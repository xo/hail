// Package fold is the applet fold, which follows fold of GNU coreutils
// (D47, D51). It breaks each line that is wider than a width into lines.
// In a locale of UTF-8 it counts the columns of each character, and never
// breaks a character, as GNU fold 9.12 does.
package fold

import (
	"bufio"
	"context"
	"errors"
	"io"
	"io/fs"
	"math"
	"syscall"
	"unicode/utf8"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/num"
	"github.com/xo/hail/applets/internal/oldopt"
	"github.com/xo/hail/applets/internal/width"
	"github.com/xo/ox"
)

// Fold is the applet fold.
var Fold = &applet.Command{Name: "fold", Run: run}

// The ways to count the width of a line.
const (
	countColumns = iota
	countBytes
	countChars
)

// flags is how fold walks its arguments, for [oldopt.Number].
var flags = oldopt.Flags{
	Short:    "bcsw",
	ShortArg: "w",
	LongArg:  []string{"width"},
}

// options holds what the flags of fold ask for.
type options struct {
	count  int
	spaces bool
	width  uint64
	utf8   bool
}

// run runs fold.
func run(ctx context.Context, inv *applet.Invocation) applet.Result {
	o := options{width: 80, utf8: inv.UTF8()}
	setWidth := func(_ *ox.Context, s string) error {
		v, err := num.Parse(s, "")
		switch {
		case errors.Is(err, num.ErrInvalid):
			inv.Errorf("invalid number of columns: %s", inv.Quote(s))
			return &applet.Stop{Status: 1}
		case err != nil || v == 0 || v > math.MaxUint64-9:
			inv.Errorf("invalid number of columns: %s: Numerical result out of range", inv.Quote(s))
			return &applet.Stop{Status: 1}
		}
		o.width = v
		return nil
	}
	f := flags
	_, f.Posix = inv.Env.Lookup("POSIXLY_CORRECT")
	sub := *inv
	sub.Args = append(inv.Args[:1:1], oldopt.Number(inv.Args[1:], f, 'w')...)
	files, res, ok := sub.Parse(applet.Spec{
		Usage:    "break the long lines of each file",
		Operands: "[FILE]...",
		Flags: ox.Flags().
			Hook("bytes", "count bytes, not columns", func(*ox.Context) { o.count = countBytes }, ox.Short("b")).
			Hook("characters", "count characters, not columns", func(*ox.Context) { o.count = countChars }, ox.Short("c")).
			Bool("spaces", "break after the last blank that fits", ox.Short("s"), ox.Bind(&o.spaces)).
			Var("width", "break at WIDTH columns, not 80", ox.HookT, ox.Default(setWidth), ox.Short("w"), ox.Spec("WIDTH")),
	})
	if !ok {
		return res
	}
	if len(files) == 0 {
		files = []string{"-"}
	}
	out := bufio.NewWriterSize(inv.Stdout, 64*1024)
	status := 0
	for _, name := range files {
		if ctx.Err() != nil {
			return applet.Canceled(ctx)
		}
		err := o.file(ctx, inv, out, name)
		var we *writeError
		switch {
		case errors.As(err, &we):
			return inv.WriteError(we.err)
		case err != nil:
			inv.Error(err)
			status = 1
		}
	}
	if err := out.Flush(); err != nil {
		return inv.WriteError(err)
	}
	if ctx.Err() != nil {
		return applet.Canceled(ctx)
	}
	return applet.Exit(status)
}

// writeError is an error of a write to the standard output.
type writeError struct {
	err error
}

func (e *writeError) Error() string {
	return e.err.Error()
}

// folder breaks the lines of one file.
type folder struct {
	o   *options
	out *bufio.Writer
	// line holds the part of the current line that is not written yet.
	line []byte
	// col is the column after line.
	col uint64
}

