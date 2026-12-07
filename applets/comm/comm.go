// Package comm is the applet comm, which follows comm of GNU coreutils
// (D47, D51). It compares two sorted files line by line, and writes the
// lines only in the first file, the lines only in the second file and the
// lines in both, in three columns.
//
// comm compares lines byte by byte, as in the C locale, in every locale.
package comm

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"io"
	"io/fs"
	"strconv"
	"syscall"

	"github.com/xo/hail/applet"
	"github.com/xo/ox"
)

// Comm is the applet comm.
var Comm = &applet.Command{Name: "comm", Run: run}

// The ways to check the order of the input.
const (
	// checkDefault checks the order once a line is not in both files.
	checkDefault = iota
	checkOn
	checkOff
)

// options are the options of comm.
type options struct {
	hide     [3]bool
	check    int
	delim    string
	delimSet bool
	total    bool
	eol      byte
}

// run runs comm.
func run(ctx context.Context, inv *applet.Invocation) applet.Result {
	o := options{delim: "\t", eol: '\n'}
	files, res, ok := inv.Parse(applet.Spec{
		Usage:    "compare the sorted files FILE1 and FILE2 line by line",
		Operands: "FILE1 FILE2",
		LongOptions: []string{"check-order", "nocheck-order", "output-delimiter", "total",
			"zero-terminated", "help", "version"},
		Flags: ox.Flags().
			Bool("1", "hide the lines only in FILE1", ox.Short("1"), ox.ShortOnly(), ox.Bind(&o.hide[0])).
			Bool("2", "hide the lines only in FILE2", ox.Short("2"), ox.ShortOnly(), ox.Bind(&o.hide[1])).
			Bool("3", "hide the lines in both files", ox.Short("3"), ox.ShortOnly(), ox.Bind(&o.hide[2])).
			Hook("check-order", "check that the input is sorted, and stop at the first line out of order",
				func(*ox.Context) { o.check = checkOn }).
			Hook("nocheck-order", "do not check that the input is sorted",
				func(*ox.Context) { o.check = checkOff }).
			Var("output-delimiter", "put STR between the columns", ox.HookT,
				ox.Default(func(_ *ox.Context, s string) error {
					if s == "" {
						s = "\x00"
					}
					if o.delimSet && s != o.delim {
						inv.Errorf("multiple output delimiters specified")
						return &applet.Stop{Status: 1}
					}
					o.delim, o.delimSet = s, true
					return nil
				}), ox.Spec("STR")).
			Bool("total", "write a summary of the counts", ox.Bind(&o.total)).
			Hook("zero-terminated", "end lines with NUL, not newline",
				func(*ox.Context) { o.eol = 0 }, ox.Short("z")),
	})
	if !ok {
		return res
	}
	switch len(files) {
	case 0:
		inv.Usage(1, "missing operand")
		return applet.Exit(1)
	case 1:
		inv.Usage(1, "missing operand after %s", inv.Quote(files[0]))
		return applet.Exit(1)
	case 2:
	default:
		inv.Usage(1, "extra operand %s", inv.Quote(files[2]))
		return applet.Exit(1)
	}
	c := &comparer{inv: inv, o: &o, out: bufio.NewWriterSize(inv.Stdout, 64*1024)}
	for i, name := range files {
		in, err := c.open(name)
		if err != nil {
			inv.Error(err)
			return applet.Exit(1)
		}
		in.n = i + 1
		c.in[i] = in
	}
	defer c.close()
	return c.run(ctx)
}

// input is one of the two files.
type input struct {
	name   string
	n      int
	r      *bufio.Reader
	closer io.Closer
	// cur is the line at hand, and prev is the line before it.
	cur, prev []byte
	has, had  bool
	warned    bool
}

// comparer compares the two files.
type comparer struct {
	inv      *applet.Invocation
	o        *options
	out      *bufio.Writer
	in       [2]*input
	unpaired bool
	disorder bool
	counts   [3]uint64
}

// errDisorder ends comm at a line out of order, under --check-order.
var errDisorder = errors.New("disorder")

