package zip

import (
	"archive/zip"
	"bufio"
	"bytes"
	"compress/flate"
	"context"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"io/fs"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/vfs"
	"github.com/xo/ox"
)

// The statuses of zip.
const (
	statusZipFormat  = 3
	statusNothing    = 12
	statusZipUsage   = 16
	statusZipWrite   = 14
	statusZipOpen    = 15
	statusZipMissing = 18
)

// bufferLimit is the most bytes of a file that zip keeps in memory. It
// reads a larger file twice.
var bufferLimit = 8 << 20

// maxComment is the most bytes that the comment of an archive holds.
const maxComment = 1<<16 - 1

// zipOptions holds what the flags of zip ask for.
type zipOptions struct {
	recurse  bool
	junk     bool
	quiet    bool
	move     bool
	update   bool
	freshen  bool
	delete   bool
	symlinks bool
	noDirs   bool
	level    int
	out      string
	archive  string
	names    []string
	excludes []string
	// includes holds the patterns of -i. A file that matches none of them
	// is left out.
	includes []string
	// stored holds the suffixes of -n, whose files zip does not compress.
	stored  []string
	verbose bool
	comment bool
	noExtra bool
	grow    bool
	// stdinAt is the place among names of the names of the standard
	// input, for -@, or -1.
	stdinAt int
}

// source is a file that zip adds, or a member that it keeps.
type source struct {
	name string
	// path is the path of the file, or "-" for the standard input.
	path string
	fi   fs.FileInfo
	old  *zip.File
	// data holds the standard input.
	data []byte
}

// zipper holds the state of one run of zip.
type zipper struct {
	ctx context.Context
	inv *applet.Invocation
	o   *zipOptions
	// msg takes the messages: the standard output, or the standard error
	// when the archive goes to the standard output.
	msg    *bufio.Writer
	loc    *time.Location
	status int
	added  map[string]bool
	// comment is the comment of the archive.
	comment string
	// size and packed hold the bytes of the members before and after they
	// are compressed, for -v.
	size, packed uint64
}

// zipSpec returns the flags of zip, for its help.
func zipSpec() applet.Spec {
	return applet.Spec{
		Usage:    "add files to a zip archive, and delete members of it. -0 stores, -1 to -9 compress, and -6 is the default",
		Operands: "ARCHIVE[.zip] [FILE]... [-x PATTERN...]",
		Status:   statusZipUsage,
		Flags: ox.Flags().
			Bool("recurse-paths", "add the files under each folder", ox.Short("r")).
			Bool("junk-paths", "store each file without its folders", ox.Short("j")).
			Bool("quiet", "write no message of each file", ox.Short("q")).
			Bool("move", "remove each file after zip adds it", ox.Short("m")).
			Bool("update", "add only the files that are new or newer than their members", ox.Short("u")).
			Bool("freshen", "replace only the members whose files are newer", ox.Short("f")).
			Bool("delete", "delete the members that match the names", ox.Short("d")).
			Bool("names-stdin", "read the names of the files from the standard input", ox.Short("@")).
			Bool("symlinks", "store a symbolic link as a link, and not its target", ox.Short("y")).
			Bool("no-dir-entries", "store no member for a folder", ox.Short("D")).
			Bool("exclude", "leave out the files that match the patterns after it", ox.Short("x")).
			Bool("include", "add only the files that match the patterns after it", ox.Short("i")).
			Bool("verbose", "show the sizes of each file, or the version without other arguments", ox.Short("v")).
			Bool("archive-comment", "read the comment of the archive from the standard input, up to a line with only .", ox.Short("z")).
			Bool("strip-extra", "store no extra fields", ox.Short("X")).
			Bool("grow", "add to the archive, which is the default", ox.Short("g")).
			String("suffixes", "do not compress the files with the suffixes LIST, as in .png:.jpg", ox.Short("n"), ox.Spec("LIST")).
			String("out", "write the archive to OUT, and leave ARCHIVE as it is", ox.Short("O"), ox.Spec("OUT")),
	}
}

// runZip runs zip.
func runZip(ctx context.Context, inv *applet.Invocation) applet.Result {
	o, res, ok := parseZip(inv)
	if !ok {
		return res
	}
	w := inv.Stdout
	if o.out == "-" || o.out == "" && o.archive == "-" {
		w = inv.Stderr
	}
	z := &zipper{ctx: ctx, inv: inv, o: o, msg: bufio.NewWriter(w), loc: inv.Zone(), added: map[string]bool{}}
	st := z.run()
	if err := z.msg.Flush(); err != nil {
		return inv.WriteError(err)
	}
	return st
}

