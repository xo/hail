// Package file is the applet file, which follows file 5.48 (D47, D51,
// W120). The command line is the applet's: the flags, -f, -F, -0, -N, -n,
// the padding of the names, the messages and the statuses. The module
// github.com/xo/magic, a port of libmagic 5.48 with the rules of file built
// in, identifies what a file holds. magic.DetectFS reads each file through
// the file system of the invocation, and names a directory, a link or a
// device by its kind, as file does.
//
// The rules are built in, so -m, -c, -C and -l, which load, check, compile
// and list rules, are errors. -p, -S and -d are taken and change nothing:
// the applet changes no time of a file, runs no sandbox and prints no
// debug output. -z and -Z decode in the process, as file -S does.
package file

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"io"
	"strings"
	"syscall"

	"github.com/xo/hail/applet"
	"github.com/xo/magic"
	"github.com/xo/ox"
)

// File is the applet file.
var File = &applet.Command{Name: "file", Run: run}

// options holds what the flags of file ask for.
type options struct {
	// brief counts -b, and nul counts -0.
	brief, nul int
	sep        string
	nopad      bool
	nobuffer   bool
	raw        bool

	mime, mimeType, mimeEncoding, apple, ext bool

	keep, follow, errors, decompress, noreport, devices bool
	checks                                              []magic.Check
	// limit is the value of -P bytes, and limitSet tells that it was set.
	limit    int
	limitSet bool
}

// checks maps the names that -e takes to the tests of magic, in the order
// of file. "tokens" is a test that libmagic no longer has.
var checks = []struct {
	name  string
	check magic.Check
}{
	{"apptype", magic.CheckAppType},
	{"ascii", magic.CheckText},
	{"cdf", magic.CheckCDF},
	{"compress", magic.CheckCompress},
	{"csv", magic.CheckCSV},
	{"elf", magic.CheckELF},
	{"encoding", magic.CheckEncoding},
	{"soft", magic.CheckRules},
	{"tar", magic.CheckTar},
	{"json", magic.CheckJSON},
	{"simh", magic.CheckSIMH},
	{"text", magic.CheckText},
	{"tokens", magic.CheckTokens},
}

// params are the names that -P takes, with the largest value of each, in
// the order of file.
var params = []struct {
	name string
	max  int
}{
	{"bytes", 0x7fffffff},
	{"elf_notes", 0xffff},
	{"elf_phnum", 0xffff},
	{"elf_shnum", 0xffff},
	{"elf_shsize", 0xffff},
	{"encoding", 0x7fffffff},
	{"indir", 0xffff},
	{"name", 0xffff},
	{"regex", 0xffff},
	{"magwarn", 0x7fffffff},
}

// filer runs file.
type filer struct {
	inv    *applet.Invocation
	out    *bufio.Writer
	utf8   bool
	status int
}

