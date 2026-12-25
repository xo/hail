// Package shuf is the applet shuf, which follows shuf of GNU coreutils
// (D47, D51). It writes a random permutation of its input lines, of its
// operands with -e, or of a range of numbers with -i.
//
// shuf reads --random-source as the reference does, so that the same
// source gives the same order. Without it, shuf reads crypto/rand.
package shuf

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"io"
	"io/fs"
	"os"
	"slices"
	"strconv"
	"strings"
	"syscall"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/num"
	"github.com/xo/ox"
)

// Shuf is the applet shuf.
var Shuf = &applet.Command{Name: "shuf", Run: run}

// reservoirSize is the size of a regular file past which shuf with -n
// samples the lines as it reads them, as the reference does.
const reservoirSize = 8 << 20

// options are the options of shuf.
type options struct {
	echo     bool
	rangeSet bool
	lo, hi   uint64
	count    uint64
	output   string
	random   string
	repeat   bool
	eol      byte
}

// run runs shuf.
func run(ctx context.Context, inv *applet.Invocation) applet.Result {
	o := options{count: unlimited, eol: '\n'}
	fail := func(format string, args ...any) error {
		inv.Errorf(format, args...)
		return &applet.Stop{Status: 1}
	}
	files, res, ok := inv.Parse(applet.Spec{
		Usage:    "write a random permutation of the lines of FILE, of each ARG, or of the numbers from LO to HI",
		Operands: "[FILE] | -e [ARG]... | -i LO-HI",
		LongOptions: []string{"echo", "input-range", "head-count", "output", "random-source",
			"repeat", "zero-terminated", "help", "version"},
		Flags: ox.Flags().
			Bool("echo", "take each ARG as a line", ox.Short("e"), ox.Bind(&o.echo)).
			Var("input-range", "take each number from LO to HI as a line", ox.HookT,
				ox.Default(func(_ *ox.Context, s string) error {
					if o.rangeSet {
						return fail("multiple -i options specified")
					}
					lo, hi, err := parseRange(s)
					if err != nil {
						if errors.Is(err, num.ErrOverflow) {
							return fail("invalid input range: %s: %s", inv.Quote(s), applet.ErrorText(syscall.EOVERFLOW))
						}
						return fail("invalid input range: %s", inv.Quote(s))
					}
					o.lo, o.hi, o.rangeSet = lo, hi, true
					return nil
				}), ox.Short("i"), ox.Spec("LO-HI")).
			Var("head-count", "write at most COUNT lines", ox.HookT,
				ox.Default(func(_ *ox.Context, s string) error {
					v, err := num.Parse(s, "")
					switch {
					case errors.Is(err, num.ErrOverflow):
						v = unlimited
					case err != nil:
						return fail("invalid line count: %s", inv.Quote(s))
					}
					o.count = min(o.count, v)
					return nil
				}), ox.Short("n"), ox.Spec("COUNT")).
			Var("output", "write to FILE, not the standard output", ox.HookT,
				ox.Default(func(_ *ox.Context, s string) error {
					if o.output != "" && o.output != s {
						return fail("multiple output files specified")
					}
					o.output = s
					return nil
				}), ox.Short("o"), ox.Spec("FILE")).
			Var("random-source", "read random bytes from FILE", ox.HookT,
				ox.Default(func(_ *ox.Context, s string) error {
					if o.random != "" && o.random != s {
						return fail("multiple random sources specified")
					}
					o.random = s
					return nil
				}), ox.Spec("FILE")).
			Bool("repeat", "take lines again after they are written", ox.Short("r"), ox.Bind(&o.repeat)).
			Hook("zero-terminated", "end lines with NUL, not newline",
				func(*ox.Context) { o.eol = 0 }, ox.Short("z")),
	})
	if !ok {
		return res
	}
	switch {
	case o.echo && o.rangeSet:
		inv.Usage(1, "cannot combine -e and -i options")
		return applet.Exit(1)
	case !o.echo && o.rangeSet && len(files) > 0, !o.echo && len(files) > 1:
		extra := files[0]
		if !o.rangeSet {
			extra = files[1]
		}
		inv.Usage(1, "extra operand %s", inv.Quote(extra))
		return applet.Exit(1)
	}
	s := &shuffler{inv: inv, o: &o}
	if o.random != "" {
		f, err := inv.Open(o.random)
		if err != nil {
			inv.Error(err)
			return applet.Exit(1)
		}
		defer f.Close()
		s.src = &source{r: bufio.NewReader(f)}
	} else {
		s.src = &source{r: bufio.NewReader(rand.Reader)}
	}
	return s.run(ctx, files)
}