// zipError writes an error of zip to the standard output and returns its
// status.
func zipError(inv *applet.Invocation, status int, format string, args ...any) applet.Result {
	fmt.Fprintf(inv.Stdout, "\nzip error: %s\n", fmt.Sprintf(format, args...))
	return applet.Exit(status)
}

// longFlags maps the long flags of zip that take no value to their short
// letters.
var longFlags = map[string]byte{
	"recurse-paths": 'r', "junk-paths": 'j', "quiet": 'q', "move": 'm',
	"update": 'u', "freshen": 'f', "delete": 'd', "names-stdin": '@',
	"symlinks": 'y', "no-dir-entries": 'D', "exclude": 'x', "help": 'h',
	"version": 'v', "verbose": 'v', "include": 'i', "archive-comment": 'z',
	"strip-extra": 'X', "grow": 'g', "suffixes": 'n',
}

// parseZip reads the arguments of zip, as Info-ZIP reads them: flags
// anywhere, the archive first among the operands, and the patterns of -x
// up to the next flag.
func parseZip(inv *applet.Invocation) (*zipOptions, applet.Result, bool) {
	o := &zipOptions{level: 6, stdinAt: -1}
	args := inv.Args[1:]
	if len(args) == 0 || len(args) == 1 && (args[0] == "-h" || args[0] == "--help") {
		help(inv, inv.Stdout, zipSpec())
		return nil, applet.Exit(0), false
	}
	if len(args) == 1 && (args[0] == "-v" || args[0] == "--version") {
		inv.WriteVersion()
		return nil, applet.Exit(0), false
	}
	var operands []string
	flags := true
	for i := 0; i < len(args); i++ {
		a := args[i]
		if !flags || a == "-" || !strings.HasPrefix(a, "-") {
			operands = append(operands, a)
			continue
		}
		if a == "--" {
			flags = false
			continue
		}
		var letters []byte
		if long, ok := strings.CutPrefix(a, "--"); ok {
			name, value, hasValue := strings.Cut(long, "=")
			if name == "out" {
				switch {
				case hasValue:
					o.out = value
				case i+1 < len(args):
					i++
					o.out = args[i]
				default:
					return nil, zipError(inv, statusZipUsage, "Invalid command arguments (option 'O' (set out zipfile different than in zipfile) requires a value)"), false
				}
				continue
			}
			c, ok := longFlags[name]
			if ok && hasValue && (c == 'x' || c == 'i' || c == 'n') {
				o.addValues(c, value)
				continue
			}
			if !ok || hasValue {
				return nil, zipError(inv, statusZipUsage, "Invalid command arguments (long option '%s' not supported)", name), false
			}
			letters = []byte{c}
		} else {
			letters = []byte(a[1:])
		}
		for j := 0; j < len(letters); j++ {
			c := letters[j]
			switch {
			case c >= '0' && c <= '9':
				o.level = int(c - '0')
			case c == 'O':
				switch {
				case j+1 < len(letters):
					o.out = string(letters[j+1:])
				case i+1 < len(args):
					i++
					o.out = args[i]
				default:
					return nil, zipError(inv, statusZipUsage, "Invalid command arguments (option 'O' (set out zipfile different than in zipfile) requires a value)"), false
				}
				j = len(letters)
			case (c == 'x' || c == 'i' || c == 'n') && j+1 < len(letters):
				o.addValues(c, string(letters[j+1:]))
				j = len(letters)
			case c == 'n':
				if i+1 >= len(args) {
					return nil, zipError(inv, statusZipUsage, "Invalid command arguments (option 'n' (don't compress files with these suffixes) requires a value)"), false
				}
				i++
				o.addValues(c, args[i])
			case c == 'x' || c == 'i':
				n := 0
				for i+1 < len(args) && (args[i+1] == "-" || !strings.HasPrefix(args[i+1], "-")) {
					i++
					if args[i] == "@" {
						break
					}
					n++
					o.addValues(c, args[i])
				}
				if n == 0 {
					what := "exclude files matching patterns"
					if c == 'i' {
						what = "include only files matching patterns"
					}
					return nil, zipError(inv, statusZipUsage, "Invalid command arguments (option '%c' (%s) requires a value)", c, what), false
				}
			case c == 'h':
				help(inv, inv.Stdout, zipSpec())
				return nil, applet.Exit(0), false
			case c == '@':
				o.stdinAt = max(len(operands)-1, 0)
			default:
				if !o.setFlag(c) {
					return nil, zipError(inv, statusZipUsage, "Invalid command arguments (short option '%c' not supported)", c), false
				}
			}
		}
	}
	if len(operands) == 0 {
		return nil, zipError(inv, statusZipUsage, "Invalid command arguments (nothing to select from)"), false
	}
	o.archive = operands[0]
	o.names = operands[1:]
	if o.archive != "-" && !strings.Contains(path.Base(o.archive), ".") {
		o.archive += ".zip"
	}
	if o.out != "" && o.out != "-" && !strings.Contains(path.Base(o.out), ".") {
		o.out += ".zip"
	}
	return o, applet.Result{}, true
}

