// Package envsubst is the applet envsubst, which follows envsubst of GNU
// gettext-runtime (D47, D51). It copies the standard input to the standard
// output, and puts the value of a variable of the environment in place of
// each $NAME and ${NAME}.
package envsubst

import (
	"bufio"
	"context"
	"errors"
	"io"

	"github.com/xo/hail/applet"
	"github.com/xo/ox"
)

// Envsubst is the applet envsubst.
var Envsubst = &applet.Command{Name: "envsubst", Run: run}

// run runs envsubst.
func run(ctx context.Context, inv *applet.Invocation) applet.Result {
	var variables bool
	args, res, ok := inv.Parse(applet.Spec{
		Usage:        "put the values of environment variables in place of their references in the standard input",
		Operands:     "[SHELL-FORMAT]",
		HelpShort:    "h",
		VersionShort: "V",
		Flags: ox.Flags().
			Bool("variables", "print the names of the variables in SHELL-FORMAT, one on each line", ox.Short("v"), ox.Bind(&variables)),
	})
	if !ok {
		return res
	}
	// envsubst writes these two errors without the line that points to
	// --help.
	switch {
	case variables && len(args) == 0:
		writeError(inv, "missing arguments")
		return applet.Exit(1)
	case len(args) > 1:
		writeError(inv, "too many arguments")
		return applet.Exit(1)
	}
	out := bufio.NewWriter(inv.Stdout)
	if variables {
		for _, name := range Names(args[0]) {
			out.WriteString(name)
			out.WriteByte('\n')
		}
		if err := out.Flush(); err != nil {
			return inv.WriteError(err)
		}
		return applet.Exit(0)
	}
	var only map[string]bool
	if len(args) == 1 {
		only = make(map[string]bool)
		for _, name := range Names(args[0]) {
			only[name] = true
		}
	}
	err := Substitute(ctx, out, bufio.NewReader(inv.Stdin), func(name string) (string, bool) {
		if only != nil && !only[name] {
			return "", false
		}
		return inv.Env.Get(name), true
	})
	var re *readError
	switch {
	case err == nil:
	case ctx.Err() != nil:
		return applet.Canceled(ctx)
	case errors.As(err, &re):
		writeError(inv, "error while reading \"standard input\": "+applet.ErrorText(re.err))
		return applet.Exit(1)
	default:
		return inv.WriteError(err)
	}
	if err := out.Flush(); err != nil {
		return inv.WriteError(err)
	}
	return applet.Exit(0)
}

// writeError writes the message msg after the name that ran envsubst, as
// gettext writes its errors.
func writeError(inv *applet.Invocation, msg string) {
	_, _ = io.WriteString(inv.Stderr, inv.Name()+": "+msg+"\n")
}

// readError is an error of a read of the input.
type readError struct {
	err error
}

func (e *readError) Error() string {
	return "reading the input: " + e.err.Error()
}

func (e *readError) Unwrap() error {
	return e.err
}

// isNameStart reports whether c can start the name of a variable.
func isNameStart(c byte) bool {
	return c == '_' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
}

// isName reports whether c can be in the name of a variable.
func isName(c byte) bool {
	return isNameStart(c) || c >= '0' && c <= '9'
}

// Names returns the names of the variables that the shell format format
// refers to, in their order, as envsubst --variables prints them. A name
// that is there twice is in the list twice.
func Names(format string) []string {
	var names []string
	for i := 0; i < len(format); i++ {
		if format[i] != '$' {
			continue
		}
		j := i + 1
		brace := j < len(format) && format[j] == '{'
		if brace {
			j++
		}
		if j >= len(format) || !isNameStart(format[j]) {
			continue
		}
		k := j + 1
		for k < len(format) && isName(format[k]) {
			k++
		}
		if brace {
			if k >= len(format) || format[k] != '}' {
				continue
			}
			names = append(names, format[j:k])
			i = k
			continue
		}
		names = append(names, format[j:k])
		i = k - 1
	}
	return names
}

// Substitute copies r to w, and puts the value that lookup gives in place
// of each reference $NAME and ${NAME}. When lookup returns false, the
// reference stays as it is. Other forms of the shell, such as ${NAME:-x},
// stay as they are.
func Substitute(ctx context.Context, w *bufio.Writer, r *bufio.Reader, lookup func(string) (string, bool)) error {
	var name []byte
	for n := 0; ; n++ {
		if n%4096 == 0 {
			if err := ctx.Err(); err != nil {
				return err
			}
		}
		c, err := r.ReadByte()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return &readError{err: err}
		}
		if c != '$' {
			if err := w.WriteByte(c); err != nil {
				return err
			}
			continue
		}
		// A reference: $ then an optional brace, then a name, then the
		// closing brace after an opening one. Each byte that ends a
		// reference goes back to the input, so that a $ there starts the
		// next reference.
		start := []byte{'$'}
		c, err = r.ReadByte()
		brace := err == nil && c == '{'
		if brace {
			start = append(start, '{')
			c, err = r.ReadByte()
		}
		if err != nil || !isNameStart(c) {
			if err == nil {
				_ = r.UnreadByte()
			}
			if _, err := w.Write(start); err != nil {
				return err
			}
			continue
		}
		name = append(name[:0], c)
		for {
			c, err = r.ReadByte()
			if err != nil || !isName(c) {
				break
			}
			name = append(name, c)
		}
		closed := brace && err == nil && c == '}'
		if err == nil && !closed {
			_ = r.UnreadByte()
		}
		if brace && !closed {
			w.Write(start)
			w.Write(name)
			continue
		}
		v, ok := lookup(string(name))
		switch {
		case ok:
			w.WriteString(v)
		case brace:
			w.WriteString("${")
			w.Write(name)
			w.WriteByte('}')
		default:
			w.WriteByte('$')
			w.Write(name)
		}
		if err != nil && err != io.EOF {
			return &readError{err: err}
		}
	}
}
