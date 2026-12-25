package zip

import (
	"archive/zip"
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"strings"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/ox"
)

// The statuses of unzip.
const (
	// statusWarn follows a warning, such as an empty archive.
	statusWarn = 1
	// statusError follows an error in the data, such as a bad CRC.
	statusError = 2
	// statusFormat follows an error in the structure of the archive.
	statusFormat = 3
	// statusNoZip follows an archive that is missing or is not one.
	statusNoZip = 9
	// statusUsage follows a bad flag.
	statusUsage = 10
	// statusNoMatch follows a name that matches no member.
	statusNoMatch = 11
	// statusDisk follows a file that cannot be written.
	statusDisk = 50
	// statusMethod follows a member that unzip cannot read.
	statusMethod = 81
)

// unzipOptions holds what the flags of unzip ask for.
type unzipOptions struct {
	// mode is 'x' to extract, 'l' and 'v' to list, 't' to test, 'p' to
	// write to the standard output, 'c' to do so with the names, and 'z' to
	// show the comment.
	mode byte
	// update is set for -u and -f, which leave a file that is not older
	// than its member. freshen is set for -f, which makes no new file.
	update    bool
	freshen   bool
	fold      bool
	quiet     int
	overwrite bool
	never     bool
	junk      bool
	// control keeps the control characters of a name, and versions keeps
	// a version of VMS at its end, such as ";1".
	control  bool
	versions bool
	dir      string
	archive  string
	include  []string
	exclude  []string
}

// unzipper holds the state of one run of unzip.
type unzipper struct {
	ctx    context.Context
	inv    *applet.Invocation
	o      *unzipOptions
	out    *bufio.Writer
	loc    *time.Location
	status int
	// size is the size of the archive in bytes.
	size int64
	// files holds the members.
	files []*zip.File
	// in reads the answers to the questions of unzip.
	in *bufio.Reader
	// all and none hold the answers A and N, for every file after.
	all, none bool
}

// unzipSpec returns the flags of unzip, for its help.
func unzipSpec() applet.Spec {
	return applet.Spec{
		Usage:    "list, test and extract the members of a zip archive",
		Operands: "FILE[.zip] [NAME]... [-x NAME...] [-d DIR]",
		Status:   statusUsage,
		Flags: ox.Flags().
			Bool("list", "list the members", ox.Short("l"), ox.ShortOnly()).
			Bool("verbose", "list the members with their sizes, methods and CRCs, or show the version", ox.Short("v"), ox.ShortOnly()).
			Bool("test", "test the data of the members", ox.Short("t"), ox.ShortOnly()).
			Bool("pipe", "write the members to the standard output", ox.Short("p"), ox.ShortOnly()).
			Bool("names", "write the members to the standard output, each with its name", ox.Short("c"), ox.ShortOnly()).
			Bool("comment", "write only the comment of the archive", ox.Short("z"), ox.ShortOnly()).
			Bool("freshen", "extract only the members that are newer than a file that exists", ox.Short("f"), ox.ShortOnly()).
			Bool("update", "extract the members that are newer than their file or have none", ox.Short("u"), ox.ShortOnly()).
			Bool("fold", "match the names without regard to case", ox.Short("C"), ox.ShortOnly()).
			Bool("zipinfo", "run zipinfo with the rest of the arguments", ox.Short("Z"), ox.ShortOnly()).
			String("exdir", "extract the members into the folder DIR", ox.Short("d"), ox.ShortOnly(), ox.Spec("DIR")).
			Bool("exclude", "leave out the members that match the names after it", ox.Short("x"), ox.ShortOnly()).
			Bool("overwrite", "replace a file that exists, without a question", ox.Short("o"), ox.ShortOnly()).
			Bool("never", "never replace a file that exists", ox.Short("n"), ox.ShortOnly()).
			Bool("junk", "extract each member into the folder, without its own folders", ox.Short("j"), ox.ShortOnly()).
			Bool("control", "keep the control characters in the names of the files", ox.Short("^"), ox.ShortOnly()).
			Bool("versions", "keep a version of VMS at the end of a name, such as ;1", ox.Short("V"), ox.ShortOnly()).
			Bool("quiet", "write fewer messages, -qq for fewer still", ox.Short("q"), ox.ShortOnly()),
	}
}

// help writes the help of the applet whose flags spec gives to w.
func help(inv *applet.Invocation, w io.Writer, spec applet.Spec) {
	c := *inv
	c.Args = []string{inv.Args[0], "--help"}
	c.Stdout = w
	c.Parse(spec)
}