// addValues adds the value v of the flag c, which is -x, -i or -n.
func (o *zipOptions) addValues(c byte, v string) {
	switch c {
	case 'x':
		o.excludes = append(o.excludes, v)
	case 'i':
		o.includes = append(o.includes, v)
	default:
		o.stored = strings.FieldsFunc(v, func(r rune) bool { return r == ':' || r == ';' })
	}
}

// setFlag sets the flag of the letter c that takes no value. It returns
// false for a letter that zip does not know.
func (o *zipOptions) setFlag(c byte) bool {
	switch c {
	case 'r':
		o.recurse = true
	case 'j':
		o.junk = true
	case 'q':
		o.quiet = true
	case 'v':
		o.verbose, o.quiet = true, false
	case 'z':
		o.comment = true
	case 'X':
		o.noExtra = true
	case 'g':
		// zip always keeps the members that are there.
		o.grow = true
	case 'm':
		o.move = true
	case 'u':
		o.update = true
	case 'f':
		o.freshen = true
	case 'd':
		o.delete = true
	case 'y':
		o.symlinks = true
	case 'D':
		o.noDirs = true
	default:
		return false
	}
	return true
}

// warn writes a warning of zip.
func (z *zipper) warn(format string, args ...any) {
	fmt.Fprintf(z.msg, "\tzip warning: %s\n", fmt.Sprintf(format, args...))
}

// fail writes an error of zip and returns its status.
func (z *zipper) fail(status int, format string, args ...any) applet.Result {
	fmt.Fprintf(z.msg, "\nzip error: %s\n", fmt.Sprintf(format, args...))
	return applet.Exit(status)
}

// readOld opens the archive that exists, and returns nil when there is
// none.
func (z *zipper) readOld() (*zip.Reader, func(), applet.Result, bool) {
	o := z.o
	none := func() {}
	if o.archive == "-" {
		return nil, none, applet.Result{}, true
	}
	// The new archive replaces this one while it is open, which Windows allows
	// only with this flag.
	f, err := z.inv.OpenFile(o.archive, vfs.O_RDONLY|vfs.O_SHARE_DELETE, 0)
	if errors.Is(err, fs.ErrNotExist) {
		if o.out != "" && o.out != o.archive {
			fmt.Fprintf(z.msg, "zip I/O error: %s\n", applet.ErrorText(err))
			fmt.Fprintf(z.msg, "zip error: File not found or no read permission (%s)\n", o.archive)
			return nil, none, applet.Exit(statusZipMissing), false
		}
		return nil, none, applet.Result{}, true
	}
	if err != nil {
		return nil, none, z.fail(statusZipOpen, "Could not open input archive (%s): %s", o.archive, applet.ErrorText(err)), false
	}
	fi, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return nil, none, z.fail(statusZipOpen, "Could not open input archive (%s): %s", o.archive, applet.ErrorText(err)), false
	}
	closeIt := func() { _ = f.Close() }
	ra, ok := f.(io.ReaderAt)
	if !ok {
		b, err := io.ReadAll(f)
		closeIt()
		if err != nil {
			return nil, none, z.fail(statusZipOpen, "Could not open input archive (%s): %s", o.archive, applet.ErrorText(err)), false
		}
		ra, closeIt = bytes.NewReader(b), none
	}
	zr, err := zip.NewReader(ra, fi.Size())
	if err != nil && !errors.Is(err, zip.ErrInsecurePath) {
		closeIt()
		return nil, none, z.fail(statusZipFormat, "Zip file structure invalid (%s)", o.archive), false
	}
	return zr, closeIt, applet.Result{}, true
}

