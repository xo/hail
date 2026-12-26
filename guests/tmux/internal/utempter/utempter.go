//go:build unix && !wasip2

// Package utempter puts a pane in the list of the users who are logged in
// (D112). It runs the helper program of libutempter, which has the permission
// to write that list, and uses no C library (D97).
package utempter

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"syscall"
)

// helpers are the places where a system keeps the program.
var helpers = []string{
	"/usr/lib/utempter/utempter", "/usr/libexec/utempter/utempter",
	"/usr/lib64/utempter/utempter", "/usr/local/libexec/utempter/utempter",
	"/usr/libexec/ulog-helper",
}

// ErrMissing is the error of a system without the program.
var ErrMissing = errors.New("the system has no utempter")

// Add adds the terminal whose leader is f, with the name host.
func Add(f *os.File, host string) error { return run(f, "add", host) }

// Remove removes the terminal whose leader is f.
func Remove(f *os.File) error { return run(f, "del") }

// run gives the helper the terminal as its standard input and output. It does
// not use exec.Cmd, which calls f.Fd. That turns off the nonblocking mode of
// the terminal, and the reader of the pane needs it.
func run(f *os.File, args ...string) error {
	raw, err := f.SyscallConn()
	if err != nil {
		return fmt.Errorf("reading the descriptor of the terminal: %w", err)
	}
	for _, h := range helpers {
		if _, err := os.Stat(h); err != nil {
			continue
		}
		var pid int
		var serr error
		if err := raw.Control(func(fd uintptr) {
			pid, serr = syscall.ForkExec(h, append([]string{h}, args...), &syscall.ProcAttr{
				Dir: "/", Env: []string{}, Files: []uintptr{fd, fd},
			})
		}); err != nil {
			return fmt.Errorf("using the descriptor of the terminal: %w", os.ErrClosed)
		}
		if serr != nil {
			return fmt.Errorf("starting %s: %w", h, serr)
		}
		p, err := os.FindProcess(pid)
		if err != nil {
			return fmt.Errorf("finding %s: %w", h, err)
		}
		state, err := p.Wait()
		if err != nil {
			return fmt.Errorf("waiting for %s: %w", h, err)
		}
		if !state.Success() {
			return fmt.Errorf("running %s %s: %w", h, args[0], &exec.ExitError{ProcessState: state})
		}
		return nil
	}
	return ErrMissing
}