// runUnzip runs unzip.
func runUnzip(ctx context.Context, inv *applet.Invocation) applet.Result {
	if len(inv.Args) > 1 && strings.HasPrefix(inv.Args[1], "-Z") {
		args := inv.Args[2:]
		if inv.Args[1] != "-Z" {
			args = append([]string{"-" + inv.Args[1][2:]}, args...)
		}
		return zipinfo(ctx, inv, args)
	}
	o, res, ok := parseUnzip(inv)
	if !ok {
		return res
	}
	u := &unzipper{ctx: ctx, inv: inv, o: o, out: bufio.NewWriter(inv.Stdout), loc: inv.Zone(), in: bufio.NewReader(inv.Stdin)}
	st := u.run()
	if err := u.out.Flush(); err != nil {
		return inv.WriteError(err)
	}
	return st
}

// parseUnzip reads the arguments of unzip, as Info-ZIP reads them: flags
// before the archive, then names, -x and its names, and -d anywhere.
func parseUnzip(inv *applet.Invocation) (*unzipOptions, applet.Result, bool) {
	o := &unzipOptions{mode: 'x'}
	args := inv.Args[1:]
	if len(args) == 0 {
		help(inv, inv.Stdout, unzipSpec())
		return nil, applet.Exit(0), false
	}
	switch args[0] {
	case "--help", "-h":
		help(inv, inv.Stdout, unzipSpec())
		return nil, applet.Exit(0), false
	case "--version", "-v":
		if len(args) == 1 {
			inv.WriteVersion()
			return nil, applet.Exit(0), false
		}
	}
	i := 0
	for ; i < len(args); i++ {
		a := args[i]
		if len(a) < 2 || a[0] != '-' {
			break
		}
		if a == "--" {
			i++
			break
		}
		next, res, ok := o.flags(inv, a, args[i+1:])
		if !ok {
			return nil, res, false
		}
		i += next
	}
	if i >= len(args) {
		return nil, unzipUsage(inv), false
	}
	o.archive = args[i]
	list := &o.include
	for i++; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "-x":
			list = &o.exclude
		case strings.HasPrefix(a, "-d"):
			if a != "-d" {
				o.dir = a[2:]
			} else if i+1 < len(args) {
				i++
				o.dir = args[i]
			} else {
				return nil, unzipUsage(inv), false
			}
		default:
			*list = append(*list, a)
		}
	}
	if o.mode == 'x' && o.overwrite && o.never {
		fmt.Fprintln(inv.Stdout, "caution:  both -n and -o specified; ignoring -o")
		o.overwrite = false
	}
	return o, applet.Result{}, true
}

// flags reads the word of flags a, with rest the words after it. It
// returns how many words of rest a flag took.
func (o *unzipOptions) flags(inv *applet.Invocation, a string, rest []string) (int, applet.Result, bool) {
	for j := 1; j < len(a); j++ {
		c := a[j]
		switch c {
		case 'l', 'v', 't', 'p', 'c', 'z':
			o.mode = c
		case 'f':
			o.freshen, o.update = true, true
		case 'u':
			o.update = true
		case 'C':
			o.fold = true
		case 'Z':
			fmt.Fprintln(inv.Stderr, "error:  -Z must be first option for ZipInfo mode (check UNZIP variable?)")
			return 0, unzipUsage(inv), false
		case 'q':
			o.quiet++
		case 'o':
			o.overwrite = true
		case 'n':
			o.never = true
		case 'j':
			o.junk = true
		case '^':
			o.control = true
		case 'V':
			o.versions = true
		case 'd':
			if j+1 < len(a) {
				o.dir = a[j+1:]
				return 0, applet.Result{}, true
			}
			if len(rest) == 0 {
				return 0, unzipUsage(inv), false
			}
			o.dir = rest[0]
			return 1, applet.Result{}, true
		case 'h':
			help(inv, inv.Stdout, unzipSpec())
			return 0, applet.Exit(0), false
		default:
			return 0, unzipUsage(inv), false
		}
	}
	return 0, applet.Result{}, true
}

// unzipUsage writes the help to the standard error, as Info-ZIP does
// after a bad flag.
func unzipUsage(inv *applet.Invocation) applet.Result {
	help(inv, inv.Stderr, unzipSpec())
	return applet.Exit(statusUsage)
}

// raise raises the status of the run to s.
func (u *unzipper) raise(s int) {
	u.status = max(u.status, s)
}

// warn writes a message to the standard error, after the messages before
// it on the standard output.
func (u *unzipper) warn(format string, args ...any) {
	_ = u.out.Flush()
	fmt.Fprintf(u.inv.Stderr, format, args...)
}

