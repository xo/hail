// Package hexdump holds the applets hexdump and hd, which follow hexdump
// of util-linux (D47, D51). hd is hexdump -C. The engine of the formats
// follows hexdump of FreeBSD, under the BSD license, which util-linux also
// comes from.
package hexdump

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"strconv"
	"strings"
	"syscall"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/internal/numeric"
	"github.com/xo/ox"
)

// Hexdump is the applet hexdump.
var Hexdump = &applet.Command{Name: "hexdump", Run: func(ctx context.Context, inv *applet.Invocation) applet.Result {
	return run(ctx, inv, false)
}}

// Hd is the applet hd, which is hexdump -C.
var Hd = &applet.Command{Name: "hd", Run: func(ctx context.Context, inv *applet.Invocation) applet.Result {
	return run(ctx, inv, true)
}}

// The formats of the flags, as util-linux gives them.
const (
	fmtAddr7    = `"%07.7_Ax\n"`
	fmtAddr8    = `"%08.8_Ax\n"`
	fmtDefault  = `"%07.7_ax " 8/2 "%04x " "\n"`
	fmtOctal1   = `"%07.7_ax " 16/1 "%03o " "\n"`
	fmtHex1     = `"%07.7_ax " 16/1 " %02x " "\n"`
	fmtChar     = `"%07.7_ax " 16/1 "%3_c " "\n"`
	fmtCanon    = `"%08.8_ax  " 8/1 "%02x " "  " 8/1 "%02x "`
	fmtCanonP   = `"  |" 16/1 "%_p" "|\n"`
	fmtDecimal2 = `"%07.7_ax " 8/2 "  %05u " "\n"`
	fmtOctal2   = `"%07.7_ax " 8/2 " %06o " "\n"`
	fmtHex2     = `"%07.7_ax " 8/2 "   %04x " "\n"`
)

// options holds what the flags ask for.
type options struct {
	formats []string
	length  string
	lenSet  bool
	skip    string
	skipSet bool
	all     bool
	color   string
}

// run runs hexdump. canonical is true for hd.
func run(ctx context.Context, inv *applet.Invocation, canonical bool) applet.Result {
	var o options
	add := func(f ...string) func(*ox.Context) {
		return func(*ox.Context) { o.formats = append(o.formats, f...) }
	}
	files, res, ok := inv.Parse(applet.Spec{
		Usage:    "show the bytes of files in hexadecimal, decimal, octal or characters",
		Operands: "[FILE]...",
		Flags: ox.Flags().
			Hook("one-byte-octal", "show bytes in octal", add(fmtAddr7, fmtOctal1), ox.Short("b")).
			Hook("one-byte-hex", "show bytes in hexadecimal", add(fmtAddr7, fmtHex1), ox.Short("X")).
			Hook("one-byte-char", "show bytes as characters", add(fmtAddr7, fmtChar), ox.Short("c")).
			Hook("canonical", "show bytes in hexadecimal and as text", add(fmtAddr8, fmtCanon, fmtCanonP), ox.Short("C")).
			Hook("two-bytes-decimal", "show 2 byte units in decimal", add(fmtAddr7, fmtDecimal2), ox.Short("d")).
			Hook("two-bytes-octal", "show 2 byte units in octal", add(fmtAddr7, fmtOctal2), ox.Short("o")).
			Hook("two-bytes-hex", "show 2 byte units in hexadecimal", add(fmtAddr7, fmtHex2), ox.Short("x")).
			String("color", "take the color specifiers of the formats; hail writes no colors", ox.Short("L"), ox.OptionalValue("WHEN"), ox.NoArg(true, "auto"), ox.Bind(&o.color)).
			Hook("format", "add the format FORMAT", func(s string) { o.formats = append(o.formats, s) }, ox.Short("e"), ox.Spec("FORMAT"), ox.NoArg(false, nil)).
			Hook("format-file", "add the formats of the file FILE", func(s string) { o.formats = append(o.formats, "\x00"+s) }, ox.Short("f"), ox.Spec("FILE"), ox.NoArg(false, nil)).
			String("length", "read only LENGTH bytes of input", ox.Short("n"), ox.Spec("LENGTH"), ox.BindSet(&o.length, &o.lenSet)).
			String("skip", "skip OFFSET bytes of input first", ox.Short("s"), ox.Spec("OFFSET"), ox.BindSet(&o.skip, &o.skipSet)).
			Bool("no-squeezing", "show repeated lines", ox.Short("v"), ox.Bind(&o.all)),
	})
	if !ok {
		return res
	}
	switch o.color {
	case "", "auto", "always", "never":
	default:
		inv.Errorf("unsupported color mode: %s", o.color)
		return applet.Exit(1)
	}
	l := inv.Numbers()
	d := &dumper{inv: inv, all: o.all, limit: -1, numbers: l}
	var err error
	if o.lenSet {
		n, err := parseSize(l.Swap(o.length))
		if err != nil {
			inv.Errorf("failed to parse length: '%s': %s", o.length, applet.ErrorText(err))
			return applet.Exit(1)
		}
		d.limit = int64(min(n, math.MaxInt64))
	}
	if o.skipSet {
		if d.skip, err = parseSize(l.Swap(o.skip)); err != nil {
			inv.Errorf("failed to parse offset: '%s': %s", o.skip, applet.ErrorText(err))
			return applet.Exit(1)
		}
	}
	texts := o.formats
	if canonical && len(texts) == 0 {
		texts = []string{fmtAddr8, fmtCanon, fmtCanonP}
	}
	if len(texts) == 0 {
		texts = []string{fmtAddr7, fmtDefault}
	}
	for _, t := range texts {
		lines := []string{t}
		if name, ok := strings.CutPrefix(t, "\x00"); ok {
			buf, err := readFile(inv, name)
			if err != nil {
				inv.Errorf("can't read %s: %s", name, applet.ErrorText(err))
				return applet.Exit(1)
			}
			lines = nil
			for _, l := range strings.Split(string(buf), "\n") {
				l = strings.TrimLeft(l, " \t")
				if l == "" || l[0] == '#' {
					continue
				}
				lines = append(lines, l)
			}
		}
		for _, l := range lines {
			f, msg := parseFormat(l)
			if msg == "" {
				msg = f.rewrite()
			}
			if msg != "" {
				inv.Errorf("%s", msg)
				return applet.Exit(1)
			}
			d.fss = append(d.fss, f)
		}
	}
	for _, f := range d.fss {
		d.block = max(d.block, f.size())
	}
	finish(d.fss, d.block)
	in := &input{inv: inv, files: files, stdin: len(files) == 0}
	out := bufio.NewWriterSize(inv.Stdout, 64*1024)
	d.out = out
	err = d.dump(ctx, in)
	var we *writeError
	if errors.As(err, &we) {
		return inv.WriteError(we.err)
	}
	if err := out.Flush(); err != nil {
		return inv.WriteError(err)
	}
	if len(files) > 0 && in.opened == 0 {
		inv.Errorf("all input file arguments failed")
		return applet.Exit(1)
	}
	if in.failed {
		return applet.Exit(1)
	}
	return applet.Exit(0)
}