// parseRange reads LO-HI. HI may be one less than LO, for no number.
func parseRange(s string) (lo, hi uint64, err error) {
	a, b, ok := strings.Cut(s, "-")
	if !ok {
		return 0, 0, num.ErrInvalid
	}
	if lo, err = num.Parse(a, ""); err != nil {
		return 0, 0, err
	}
	if hi, err = num.Parse(b, ""); err != nil {
		return 0, 0, err
	}
	// the count hi-lo+1 must fit in 64 bits
	if hi < lo && lo-hi != 1 || lo == 0 && hi == unlimited {
		return 0, 0, num.ErrInvalid
	}
	return lo, hi, nil
}

// shuffler writes the permutation.
type shuffler struct {
	inv *applet.Invocation
	o   *options
	src *source
	// buf holds the output until it grows past a size, so that a random
	// source that ends early writes nothing, as in the reference.
	buf bytes.Buffer
	out io.Writer
	cl  io.Closer
}

// run reads the input and writes the permutation.
func (s *shuffler) run(ctx context.Context, files []string) applet.Result {
	inv, o := s.inv, s.o
	var lines [][]byte
	var n uint64
	switch {
	case o.count == 0:
		// The input stays closed, so that a missing file is no error.
	case o.rangeSet:
		n = o.hi - o.lo + 1
	case o.echo:
		for _, f := range files {
			lines = append(lines, []byte(f))
		}
		n = uint64(len(lines))
	default:
		name := "-"
		if len(files) == 1 {
			name = files[0]
		}
		var r io.Reader = inv.Stdin
		sample := o.count != unlimited && !o.repeat
		// size is the size of a regular file, to read it in one piece
		size := int64(-1)
		if name != "-" {
			f, err := inv.Open(name)
			if err != nil {
				inv.Error(err)
				return applet.Exit(1)
			}
			defer f.Close()
			fi, err := f.Stat()
			if err == nil && fi.IsDir() {
				inv.Errorf("read error: %s", applet.ErrorText(syscall.EISDIR))
				return applet.Exit(1)
			}
			if err == nil && fi.Mode().IsRegular() {
				size = fi.Size()
			}
			r = f
		} else if f, ok := r.(fs.File); ok {
			if fi, err := f.Stat(); err == nil && fi.Mode().IsRegular() {
				size = fi.Size()
			}
		}
		if size >= 0 && size <= reservoirSize {
			sample = false
		}
		var err error
		if sample {
			lines, err = s.reservoir(ctx, r)
		} else {
			lines, err = s.readAll(ctx, r, size)
		}
		if err != nil {
			return s.fail(ctx, err)
		}
		n = uint64(len(lines))
	}
	if o.output != "" {
		f, err := inv.OpenFile(o.output, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o666)
		if err != nil {
			inv.Error(err)
			return applet.Exit(1)
		}
		s.out, s.cl = f, f
	} else {
		s.out = inv.Stdout
	}
	write := func(i uint64) error {
		if o.rangeSet {
			s.buf.Write(strconv.AppendUint(nil, o.lo+i, 10))
		} else {
			s.buf.Write(lines[i])
		}
		s.buf.WriteByte(o.eol)
		if s.buf.Len() >= 1<<20 {
			_, err := s.buf.WriteTo(s.out)
			return err
		}
		return nil
	}
	var err error
	switch {
	case o.repeat && n == 0 && o.count > 0:
		inv.Errorf("no lines to repeat")
		return applet.Exit(1)
	case o.repeat:
		for k := uint64(0); k < o.count && err == nil; k++ {
			if err = ctx.Err(); err != nil {
				break
			}
			var i uint64
			if i, err = s.src.below(n - 1); err == nil {
				err = write(i)
			}
		}
	default:
		p := newPerm(s.src, n, min(o.count, n))
		for k := uint64(0); k < min(o.count, n) && err == nil; k++ {
			if err = ctx.Err(); err != nil {
				break
			}
			var i uint64
			if i, err = p.next(); err == nil {
				err = write(i)
			}
		}
	}
	if err == nil {
		_, err = s.buf.WriteTo(s.out)
	}
	if s.cl != nil {
		if cerr := s.cl.Close(); err == nil && cerr != nil {
			err = cerr
		}
	}
	if err != nil {
		return s.fail(ctx, err)
	}
	return applet.Exit(0)
}