// run runs file.
func run(ctx context.Context, inv *applet.Invocation) applet.Result {
	_, posixly := inv.Env.Lookup("POSIXLY_CORRECT")
	o := options{sep: ":", follow: posixly}
	f := &filer{inv: inv, out: bufio.NewWriterSize(inv.Stdout, 64*1024), utf8: inv.UTF8()}
	var badTest bool
	// action is the first flag of -c, -C and -l, which need rules that
	// the applet cannot read, and magicFile is set by -m.
	var action, magicFile string
	didFiles := false
	// listErr is an error that ends file in -f, such as a failed write.
	var listErr error
	usage := func() error {
		_, _ = io.WriteString(inv.Stderr, usageText(inv.ShortName()))
		return &applet.Stop{Status: 1}
	}
	setAction := func(flag string) func(*ox.Context) {
		return func(*ox.Context) {
			action = flag
		}
	}
	exclude := func(quiet bool) func(*ox.Context, string) error {
		return func(_ *ox.Context, name string) error {
			for _, c := range checks {
				if c.name == name {
					o.checks = append(o.checks, c.check)
					return nil
				}
			}
			if !quiet {
				badTest = true
			}
			return nil
		}
	}
	filesFrom := func(_ *ox.Context, name string) error {
		if action != "" {
			return usage()
		}
		if magicFile != "" {
			unsupported(inv, "-m")
			return &applet.Stop{Status: 1}
		}
		didFiles = true
		if err := f.list(ctx, name, o); err != nil {
			listErr = err
			return &applet.Stop{Status: 1}
		}
		return nil
	}
	param := func(_ *ox.Context, p string) error {
		return o.param(inv, p)
	}
	// stderr holds what Parse writes, so that a usage error ends with the
	// usage text of file, and not with the line that points to --help.
	var stderr bytes.Buffer
	pinv := *inv
	pinv.Stderr = &stderr
	operands, res, ok := pinv.Parse(applet.Spec{
		Usage:        "name the type of each file",
		Operands:     "[FILE]...",
		VersionShort: "v",
		Flags: ox.Flags().
			Var("magic-file", "use the rules in LIST, which hail cannot do", ox.HookT, ox.Short("m"), ox.Spec("LIST"),
				ox.Default(func(_ *ox.Context, s string) error { magicFile = s; return nil })).
			Bool("uncompress", "look inside compressed files", ox.Short("z"), ox.Bind(&o.decompress)).
			Bool("uncompress-noreport", "look inside compressed files, and name only what is inside", ox.Short("Z"), ox.Bind(&o.noreport)).
			Hook("brief", "do not print the names of the files", func(*ox.Context) { o.brief++ }, ox.Short("b")).
			Hook("checking-printout", "print the parsed rules, which hail cannot do", setAction("-c"), ox.Short("c")).
			Var("exclude", "leave out the test TEST: apptype, ascii, cdf, compress, csv, elf, encoding, soft, tar, json, simh, text or tokens",
				ox.HookT, ox.Short("e"), ox.Spec("TEST"), ox.Default(exclude(false))).
			Var("exclude-quiet", "as --exclude, and take an unknown test without an error", ox.HookT, ox.Spec("TEST"), ox.Default(exclude(true))).
			Var("files-from", "read the names of the files from FILE, one on each line", ox.HookT, ox.Short("f"), ox.Spec("FILE"),
				ox.Default(filesFrom)).
			String("separator", "print STRING after each name in place of a colon", ox.Short("F"), ox.Spec("STRING"), ox.Bind(&o.sep)).
			Bool("mime", "print the MIME type and the encoding", ox.Short("i"), ox.Bind(&o.mime)).
			Bool("apple", "print the creator and the type of classic Mac OS", ox.Bind(&o.apple)).
			Bool("extension", "print the usual extensions, separated by slashes", ox.Bind(&o.ext)).
			Bool("mime-type", "print the MIME type", ox.Bind(&o.mimeType)).
			Bool("mime-encoding", "print the MIME encoding", ox.Bind(&o.mimeEncoding)).
			Bool("keep-going", "print every match, and not only the first", ox.Short("k"), ox.Bind(&o.keep)).
			Hook("list", "list the strength of each rule, which hail cannot do", setAction("-l"), ox.Short("l")).
			Hook("dereference", "follow symbolic links, the default when POSIXLY_CORRECT is set", func(*ox.Context) {
				o.follow = true
			}, ox.Short("L")).
			Hook("no-dereference", "do not follow symbolic links, the default otherwise", func(*ox.Context) {
				o.follow = false
			}, ox.Short("h")).
			Bool("no-buffer", "write the answer for each file as soon as it is known", ox.Short("n"), ox.Bind(&o.nobuffer)).
			Bool("no-pad", "do not pad the names to one width", ox.Short("N"), ox.Bind(&o.nopad)).
			Hook("print0", "print a NUL after each name; twice, end each answer with a NUL", func(*ox.Context) { o.nul++ }, ox.Short("0")).
			Bool("preserve-date", "keep the time of access of each file, which hail never changes", ox.Short("p")).
			Var("parameter", "set the limit NAME to VALUE; only bytes, the bytes read from each file, changes the answer",
				ox.HookT, ox.Short("P"), ox.Spec("NAME=VALUE"), ox.Default(param)).
			Bool("raw", "print characters that do not print as they are", ox.Short("r"), ox.Bind(&o.raw)).
			Bool("special-files", "read devices and named pipes as regular files", ox.Short("s"), ox.Bind(&o.devices)).
			Bool("no-sandbox", "ignored: hail runs no sandbox", ox.Short("S")).
			Hook("compile", "compile the rules, which hail cannot do", setAction("-C"), ox.Short("C")).
			Bool("debug", "ignored", ox.Short("d")).
			Bool("E", "make a file that cannot be read an error", ox.Short("E"), ox.ShortOnly(), ox.Bind(&o.errors)),
	})
	if listErr != nil {
		_, _ = io.WriteString(inv.Stderr, stderr.String())
		return f.fail(ctx, listErr)
	}
	if !ok {
		text := stderr.String()
		if res.Status != 0 && res.Signal == 0 {
			if i := strings.LastIndex(text, "Try '"); i >= 0 {
				text = text[:i] + usageText(inv.ShortName())
			}
		}
		_, _ = io.WriteString(inv.Stderr, text)
		if err := f.out.Flush(); err != nil {
			return inv.WriteError(err)
		}
		if res.Status == 0 && f.status != 0 {
			res.Status = f.status
		}
		return res
	}
	if badTest {
		_ = usage()
		return f.end(1)
	}
	if f.status != 0 {
		return f.end(f.status)
	}
	switch {
	case action != "":
		unsupported(inv, action)
		return f.end(1)
	case magicFile != "":
		unsupported(inv, "-m")
		return f.end(1)
	case len(operands) == 0 && !didFiles:
		_ = usage()
		return f.end(1)
	}
	wid := 0
	for _, name := range operands {
		wid = max(wid, nameWidth(name, f.utf8, o.raw))
	}
	if o.brief == 2 {
		o.brief = 0
		if len(operands) <= 1 {
			o.brief = 1
		}
	}
	d := f.detector(o)
	for _, name := range operands {
		if ctx.Err() != nil {
			break
		}
		if err := f.process(ctx, d, o, name, wid); err != nil {
			return f.fail(ctx, err)
		}
	}
	return f.end(f.status)
}