// run reads the archive that exists, changes its members and writes it.
func (z *zipper) run() applet.Result {
	o := z.o
	if o.delete && o.archive == "-" {
		return z.fail(statusZipUsage, "Invalid command arguments (can't use -d, -f, -u, -U, or -g on stdout\n)")
	}
	zr, closeIt, res, ok := z.readOld()
	if !ok {
		return res
	}
	defer closeIt()
	var old []*zip.File
	if zr != nil {
		old = zr.File
		z.comment = zr.Comment
	}
	if len(old) == 0 && (o.update || o.freshen || o.grow) {
		z.warn("%s not found or empty", o.archive)
	}
	names := o.names
	if o.stdinAt >= 0 {
		in, err := z.stdinNames()
		if err != nil {
			return z.inv.WriteError(err)
		}
		names = slices.Insert(slices.Clone(names), min(o.stdinAt, len(names)), in...)
	}
	// Without names, -u and -f look at the file of each member.
	all := len(names) == 0 && (o.update || o.freshen)
	for _, f := range old {
		if !all {
			break
		}
		if _, err := z.inv.Lstat(f.Name); err == nil {
			names = append(names, f.Name)
		}
	}
	members := make([]*source, len(old))
	for i, f := range old {
		members[i] = &source{name: f.Name, old: f}
	}
	if o.delete {
		return z.deleteMembers(members, names)
	}
	var added []*source
	for _, name := range names {
		if z.ctx.Err() != nil {
			return applet.Canceled(z.ctx)
		}
		added = z.addName(added, name)
	}
	changed := false
	byName := map[string]int{}
	for i, m := range members {
		byName[m.name] = i
	}
	var fresh []*source
	for _, s := range added {
		if i, ok := byName[s.name]; ok {
			if (o.update || o.freshen) && !z.newer(s, members[i].old) {
				continue
			}
			s.old = members[i].old
			members[i] = s
			changed = true
			continue
		}
		if o.freshen {
			continue
		}
		fresh = append(fresh, s)
		changed = true
	}
	switch {
	case changed || o.comment && len(members) > 0:
	case len(o.includes) > 0 && len(added) == 0 && len(names) > 0:
		// The archive is written, and can be empty.
	case o.update || o.freshen:
		return applet.Exit(statusNothing)
	default:
		return z.fail(statusNothing, "Nothing to do! (%s)", z.shownOut())
	}
	members = append(members, fresh...)
	if res, ok := z.write(members); !ok {
		return res
	}
	if o.move {
		z.removeAdded(members)
	}
	return applet.Exit(z.status)
}

// shownOut returns the name of the archive in the messages.
func (z *zipper) shownOut() string {
	return z.o.archive
}

// stdinNames reads the names of -@, one on each line.
func (z *zipper) stdinNames() ([]string, error) {
	var names []string
	sc := bufio.NewScanner(z.inv.Stdin)
	sc.Buffer(make([]byte, 64*1024), 1<<20)
	for sc.Scan() {
		if line := strings.TrimRight(sc.Text(), "\r"); line != "" {
			names = append(names, line)
		}
	}
	return names, sc.Err()
}

// deleteMembers deletes the members that match the patterns names, and
// writes the archive.
func (z *zipper) deleteMembers(members []*source, names []string) applet.Result {
	gone := make([]bool, len(members))
	deleted := false
	for _, p := range names {
		found := false
		for i, m := range members {
			if match(p, m.name) {
				gone[i] = true
				found = true
				deleted = true
			}
		}
		if !found {
			z.warn("name not matched: %s", p)
		}
	}
	if !deleted {
		return z.fail(statusNothing, "Nothing to do! (%s)", z.shownOut())
	}
	var keep []*source
	for i, m := range members {
		if gone[i] {
			if !z.o.quiet {
				fmt.Fprintf(z.msg, "deleting: %s\n", m.name)
			}
			continue
		}
		keep = append(keep, m)
	}
	if res, ok := z.write(keep); !ok {
		return res
	}
	return applet.Exit(z.status)
}

// newer reports whether the file of s is newer than the member old, by
// the two seconds of the time of MS-DOS.
func (z *zipper) newer(s *source, old *zip.File) bool {
	if s.fi == nil {
		return true
	}
	return s.fi.ModTime().Unix()/2 > modTime(&old.FileHeader, z.loc).Unix()/2
}

