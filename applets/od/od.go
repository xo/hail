// Package od is the applet od, which follows od of GNU coreutils (D47,
// D51). It dumps its input in octal, decimal, hexadecimal, as characters
// or as floating point numbers, one or more formats on each line.
package od

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	"strings"
	"syscall"

	"github.com/xo/hail/applet"
	"github.com/xo/ox"
)

// Od is the applet od.
var Od = &applet.Command{Name: "od", Run: run}

// options holds what the flags ask for.
type options struct {
	radix      string
	radixSet   bool
	endian     string
	endianSet  bool
	skip       string
	skipSet    bool
	limit      string
	limitSet   bool
	strings    string
	stringsSet bool
	types      []string
	dups       bool
	width      string
	widthSet   bool
	trad       bool
	// modern is true when a flag of POSIX was given, which turns off the
	// old operands of an offset and a label.
	modern bool
}

// run runs od.
func run(ctx context.Context, inv *applet.Invocation) applet.Result {
	var o options
	add := func(t string) func(*ox.Context) {
		return func(*ox.Context) { o.types = append(o.types, t) }
	}
	short := func(fs *ox.FlagSet, letter, t, usage string) *ox.FlagSet {
		return fs.Hook(letter, usage, add(t), ox.Short(letter), ox.ShortOnly())
	}
	flags := ox.Flags().
		String("address-radix", "the radix of the offsets: d, o, x, or n for none", ox.Short("A"), ox.Spec("RADIX"), ox.BindSet(&o.radix, &o.radixSet)).
		String("endian", "read multibyte units as big or little endian", ox.Spec("{big|little}"), ox.BindSet(&o.endian, &o.endianSet)).
		String("skip-bytes", "skip BYTES bytes of input first", ox.Short("j"), ox.Spec("BYTES"), ox.BindSet(&o.skip, &o.skipSet)).
		String("read-bytes", "dump at most BYTES bytes of input", ox.Short("N"), ox.Spec("BYTES"), ox.BindSet(&o.limit, &o.limitSet)).
		String("S", "show only strings of at least BYTES printable characters that end with NUL", ox.Short("S"), ox.ShortOnly(), ox.Spec("BYTES"), ox.BindSet(&o.strings, &o.stringsSet)).
		String("strings", "as -S, with 3 when BYTES is not given", ox.OptionalValue("BYTES"), ox.NoArg(true, "3"), ox.BindSet(&o.strings, &o.stringsSet)).
		Hook("format", "add the formats of TYPE", func(t string) {
			o.types = append(o.types, "t"+t)
		}, ox.Short("t"), ox.Spec("TYPE"), ox.NoArg(false, nil)).
		Bool("output-duplicates", "do not mark repeated lines with *", ox.Short("v"), ox.Bind(&o.dups)).
		String("width", "dump BYTES bytes on each line, 32 when BYTES is not given", ox.Short("w"), ox.OptionalValue("BYTES"), ox.NoArg(true, "32"), ox.BindSet(&o.width, &o.widthSet)).
		Bool("traditional", "take the operands of the old form: FILE OFFSET LABEL", ox.Bind(&o.trad))
	flags = short(flags, "a", "a", "named characters, as -t a")
	flags = short(flags, "b", "o1", "octal bytes, as -t o1")
	flags = short(flags, "c", "c", "characters or escapes, as -t c")
	flags = short(flags, "d", "u2", "unsigned decimal 2 byte units, as -t u2")
	flags = short(flags, "f", "fF", "floats, as -t fF")
	flags = short(flags, "i", "dI", "decimal ints, as -t dI")
	flags = short(flags, "l", "dL", "decimal longs, as -t dL")
	flags = short(flags, "o", "o2", "octal 2 byte units, as -t o2")
	flags = short(flags, "s", "d2", "decimal 2 byte units, as -t d2")
	flags = short(flags, "x", "x2", "hexadecimal 2 byte units, as -t x2")
	for _, h := range []struct{ letter, t string }{
		{"B", "o2"}, {"D", "u4"}, {"e", "fD"}, {"F", "fD"}, {"h", "x2"}, {"H", "x4"},
		{"I", "dL"}, {"L", "dL"}, {"O", "o4"}, {"X", "x4"},
	} {
		flags = flags.Hook(h.letter, "as -t "+h.t, add(h.t), ox.Short(h.letter), ox.ShortOnly(), ox.Hidden(true))
	}
	operands, res, ok := inv.Parse(applet.Spec{
		Usage:    "write the bytes of FILE in octal and other formats",
		Operands: "[FILE]...",
		Flags:    flags,
	})
	if !ok {
		return res
	}
	o.modern = o.radixSet || o.skipSet || o.limitSet || o.stringsSet || o.widthSet || o.dups
	for _, t := range o.types {
		if strings.HasPrefix(t, "t") {
			o.modern = true
		}
	}
	d, res, ok := newDumper(inv, &o)
	if !ok {
		return res
	}
	files, res, ok := d.operands(&o, operands)
	if !ok {
		return res
	}
	if len(files) == 0 {
		files = []string{"-"}
	}
	in := &input{inv: inv, files: files}
	out := bufio.NewWriterSize(inv.Stdout, 64*1024)
	d.out = out
	err := d.dump(ctx, in)
	var we *writeError
	switch {
	case errors.As(err, &we):
		return inv.WriteError(we.err)
	case errors.Is(err, errSkip):
		if ferr := out.Flush(); ferr != nil {
			return inv.WriteError(ferr)
		}
		inv.Errorf("cannot skip past end of combined input")
		return applet.Exit(1)
	case err != nil && ctx.Err() == nil:
		if ferr := out.Flush(); ferr != nil {
			return inv.WriteError(ferr)
		}
		inv.Error(err)
		in.failed = true
	}
	if err := out.Flush(); err != nil {
		return inv.WriteError(err)
	}
	if in.failed {
		return applet.Exit(1)
	}
	return applet.Exit(0)
}