// unsupported writes the error of a flag that needs rules that the applet
// cannot read.
func unsupported(inv *applet.Invocation, flag string) {
	inv.Errorf("cannot use %s: the rules of file are built into hail", flag)
}

// param reads the value of -P, as setparam of file does. A name matches
// when it starts with the text before the "=". The value is a number in
// the form of strtol with the base 0.
func (o *options) param(inv *applet.Invocation, p string) error {
	name, value, ok := strings.Cut(p, "=")
	if ok {
		for _, pm := range params {
			if !strings.HasPrefix(pm.name, name) {
				continue
			}
			n, end, over := strtol(value)
			switch {
			case end == 0:
				inv.Errorf("Not a number `%s'", value)
				return &applet.Stop{Status: 1}
			case end < len(value):
				inv.Errorf("Trailing junk in number `%s'%s", value[end:], rangeText(over))
				return &applet.Stop{Status: 1}
			case over:
				inv.Errorf("Out of range number `%s'%s", value, rangeText(over))
				return &applet.Stop{Status: 1}
			case n < 0 || n > int64(pm.max):
				inv.Errorf("Out of bounds value %d for %s", n, pm.name)
				return &applet.Stop{Status: 1}
			}
			if pm.name == "bytes" {
				o.limit, o.limitSet = int(n), true
			}
			return nil
		}
	}
	inv.Errorf("Unknown param %s", p)
	return &applet.Stop{Status: 1}
}

// rangeText returns the error of strtol that file_err of file adds to its
// message, when the number overflowed.
func rangeText(over bool) string {
	if !over {
		return ""
	}
	return " (" + applet.ErrorText(syscall.ERANGE) + ")"
}

// strtol reads a number as strtol of glibc does with the base 0: spaces, a
// sign, and digits in hexadecimal after "0x", in octal after "0", or in
// decimal. It returns the value, the index of the first byte after the
// number, which is 0 when s holds no number, and whether the value
// saturated at the limits of a long.
func strtol(s string) (n int64, end int, over bool) {
	i := 0
	for i < len(s) && strings.IndexByte(" \t\n\v\f\r", s[i]) >= 0 {
		i++
	}
	neg := false
	if i < len(s) && (s[i] == '+' || s[i] == '-') {
		neg = s[i] == '-'
		i++
	}
	base := uint64(10)
	switch {
	case i+2 < len(s) && s[i] == '0' && (s[i+1] == 'x' || s[i+1] == 'X') && digit(s[i+2], 16) >= 0:
		base = 16
		i += 2
	case i < len(s) && s[i] == '0':
		base = 8
	}
	const maxLong = 1<<63 - 1
	limit := uint64(maxLong)
	if neg {
		limit++
	}
	var v uint64
	start := i
	for ; i < len(s); i++ {
		d := digit(s[i], base)
		if d < 0 {
			break
		}
		if v > (limit-uint64(d))/base {
			over = true
			continue
		}
		v = v*base + uint64(d)
	}
	if i == start {
		return 0, 0, false
	}
	switch {
	case over && neg:
		return -maxLong - 1, i, true
	case over:
		return maxLong, i, true
	case neg:
		return -int64(v), i, false
	}
	return int64(v), i, false
}

// digit returns the value of the byte c as a digit in the base base, or
// -1 when c is not such a digit.
func digit(c byte, base uint64) int {
	var d int
	switch {
	case c >= '0' && c <= '9':
		d = int(c - '0')
	case c >= 'a' && c <= 'z':
		d = int(c-'a') + 10
	case c >= 'A' && c <= 'Z':
		d = int(c-'A') + 10
	default:
		return -1
	}
	if uint64(d) >= base {
		return -1
	}
	return d
}

