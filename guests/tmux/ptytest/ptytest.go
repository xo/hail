// Package ptytest gives the tests of hail the pseudo-terminals of the port of
// tmux, so that a test can run hail in a terminal on Unix, and in a pseudo
// console on Windows. Only tests use it.
package ptytest

import "github.com/xo/hail/guests/tmux/internal/pty"

type (
	// Command is a program to run in a terminal.
	Command = pty.Command
	// Size is the size of a terminal.
	Size = pty.Size
	// Status is how a program ended.
	Status = pty.Status
	// Terminal is a terminal with a program in it.
	Terminal = pty.Terminal
)

// Start opens a terminal and starts c in it. On Unix it is the controlling
// terminal of the program.
func Start(c Command) (*Terminal, error) {
	return pty.Start(c) //nolint:wrapcheck // the error of the port, as it is
}