// errSkip is the error of -j past the end of the input.
var errSkip = errors.New("cannot skip past end of combined input")

// writeError is an error of a write to the standard output.
type writeError struct {
	err error
}

func (e *writeError) Error() string {
	return e.err.Error()
}

// input reads the files of od one after the other, as one stream. A file
// that cannot be opened gets a message and is passed over.
type input struct {
	inv    *applet.Invocation
	files  []string
	cur    io.Reader
	close  func()
	failed bool
	// opened is true once a file opened.
	opened bool
}

// next opens the next file, and returns false at the end of the files.
func (in *input) next() bool {
	if in.close != nil {
		in.close()
		in.close = nil
	}
	in.cur = nil
	for len(in.files) > 0 {
		name := in.files[0]
		in.files = in.files[1:]
		if name == "-" {
			in.cur, in.opened = in.inv.Stdin, true
			return true
		}
		f, err := in.inv.Open(name)
		if err != nil {
			in.inv.Error(err)
			in.failed = true
			continue
		}
		if fi, err := f.Stat(); err == nil && fi.IsDir() {
			f.Close()
			in.inv.Error(&fs.PathError{Op: "read", Path: name, Err: syscall.EISDIR})
			in.failed = true
			continue
		}
		in.cur, in.close, in.opened = f, func() { f.Close() }, true
		return true
	}
	return false
}

// Read reads from the files in turn, and returns io.EOF after the last.
func (in *input) Read(p []byte) (int, error) {
	for {
		if in.cur == nil && !in.next() {
			return 0, io.EOF
		}
		n, err := in.cur.Read(p)
		if err == io.EOF {
			in.cur = nil
			if n > 0 {
				return n, nil
			}
			continue
		}
		if err != nil {
			in.cur = nil
			in.inv.Errorf("%s", applet.ErrorText(err))
			in.failed = true
			if n > 0 {
				return n, nil
			}
			continue
		}
		return n, nil
	}
}

// dumper writes the dump.
type dumper struct {
	inv    *applet.Invocation
	out    *bufio.Writer
	specs  []*spec
	big    bool
	radix  byte
	width  int
	block  int
	dups   bool
	skip   uint64
	limit  uint64
	limit1 bool
	label  uint64
	hasLbl bool
	minStr int
	strs   bool
}

// maxWidth is the largest width that -w takes.
const maxWidth = 1 << 32