// open opens the file name, or the standard input for "-".
func (c *comparer) open(name string) (*input, error) {
	in := &input{name: name}
	if name == "-" {
		in.r = bufio.NewReaderSize(c.inv.Stdin, 64*1024)
		return in, nil
	}
	f, err := c.inv.Open(name)
	if err != nil {
		return nil, err
	}
	if fi, err := f.Stat(); err == nil && fi.IsDir() {
		f.Close()
		return nil, &fs.PathError{Op: "read", Path: name, Err: syscall.EISDIR}
	}
	in.r, in.closer = bufio.NewReaderSize(f, 64*1024), f
	return in, nil
}

// close closes the files.
func (c *comparer) close() {
	for _, in := range c.in {
		if in != nil && in.closer != nil {
			in.closer.Close()
		}
	}
}

// next reads the next line of in, and checks its order. At the end of a
// file, the reference checks the order of the last two lines, and so does
// comm.
func (c *comparer) next(in *input) error {
	line, err := in.r.ReadBytes(c.o.eol)
	if err != nil && err != io.EOF {
		return &fs.PathError{Op: "read", Path: in.name, Err: err}
	}
	line = bytes.TrimSuffix(line, []byte{c.o.eol})
	got := err == nil || len(line) > 0
	if c.o.check == checkOn || c.o.check == checkDefault && c.unpaired {
		var bad bool
		switch {
		case got && in.has:
			bad = bytes.Compare(in.cur, line) > 0
		case !got && in.had && in.has:
			bad = bytes.Compare(in.prev, in.cur) > 0
		}
		if bad {
			if !in.warned {
				c.out.Flush()
				c.inv.Errorf("file %d is not in sorted order", in.n)
				in.warned = true
			}
			c.disorder = true
			if c.o.check == checkOn {
				return errDisorder
			}
		}
	}
	in.prev, in.had = in.cur, in.has
	in.cur, in.has = line, got
	return nil
}

// run compares the files and returns the result.
func (c *comparer) run(ctx context.Context) applet.Result {
	inv, o := c.inv, c.o
	fail := func(err error) applet.Result {
		if werr := c.out.Flush(); werr != nil {
			return inv.WriteError(werr)
		}
		if !errors.Is(err, errDisorder) {
			inv.Error(err)
		}
		return applet.Exit(1)
	}
	for _, in := range c.in {
		if err := c.next(in); err != nil {
			return fail(err)
		}
	}
	for c.in[0].has || c.in[1].has {
		if ctx.Err() != nil {
			c.out.Flush()
			return applet.Canceled(ctx)
		}
		var order int
		switch {
		case !c.in[1].has:
			order = -1
		case !c.in[0].has:
			order = 1
		default:
			order = bytes.Compare(c.in[0].cur, c.in[1].cur)
		}
		switch {
		case order < 0:
			c.write(0, c.in[0].cur)
		case order > 0:
			c.write(1, c.in[1].cur)
		default:
			c.write(2, c.in[0].cur)
		}
		if order != 0 {
			c.unpaired = true
		}
		if order <= 0 {
			if err := c.next(c.in[0]); err != nil {
				return fail(err)
			}
		}
		if order >= 0 {
			if err := c.next(c.in[1]); err != nil {
				return fail(err)
			}
		}
	}
	if o.total {
		var buf []byte
		for _, n := range c.counts {
			buf = strconv.AppendUint(buf, n, 10)
			buf = append(buf, o.delim...)
		}
		buf = append(buf, "total"...)
		buf = append(buf, o.eol)
		c.out.Write(buf)
	}
	if err := c.out.Flush(); err != nil {
		return inv.WriteError(err)
	}
	if c.disorder {
		inv.Errorf("input is not in sorted order")
		return applet.Exit(1)
	}
	return applet.Exit(0)
}

// write writes line in the column col, counted from 0, unless the column
// is hidden.
func (c *comparer) write(col int, line []byte) {
	c.counts[col]++
	if c.o.hide[col] {
		return
	}
	for i := range col {
		if !c.o.hide[i] {
			c.out.WriteString(c.o.delim)
		}
	}
	c.out.Write(line)
	c.out.WriteByte(c.o.eol)
}
