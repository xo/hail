//go:build !linux && !freebsd && !netbsd

package compat

import (
	"errors"
	"os/exec"
)

// runPty fails, because this system gives the harness no pseudo-terminal.
func runPty(*exec.Cmd, *Case) (GoldenCase, error) {
	return GoldenCase{}, errors.New("a case that sets pty needs Linux, FreeBSD or NetBSD")
}