// readFile reads the whole file name.
func readFile(inv *applet.Invocation, name string) ([]byte, error) {
	f, err := inv.Open(name)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return io.ReadAll(f)
}

// parseSize reads a size as strtosize of util-linux reads it: a number in
// decimal, octal after 0 or hexadecimal after 0x, with a fraction and a
// suffix such as K, KiB or KB.
func parseSize(s string) (uint64, error) {
	t := strings.TrimLeft(s, " \t\n\v\f\r")
	if t == "" || t[0] == '-' {
		return 0, syscall.EINVAL
	}
	t = strings.TrimPrefix(t, "+")
	base := 10
	switch {
	case len(t) > 1 && t[0] == '0' && (t[1] == 'x' || t[1] == 'X'):
		base, t = 16, t[2:]
	case len(t) > 1 && t[0] == '0':
		base = 8
	}
	i := 0
	for i < len(t) && digit(t[i], base) {
		i++
	}
	if i == 0 {
		return 0, syscall.EINVAL
	}
	n, err := strconv.ParseUint(t[:i], base, 64)
	if err != nil {
		return 0, syscall.ERANGE
	}
	rest := t[i:]
	var frac string
	if strings.HasPrefix(rest, ".") {
		j := 1
		for j < len(rest) && rest[j] >= '0' && rest[j] <= '9' {
			j++
		}
		frac, rest = rest[1:j], rest[j:]
	}
	if rest == "" {
		return n, nil
	}
	power := strings.IndexByte("KMGTPEZY", upper(rest[0])) + 1
	if power == 0 {
		return 0, syscall.EINVAL
	}
	unit := uint64(1024)
	switch rest[1:] {
	case "", "iB", "ib":
	case "B", "b":
		unit = 1000
	default:
		return 0, syscall.EINVAL
	}
	mult := uint64(1)
	for range power {
		if mult > math.MaxUint64/unit {
			return 0, syscall.ERANGE
		}
		mult *= unit
	}
	if n > math.MaxUint64/mult {
		return 0, syscall.ERANGE
	}
	n *= mult
	if frac != "" {
		f, _ := strconv.ParseFloat("0."+frac, 64)
		n += uint64(f * float64(mult))
	}
	return n, nil
}

