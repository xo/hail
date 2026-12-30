// Package iconv is the applet iconv, which follows iconv of the GNU C library
// 2.44 (D47, D51, W327). It converts text from one character set to another.
//
// The applet has the forms of Unicode, ASCII, and the sets of one byte in
// tables.go. It does not have the sets of East Asia, such as EUC-JP, GBK and
// Big5, because their tables are large, and it says so when a command line
// names one of them.
//
// It reads and writes in pieces, so a file can be of any size. A few answers
// differ from glibc:
//
//   - A number over U+10FFFF is an error in every set. glibc copies some of
//     them.
//   - CP1255 and CP1258 give a letter and a mark as two characters. glibc joins
//     them.
//   - //TRANSLIT writes "?" for the letters of Greek and Cyrillic. glibc writes
//     Latin letters for them.
package iconv

import (
	"bufio"
	"context"
	"errors"
	"io"
	"io/fs"
	"math/rand/v2"
	"path"
	"strconv"
	"strings"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/quotestyle"
	"github.com/xo/hail/vfs"
	"github.com/xo/ox"
)

// Iconv is the applet iconv.
var Iconv = &applet.Command{Name: "iconv", Run: run}

// tryHelp is the line after a character set that is not known.
const tryHelp = "Try `iconv --help' or `iconv --usage' for more information."

// converter converts the files of one command line.
type converter struct {
	ctx context.Context
	inv *applet.Invocation
	in  decoder
	out encoder
	w   *bufio.Writer
	// output is the name of the output file, or "" for the standard output.
	output string
	file   vfs.File
	// temp is the name of the temporary file, when an input is also the
	// output.
	temp string
	// omit is true with -c, and ignore with //IGNORE. Both leave out what
	// they cannot convert. ignore then stops after the file with an error.
	omit, ignore bool
	translit     bool
	isUTF8       bool
	verbose      bool
	status       int
	buf          []byte
}

// errStop ends the conversion after a message.
var errStop = errors.New("stop")

// writeError is an error of a write of the output.
type writeError struct{ err error }

func (e *writeError) Error() string { return e.err.Error() }

func (e *writeError) Unwrap() error { return e.err }

// run runs iconv.
func run(ctx context.Context, inv *applet.Invocation) applet.Result {
	c := &converter{ctx: ctx, inv: inv, isUTF8: inv.LocaleUTF8(applet.LCCtype)}
	var from, to string
	var list bool
	args, res, ok := inv.Parse(applet.Spec{
		Usage:    "convert files from one character set to another",
		Operands: "[FILE]...",
		Argp:     true,
		Hint:     tryHelp,
		Flags: ox.Flags().
			String("from-code", "read the character set NAME, by default the one of the locale", ox.Short("f"), ox.Spec("NAME"), ox.Bind(&from)).
			String("to-code", "write the character set NAME, by default the one of the locale. NAME//TRANSLIT writes similar characters for those that NAME does not have, and NAME//IGNORE leaves them out", ox.Short("t"), ox.Spec("NAME"), ox.Bind(&to)).
			Bool("list", "write the names of the character sets", ox.Short("l"), ox.Bind(&list)).
			Bool("c", "leave out what iconv cannot convert", ox.Short("c"), ox.ShortOnly(), ox.Bind(&c.omit)).
			String("output", "write to FILE", ox.Short("o"), ox.Spec("FILE"), ox.Bind(&c.output)).
			Bool("silent", "do nothing, because iconv writes no warnings", ox.Short("s")).
			Bool("verbose", "write the name of each file to the standard error", ox.Bind(&c.verbose)),
	})
	if !ok {
		return res
	}
	if list {
		if _, err := io.WriteString(inv.Stdout, strings.Join(allNames(), "//\n")+"//\n"); err != nil {
			return inv.WriteError(err)
		}
		return applet.Exit(0)
	}
	from, _, _ = strings.Cut(from, "//")
	to, options, _ := strings.Cut(to, "//")
	for _, o := range strings.FieldsFunc(strings.ToUpper(options), func(r rune) bool { return r == '/' || r == ',' }) {
		switch o {
		case "TRANSLIT":
			c.translit = true
		case "IGNORE":
			c.ignore = true
		}
	}
	outSet, inSet, ok := c.find(to, from)
	if !ok {
		return applet.Exit(1)
	}
	// The files are one text, so only the first has a byte order mark.
	c.in, c.out = inSet.newInput(), outSet.newOutput()
	if len(args) == 0 {
		args = []string{"-"}
	}
	return c.convertAll(args)
}

// errorf writes a message after the name as it is, as error(3) of glibc does.
func (c *converter) errorf(format string, args ...any) {
	_, _ = io.WriteString(c.inv.Stderr, c.inv.Name()+": "+quotestyle.Message(c.inv, format, args...)+"\n")
}

