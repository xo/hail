// Package pty runs a program in a pseudo-terminal, on Unix and on Windows. It
// knows nothing of tmux.
package pty

import "fmt"

// Size is the size of a terminal. The size in pixels can be 0.
type Size struct {
	Cols, Rows     uint16
	XPixel, YPixel uint16
}

// Command is a program to run.
type Command struct {
	// Path is the program. Start does not search PATH for it.
	Path string
	// Args are the arguments, and the first one is the name that the program
	// gets. A login shell has a name that starts with a hyphen.
	Args []string
	// Dir is the directory of the program. It is the directory of this
	// process when it is empty.
	Dir string
	// Env is the whole environment, as NAME=VALUE. The program gets nothing
	// of the environment of this process.
	Env []string
	// Size is the size of the terminal when the program starts.
	Size Size
	// Characters are the control characters of the terminal, in the order of
	// Unix. When there are none, the terminal keeps those that the system
	// gave. Windows has none.
	Characters []byte
	// Erase is the character that erases one character, which is VERASE of
	// Unix. When it is 0, the terminal keeps the one that the system gave.
	Erase byte
}

// Status is how a program ended.
type Status struct {
	// Code is the exit status, or 0 when a signal ended the program.
	Code uint32
	// Signal is the number of the signal that ended the program, or 0.
	Signal int
}

// Success reports whether the program ended with the status 0.
func (s Status) Success() bool { return s == Status{} }

// String returns the status as text.
func (s Status) String() string {
	if s.Signal != 0 {
		return fmt.Sprintf("signal %d", s.Signal)
	}
	return fmt.Sprintf("exit status %d", s.Code)
}