// fail reports err and returns the result.
func (s *shuffler) fail(ctx context.Context, err error) applet.Result {
	inv := s.inv
	var pe *fs.PathError
	switch {
	case ctx.Err() != nil:
		s.buf.WriteTo(s.out)
		return applet.Canceled(ctx)
	case errors.Is(err, errEOF):
		inv.Errorf("%s: end of file", inv.Quote(s.o.random))
	case errors.As(err, &pe) && pe.Op == "read":
		inv.Errorf("read error: %s", applet.ErrorText(pe.Err))
	case errors.As(err, &pe) && pe.Op == "random":
		inv.Errorf("%s: %s", inv.QuoteFile(s.o.random), applet.ErrorText(pe.Err))
	case s.cl != nil:
		inv.Errorf("%s: %s", inv.QuoteFile(s.o.output), applet.ErrorText(err))
	default:
		return inv.WriteError(err)
	}
	return applet.Exit(1)
}

// readAll reads every line of r. It reads all of r into one buffer, which
// starts at size and a byte more when size is known, and each line is a
// part of that buffer.
func (s *shuffler) readAll(ctx context.Context, r io.Reader, size int64) ([][]byte, error) {
	data := make([]byte, 0, max(size+1, 64*1024))
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if len(data) == cap(data) {
			data = slices.Grow(data, len(data))
		}
		m, err := r.Read(data[len(data):cap(data)])
		data = data[:len(data)+m]
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, &fs.PathError{Op: "read", Err: err}
		}
	}
	lines := make([][]byte, 0, bytes.Count(data, []byte{s.o.eol})+1)
	for len(data) > 0 {
		i := bytes.IndexByte(data, s.o.eol)
		if i < 0 {
			lines = append(lines, data)
			break
		}
		lines = append(lines, data[:i:i])
		data = data[i+1:]
	}
	return lines, nil
}

// reservoir keeps a random sample of count lines of r, as it reads them.
// Once the sample is full, the reference draws a number before it reads
// each further line, and one more at the end, and so does shuf.
func (s *shuffler) reservoir(ctx context.Context, r io.Reader) ([][]byte, error) {
	br := bufio.NewReaderSize(r, 64*1024)
	k := s.o.count
	var lines [][]byte
	var i uint64
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		var j uint64
		if uint64(len(lines)) == k {
			var err error
			if j, err = s.src.below(i); err != nil {
				return nil, err
			}
		}
		line, err := br.ReadBytes(s.o.eol)
		if len(line) > 0 {
			line = bytes.TrimSuffix(line, []byte{s.o.eol})
			switch {
			case uint64(len(lines)) < k:
				lines = append(lines, line)
			case j < k:
				lines[j] = line
			}
			i++
		}
		if err == io.EOF {
			return lines, nil
		}
		if err != nil {
			return nil, &fs.PathError{Op: "read", Err: err}
		}
	}
}
