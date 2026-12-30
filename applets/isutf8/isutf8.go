// Package isutf8 is the applet isutf8, which follows isutf8 of moreutils
// (D47, D51). It says whether files are valid UTF-8, and where they are not.
package isutf8

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"strings"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/moreutils"
	"github.com/xo/ox"
)

// Isutf8 is the applet isutf8.
var Isutf8 = &applet.Command{Name: "isutf8", Run: run}

// stdinName is the name of the standard input in a message.
const stdinName = "(standard input)"

// options are the options of the command line.
type options struct {
	quiet, list, invert, verbose bool
}

// run runs isutf8.
func run(ctx context.Context, inv *applet.Invocation) applet.Result {
	var o options
	names, res, ok := inv.Parse(applet.Spec{
		Usage:    "check that files are valid UTF-8, and show the first place where one is not",
		Operands: "[FILE]...",
		Flags: ox.Flags().
			Bool("quiet", "write nothing, and give only the status", ox.Short("q"), ox.Bind(&o.quiet)).
			Bool("list", "write only the names of the files that are not valid", ox.Short("l"), ox.Bind(&o.list)).
			Bool("invert", "write only the names of the files that are valid", ox.Short("i"), ox.Bind(&o.invert)).
			Bool("verbose", "show the bytes around the place", ox.Short("v"), ox.Bind(&o.verbose)),
		HelpShort: "h",
	})
	if !ok {
		return res
	}
	out := bufio.NewWriter(inv.Stdout)
	status := 0
	check := func(name string, r io.Reader, regular bool) error {
		f, err := scan(ctx, r, regular)
		if err != nil {
			return err
		}
		if f != nil {
			status = 1
		}
		// isutf8 counts the characters of a line from 1 in a regular file,
		// and from 0 in a stream.
		if f != nil && regular {
			f.column++
		}
		o.report(out, inv, name, f)
		return nil
	}
	if len(names) == 0 {
		if err := check(stdinName, inv.Stdin, false); err != nil && ctx.Err() == nil {
			fmt.Fprintf(inv.Stderr, "read: %s\n", applet.ErrorText(err))
			status = 1
		}
	}
	for _, name := range names {
		if ctx.Err() != nil {
			break
		}
		step, err := checkFile(inv, name, check)
		if err != nil && ctx.Err() == nil {
			fmt.Fprintf(inv.Stderr, "%s: %s\n", step, applet.ErrorText(err))
			status = 1
		}
	}
	if ctx.Err() != nil {
		return applet.Canceled(ctx)
	}
	if err := out.Flush(); err != nil {
		return inv.WriteError(err)
	}
	return applet.Exit(status)
}

// checkFile checks the file name. The error comes from step.
func checkFile(inv *applet.Invocation, name string, check func(name string, r io.Reader, regular bool) error) (step string, err error) {
	f, err := inv.Open(name)
	if err != nil {
		return "open", err
	}
	defer f.Close()
	fi, err := f.Stat()
	return "read: " + moreutils.Shown(inv, 2, name), check(name, f, err == nil && fi.Mode().IsRegular())
}

// report writes what the options ask for the file name, whose first fault is
// f, or nil.
func (o *options) report(out *bufio.Writer, inv *applet.Invocation, name string, f *fault) {
	// Flush gives the error of a write.
	show := func() { _, _ = out.WriteString(moreutils.Shown(inv, 1, name)) }
	switch {
	case o.quiet:
	case o.invert:
		// The standard input has no name to list.
		if f == nil && name != stdinName {
			show()
			_ = out.WriteByte('\n')
		}
	case f == nil:
	case o.list:
		show()
		_ = out.WriteByte('\n')
	default:
		show()
		_, _ = fmt.Fprintf(out, ": line %d, char %d, byte %d: %s\n", f.line, f.column, f.offset, f.text)
		if o.verbose {
			f.dump(out)
		}
	}
}

// dump writes the bytes around the fault in hexadecimal and as text, and
// marks those of the fault.
func (f *fault) dump(out *bufio.Writer) {
	var hex, marks []string
	var text, under strings.Builder
	for i, c := range f.around {
		hex = append(hex, fmt.Sprintf("%02X", c))
		if c < ' ' || c >= 0x7f {
			c = '.'
		}
		text.WriteByte(c)
		if i >= f.at && i < f.at+f.length {
			marks = append(marks, "^^")
			under.WriteByte('^')
		} else {
			marks = append(marks, "  ")
			under.WriteByte(' ')
		}
	}
	// A mark also fills the space between two bytes that have one.
	line := strings.Join(marks, " ")
	line = strings.ReplaceAll(line, "^ ^", "^^^")
	_, _ = fmt.Fprintf(out, "%-48s | %s\n%-48s | %s\n\n", strings.Join(hex, " "), text.String(), line, strings.TrimRight(under.String(), " "))
}