// detector returns the detector for the options o.
func (f *filer) detector(o options) *detector {
	d := &detector{
		inv:    f.inv,
		fsys:   files{inv: f.inv},
		follow: o.follow,
		errors: o.errors,
		limit:  defaultLimit,
		opts:   []magic.Option{magic.WithRaw()},
	}
	switch {
	case o.mime || o.mimeType && o.mimeEncoding:
		d.form = formMIME
	case o.mimeType:
		d.form = formMIMEType
	case o.mimeEncoding:
		d.form = formEncoding
	case o.apple:
		d.form = formApple
	case o.ext:
		d.form = formExt
	}
	if o.keep {
		d.opts = append(d.opts, magic.WithAll())
	}
	switch {
	case o.noreport:
		d.opts = append(d.opts, magic.WithUncompressNoReport())
	case o.decompress:
		d.opts = append(d.opts, magic.WithDecompress())
	}
	if o.follow {
		d.opts = append(d.opts, magic.WithFollowSymlinks())
	}
	if o.devices {
		d.opts = append(d.opts, magic.WithDevices())
	}
	for _, c := range o.checks {
		d.opts = append(d.opts, magic.WithoutCheck(c))
	}
	if o.limitSet {
		d.limit = o.limit
		d.opts = append(d.opts, magic.WithLimit(o.limit))
	}
	return d
}

// writeError is an error of a write to the standard output, which ends
// file.
type writeError struct {
	err error
}

func (e *writeError) Error() string {
	return e.err.Error()
}

// fail returns the result of the error err, which ends file.
func (f *filer) fail(ctx context.Context, err error) applet.Result {
	var we *writeError
	switch {
	case errors.As(err, &we):
		return f.inv.WriteError(we.err)
	case ctx.Err() != nil:
		_ = f.out.Flush()
		return applet.Canceled(ctx)
	}
	f.inv.Errorf("%s", strings.TrimPrefix(err.Error(), "magic: "))
	return f.end(1)
}

// end flushes the output and returns the status status.
func (f *filer) end(status int) applet.Result {
	if err := f.out.Flush(); err != nil {
		return f.inv.WriteError(err)
	}
	return applet.Exit(status)
}

// process prints the answer for the file name, with the name padded to the
// width wid, as process of file does.
func (f *filer) process(ctx context.Context, d *detector, o options, name string, wid int) error {
	stdin := name == "-"
	if wid > 0 && o.brief == 0 {
		pname := name
		if stdin {
			pname = "/dev/stdin"
		}
		if !o.raw {
			pname = quoteName(pname, f.utf8)
		}
		_, _ = f.out.WriteString(pname)
		if o.nul > 0 {
			_ = f.out.WriteByte(0)
		}
		if o.nul < 2 {
			_, _ = f.out.WriteString(o.sep)
			pad := 0
			if !o.nopad {
				pad = wid - nameWidth(name, f.utf8, o.raw)
			}
			// printf("%*s ") pads to the absolute value of a negative
			// width.
			_, _ = f.out.WriteString(strings.Repeat(" ", max(pad, -pad)+1))
		}
	}
	var a answer
	var err error
	if stdin {
		a, err = d.stdin(ctx)
	} else {
		a, err = d.file(ctx, name)
	}
	if err != nil {
		return err
	}
	end := byte('\n')
	if o.nul > 1 {
		end = 0
	}
	text := a.text
	if !o.raw {
		text = quoteText(text, f.utf8)
	}
	switch {
	case a.err:
		_, _ = f.out.WriteString("ERROR: " + text)
		f.status = 1
	case a.text == "":
		_, _ = f.out.WriteString("ERROR: (null)")
		f.status = 1
	default:
		_, _ = f.out.WriteString(text)
	}
	_ = f.out.WriteByte(end)
	if o.nobuffer {
		if err := f.out.Flush(); err != nil {
			return &writeError{err}
		}
	}
	return nil
}

// list reads the names of files from the file name, one on each line, and
// prints the answer for each, as unwrap of file does. The options are
// those of the flags before -f.
func (f *filer) list(ctx context.Context, name string, o options) error {
	var r io.Reader
	if name == "-" {
		r = f.inv.Stdin
	} else {
		fl, err := f.inv.Open(name)
		if err != nil {
			f.inv.Errorf("Cannot open `%s' (%s)", name, applet.ErrorText(err))
			f.status = 1
			return nil
		}
		defer func() { _ = fl.Close() }()
		r = fl
	}
	d := f.detector(o)
	br := bufio.NewReader(r)
	var names []string
	wid := 0
	for ctx.Err() == nil {
		line, err := br.ReadString('\n')
		if line != "" {
			line = strings.TrimSuffix(line, "\n")
			w := nameWidth(line, f.utf8, o.raw)
			if o.nobuffer {
				if perr := f.process(ctx, d, o, line, w); perr != nil {
					return perr
				}
			} else {
				wid = max(wid, w)
				names = append(names, line)
			}
		}
		if err != nil {
			break
		}
	}
	for _, n := range names {
		if ctx.Err() != nil {
			break
		}
		if err := f.process(ctx, d, o, n, wid); err != nil {
			return err
		}
	}
	return nil
}
