package applet

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"syscall"

	"github.com/xo/hail/internal/errtext"
)

// Errorf writes a message to the standard error, after the short name of
// the applet and ": ", with a newline at the end, as error of gnulib writes
// it: "cp: missing file operand".
func (inv *Invocation) Errorf(format string, args ...any) {
	_, _ = fmt.Fprintf(inv.Stderr, "%s: %s\n", inv.ShortName(), fmt.Sprintf(format, args...))
}

// Error writes the error err to the standard error, as the GNU programs
// write the error of a system call. For an error on a file it names the
// file, quoted by [QuoteFile]: "cat: 'x y': No such file or directory".
// Otherwise it writes the text of the error alone.
func (inv *Invocation) Error(err error) {
	var pe *fs.PathError
	if errors.As(err, &pe) {
		inv.Errorf("%s: %s", inv.QuoteFile(pe.Path), errtext.Text(pe.Err))
		return
	}
	inv.Errorf("%s", errtext.Text(err))
}

// ErrorText returns the text that glibc gives for the error err, such as
// "No such file or directory", without a name.
func ErrorText(err error) string {
	var pe *fs.PathError
	if errors.As(err, &pe) {
		return errtext.Text(pe.Err)
	}
	return errtext.Text(err)
}

// usage writes the line that points to --help, and returns the result with
// the status status.
func (inv *Invocation) usage(status int) Result {
	if inv.synopsis != "" {
		_, _ = fmt.Fprintln(inv.Stderr, inv.synopsis)
	}
	if inv.hint != "" {
		_, _ = fmt.Fprintln(inv.Stderr, inv.hint)
		return Exit(status)
	}
	if inv.argp {
		_, _ = fmt.Fprintf(inv.Stderr, "Try '%s --help' or '%s --usage' for more information.\n", inv.Name(), inv.Name())
		return Exit(status)
	}
	_, _ = fmt.Fprintf(inv.Stderr, "Try '%s --help' for more information.\n", inv.Name())
	return Exit(status)
}

// Usage writes a usage error, as the GNU programs write it, and returns the
// result with the status status. The message comes first, if format is not
// "", after the short name, and then a line that points to --help, with the
// name as it is:
//
//	cp: missing file operand
//	Try '/usr/bin/cp --help' for more information.
func (inv *Invocation) Usage(status int, format string, args ...any) Result {
	if format != "" {
		inv.Errorf(format, args...)
	}
	return inv.usage(status)
}

// IsPipe reports whether the error err comes from a write to a pipe that no
// process reads.
func IsPipe(err error) bool {
	return errors.Is(err, syscall.EPIPE)
}

// WriteError returns the result of an applet whose write to the standard
// output failed with the error err. A pipe with no reader ends the applet as
// SIGPIPE ends a GNU program, silently, unless SIGPIPE is ignored (D49).
// Otherwise it writes "NAME: write error: TEXT", as close_stdout of gnulib
// writes it, and returns the status 1.
func (inv *Invocation) WriteError(err error) Result {
	if (IsPipe(err) || inv.lostReader(err)) && !inv.PipeIgnored {
		return Killed(SIGPIPE)
	}
	inv.Errorf("write error: %s", ErrorText(err))
	return Exit(1)
}

// Flusher is a writer that holds what it was given until Flush, such as a
// *bufio.Writer.
type Flusher interface {
	io.Writer
	Flush() error
}
