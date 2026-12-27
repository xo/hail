//go:build tinygo && linux && !wasip2

// TinyGo cannot start a child for a shell through os/exec, so a build by
// TinyGo on Linux starts a child with raw system calls (D24, W22).

package proc

import (
	"fmt"
	"syscall"
)

// sysProcess is empty, because the spawner keeps nothing but the process ID.
type sysProcess struct{}

// start starts the child with raw system calls.
func start(path string, argv []string, attr *Attr) (*Process, error) {
	return spawn(path, argv, attr)
}

// needsIgnore reports false: the spawner itself makes the child ignore the
// signals of attr.Ignore.
func needsIgnore(*Attr) bool {
	return false
}

// nextChange takes the next change of the child with wait4, and tells a stop
// and a continue apart from an end. Without wait, it returns false when the
// child has no change.
func (p *Process) nextChange(wait bool) (Status, bool, error) {
	options := syscall.WUNTRACED | syscall.WCONTINUED
	if !wait {
		options |= syscall.WNOHANG
	}
	pid, ws, err := wait4(p.Pid, options)
	switch {
	case err != nil:
		return Status{}, false, fmt.Errorf("waiting for process %d: %w", p.Pid, err)
	case pid == 0:
		return Status{}, false, nil
	}
	return waitStatus(ws), true, nil
}