// newDumper reads the flags into a dumper.
func newDumper(inv *applet.Invocation, o *options) (*dumper, applet.Result, bool) {
	d := &dumper{inv: inv, radix: 'o', dups: o.dups}
	if o.radixSet {
		if o.radix == "" || !strings.Contains("doxn", o.radix[:1]) {
			inv.Errorf("invalid output address radix '%s'; it must be one character from [doxn]", o.radix)
			return nil, applet.Exit(1), false
		}
		d.radix = o.radix[0]
	}
	if o.endianSet {
		switch o.endian {
		case "big":
			d.big = true
		case "little":
		default:
			u := inv.UTF8()
			return nil, inv.Usage(1, "invalid argument %s for %s\nValid arguments are:\n  - %s\n  - %s",
				applet.Quote(o.endian, u), applet.Quote("--endian", u), applet.Quote("little", u), applet.Quote("big", u)), false
		}
	}
	var err error
	if o.skipSet {
		if d.skip, err = parseSize(o.skip); err != nil {
			return nil, sizeError(inv, err, "-j", o.skip), false
		}
	}
	if o.limitSet {
		if d.limit, err = parseSize(o.limit); err != nil {
			return nil, sizeError(inv, err, "-N", o.limit), false
		}
		d.limit1 = true
	}
	if o.stringsSet {
		n, err := parseSize(o.strings)
		if err != nil {
			return nil, sizeError(inv, err, "-S", o.strings), false
		}
		if n > 1<<30 {
			inv.Errorf("-S argument %s too large", applet.Quote(o.strings, inv.UTF8()))
			return nil, applet.Exit(1), false
		}
		d.strs, d.minStr = true, int(n)
	}
	for _, t := range o.types {
		if d.strs && strings.HasPrefix(t, "t") {
			inv.Errorf("no type may be specified when dumping strings")
			return nil, applet.Exit(1), false
		}
		specs, msg := parseTypes(strings.TrimPrefix(t, "t"), inv.Quote)
		if msg != "" {
			inv.Errorf("%s", msg)
			return nil, applet.Exit(1), false
		}
		d.specs = append(d.specs, specs...)
	}
	if len(d.specs) == 0 {
		d.specs = []*spec{newSpec('o', 2, false)}
	}
	d.block = 1
	numbers := inv.Numbers()
	for _, s := range d.specs {
		s.numbers = numbers
		d.block = lcm(d.block, s.size)
	}
	d.width = 16
	if o.widthSet {
		n, err := parseSize(o.width)
		if err != nil || n == 0 {
			inv.Errorf("invalid -w argument %s", applet.Quote(o.width, inv.UTF8()))
			return nil, applet.Exit(1), false
		}
		if n > maxWidth {
			inv.Errorf("%s is too large", o.width)
			return nil, applet.Exit(1), false
		}
		if n > 1<<24 {
			n = 1 << 24
		}
		d.width = int(n)
	}
	if d.width%d.block != 0 {
		inv.Errorf("warning: invalid width %d; using %d instead", d.width, d.block)
		d.width = d.block
	}
	d.layout()
	return d, applet.Result{}, true
}

// sizeError writes the error of a bad number of the flag flag.
func sizeError(inv *applet.Invocation, err error, flag, value string) applet.Result {
	q := applet.Quote(value, inv.UTF8())
	switch {
	case errors.Is(err, errSuffix):
		inv.Errorf("invalid suffix in %s argument %s", flag, q)
	case errors.Is(err, errRange):
		inv.Errorf("%s argument %s too large", flag, q)
	default:
		inv.Errorf("invalid %s argument %s", flag, q)
	}
	return applet.Exit(1)
}

// lcm returns the least common multiple of a and b.
func lcm(a, b int) int {
	x, y := a, b
	for y != 0 {
		x, y = y, x%y
	}
	return a / x * b
}

// operands reads the old forms of the operands, an offset and a label,
// and returns the files.
func (d *dumper) operands(o *options, ops []string) ([]string, applet.Result, bool) {
	if o.trad {
		switch len(ops) {
		case 0, 1:
			if len(ops) == 1 {
				if off, ok := parseOffset(ops[0]); ok {
					d.skip = off
					return nil, applet.Result{}, true
				}
			}
			return ops, applet.Result{}, true
		case 2:
			off1, ok1 := parseOffset(ops[0])
			off2, ok2 := parseOffset(ops[1])
			switch {
			case ok1 && ok2:
				d.skip, d.label, d.hasLbl = off1, off2, true
				return nil, applet.Result{}, true
			case ok2:
				d.skip = off2
				return ops[:1], applet.Result{}, true
			}
		case 3:
			off, ok1 := parseOffset(ops[1])
			lbl, ok2 := parseOffset(ops[2])
			if ok1 && ok2 {
				d.skip, d.label, d.hasLbl = off, lbl, true
				return ops[:1], applet.Result{}, true
			}
		}
		u := d.inv.UTF8()
		d.inv.Errorf("extra operand %s", applet.Quote(ops[1], u))
		return nil, d.inv.Usage(1, "compatibility mode supports at most one file"), false
	}
	if o.modern {
		return ops, applet.Result{}, true
	}
	switch {
	case len(ops) == 1 && strings.HasPrefix(ops[0], "+"):
		if off, ok := parseOffset(ops[0]); ok {
			d.skip = off
			return nil, applet.Result{}, true
		}
	case len(ops) == 2:
		last := ops[1]
		if last != "" && (last[0] == '+' || last[0] >= '0' && last[0] <= '9') {
			if off, ok := parseOffset(last); ok {
				d.skip = off
				return ops[:1], applet.Result{}, true
			}
		}
	}
	return ops, applet.Result{}, true
}

