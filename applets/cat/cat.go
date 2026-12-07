// Package cat is the applet cat, which follows cat of GNU coreutils (D47,
// D51). It is the model of an applet: read the arguments with
// [applet.Invocation.Parse], reach files through the invocation, buffer the
// output, and give the messages and the statuses of the reference.
package cat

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
	"github.com/xo/hail/vfs"
	"github.com/xo/ox"
)

// Cat is the applet cat.
var Cat = &applet.Command{Name: "cat", Run: run}

// options holds what the flags of cat ask for.
type options struct {
	number, nonblank, ends, squeeze, tabs, nonprinting bool
}

// run runs cat.
func run(ctx context.Context, inv *applet.Invocation) applet.Result {
	var o options
	all := func(*ox.Context) { o.nonprinting, o.ends, o.tabs = true, true, true }
	e := func(*ox.Context) { o.nonprinting, o.ends = true, true }
	t := func(*ox.Context) { o.nonprinting, o.tabs = true, true }
	files, res, ok := inv.Parse(applet.Spec{
		Usage:    "concatenate files to the standard output",
		Operands: "[FILE]...",
		LongOptions: []string{"number-nonblank", "number", "squeeze-blank", "show-nonprinting",
			"show-ends", "show-tabs", "show-all", "help", "version"},
		Flags: ox.Flags().
			Hook("show-all", "same as -vET", all, ox.Short("A")).
			Bool("number-nonblank", "number the lines that are not empty, and override -n", ox.Short("b"), ox.Bind(&o.nonblank)).
			Hook("e", "same as -vE", e, ox.Short("e"), ox.ShortOnly()).
			Bool("show-ends", "show $ at the end of each line", ox.Short("E"), ox.Bind(&o.ends)).
			Bool("number", "number every line", ox.Short("n"), ox.Bind(&o.number)).
			Bool("squeeze-blank", "keep one of each run of empty lines", ox.Short("s"), ox.Bind(&o.squeeze)).
			Hook("t", "same as -vT", t, ox.Short("t"), ox.ShortOnly()).
			Bool("show-tabs", "show each tab as ^I", ox.Short("T"), ox.Bind(&o.tabs)).
			Hook("u", "ignored", func(*ox.Context) {}, ox.Short("u"), ox.ShortOnly()).
			Bool("show-nonprinting", "show control characters with ^ and M-, but not tabs and newlines", ox.Short("v"), ox.Bind(&o.nonprinting)),
	})
	if !ok {
		return res
	}
	if o.nonblank {
		o.number = true
	}
	if len(files) == 0 {
		files = []string{"-"}
	}
	out := bufio.NewWriterSize(inv.Stdout, 64*1024)
	c := &catter{inv: inv, o: o, out: out, line: 1, atStart: true}
	status := 0
	for _, name := range files {
		if err := ctx.Err(); err != nil {
			break
		}
		err := c.file(ctx, name)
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
	return applet.Exit(status)
}

// writeError is an error of a write to the standard output, which ends cat.
type writeError struct {
	err error
}

func (e *writeError) Error() string {
	return e.err.Error()
}

// catter copies files to the standard output. The number of the line and
// the run of empty lines go on from one file to the next, as in GNU cat.
type catter struct {
	inv *applet.Invocation
	o   options
	out *bufio.Writer
	// line is the number of the next line.
	line int
	// atStart is true at the start of a line.
	atStart bool
	// empties counts the empty lines in a row before the current one.
	empties int
}

// file copies the file name, or the standard input for "-".
func (c *catter) file(ctx context.Context, name string) error {
	var r io.Reader
	if name == "-" {
		r = c.inv.Stdin
	} else {
		f, err := c.inv.Open(name)
		if err != nil {
			return err
		}
		defer f.Close()
		if fi, err := f.Stat(); err == nil && fi.IsDir() {
			return &fs.PathError{Op: "read", Path: name, Err: syscall.EISDIR}
		}
		r = f
	}
	var err error
	if c.o == (options{}) {
		err = c.fast(ctx, r)
	} else {
		err = c.lines(r)
	}
	var pe *fs.PathError
	if err != nil && !errors.As(err, new(*writeError)) && !errors.As(err, &pe) {
		err = &fs.PathError{Op: "read", Path: name, Err: err}
	}
	return err
}

// fast copies r as it is, inside the kernel when the system can, as GNU
// cat does with copy_file_range(2). Otherwise it calls copy.
func (c *catter) fast(ctx context.Context, r io.Reader) error {
	if err := c.out.Flush(); err != nil {
		return &writeError{err}
	}
	_, handled, err := vfs.CopyFileRange(ctx, c.inv.Stdout, r)
	if !handled {
		return c.copy(r)
	}
	if ce, ok := errors.AsType[*vfs.CopyError](err); ok {
		if ce.Op == "write" {
			return &writeError{ce.Err}
		}
		return ce.Err
	}
	// The other error is that of ctx. The loop of run sees it and stops.
	return nil
}

// copy copies r as it is.
func (c *catter) copy(r io.Reader) error {
	buf := make([]byte, 64*1024)
	for {
		n, err := r.Read(buf)
		if n > 0 {
			if _, werr := c.out.Write(buf[:n]); werr != nil {
				return &writeError{werr}
			}
		}
		switch {
		case err == io.EOF:
			return nil
		case err != nil:
			return err
		}
	}
}

// lines copies r through the flags.
func (c *catter) lines(r io.Reader) error {
	buf := make([]byte, 64*1024)
	for {
		n, err := r.Read(buf)
		if werr := c.chunk(buf[:n]); werr != nil {
			return &writeError{werr}
		}
		switch {
		case err == io.EOF:
			return nil
		case err != nil:
			return err
		}
	}
}

// chunk writes p through the flags. It writes each run of bytes that the
// flags leave as they are with one call, and the other bytes one at a
// time.
func (c *catter) chunk(p []byte) error {
	for len(p) > 0 {
		if !c.atStart {
			if n := c.plain(p); n > 0 {
				if _, err := c.out.Write(p[:n]); err != nil {
					return err
				}
				p = p[n:]
				continue
			}
		}
		if err := c.byte(p[0]); err != nil {
			return err
		}
		p = p[1:]
	}
	return nil
}

// plain returns the length of the run of bytes at the start of p that
// byte would write as they are, inside a line.
func (c *catter) plain(p []byte) int {
	if !c.o.nonprinting && !c.o.tabs {
		if i := bytes.IndexByte(p, '\n'); i >= 0 {
			return i
		}
		return len(p)
	}
	for i, b := range p {
		switch {
		case b == '\n', b == '\t' && c.o.tabs:
			return i
		case c.o.nonprinting && b != '\t' && (b < 32 || b >= 127):
			return i
		}
	}
	return len(p)
}

// byte writes the byte b through the flags.
func (c *catter) byte(b byte) error {
	if c.atStart {
		if b == '\n' {
			c.empties++
			if c.o.squeeze && c.empties > 1 {
				return nil
			}
		} else {
			c.empties = 0
		}
		if c.o.number && !(c.o.nonblank && b == '\n') {
			c.writeNumber()
		}
		c.atStart = false
	}
	if b == '\n' {
		if c.o.ends {
			c.out.WriteByte('$')
		}
		c.atStart = true
		return c.out.WriteByte('\n')
	}
	switch {
	case b == '\t' && c.o.tabs:
		_, err := c.out.WriteString("^I")
		return err
	case b == '\t' || !c.o.nonprinting:
		return c.out.WriteByte(b)
	}
	if b >= 128 {
		c.out.WriteString("M-")
		b -= 128
	}
	switch {
	case b < 32:
		c.out.WriteByte('^')
		return c.out.WriteByte(b + 64)
	case b == 127:
		_, err := c.out.WriteString("^?")
		return err
	}
	return c.out.WriteByte(b)
}

// writeNumber writes the number of the line as GNU cat writes it: right
// aligned in six columns, and a tab.
func (c *catter) writeNumber() {
	s := strconv.Itoa(c.line)
	for i := len(s); i < 6; i++ {
		c.out.WriteByte(' ')
	}
	c.out.WriteString(s)
	c.out.WriteByte('\t')
	c.line++
}
