package xxd

import (
	"bufio"
	"context"
	"errors"
	"io"

	"github.com/xo/hail/applet"
)

// errBackwards is the error of a dump that goes back on an output that
// cannot seek.
var errBackwards = errors.New("cannot seek backwards")

// reverter writes the bytes of a dump.
type reverter struct {
	w *bufio.Writer
	s io.Seeker
	// have is the offset where the next byte goes.
	have int64
}

// moveTo moves the output to the offset want: it seeks, or on an output
// that cannot seek, writes zeros up to it.
func (r *reverter) moveTo(want int64) error {
	if want == r.have {
		return nil
	}
	if r.s != nil {
		if err := r.w.Flush(); err != nil {
			return &errWrite{err}
		}
		if _, err := r.s.Seek(want, io.SeekStart); err == nil {
			r.have = want
			return nil
		}
	}
	if want < r.have {
		return errBackwards
	}
	for ; r.have < want; r.have++ {
		if err := r.w.WriteByte(0); err != nil {
			return &errWrite{err}
		}
	}
	return nil
}

// put writes the byte c.
func (r *reverter) put(c byte) error {
	if err := r.w.WriteByte(c); err != nil {
		return &errWrite{err}
	}
	r.have++
	return nil
}

// revert reads the dump in and writes its bytes to out. A line of a dump
// starts with an offset in hexadecimal, which ends at the first other
// character. Pairs of hexadecimal digits then give bytes, up to cols
// bytes, or up to three other characters in a row, which start the text
// column. With -b, each 8 digits 0 and 1 give a byte. With -p, the dump
// has no offsets, and xxd skips white space.
func revert(ctx context.Context, inv *applet.Invocation, o *options, in io.Reader, out io.Writer, toFile bool) applet.Result {
	r := &reverter{w: bufio.NewWriterSize(out, 32*1024)}
	if s, ok := out.(io.Seeker); ok {
		r.s = s
	}
	err := r.run(ctx, o, bufio.NewReader(in))
	if ferr := r.w.Flush(); err == nil && ferr != nil {
		err = &errWrite{ferr}
	}
	var we *errWrite
	switch {
	case err == nil:
		return applet.Exit(0)
	case errors.Is(err, errBackwards):
		inv.Errorf("Sorry, cannot seek backwards.")
		return applet.Exit(5)
	case errors.As(err, &we) && toFile:
		inv.Errorf("%s", applet.ErrorText(we.err))
		return applet.Exit(3)
	case errors.As(err, &we):
		return inv.WriteError(we.err)
	}
	return applet.Canceled(ctx)
}

// run reads the dump in and writes its bytes.
func (r *reverter) run(ctx context.Context, o *options, in *bufio.Reader) error {
	plain := o.kind == kindPlain
	bits := o.kind == kindBits
	cols := o.cols
	if cols == 0 {
		switch {
		case bits:
			cols = 6
		default:
			cols = 16
		}
	}
	var base int64
	if o.seekSet {
		base = o.seek
	}
	// p counts the bytes of the line, and is cols while the offset is
	// read. n1, n2 and n3 are the values of the last three characters, or
	// -1 for a character that is not a hexadecimal digit. ignore skips the
	// characters before the offset.
	var want int64
	p := cols
	n1, n2, n3 := -1, -1, -1
	ignore := true
	var acc byte
	nbits := 0
	for count := 0; ; count++ {
		if count%4096 == 0 {
			if err := ctx.Err(); err != nil {
				return err
			}
		}
		c, err := in.ReadByte()
		if err != nil {
			return nil
		}
		if c == '\r' {
			continue
		}
		if plain && (c == ' ' || c == '\n' || c == '\t') {
			continue
		}
		n3, n2 = n2, n1
		n1 = hexValue(c)
		if n1 < 0 && ignore {
			continue
		}
		ignore = false
		if !plain && p >= cols {
			if n1 < 0 {
				p = 0
				continue
			}
			want = want<<4 | int64(n1)
			continue
		}
		if err := r.moveTo(base + want); err != nil {
			return err
		}
		eol := false
		switch {
		case bits:
			if c == '0' || c == '1' {
				acc = acc<<1 | (c - '0')
				nbits++
				if nbits == 8 {
					if err := r.put(acc); err != nil {
						return err
					}
					want++
					acc, nbits = 0, 0
					p++
					eol = p >= cols
				}
			}
		case n2 >= 0 && n1 >= 0:
			if err := r.put(byte(n2<<4 | n1)); err != nil {
				return err
			}
			want++
			n1 = -1
			if !plain {
				p++
				eol = p >= cols
			}
		case n1 < 0 && n2 < 0 && n3 < 0:
			eol = !plain
		}
		if eol && c != '\n' {
			if _, err := in.ReadBytes('\n'); err != nil {
				return nil
			}
			c = '\n'
		}
		if c == '\n' {
			if !plain {
				want = 0
			}
			p = cols
			ignore = true
			acc, nbits = 0, 0
		}
	}
}