// upper returns the letter c in upper case.
func upper(c byte) byte {
	if c >= 'a' && c <= 'z' {
		return c - 'a' + 'A'
	}
	return c
}

// digit reports whether c is a digit of the base base.
func digit(c byte, base int) bool {
	switch {
	case c >= '0' && c <= '9':
		return int(c-'0') < base
	case base == 16:
		return c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F'
	}
	return false
}

// writeError is an error of a write to the standard output.
type writeError struct {
	err error
}

func (e *writeError) Error() string {
	return e.err.Error()
}

// input reads the files one after the other, as one stream.
type input struct {
	inv    *applet.Invocation
	files  []string
	stdin  bool
	cur    io.Reader
	close  func()
	failed bool
	opened int
}

// next opens the next file, and returns false after the last.
func (in *input) next() bool {
	if in.close != nil {
		in.close()
		in.close = nil
	}
	if in.stdin {
		in.stdin = false
		in.cur = in.inv.Stdin
		in.opened++
		return true
	}
	for len(in.files) > 0 {
		name := in.files[0]
		in.files = in.files[1:]
		f, err := in.inv.Open(name)
		if err != nil {
			in.inv.Errorf("%s: %s", name, applet.ErrorText(err))
			in.failed = true
			continue
		}
		if fi, err := f.Stat(); err == nil && fi.IsDir() {
			// util-linux says so, and goes on as if the file were empty.
			f.Close()
			in.inv.Errorf("%s: %s", name, applet.ErrorText(syscall.EISDIR))
			in.opened++
			continue
		}
		in.opened++
		in.cur, in.close = f, func() { f.Close() }
		return true
	}
	return false
}

// Read reads from the files in turn.
func (in *input) Read(p []byte) (int, error) {
	for {
		if in.cur == nil && !in.next() {
			return 0, io.EOF
		}
		n, err := in.cur.Read(p)
		if err != nil {
			in.cur = nil
			if err != io.EOF {
				in.inv.Errorf("%s", applet.ErrorText(err))
				in.failed = true
			}
		}
		if n > 0 || err == nil {
			return n, nil
		}
	}
}

// dumper writes the dump.
type dumper struct {
	inv   *applet.Invocation
	out   *bufio.Writer
	fss   []*fstr
	block int
	all   bool
	skip  uint64
	// numbers gives the decimal sign of the output.
	numbers numeric.Locale
	limit   int64
}

// dump writes the dump of in.
func (d *dumper) dump(ctx context.Context, in *input) error {
	br := bufio.NewReaderSize(in, 64*1024)
	consumed := false
	var skipped uint64
	if d.skip > 0 {
		n, err := io.CopyN(io.Discard, br, int64(min(d.skip, math.MaxInt64)))
		if err != nil && err != io.EOF {
			return err
		}
		consumed = n > 0
		skipped = uint64(n)
	}
	var r io.Reader = br
	if d.limit >= 0 {
		r = io.LimitReader(br, d.limit)
	}
	if d.block == 0 {
		return nil
	}
	any := consumed
	addr := skipped
	buf := make([]byte, d.block)
	prev := make([]byte, d.block)
	havePrev, starred := false, false
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		n, err := io.ReadFull(r, buf)
		if n == 0 {
			break
		}
		any = true
		if n == d.block && havePrev && !d.all && bytes.Equal(buf, prev) {
			if !starred {
				if _, err := d.out.WriteString("*\n"); err != nil {
					return &writeError{err}
				}
				starred = true
			}
		} else {
			starred = false
			if err := d.display(addr, buf[:n]); err != nil {
				return &writeError{err}
			}
		}
		copy(prev, buf[:n])
		havePrev = n == d.block
		addr += uint64(n)
		if err != nil {
			break
		}
	}
	if !any {
		return nil
	}
	return d.end(addr)
}

// end writes the unit with %_A, the last one of the formats, with the
// offset of the end of the input addr.
func (d *dumper) end(addr uint64) error {
	var last *fu
	for _, f := range d.fss {
		for _, u := range f.fus {
			if u.end {
				last = u
			}
		}
	}
	if last == nil {
		return nil
	}
	var b []byte
	for _, p := range last.prs {
		b = append(b, p.pre...)
		if p.kind == kAddress {
			b = append(b, address(p, addr)...)
		}
		b = append(b, p.post...)
	}
	if _, err := d.out.Write(b); err != nil {
		return &writeError{err}
	}
	return nil
}

