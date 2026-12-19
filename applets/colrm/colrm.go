// Package colrm is the applet colrm, which follows colrm of util-linux
// (D47, D51). It copies the standard input to the standard output without
// the columns from START to END. A tab moves to the next multiple of 8, a
// backspace moves one column back, and a character takes the columns that
// a terminal gives it. A byte that is not a character of the locale stops
// colrm with an error, as fgetwc stops colrm of util-linux.
package colrm

import (
	"bufio"
	"context"
	"errors"
	"io"
	"math"
	"syscall"
	"unicode/utf8"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/ulopt"
	"github.com/xo/hail/applets/internal/width"
)

// Colrm is the applet colrm.
var Colrm = &applet.Command{Name: "colrm", Run: run}

// run runs colrm.
func run(ctx context.Context, inv *applet.Invocation) applet.Result {
	_, res, ok := ulopt.Parse(inv, applet.Spec{
		Usage:    "remove columns from the standard input",
		Operands: "[START [END]]",
	})
	if !ok {
		return res
	}
	// colrm reads its first two arguments as they are, after getopt
	// found no option in them, so "--" is a bad first column.
	var first, last uint64
	if len(inv.Args) > 1 {
		n, err := ulopt.Uint(inv.Args[1], math.MaxUint64)
		if err != nil {
			ulopt.NumberError(inv, "invalid first argument", inv.Args[1], err)
			return applet.Exit(1)
		}
		first = n
	}
	if len(inv.Args) > 2 {
		n, err := ulopt.Uint(inv.Args[2], math.MaxUint64)
		if err != nil {
			ulopt.NumberError(inv, "invalid second argument", inv.Args[2], err)
			return applet.Exit(1)
		}
		last = n
	}
	out := bufio.NewWriterSize(inv.Stdout, 64*1024)
	r := &remover{
		in:    bufio.NewReaderSize(inv.Stdin, 64*1024),
		out:   out,
		utf8:  inv.UTF8(),
		first: int64(min(first, math.MaxInt64)),
		last:  int64(min(last, math.MaxInt64)),
	}
	for r.err == nil && r.line() {
		if ctx.Err() != nil {
			_ = out.Flush()
			return applet.Canceled(ctx)
		}
	}
	if err := out.Flush(); err != nil {
		return inv.WriteError(err)
	}
	if r.err != nil {
		if r.werr {
			return inv.WriteError(r.err)
		}
		inv.Errorf("fgetwc() failed: %s", applet.ErrorText(r.err))
		return applet.Exit(1)
	}
	return applet.Exit(0)
}

// remover removes the columns from first to last of each line. A first
// column of 0 removes nothing, and a last column of 0 removes to the end of
// the line.
type remover struct {
	in          *bufio.Reader
	out         *bufio.Writer
	utf8        bool
	first, last int64
	// err is the first error, of a read when werr is false and of a write
	// when it is true.
	err  error
	werr bool
}

// next reads the next character, and its bytes. ok is false at the end of
// the input and after an error.
func (r *remover) next() (c rune, b []byte, ok bool) {
	c0, err := r.in.ReadByte()
	if err != nil {
		if !errors.Is(err, io.EOF) {
			r.err = err
		}
		return 0, nil, false
	}
	if c0 < utf8.RuneSelf {
		return rune(c0), []byte{c0}, true
	}
	if !r.utf8 {
		r.err = syscall.EILSEQ
		return 0, nil, false
	}
	_ = r.in.UnreadByte()
	c, n, err := r.in.ReadRune()
	if err != nil || c == utf8.RuneError && n <= 1 {
		r.err = syscall.EILSEQ
		return 0, nil, false
	}
	return c, utf8.AppendRune(nil, c), true
}

// put writes the bytes b.
func (r *remover) put(b []byte) {
	if r.err != nil {
		return
	}
	if _, err := r.out.Write(b); err != nil {
		r.err, r.werr = err, true
	}
}

// spaces writes n spaces.
func (r *remover) spaces(n int64) {
	for ; n > 0; n-- {
		r.put([]byte{' '})
	}
}

// columns returns the columns that the character c takes at the column
// ct: the move to the next tab stop for a tab, -1 for a backspace that is
// not at the first column, and the width of any other character, or 0
// when it does not print.
func columns(c rune, ct int64) int64 {
	switch c {
	case '\t':
		return (ct+8)&^7 - ct
	case '\b':
		if ct == 0 {
			return 0
		}
		return -1
	}
	return int64(max(width.Rune(c), 0))
}

// line copies one line, and reports whether a line follows it.
func (r *remover) line() bool {
	var ct, w int64
	for {
		c, b, ok := r.next()
		if !ok {
			return false
		}
		w = columns(c, ct)
		ct += w
		if c == '\n' {
			r.put(b)
			return true
		}
		if r.first == 0 || ct < r.first {
			r.put(b)
			continue
		}
		break
	}
	// The character that reached the first column is dropped. Spaces stand
	// for the columns of it that come before the first column.
	r.spaces(r.first - (ct - w + 1))
	for r.last == 0 || ct < r.last {
		c, b, ok := r.next()
		if !ok {
			return false
		}
		if c == '\n' {
			r.put(b)
			return true
		}
		ct += columns(c, ct)
	}
	padded := false
	for {
		c, b, ok := r.next()
		if !ok {
			return false
		}
		if c == '\n' {
			r.put(b)
			return true
		}
		if !padded && r.last < ct {
			// Spaces stand for the columns of the last removed
			// character that come after the last column.
			r.spaces(ct - r.last)
			padded = true
		}
		r.put(b)
	}
}