// open opens the archive, with the suffixes .zip and .ZIP that Info-ZIP
// tries. It writes the message and returns false when it fails.
func (u *unzipper) open() (*zip.Reader, func(), bool) {
	name := u.o.archive
	var f fs.File
	var err error
	for _, n := range []string{name, name + ".zip", name + ".ZIP"} {
		var fi fs.FileInfo
		if fi, err = u.inv.Stat(n); err != nil || fi.IsDir() {
			continue
		}
		if f, err = u.inv.Open(n); err == nil {
			u.o.archive = n
			u.size = fi.Size()
			break
		}
	}
	if f == nil {
		u.warn("unzip:  cannot find or open %s, %s.zip or %s.ZIP.\n", name, name, name)
		u.raise(statusNoZip)
		return nil, nil, false
	}
	closeIt := func() { _ = f.Close() }
	ra, ok := f.(io.ReaderAt)
	if !ok {
		b, err := io.ReadAll(f)
		closeIt()
		if err != nil {
			u.warn("unzip:  cannot read %s: %s\n", u.o.archive, applet.ErrorText(err))
			u.raise(statusNoZip)
			return nil, nil, false
		}
		ra, closeIt = strings.NewReader(string(b)), func() {}
	}
	if u.o.quiet == 0 && u.o.mode != 'p' {
		fmt.Fprintf(u.out, "Archive:  %s\n", u.o.archive)
	}
	zr, err := zip.NewReader(ra, u.size)
	if err != nil && !errors.Is(err, zip.ErrInsecurePath) {
		closeIt()
		if errors.Is(err, zip.ErrFormat) {
			u.warn("  End-of-central-directory signature not found.  Either this file is not\n" +
				"  a zipfile, or it constitutes one disk of a multi-part archive.  In the\n" +
				"  latter case the central directory and zipfile comment will be found on\n" +
				"  the last disk(s) of this archive.\n")
			u.warn("unzip:  cannot find zipfile directory in one of %s or\n        %s.zip, and cannot find %s.ZIP, period.\n", name, name, name)
			u.raise(statusNoZip)
		} else {
			u.warn("error [%s]:  %s\n", u.o.archive, applet.ErrorText(err))
			u.raise(statusFormat)
		}
		return nil, nil, false
	}
	u.files = zr.File
	return zr, closeIt, true
}

// run runs the operation of the flags.
func (u *unzipper) run() applet.Result {
	zr, closeIt, ok := u.open()
	if !ok {
		return applet.Exit(u.status)
	}
	defer closeIt()
	if u.o.mode == 'z' || u.o.quiet == 0 && u.o.mode != 'p' {
		u.comment(zr.Comment)
	}
	if u.o.mode == 'z' {
		return applet.Exit(u.status)
	}
	if len(u.files) == 0 {
		u.warn("warning [%s]:  zipfile is empty\n", u.o.archive)
		return applet.Exit(statusWarn)
	}
	sel := u.selected()
	switch u.o.mode {
	case 'l':
		u.list(sel)
	case 'v':
		u.listVerbose(sel)
	case 't':
		u.test(sel)
	case 'p', 'c':
		u.pipe(sel)
	default:
		u.extract(sel)
	}
	if u.ctx.Err() != nil {
		return applet.Canceled(u.ctx)
	}
	return applet.Exit(u.status)
}

// comment writes the comment s of the archive without its carriage
// returns, and ends its last line.
func (u *unzipper) comment(s string) {
	if s == "" {
		return
	}
	s = strings.ReplaceAll(s, "\r", "")
	_, _ = u.out.WriteString(s)
	if !strings.HasSuffix(s, "\n") {
		_ = u.out.WriteByte('\n')
	}
}

// match reports whether the member name matches the wildcard p, without
// regard to case for -C.
func (u *unzipper) match(p, name string) bool {
	if u.o.fold {
		p, name = strings.ToLower(p), strings.ToLower(name)
	}
	return match(p, name)
}

// selected returns the indexes of the members that the names select and
// the excludes leave. It writes a caution for each name that matches no
// member, except in a listing.
func (u *unzipper) selected() []int {
	found := make([]bool, len(u.o.include))
	excluded := make([]bool, len(u.o.exclude))
	var sel []int
	for i, f := range u.files {
		ok := len(u.o.include) == 0
		for k, p := range u.o.include {
			if u.match(p, f.Name) {
				found[k] = true
				ok = true
			}
		}
		for k, p := range u.o.exclude {
			if u.match(p, f.Name) {
				excluded[k] = true
				ok = false
			}
		}
		if ok {
			sel = append(sel, i)
		}
	}
	listing := u.o.mode == 'l' || u.o.mode == 'v'
	for k, p := range u.o.include {
		if !found[k] && !listing {
			u.warn("caution: filename not matched:  %s\n", p)
			u.raise(statusNoMatch)
		}
	}
	for k, p := range u.o.exclude {
		if !excluded[k] && !listing {
			u.warn("caution: excluded filename not matched:  %s\n", p)
		}
	}
	if len(sel) == 0 {
		u.raise(statusNoMatch)
	}
	return sel
}