// address formats the offset addr for the address unit p.
func address(p *pr, addr uint64) string {
	verb := p.radix
	if verb == 'd' {
		verb = 'u'
	}
	return cInt(p.flags, p.width, p.prec, verb, addr, false)
}

// display writes the lines of every format for the block data at the
// offset addr. data is shorter than the block at the end of the input.
func (d *dumper) display(addr uint64, data []byte) error {
	var b []byte
	for _, f := range d.fss {
		pos := 0
		for _, u := range f.fus {
			if u.end {
				continue
			}
			for rep := range u.reps {
				for k, p := range u.prs {
					post := p.post
					if p.kind == kText {
						post = p.pre
					}
					if p.nospace && rep == u.reps-1 && k == len(u.prs)-1 && post != "" {
						post = post[:len(post)-1]
					}
					if p.kind == kText {
						b = append(b, post...)
						continue
					}
					b = append(b, p.pre...)
					switch {
					case pos >= len(data):
						b = append(b, strings.Repeat(" ", p.width)...)
					case p.kind == kAddress:
						b = append(b, address(p, addr+uint64(pos))...)
					default:
						unit := make([]byte, p.bcnt)
						copy(unit, data[pos:])
						avail := min(p.bcnt, len(data)-pos)
						b = append(b, d.convert(p, unit, avail)...)
					}
					b = append(b, post...)
					pos += p.bcnt
				}
			}
		}
	}
	_, err := d.out.Write(b)
	return err
}

// convert formats the unit u of the print unit p. avail is the number of
// bytes of u that came from the input.
func (d *dumper) convert(p *pr, u []byte, avail int) string {
	switch p.kind {
	case kChar:
		return pad(p.flags, p.width, "", string(u[:1]), false)
	case kC:
		return convC(p, u[0])
	case kP:
		c := u[0]
		if c < 0x20 || c >= 0x7f {
			c = '.'
		}
		return pad(p.flags, p.width, "", string(rune(c)), false)
	case kU:
		return convU(p, u[0])
	case kStr:
		return cStr(p.flags, p.width, p.prec, string(u[:avail]))
	case kFloat:
		var v float64
		if p.bcnt == 4 {
			v = float64(math.Float32frombits(binary.LittleEndian.Uint32(u)))
		} else {
			v = math.Float64frombits(binary.LittleEndian.Uint64(u))
		}
		return d.numbers.Swap(cFloat(p.flags, p.width, p.prec, p.verb, v))
	}
	var v uint64
	switch p.bcnt {
	case 1:
		v = uint64(u[0])
	case 2:
		v = uint64(binary.LittleEndian.Uint16(u))
	case 4:
		v = uint64(binary.LittleEndian.Uint32(u))
	case 8:
		v = binary.LittleEndian.Uint64(u)
	}
	if p.kind == kInt {
		shift := 64 - 8*p.bcnt
		s := int64(v<<shift) >> shift
		if s < 0 {
			return cInt(p.flags, p.width, p.prec, 'd', uint64(-s), true)
		}
		return cInt(p.flags, p.width, p.prec, 'd', uint64(s), false)
	}
	return cInt(p.flags, p.width, p.prec, p.verb, v, false)
}

// convC formats the byte c for %_c: the character, an escape of C, or 3
// octal digits.
func convC(p *pr, c byte) string {
	var s string
	switch c {
	case 0:
		s = `\0`
	case '\a':
		s = `\a`
	case '\b':
		s = `\b`
	case '\f':
		s = `\f`
	case '\n':
		s = `\n`
	case '\r':
		s = `\r`
	case '\t':
		s = `\t`
	case '\v':
		s = `\v`
	default:
		if c >= 0x20 && c < 0x7f {
			s = string(rune(c))
		} else {
			s = fmt.Sprintf("%03o", c)
		}
	}
	return pad(p.flags, p.width, "", s, false)
}

// uNames holds the names of the control characters for %_u, each in 4
// bytes.
const uNames = "nul soh stx etx eot enq ack bel bs  ht  lf  vt  ff  cr  so  si  " +
	"dle dc1 dc2 dc3 dc4 nak syn etb can em  sub esc fs  gs  rs  us  "

// convU formats the byte c for %_u: the name of a control character, the
// character, or hexadecimal past ASCII.
func convU(p *pr, c byte) string {
	var s string
	switch {
	case c < 0x20:
		s = strings.TrimRight(uNames[4*int(c):4*int(c)+4], " ")
	case c == 0x7f:
		s = "del"
	case c > 0x7f:
		s = strconv.FormatUint(uint64(c), 16)
	default:
		s = string(rune(c))
	}
	return pad(p.flags, p.width, "", s, false)
}