// memberName returns the name of the member of the file p: without a
// leading "/", "./" or ".." part, and only its last part for -j.
func (z *zipper) memberName(p string, dir bool) string {
	var parts []string
	for _, s := range strings.Split(p, "/") {
		if s != "" && s != "." && s != ".." {
			parts = append(parts, s)
		}
	}
	if z.o.junk && len(parts) > 0 {
		parts = parts[len(parts)-1:]
	}
	name := strings.Join(parts, "/")
	if dir && name != "" {
		name += "/"
	}
	return name
}

// excluded reports whether a pattern of -x matches the member name, or no
// pattern of -i does.
func (z *zipper) excluded(name string) bool {
	for _, p := range z.o.excludes {
		if match(p, name) {
			return true
		}
	}
	return len(z.o.includes) > 0 && !slices.ContainsFunc(z.o.includes, func(p string) bool { return match(p, name) })
}

// isArchive reports whether the path p is the archive or the output.
func (z *zipper) isArchive(p string) bool {
	a := z.inv.Abs(p)
	return z.o.archive != "-" && a == z.inv.Abs(z.o.archive) || z.o.out != "" && z.o.out != "-" && a == z.inv.Abs(z.o.out)
}

// addName adds the file of the operand name to added, with the files
// under it for -r.
func (z *zipper) addName(added []*source, name string) []*source {
	if name == "-" {
		data, err := io.ReadAll(z.inv.Stdin)
		if err != nil {
			z.warn("could not read the standard input: %s", applet.ErrorText(err))
			return added
		}
		if z.added["-"] {
			return added
		}
		z.added["-"] = true
		return append(added, &source{name: "-", path: "-", data: data})
	}
	stat := z.inv.Stat
	if z.o.symlinks {
		stat = z.inv.Lstat
	}
	fi, err := stat(name)
	if err != nil {
		z.warn("name not matched: %s", name)
		return added
	}
	return z.addPath(added, name, fi, 0)
}

// addPath adds the file p with the information fi, and the files under
// it for -r. depth bounds the walk.
func (z *zipper) addPath(added []*source, p string, fi fs.FileInfo, depth int) []*source {
	if z.ctx.Err() != nil || depth > 256 {
		return added
	}
	dir := fi.IsDir()
	name := z.memberName(p, dir)
	switch {
	case name == "" || z.isArchive(p):
	case dir && (z.o.junk || z.o.noDirs):
	case !dir && !fi.Mode().IsRegular() && fi.Mode()&fs.ModeSymlink == 0:
		// a named pipe or a device
	case z.excluded(name) || z.added[name]:
	default:
		z.added[name] = true
		added = append(added, &source{name: name, path: p, fi: fi})
	}
	if !dir || !z.o.recurse {
		return added
	}
	entries, err := z.readDir(p)
	if err != nil {
		z.warn("could not read the folder %s: %s", p, applet.ErrorText(err))
		return added
	}
	for _, e := range entries {
		child := strings.TrimSuffix(p, "/") + "/" + e
		stat := z.inv.Stat
		if z.o.symlinks {
			stat = z.inv.Lstat
		}
		cfi, err := stat(child)
		if err != nil {
			z.warn("name not matched: %s", child)
			continue
		}
		added = z.addPath(added, child, cfi, depth+1)
	}
	return added
}

// readDir returns the names in the folder p, in order.
func (z *zipper) readDir(p string) ([]string, error) {
	fsys, rel, err := z.inv.Resolve(p)
	if err != nil {
		return nil, err
	}
	entries, err := fs.ReadDir(fsys, rel)
	if err != nil {
		return nil, err
	}
	names := make([]string, len(entries))
	for i, e := range entries {
		names[i] = e.Name()
	}
	slices.Sort(names)
	return names, nil
}

