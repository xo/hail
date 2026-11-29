//go:build linux

package compat

import (
	"io"
	"os"
	"os/exec"
	"syscall"
)

// bashTerminal is true where a test of bash runs with a terminal
// (attachTerminal).
const bashTerminal = true

// attachTerminal gives the session of cmd a new pseudo-terminal as its
// controlling terminal and its input, as a run of make check in a terminal
// has. The output of cmd stays where it is. What the test writes to the
// terminal is read and dropped, and nothing is typed. Call the function
// that attachTerminal returns when the test ended, to close the terminal.
func attachTerminal(cmd *exec.Cmd) (func(), error) {
	leader, follower, err := openPty()
	if err != nil {
		return nil, err
	}
	cmd.Stdin = follower
	cmd.SysProcAttr = &syscall.SysProcAttr{Setctty: true, Ctty: 0}
	// The leader is in non-blocking mode, so Close ends the read.
	f := os.NewFile(uintptr(leader), "/dev/ptmx")
	go func() {
		_, _ = io.Copy(io.Discard, f)
	}()
	return func() {
		follower.Close()
		f.Close()
	}, nil
}
