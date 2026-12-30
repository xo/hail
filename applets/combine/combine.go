// Package combine is the applet combine, which follows combine of moreutils
// (D47, D51). It joins the sets of the lines of two files.
package combine

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"strings"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/moreutils"
)

// Combine is the applet combine.
var Combine = &applet.Command{Name: "combine", Run: run}

const (
	statusUsage = 255
	// statusFile is the status when a file cannot be read.
	statusFile = 2
)

// run runs combine.
func run(ctx context.Context, inv *applet.Invocation) applet.Result {
	if res, ok := moreutils.Help(inv, applet.Spec{
		Usage: "write the lines of FILE1 that are in FILE2 (and) or not in FILE2 (not), " +
			"the lines of both files (or), or those that only one of them has (xor)",
		Operands: "FILE1 and|not|or|xor FILE2",
	}); ok {
		return res
	}
	args := inv.Args[1:]
	// The program has a second name, "_", for which the last argument is
	// "_" too, as in _ FILE1 and FILE2 _.
	if len(args) == 4 && args[3] == "_" {
		args = args[:3]
	}
	if len(args) != 3 {
		fmt.Fprintln(inv.Stderr, "Usage: combine file1 OP file2")
		return applet.Exit(statusUsage)
	}
	c := &combiner{ctx: ctx, inv: inv, out: bufio.NewWriterSize(inv.Stdout, 64*1024)}
	name1, op, name2 := args[0], strings.ToLower(args[1]), args[2]
	var err error
	switch op {
	case "and", "not":
		var in2 lineSet
		if in2, err = c.read(name2); err == nil {
			err = c.each(name1, func(line string) error {
				if in2.has(line) == (op == "and") {
					return c.write(line)
				}
				return nil
			})
		}
	case "or":
		if err = c.each(name1, c.write); err == nil {
			err = c.each(name2, c.write)
		}
	case "xor":
		err = c.xor(name1, name2)
	default:
		fmt.Fprintf(inv.Stderr, "unknown operation, %s\n", moreutils.Shown(inv, 2, args[1]))
		return applet.Exit(statusUsage)
	}
	if ferr := c.out.Flush(); err == nil && ferr != nil {
		err = &writeError{ferr}
	}
	switch e := err.(type) {
	case nil:
		return applet.Exit(0)
	case *writeError:
		return inv.WriteError(e.err)
	}
	if ctx.Err() != nil {
		return applet.Canceled(ctx)
	}
	fmt.Fprintln(inv.Stderr, err)
	return applet.Exit(statusFile)
}

// writeError is the error of a write to the standard output.
type writeError struct{ err error }

// Error satisfies the interface error.
func (e *writeError) Error() string { return e.err.Error() }

// Unwrap returns the error of the system.
func (e *writeError) Unwrap() error { return e.err }

// combiner is one run of combine.
type combiner struct {
	ctx context.Context
	inv *applet.Invocation
	out *bufio.Writer
}

// lineSet is a set of lines without their newlines.
type lineSet map[string]struct{}

// has reports whether the set holds line.
func (s lineSet) has(line string) bool {
	_, ok := s[line]
	return ok
}

// write writes line with a newline.
func (c *combiner) write(line string) error {
	_, _ = c.out.WriteString(line)
	if err := c.out.WriteByte('\n'); err != nil {
		return &writeError{err}
	}
	return nil
}

// read returns the set of the lines of the file name.
func (c *combiner) read(name string) (lineSet, error) {
	set := make(lineSet)
	return set, c.each(name, func(line string) error {
		set[line] = struct{}{}
		return nil
	})
}

// xor writes the lines of name1 that name2 does not have, and then those of
// name2 that name1 does not have. It reads name2 first, and keeps its lines,
// because a pipe gives them only once.
func (c *combiner) xor(name1, name2 string) error {
	in2, in1 := make(lineSet), make(lineSet)
	var lines2 []string
	if err := c.each(name2, func(line string) error {
		in2[line] = struct{}{}
		lines2 = append(lines2, line)
		return nil
	}); err != nil {
		return err
	}
	if err := c.each(name1, func(line string) error {
		in1[line] = struct{}{}
		if in2.has(line) {
			return nil
		}
		return c.write(line)
	}); err != nil {
		return err
	}
	for _, line := range lines2 {
		if in1.has(line) {
			continue
		}
		if err := c.write(line); err != nil {
			return err
		}
	}
	return nil
}

// each calls f for each line of the file name, or of the standard input for
// "-".
func (c *combiner) each(name string, f func(line string) error) error {
	r := c.inv.Stdin
	if name != "-" {
		file, err := c.inv.Open(name)
		if err != nil {
			return c.fail(name, err)
		}
		defer file.Close()
		r = file
	}
	br := bufio.NewReaderSize(r, 64*1024)
	for {
		if err := c.ctx.Err(); err != nil {
			return err
		}
		line, err := br.ReadString('\n')
		if err != nil && err != io.EOF {
			return c.fail(name, err)
		}
		if line != "" {
			if ferr := f(strings.TrimSuffix(line, "\n")); ferr != nil {
				return ferr
			}
		}
		if err == io.EOF {
			return nil
		}
	}
}

// fail returns the error of the file name with the text of the message.
func (c *combiner) fail(name string, err error) error {
	return fmt.Errorf("%s: %s", moreutils.Shown(c.inv, 2, name), applet.ErrorText(err))
}