// write writes the members to the output, through a temporary file
// beside it that it renames at the end, as Info-ZIP does.
func (z *zipper) write(members []*source) (applet.Result, bool) {
	out := z.o.out
	if out == "" {
		out = z.o.archive
	}
	var w io.Writer
	var tmp string
	var file vfs.File
	done := func() {}
	defer func() { done() }()
	if out == "-" {
		w = z.inv.Stdout
	} else {
		var err error
		file, tmp, done, err = z.temp(out)
		if err != nil {
			fmt.Fprintf(z.msg, "zip I/O error: %s\n", applet.ErrorText(err))
			return z.fail(statusZipOpen, "Could not create output file (%s)", out), false
		}
		w = file
	}
	bw := bufio.NewWriterSize(w, 64*1024)
	zw := zip.NewWriter(bw)
	cleanup := func() {
		if file != nil {
			_ = file.Close()
			if fsys, rel, err := z.inv.Resolve(tmp); err == nil {
				_ = vfs.Remove(fsys, rel)
			}
		}
	}
	for _, m := range members {
		if z.ctx.Err() != nil {
			cleanup()
			return applet.Canceled(z.ctx), false
		}
		var err error
		if m.fi == nil && m.data == nil && m.old != nil {
			err = zw.Copy(m.old)
			z.size += m.old.UncompressedSize64
			z.packed += m.old.CompressedSize64
		} else {
			err = z.writeMember(zw, m)
		}
		if err != nil {
			cleanup()
			var rerr *readError
			if errors.As(err, &rerr) {
				fmt.Fprintf(z.msg, "zip I/O error: %s\n", applet.ErrorText(rerr.err))
				return z.fail(statusZipOpen, "Could not read the file (%s)", rerr.path), false
			}
			fmt.Fprintf(z.msg, "zip I/O error: %s\n", applet.ErrorText(err))
			return z.fail(statusZipWrite, "Output file write failure (write error on zip file)"), false
		}
	}
	if len(members) == 0 {
		z.warn("zip file empty")
	}
	if z.o.verbose && !z.o.quiet && len(members) > 0 && !z.o.delete {
		fmt.Fprintf(z.msg, "total bytes=%d, compressed=%d -> %d%% savings\n", z.size, z.packed, percent(permille(z.size, z.packed)))
	}
	if z.o.comment {
		if err := z.readComment(); err != nil {
			cleanup()
			return z.inv.WriteError(err), false
		}
	}
	err := zw.SetComment(z.comment)
	if err == nil {
		err = zw.Close()
	}
	if err == nil {
		err = bw.Flush()
	}
	if file != nil {
		if cerr := file.Close(); err == nil {
			err = cerr
		}
	}
	if err != nil {
		cleanup()
		fmt.Fprintf(z.msg, "zip I/O error: %s\n", applet.ErrorText(err))
		return z.fail(statusZipWrite, "Output file write failure (write error on zip file)"), false
	}
	if file != nil {
		fsys, rel, err := z.inv.Resolve(tmp)
		var dfs fs.FS
		var drel string
		if err == nil {
			dfs, drel, err = z.inv.Resolve(out)
		}
		if err == nil && dfs != fsys {
			err = errors.New("invalid cross-device link")
		}
		if err == nil {
			err = vfs.Rename(fsys, rel, drel)
		}
		done()
		if err != nil {
			cleanup()
			fmt.Fprintf(z.msg, "zip I/O error: %s\n", applet.ErrorText(err))
			return z.fail(statusZipOpen, "Could not create output file (%s)", out), false
		}
	}
	return applet.Result{}, true
}

// readComment reads the comment of the archive for -z: the lines of the
// standard input up to one that holds only a dot, or up to the end. It
// joins them as Info-ZIP does, with the ends of lines of MS-DOS.
func (z *zipper) readComment() error {
	if !z.o.quiet {
		if z.comment != "" {
			fmt.Fprintf(z.msg, "current zip file comment is:\n%s\n", z.comment)
		}
		fmt.Fprintln(z.msg, "enter new zip file comment (end with .):")
	}
	if err := z.msg.Flush(); err != nil {
		return err
	}
	var lines []string
	size := 0
	r := bufio.NewReader(z.inv.Stdin)
	for size <= maxComment {
		line, err := r.ReadString('\n')
		text := strings.TrimSuffix(line, "\n")
		if line != "" && text != "." {
			lines = append(lines, text)
			size += len(line)
		}
		if err != nil || text == "." {
			break
		}
	}
	z.comment = strings.Join(lines, "\r\n")
	z.comment = z.comment[:min(len(z.comment), maxComment)]
	return nil
}