// dump writes the dump of in.
func (d *dumper) dump(ctx context.Context, in *input) error {
	var src io.Reader = in
	if d.limit1 && d.limit <= math.MaxInt64-d.skip {
		// The bytes after the limit stay for the next program.
		src = io.LimitReader(in, int64(d.skip+d.limit))
	}
	br := bufio.NewReaderSize(src, 64*1024)
	if d.skip > 0 {
		n, err := io.CopyN(io.Discard, br, int64(min(d.skip, 1<<62)))
		if err != nil && err != io.EOF {
			return err
		}
		if uint64(n) < d.skip {
			return errSkip
		}
	}
	var r io.Reader = br
	if d.limit1 {
		r = io.LimitReader(br, int64(min(d.limit, 1<<62)))
	}
	if d.strs {
		return d.dumpStrings(ctx, bufio.NewReader(r), d.limit1)
	}
	offset := d.skip
	buf := make([]byte, d.width)
	prev := make([]byte, d.width)
	havePrev, starred := false, false
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		n, err := io.ReadFull(r, buf)
		if n == 0 {
			break
		}
		if n == d.width && havePrev && !d.dups && bytes.Equal(buf, prev) {
			if !starred {
				if _, err := d.out.WriteString("*\n"); err != nil {
					return &writeError{err}
				}
				starred = true
			}
		} else {
			starred = false
			if err := d.line(offset, buf[:n]); err != nil {
				return &writeError{err}
			}
		}
		copy(prev, buf[:n])
		havePrev = n == d.width
		offset += uint64(n)
		if err != nil {
			break
		}
	}
	if !in.opened {
		return nil
	}
	return d.address(offset, "\n")
}

// address writes the offset off, with the label, then end. It writes
// nothing for the radix n.
func (d *dumper) address(off uint64, end string) error {
	if d.radix == 'n' {
		if end != "\n" {
			return nil
		}
		return nil
	}
	var err error
	_, err = d.out.WriteString(d.addressText(off))
	if err == nil && d.hasLbl {
		_, err = fmt.Fprintf(d.out, " (%s)", d.addressText(off-d.skip+d.label))
	}
	if err == nil {
		_, err = d.out.WriteString(end)
	}
	if err != nil {
		return &writeError{err}
	}
	return nil
}

// addressText returns the offset off in the radix of the addresses.
func (d *dumper) addressText(off uint64) string {
	switch d.radix {
	case 'd':
		return fmt.Sprintf("%07d", off)
	case 'x':
		return fmt.Sprintf("%06x", off)
	}
	return fmt.Sprintf("%07o", off)
}

// dumpStrings writes each string of printable characters that ends with
// NUL and is at least d.minStr long. With limited, a string can also end where
// -N ends the input.
func (d *dumper) dumpStrings(ctx context.Context, br *bufio.Reader, limited bool) error {
	off := d.skip
	var cur []byte
	start := off
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		c, err := br.ReadByte()
		if err != nil {
			if !limited || off-d.skip < d.limit || len(cur) == 0 {
				break
			}
			limited, c = false, 0
		}
		switch {
		case c == 0:
			if len(cur) >= d.minStr {
				if err := d.stringLine(start, cur); err != nil {
					return err
				}
			}
			cur = cur[:0]
			start = off + 1
		case c >= 0x20 && c < 0x7f:
			if len(cur) == 0 {
				start = off
			}
			cur = append(cur, c)
		default:
			cur = cur[:0]
			start = off + 1
		}
		off++
	}
	// The limit of -N ends a string too, and the end of the input does not.
	if d.limit1 && off-d.skip == d.limit && len(cur) > 0 && len(cur) >= d.minStr {
		return d.stringLine(start, cur)
	}
	return nil
}

// stringLine writes the string s, which starts at the offset off.
func (d *dumper) stringLine(off uint64, s []byte) error {
	if d.radix != 'n' {
		_, _ = d.out.WriteString(d.addressText(off))
		_ = d.out.WriteByte(' ')
	}
	_, _ = d.out.Write(s)
	if err := d.out.WriteByte('\n'); err != nil {
		return &writeError{err}
	}
	return nil
}