// find returns the character sets to and from. "" is the set of the locale. It
// writes a message when hail does not have one of them.
func (c *converter) find(to, from string) (out, in charset, ok bool) {
	names := [2]string{to, from}
	var sets [2]charset
	var found [2]bool
	eastAsia := false
	for i, name := range names {
		name = strings.TrimRight(name, "/")
		if name == "" {
			name = "ASCII"
			if c.isUTF8 {
				name = "UTF-8"
			}
		}
		names[i] = name
		sets[i], found[i] = find(name)
		eastAsia = eastAsia || !found[i] && strings.Contains(missing, " "+strings.ToUpper(name)+" ")
	}
	switch {
	case found[0] && found[1]:
		return sets[0], sets[1], true
	case found[1]:
		c.errorf("conversion to `%s' is not supported", names[0])
	case found[0]:
		c.errorf("conversion from `%s' is not supported", names[1])
	default:
		c.errorf("conversions from `%s' and to `%s' are not supported", names[1], names[0])
	}
	if eastAsia {
		c.errorf("hail has no tables for the character sets of East Asia")
	} else {
		_, _ = io.WriteString(c.inv.Stderr, tryHelp+"\n")
	}
	return charset{}, charset{}, false
}

// convertAll converts the files args.
func (c *converter) convertAll(args []string) applet.Result {
	if c.output == "-" {
		c.output = ""
	}
	c.w = bufio.NewWriterSize(outputWriter{c}, 64<<10)
	c.buf = make([]byte, 64<<10)
	if c.output != "" && c.isInput(args) {
		if err := c.openTemp(); err != nil {
			c.errorf("cannot open output file: %s", applet.ErrorText(err))
			return applet.Exit(1)
		}
		defer c.removeTemp()
	}
	var err error
	for _, name := range args {
		if err = c.convertFile(name); err != nil {
			break
		}
	}
	if err == nil || errors.Is(err, errStop) {
		if ferr := c.finish(); ferr != nil {
			err = ferr
		}
	}
	if c.file != nil {
		_ = c.file.Close()
	}
	var we *writeError
	var oe *openError
	switch {
	case c.ctx.Err() != nil:
		return applet.Canceled(c.ctx)
	case errors.As(err, &oe):
		c.errorf("cannot open output file: %s", applet.ErrorText(oe.err))
		return applet.Exit(1)
	case errors.As(err, &we):
		if c.output == "" {
			return c.inv.WriteError(we.err)
		}
		c.errorf("unable to write output file: %s", applet.ErrorText(we.err))
		return applet.Exit(1)
	case err != nil:
		return applet.Exit(1)
	}
	return applet.Exit(c.status)
}

// convertFile converts the file name, or the standard input for "-".
func (c *converter) convertFile(name string) error {
	if c.verbose {
		_, _ = io.WriteString(c.inv.Stderr, quotestyle.Message(c.inv, "%s:\n", name))
	}
	r := c.inv.Stdin
	if name != "-" {
		f, err := c.inv.Open(name)
		if err != nil {
			c.errorf("cannot open input file `%s': %s", name, applet.ErrorText(err))
			c.status = 1
			return nil
		}
		defer f.Close()
		r = f
	}
	return c.convert(r)
}

// convert converts the text of r.
func (c *converter) convert(r io.Reader) error {
	var (
		// start is the position of c.buf[0] in the input.
		start   int64
		n       int
		omitted bool
		dst     []byte
	)
	illegal := func(at int64) error {
		// What is converted comes before the message.
		if err := c.flush(); err != nil {
			return err
		}
		c.errorf("illegal input sequence at position %d", at)
		return errStop
	}
	for {
		if c.ctx.Err() != nil {
			return c.ctx.Err()
		}
		m, rerr := r.Read(c.buf[n:])
		n += m
		p, i := c.buf[:n], 0
		for i < n {
			ch, size, f := c.in.decode(p[i:])
			if f == faultShort {
				break
			}
			if f == faultNone && ch >= 0 {
				var ok bool
				if dst, ok = c.encode(dst[:0], ch); ok {
					if _, err := c.w.Write(dst); err != nil {
						return &writeError{err}
					}
				} else {
					f = faultIllegal
				}
			}
			if f == faultIllegal {
				if !c.omit && !c.ignore {
					return illegal(start + int64(i))
				}
				omitted = true
			}
			i += size
		}
		start += int64(i)
		n = copy(c.buf, p[i:])
		if rerr == nil {
			continue
		}
		if err := c.flush(); err != nil {
			return err
		}
		if rerr != io.EOF {
			c.errorf("error while reading the input: %s", applet.ErrorText(rerr))
			return errStop
		}
		break
	}
	if n > 0 {
		c.errorf("incomplete character or shift sequence at end of buffer")
		c.status = 1
		return nil
	}
	if omitted {
		if !c.omit {
			return illegal(start)
		}
		c.status = 1
	}
	return nil
}