// temp makes a new temporary file in the folder of the archive out. done is
// that of [applet.Invocation.OpenUnfinished], also after an error.
func (z *zipper) temp(out string) (f vfs.File, name string, done func(), err error) {
	dir := path.Dir(out)
	done = func() {}
	for i := range 100 {
		name = path.Join(dir, "zi"+strconv.FormatInt(int64(z.inv.PID()), 36)+strconv.Itoa(i))
		var fsys fs.FS
		var rel string
		fsys, rel, err = z.inv.Resolve(name)
		if err != nil {
			return nil, "", done, err
		}
		f, done, err = z.inv.OpenUnfinishedIn(fsys, rel, vfs.O_WRONLY|vfs.O_CREATE|vfs.O_EXCL, 0o666&^z.inv.Umask)
		if err == nil {
			return f, name, done, nil
		}
		if !errors.Is(err, fs.ErrExist) {
			break
		}
	}
	return nil, "", done, err
}

// readError is an error that reading the file path gave.
type readError struct {
	path string
	err  error
}

func (e *readError) Error() string { return e.path + ": " + e.err.Error() }

func (e *readError) Unwrap() error { return e.err }

// header returns the header of the member m, without its sizes.
func (z *zipper) header(m *source, mode fs.FileMode, mtime time.Time) *zip.FileHeader {
	t := mtime.In(z.loc)
	fh := &zip.FileHeader{Name: m.name, CreatorVersion: creatorUnix<<8 | 30, ReaderVersion: 10}
	fh.ModifiedDate, fh.ModifiedTime = dosTime(t)
	extra := make([]byte, 9)
	extra[0], extra[1] = byte(extTimeID&0xff), byte(extTimeID>>8)
	extra[2] = 5
	extra[4] = 1
	u := uint32(mtime.Unix())
	extra[5], extra[6], extra[7], extra[8] = byte(u), byte(u>>8), byte(u>>16), byte(u>>24)
	if !z.o.noExtra {
		fh.Extra = extra
	}
	typ := uint32(0o100000)
	switch {
	case mode.IsDir():
		typ = 0o040000
	case mode&fs.ModeSymlink != 0:
		typ = 0o120000
	}
	perm := uint32(mode.Perm())
	if mode&fs.ModeSetuid != 0 {
		perm |= 0o4000
	}
	if mode&fs.ModeSetgid != 0 {
		perm |= 0o2000
	}
	if mode&fs.ModeSticky != 0 {
		perm |= 0o1000
	}
	fh.ExternalAttrs = (typ | perm) << 16
	if mode.IsDir() {
		fh.ExternalAttrs |= 0x10
	}
	if mode.Perm()&0o200 == 0 {
		fh.ExternalAttrs |= 1
	}
	return fh
}

// levelFlags returns the bits of the general flags that say how hard
// Deflate tried at the level level, as Info-ZIP sets them.
func levelFlags(level int) uint16 {
	switch {
	case level >= 8:
		return 2
	case level == 2:
		return 4
	case level == 1:
		return 6
	}
	return 0
}

// writeMember compresses the file of m into zw, and writes its message.
func (z *zipper) writeMember(zw *zip.Writer, m *source) error {
	verb := "  adding"
	if m.old != nil {
		verb = "updating"
		if z.o.freshen {
			verb = "freshening"
		}
	}
	var mode fs.FileMode = 0o600
	mtime := z.inv.Now()
	if m.fi != nil {
		mode, mtime = m.fi.Mode(), m.fi.ModTime()
	}
	fh := z.header(m, mode, mtime)
	switch {
	case mode.IsDir():
		if _, err := zw.CreateRaw(fh); err != nil {
			return err
		}
		z.message(verb, m.name, 0, 0, "stored 0%")
		return nil
	case mode&fs.ModeSymlink != 0:
		fsys, rel, err := z.inv.Resolve(m.path)
		var target string
		if err == nil {
			target, err = fs.ReadLink(fsys, rel)
		}
		if err != nil {
			return &readError{m.path, err}
		}
		m.data = []byte(target)
	}
	// The first pass reads the data, its CRC and its size compressed.
	sum := crc32.NewIEEE()
	raw := &capBuffer{limit: bufferLimit}
	packed := &capBuffer{limit: bufferLimit}
	var fw *flate.Writer
	level := z.o.level
	if slices.ContainsFunc(z.o.stored, func(s string) bool { return strings.HasSuffix(m.name, s) }) {
		level = 0
	}
	if level > 0 {
		var err error
		if fw, err = flate.NewWriter(packed, level); err != nil {
			return err
		}
	}
	n, err := z.copySource(m, func(b []byte) error {
		sum.Write(b)
		raw.Write(b)
		if fw != nil {
			_, err := fw.Write(b)
			return err
		}
		return nil
	})
	if err != nil {
		return err
	}
	if fw != nil {
		if err := fw.Close(); err != nil {
			return err
		}
	}
	fh.CRC32 = sum.Sum32()
	fh.UncompressedSize64 = uint64(n)
	deflate := fw != nil && n > 0 && packed.n < n
	if deflate {
		fh.Method = zip.Deflate
		fh.ReaderVersion = 20
		fh.Flags |= levelFlags(level)
		fh.CompressedSize64 = uint64(packed.n)
	} else {
		fh.Method = zip.Store
		fh.CompressedSize64 = uint64(n)
	}
	w, err := zw.CreateRaw(fh)
	if err != nil {
		return err
	}
	switch {
	case deflate && !packed.over:
		_, err = w.Write(packed.Bytes())
	case !deflate && !raw.over:
		_, err = w.Write(raw.Bytes())
	case deflate:
		// The second pass compresses again, which gives the same bytes.
		var fw2 *flate.Writer
		if fw2, err = flate.NewWriter(w, level); err != nil {
			return err
		}
		if _, err = z.copySource(m, func(b []byte) error { _, err := fw2.Write(b); return err }); err == nil {
			err = fw2.Close()
		}
	default:
		_, err = z.copySource(m, func(b []byte) error { _, err := w.Write(b); return err })
	}
	if err != nil {
		return err
	}
	if deflate {
		z.message(verb, m.name, n, packed.n, fmt.Sprintf("deflated %d%%", percent(permille(uint64(n), uint64(packed.n)))))
	} else {
		z.message(verb, m.name, n, n, "stored 0%")
	}
	return nil
}

