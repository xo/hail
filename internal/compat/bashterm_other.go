//go:build unix && !linux

package compat

import "os/exec"

// bashTerminal is true where a test of bash runs with a terminal. The
// harness opens a pseudo-terminal only on Linux (openPty).
const bashTerminal = false

// attachTerminal does nothing on this system.
func attachTerminal(*exec.Cmd) (func(), error) {
	return func() {}, nil
}
