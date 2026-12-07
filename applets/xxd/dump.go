package xxd

import (
	"bufio"
	"context"
	"errors"
	"io"
	"strconv"
	"strings"

	"github.com/xo/hail/applet"
)

// ebcdic is the text column of -E: the character of each byte read as
// EBCDIC, or a dot.
const ebcdic = "" +
	"................................" +
	"................................" +
	" ...........<(+|&.........!$*);~" +
	"-/.........,%_>?.........`:#@'=\"" +
	".abcdefghi.......jklmnopqr^....." +
	"..stuvwxyz...[...............].." +
	"{ABCDEFGHI......}JKLMNOPQR......" +
	"\\.STUVWXYZ......0123456789......"

// dumper writes a dump.
type dumper struct {
	o      *options
	inv    *applet.Invocation
	toFile bool
	// addr is the offset that the next line shows.
	addr uint64
	w    *bufio.Writer
	// zeros counts the lines of zero bytes in a row, for -a, and held is
	// the second of them, which shows only when the run ends with it.
	zeros int
	held  []byte
	// color is true when the dump is in color, for -R.
	color bool
}

// errWrite marks an error of a write.
type errWrite struct {
	err error
}

func (e *errWrite) Error() string {
	return e.err.Error()
}

// dump writes the dump of in to out.
func (d *dumper) dump(ctx context.Context, in io.Reader, out io.Writer, name string, operands []string) applet.Result {
	d.w = bufio.NewWriterSize(out, 32*1024)
	var err error
	switch d.o.kind {
	case kindPlain:
		err = d.plain(ctx, in)
	case kindInclude:
		header := d.o.nameSet || len(operands) > 0 && operands[0] != "-"
		err = d.include(ctx, in, name, header)
	default:
		err = d.normal(ctx, in)
	}
	var we *errWrite
	switch {
	case errors.As(err, &we):
		return d.writeError(we.err)
	case err != nil && ctx.Err() != nil:
		return applet.Canceled(ctx)
	case err != nil:
		if ferr := d.w.Flush(); ferr != nil {
			return d.writeError(ferr)
		}
		d.inv.Errorf("%s", applet.ErrorText(readError(err)))
		return applet.Exit(2)
	}
	if err := d.w.Flush(); err != nil {
		return d.writeError(err)
	}
	return applet.Exit(0)
}

// writeError reports the error err of a write.
func (d *dumper) writeError(err error) applet.Result {
	if d.toFile {
		d.inv.Errorf("%s", applet.ErrorText(err))
		return applet.Exit(3)
	}
	return d.inv.WriteError(err)
}

// write writes b, and turns an error into an errWrite.
func (d *dumper) write(b []byte) error {
	if _, err := d.w.Write(b); err != nil {
		return &errWrite{err}
	}
	return nil
}

// fill reads into buf until it is full or the input ends.
func fill(ctx context.Context, in io.Reader, buf []byte) (int, error) {
	n := 0
	for n < len(buf) {
		if err := ctx.Err(); err != nil {
			return n, err
		}
		m, err := in.Read(buf[n:])
		n += m
		switch {
		case err == io.EOF:
			return n, nil
		case err != nil:
			return n, err
		}
	}
	return n, nil
}

// digits returns the hexadecimal digits of xxd.
func (d *dumper) digits() string {
	if d.o.upper {
		return "0123456789ABCDEF"
	}
	return "0123456789abcdef"
}

// normal writes the dump with offsets, groups and a text column, in
// hexadecimal or in bits.
func (d *dumper) normal(ctx context.Context, in io.Reader) error {
	cols := d.o.cols
	if cols == 0 {
		cols = 16
		if d.o.kind == kindBits {
			cols = 6
		}
	}
	g := d.o.group
	if g <= 0 || g > cols {
		g = cols
	}
	w := 2
	if d.o.kind == kindBits {
		w = 8
	}
	groups := (cols + g - 1) / g
	width := cols*w + groups
	if d.o.kind == kindLittle {
		width = groups * (g*w + 1)
	}
	hex := d.digits()
	buf := make([]byte, cols)
	line := make([]byte, 0, 32+width+cols)
	var colors, painted []byte
	for {
		n, err := fill(ctx, in, buf)
		if err != nil {
			return err
		}
		if n == 0 {
			break
		}
		line = line[:0]
		if d.o.decimal {
			line = append(line, pad8(strconv.FormatUint(d.addr, 10))...)
		} else {
			line = append(line, pad8(strconv.FormatUint(d.addr, 16))...)
		}
		line = append(line, ": "...)
		area := len(line)
		text := area + width + 1
		for range width + 1 + 4*cols {
			line = append(line, ' ')
		}
		zero := true
		for p := range n {
			c := buf[p]
			if c != 0 {
				zero = false
			}
			at := p*w + p/g
			if d.o.kind == kindLittle {
				at = littleAt(p, g, w)
			}
			if w == 8 {
				for i := range 8 {
					line[area+at+i] = '0' + c>>(7-i)&1
				}
			} else {
				line[area+at] = hex[c>>4]
				line[area+at+1] = hex[c&15]
			}
			// The text of a byte goes in after its digits, so that with
			// -e the digits of a later byte can cover it, as in xxd.
			switch {
			case d.o.ebcdic:
				line[text+p] = ebcdic[c]
			case c >= 0x20 && c < 0x7f:
				line[text+p] = c
			default:
				line[text+p] = '.'
			}
		}
		// As in xxd, the line ends after its text, and cuts off digits
		// of -e that fall past it.
		line = append(line[:text+n], '\n')
		if d.color {
			// The newline takes the color of digits of -e that fall
			// where it is, as in xxd.
			colors = d.colors(colors, buf[:n], cols, g, w, area, width)
			painted = paint(painted[:0], line, colors)
			line, painted = painted, line
		}
		d.addr += uint64(n)
		nz := 1
		if d.o.autoskip && zero && n == cols {
			nz = 0
		}
		if err := d.line(line, nz); err != nil {
			return err
		}
		if n < cols {
			return nil
		}
	}
	if d.o.autoskip {
		return d.line(line, -1)
	}
	return nil
}