// message writes the line of a member that zip wrote, with size bytes
// before zip compressed it and packed after.
func (z *zipper) message(verb, name string, size, packed int64, how string) {
	z.size += uint64(size)
	z.packed += uint64(packed)
	switch {
	case z.o.quiet:
	case z.o.verbose:
		fmt.Fprintf(z.msg, "%s: %s\t(in=%d) (out=%d) (%s)\n", verb, name, size, packed, how)
	default:
		fmt.Fprintf(z.msg, "%s: %s (%s)\n", verb, name, how)
	}
}

// copySource passes the data of m to put, in pieces, and returns its size.
func (z *zipper) copySource(m *source, put func([]byte) error) (int64, error) {
	if m.data != nil || m.path == "-" {
		return int64(len(m.data)), put(m.data)
	}
	f, err := z.inv.Open(m.path)
	if err != nil {
		return 0, &readError{m.path, err}
	}
	defer f.Close()
	buf := make([]byte, 64*1024)
	var n int64
	for {
		if z.ctx.Err() != nil {
			return n, z.ctx.Err()
		}
		k, err := f.Read(buf)
		if k > 0 {
			n += int64(k)
			if perr := put(buf[:k]); perr != nil {
				return n, perr
			}
		}
		if err == io.EOF {
			return n, nil
		}
		if err != nil {
			return n, &readError{m.path, err}
		}
	}
}

// capBuffer keeps the bytes written to it up to its limit, and counts
// them all.
type capBuffer struct {
	bytes.Buffer
	limit int
	n     int64
	over  bool
}

func (c *capBuffer) Write(b []byte) (int, error) {
	c.n += int64(len(b))
	if !c.over {
		if c.Len()+len(b) > c.limit {
			c.over = true
			c.Reset()
		} else {
			c.Buffer.Write(b)
		}
	}
	return len(b), nil
}

// removeAdded removes the files that zip added, for -m: the files first,
// then the folders, the deepest first.
func (z *zipper) removeAdded(members []*source) {
	var dirs []string
	for _, m := range members {
		if m.fi == nil || m.path == "-" {
			continue
		}
		if m.fi.IsDir() {
			dirs = append(dirs, m.path)
			continue
		}
		z.remove(m.path)
	}
	slices.SortFunc(dirs, func(a, b string) int { return strings.Count(b, "/") - strings.Count(a, "/") })
	for _, d := range dirs {
		z.remove(d)
	}
}

// remove removes the file p.
func (z *zipper) remove(p string) {
	fsys, rel, err := z.inv.Resolve(p)
	if err == nil {
		err = vfs.Remove(fsys, rel)
	}
	if err != nil {
		z.warn("could not delete %s: %s", p, applet.ErrorText(err))
	}
}