// file folds the file name, or the standard input for "-".
func (o *options) file(ctx context.Context, inv *applet.Invocation, out *bufio.Writer, name string) error {
	var r io.Reader
	if name == "-" {
		r = inv.Stdin
	} else {
		f, err := inv.Open(name)
		if err != nil {
			return err
		}
		defer f.Close()
		if fi, err := f.Stat(); err == nil && fi.IsDir() {
			return &fs.PathError{Op: "read", Path: name, Err: syscall.EISDIR}
		}
		r = f
	}
	fd := &folder{o: o, out: out}
	br := bufio.NewReaderSize(r, 64*1024)
	for {
		if ctx.Err() != nil {
			return nil
		}
		c, err := o.next(br)
		if len(c) > 0 {
			if werr := fd.char(c); werr != nil {
				return &writeError{werr}
			}
		}
		if err == io.EOF {
			if _, werr := out.Write(fd.line); werr != nil {
				return &writeError{werr}
			}
			return nil
		}
		if err != nil {
			if _, werr := out.Write(fd.line); werr != nil {
				return &writeError{werr}
			}
			return &fs.PathError{Op: "read", Path: name, Err: err}
		}
	}
}

// next reads the next character of br: one byte, or a character of UTF-8
// in a locale of UTF-8.
func (o *options) next(br *bufio.Reader) ([]byte, error) {
	b, err := br.ReadByte()
	if err != nil {
		return nil, err
	}
	if !o.utf8 || b < utf8.RuneSelf {
		return []byte{b}, nil
	}
	p, _ := br.Peek(utf8.UTFMax - 1)
	buf := append([]byte{b}, p...)
	r, n := utf8.DecodeRune(buf)
	if r == utf8.RuneError && n <= 1 {
		return buf[:1], nil
	}
	br.Discard(n - 1)
	return buf[:n], nil
}

// adjust returns the column after the character c at the column col.
func (fd *folder) adjust(col uint64, c []byte) uint64 {
	if fd.o.count == countBytes {
		return col + uint64(len(c))
	}
	switch c[0] {
	case '\b':
		if col > 0 {
			return col - 1
		}
		return 0
	case '\r':
		return 0
	case '\t':
		return col + 8 - col%8
	case 0:
		// GNU fold gives NUL no width.
		return col
	}
	if len(c) == 1 || fd.o.count == countChars {
		return col + 1
	}
	r, _ := utf8.DecodeRune(c)
	w := width.Rune(r)
	if w < 0 {
		w = 1
	}
	return col + uint64(w)
}

// char takes the character c.
func (fd *folder) char(c []byte) error {
	if c[0] == '\n' {
		fd.line = append(fd.line, '\n')
		_, err := fd.out.Write(fd.line)
		fd.line, fd.col = fd.line[:0], 0
		return err
	}
	for {
		next := fd.adjust(fd.col, c)
		if next <= fd.o.width {
			fd.line = append(fd.line, c...)
			fd.col = next
			return nil
		}
		if fd.o.spaces {
			if i := fd.lastBlank(); i >= 0 {
				rest := append([]byte(nil), fd.line[i+1:]...)
				if err := fd.flush(fd.line[:i+1]); err != nil {
					return err
				}
				fd.line = append(fd.line[:0], rest...)
				fd.col = fd.columns(fd.line)
				continue
			}
		}
		if len(fd.line) == 0 {
			fd.line = append(fd.line, c...)
			fd.col = next
			return nil
		}
		if err := fd.flush(fd.line); err != nil {
			return err
		}
		fd.line, fd.col = fd.line[:0], 0
	}
}

// flush writes p and a newline.
func (fd *folder) flush(p []byte) error {
	if _, err := fd.out.Write(p); err != nil {
		return err
	}
	return fd.out.WriteByte('\n')
}

// lastBlank returns the index of the last blank of the line, or -1.
func (fd *folder) lastBlank() int {
	for i := len(fd.line) - 1; i >= 0; i-- {
		if c := fd.line[i]; c == ' ' || c == '\t' {
			return i
		}
	}
	return -1
}

// columns returns the column after p from the start of a line.
func (fd *folder) columns(p []byte) uint64 {
	var col uint64
	for i := 0; i < len(p); {
		n := 1
		if fd.o.utf8 && p[i] >= utf8.RuneSelf {
			if _, size := utf8.DecodeRune(p[i:]); size > 1 {
				n = size
			}
		}
		col = fd.adjust(col, p[i:i+n])
		i += n
	}
	return col
}
