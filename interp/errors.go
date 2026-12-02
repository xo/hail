package interp

// This file follows src/results.rs and src/error.rs of brush-core: how a
// command changes the flow of a script, and how the shell reports an error.

import (
	"errors"
	"fmt"
	"io/fs"
	"strconv"
	"strings"
	"syscall"
)

// The flow of a script changes through error values. A function of the
// executor returns one of the types below, and each one rises through the
// callers until the construct that it ends: a loop for break and continue,
// a function or a sourced file for return, and a subshell or the shell for
// exit. A subshell turns an exit into its status, so exit in a subshell
// never ends the shell (D6). No panic crosses a goroutine.

// exitError ends the shell, or the subshell that runs it, with a status.
// The builtin exit returns it, and so does a fatal error, such as a bad
// substitution in a shell that is not interactive.
type exitError struct {
	status int
}

// Error describes the exit.
func (e *exitError) Error() string {
	return "exit " + strconv.Itoa(e.status)
}

// discardError abandons the complete command that runs, with a status, and
// the shell goes on with the next one. bash does this after some errors,
// such as an assignment to a readonly variable, or exit with too many
// arguments. In a subshell, it ends the subshell.
type discardError struct {
	status int
	// keep is true for a discard that does not end a shell in POSIX mode
	// although a special builtin asked for it, as the error of too many
	// arguments of bash.
	keep bool
	// goOn is true for a discard after which the text of eval or . goes
	// on with its next command outside a subshell, as parse_and_execute
	// of bash does after an error of an expansion, which does not clean
	// up the top level first.
	goOn bool
}

// Error describes the discard.
func (e *discardError) Error() string {
	return "discard " + strconv.Itoa(e.status)
}

// returnError ends the function or the sourced file that runs it.
type returnError struct {
	status int
	// prev is $? as return started. The trap RETURN of a function or a
	// file of . sees it, as in bash.
	prev int
}

// Error describes the return.
func (e *returnError) Error() string {
	return "return " + strconv.Itoa(e.status)
}

// loopError is a break or a continue. n counts the loops that it leaves,
// from 1. status is the status after the loop, for a break that an error
// caused.
type loopError struct {
	n      int
	again  bool
	status int
}

// Error describes the break or the continue.
func (e *loopError) Error() string {
	if e.again {
		return "continue " + strconv.Itoa(e.n)
	}
	return "break " + strconv.Itoa(e.n)
}

// statusOf returns the status that the error err of a subshell gives it.
// It returns false when err is not a change of the flow.
func statusOf(err error) (int, bool) {
	var exit *exitError
	var ret *returnError
	var discard *discardError
	switch {
	case errors.As(err, &exit):
		return exit.status, true
	case errors.As(err, &ret):
		return ret.status, true
	case errors.As(err, &discard):
		return discard.status, true
	}
	return 0, false
}

// prefix returns the start of an error message of the shell, such as
// "bash: line 3: ", or "bash: " in an interactive shell.
func (s *Shell) prefix() string {
	if s.opts.interactive {
		// An interactive bash names neither the file nor the line, and
		// names itself by the last part of the path that started it.
		name := s.name
		if i := strings.LastIndexByte(name, '/'); i >= 0 {
			name = name[i+1:]
		}
		return name + ": "
	}
	return s.errorName() + ": line " + strconv.Itoa(s.line) + ": "
}

// errorName returns the name that an error message of a shell that is not
// interactive starts with, as get_name_for_error of bash does: the file
// of source, or else the file of the innermost frame, which is
// ${BASH_SOURCE[0]}, or else $0.
func (s *Shell) errorName() string {
	if s.source != "" {
		return s.source
	}
	if n := len(s.frames); n > 0 && s.frames[n-1].source != "" {
		return s.frames[n-1].source
	}
	if s.commandString && s.argv0Set {
		// The program of -c names itself by $0, which BASH_ARGV0
		// changes, as in bash.
		return s.argv0
	}
	return s.name
}

// sysErrorf prints an error message of the shell on its descriptor 2, after
// the name of the shell or of the file of source, with no line, as
// sys_error of bash does.
func (s *Shell) sysErrorf(format string, args ...any) {
	name := s.name
	if !s.opts.interactive {
		name = s.errorName()
	}
	_, _ = fmt.Fprintf(s.files.writer(2), name+": "+format+"\n", args...)
}

// prefixNoLine returns the prefix of an error that names no line, as
// sys_error of bash prints it: the name of the shell or of the file of .,
// and ": ".
func (s *Shell) prefixNoLine() string {
	if s.opts.interactive {
		return s.prefix()
	}
	if s.source != "" {
		return s.source + ": "
	}
	return s.name + ": "
}

// errorf prints an error message of the shell on its descriptor 2, after
// the prefix of the shell.
func (s *Shell) errorf(format string, args ...any) {
	_, _ = fmt.Fprintf(s.files.writer(2), s.prefix()+format+"\n", args...)
}

// ErrorText returns the text that the C library gives for the error err, as
// bash prints it, such as "No such file or directory".
func ErrorText(err error) string {
	return errText(err)
}

// errText returns the text that the C library gives for the error err, as
// bash prints it, such as "No such file or directory".
func errText(err error) string {
	var errno syscall.Errno
	switch {
	case errors.As(err, &errno):
		return capitalize(errnoText(errno))
	case errors.Is(err, fs.ErrNotExist):
		return "No such file or directory"
	case errors.Is(err, fs.ErrPermission):
		return "Permission denied"
	case errors.Is(err, fs.ErrExist):
		return "File exists"
	}
	var pe *fs.PathError
	if errors.As(err, &pe) {
		return capitalize(pe.Err.Error())
	}
	return capitalize(err.Error())
}

// capitalize returns s with its first letter in upper case.
func capitalize(s string) string {
	if s == "" || s[0] < 'a' || s[0] > 'z' {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}