// littleAt returns the place of the digits of byte p of a line in the dump
// of -e, from the start of the digits, with g bytes in a group and w
// digits for each byte. The bytes of a group go in reverse order. When the
// line holds fewer bytes than -g asks for, g is the number of bytes of the
// line, which need not be a power of 2. The places then follow the same
// rule, and as in xxd they can overlap each other and the text column.
func littleAt(p, g, w int) int {
	return (g*w + 1) * (p ^ (g - 1)) / g
}

// line writes a line of the normal dump. nz is 1 for a line to show, 0
// for a line of zero bytes that -a can hide, and -1 at the end of the
// input, where l is the last line, to show what -a held back. Of a run of
// lines of zero bytes, the first shows, a second shows when the run ends
// with it, and a longer run shows as a line * and its last line.
func (d *dumper) line(l []byte, nz int) error {
	if nz == 0 && d.zeros == 1 {
		d.held = append(d.held[:0], l...)
	}
	if nz == 0 && d.zeros > 0 {
		d.zeros++
		return nil
	}
	if nz == 0 {
		d.zeros++
		return d.write(l)
	}
	if nz < 0 {
		d.zeros--
	}
	if d.zeros == 2 {
		if err := d.write(d.held); err != nil {
			return err
		}
	}
	if d.zeros > 2 {
		if err := d.write([]byte("*\n")); err != nil {
			return err
		}
	}
	if nz > 0 || d.zeros > 0 {
		if err := d.write(l); err != nil {
			return err
		}
	}
	d.zeros = 0
	return nil
}

// pad8 pads s with zeros to 8 characters.
func pad8(s string) string {
	if len(s) >= 8 {
		return s
	}
	return strings.Repeat("0", 8-len(s)) + s
}

// plain writes plain hexadecimal, cols bytes on each line, or all of them
// on one line when cols is 0.
func (d *dumper) plain(ctx context.Context, in io.Reader) error {
	cols := d.o.cols
	if !d.o.colsSet {
		cols = 30
	}
	hex := d.digits()
	buf := make([]byte, 4096)
	col := 0
	var out []byte
	for {
		n, err := fill(ctx, in, buf)
		if err != nil {
			return err
		}
		out = out[:0]
		for _, c := range buf[:n] {
			out = append(out, hex[c>>4], hex[c&15])
			col++
			if cols > 0 && col == cols {
				out = append(out, '\n')
				col = 0
			}
		}
		if err := d.write(out); err != nil {
			return err
		}
		if n < len(buf) {
			break
		}
	}
	if col > 0 {
		return d.write([]byte{'\n'})
	}
	return nil
}

// include writes an array of C. With header, it names the array after
// the file or after -n, and ends with its length.
func (d *dumper) include(ctx context.Context, in io.Reader, file string, header bool) error {
	cols := d.o.cols
	if cols == 0 {
		cols = 12
	}
	name := file
	if d.o.nameSet {
		name = d.o.name
	}
	name = cName(name, d.o.capital)
	if header {
		if err := d.write([]byte("unsigned char " + name + "[] = {\n")); err != nil {
			return err
		}
	}
	prefix := "0x"
	hex := d.digits()
	if d.o.upper {
		prefix = "0X"
	}
	if d.o.bits {
		prefix = "0b"
	}
	buf := make([]byte, 4096)
	total := 0
	var out []byte
	item := func(c byte) {
		switch {
		case total == 0:
			out = append(out, "  "...)
		case total%cols == 0:
			out = append(out, ",\n  "...)
		default:
			out = append(out, ", "...)
		}
		out = append(out, prefix...)
		if d.o.bits {
			for i := range 8 {
				out = append(out, '0'+c>>(7-i)&1)
			}
			return
		}
		out = append(out, hex[c>>4], hex[c&15])
	}
	for {
		n, err := fill(ctx, in, buf)
		out = out[:0]
		for _, c := range buf[:n] {
			item(c)
			total++
		}
		if werr := d.write(out); werr != nil {
			return werr
		}
		if err != nil {
			return err
		}
		if n < len(buf) {
			break
		}
	}
	out = out[:0]
	count := total
	if d.o.terminate {
		item(0)
	}
	if count > 0 {
		out = append(out, '\n')
	}
	if header {
		length := "_len"
		if d.o.capital {
			length = "_LEN"
		}
		out = append(out, "};\nunsigned int "+name+length+" = "+strconv.Itoa(count)+";\n"...)
	}
	return d.write(out)
}

// cName turns s into a name of C as xxd does: each byte that is not a
// letter or a digit becomes _, a name that starts with a digit gets the
// prefix __, and capital makes the letters upper case.
func cName(s string, capital bool) string {
	b := []byte(s)
	for i, c := range b {
		switch {
		case c >= '0' && c <= '9', c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z':
		default:
			b[i] = '_'
		}
		if capital && c >= 'a' && c <= 'z' {
			b[i] = c - 'a' + 'A'
		}
	}
	if len(b) > 0 && b[0] >= '0' && b[0] <= '9' {
		return "__" + string(b)
	}
	return string(b)
}