// encode appends the character ch to dst, or what //TRANSLIT writes for it.
func (c *converter) encode(dst []byte, ch rune) ([]byte, bool) {
	dst, ok := c.out.encode(dst, ch)
	if ok || !c.translit {
		return dst, ok
	}
	for _, r := range replacement(ch, c.isUTF8) {
		if dst, ok = c.out.encode(dst, r); !ok {
			return c.out.encode(dst[:0], '?')
		}
	}
	return dst, true
}

// flush writes what c holds.
func (c *converter) flush() error {
	if err := c.w.Flush(); err != nil {
		return &writeError{err}
	}
	return nil
}

// outputWriter writes to the output of a converter, and opens the file of -o
// at the first write.
type outputWriter struct{ c *converter }

func (w outputWriter) Write(p []byte) (int, error) {
	c := w.c
	if c.output == "" {
		return c.inv.Stdout.Write(p)
	}
	if err := c.open(); err != nil {
		return 0, err
	}
	return c.file.Write(p)
}

// openError is an error of the open of the output file.
type openError struct{ err error }

func (e *openError) Error() string { return e.err.Error() }

func (e *openError) Unwrap() error { return e.err }

// open opens the output file, when it is not open.
func (c *converter) open() error {
	if c.file != nil {
		return nil
	}
	f, err := c.inv.OpenFile(c.output, vfs.O_WRONLY|vfs.O_CREATE|vfs.O_TRUNC, 0o666)
	if err != nil {
		return &openError{err}
	}
	c.file = f
	return nil
}

// finish writes what c still holds, and copies the temporary file to the
// output.
func (c *converter) finish() error {
	err := c.flush()
	if err == nil && c.output != "" {
		if c.temp != "" {
			err = c.copyTemp()
		} else if oerr := c.open(); oerr != nil {
			err = &writeError{oerr}
		}
		if err == nil {
			if cerr := c.file.Close(); cerr != nil {
				err = &writeError{cerr}
			}
			c.file = nil
		}
	}
	return err
}

// isInput reports whether the output file is one of the inputs args.
func (c *converter) isInput(args []string) bool {
	out, err := c.inv.Stat(c.output)
	if err != nil || !out.Mode().IsRegular() {
		return false
	}
	for _, name := range args {
		if name == "-" {
			if f, ok := c.inv.Stdin.(fs.File); ok {
				if in, err := f.Stat(); err == nil && vfs.SameFile(in, out) {
					return true
				}
			}
			continue
		}
		if in, err := c.inv.Stat(name); err == nil && vfs.SameFile(in, out) {
			return true
		}
	}
	return false
}

// openTemp opens a new temporary file for the output, in TMPDIR, in /tmp or
// beside the output.
func (c *converter) openTemp() error {
	var err error
	for _, dir := range []string{c.inv.Env.Get("TMPDIR"), "/tmp", path.Dir(c.output)} {
		if dir == "" {
			continue
		}
		if err = c.openTempIn(dir); err == nil {
			break
		}
	}
	return err
}

// openTempIn opens a new temporary file in the folder dir.
func (c *converter) openTempIn(dir string) error {
	var err error
	for range 100 {
		name := dir + "/iconv" + strconv.FormatUint(rand.Uint64(), 36)
		var f vfs.File
		if f, err = c.inv.OpenFile(name, vfs.O_RDWR|vfs.O_CREATE|vfs.O_EXCL, 0o600); err == nil {
			c.temp, c.file = name, f
			return nil
		}
		if !errors.Is(err, fs.ErrExist) {
			break
		}
	}
	return err
}

// copyTemp copies the temporary file to the output file.
func (c *converter) copyTemp() error {
	err := c.file.Close()
	c.file = nil
	if err != nil {
		return &writeError{err}
	}
	f, err := c.inv.Open(c.temp)
	if err != nil {
		return &writeError{err}
	}
	defer f.Close()
	if err := c.open(); err != nil {
		return &writeError{err}
	}
	for {
		if c.ctx.Err() != nil {
			return c.ctx.Err()
		}
		n, rerr := f.Read(c.buf)
		if _, err := c.file.Write(c.buf[:n]); err != nil {
			return &writeError{err}
		}
		switch {
		case rerr == io.EOF:
			return nil
		case rerr != nil:
			return &writeError{rerr}
		}
	}
}

// removeTemp removes the temporary file.
func (c *converter) removeTemp() {
	if fsys, name, err := c.inv.Resolve(c.temp); err == nil {
		_ = vfs.Remove(fsys, name)
	}
}
