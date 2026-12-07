//go:build !(linux || (!tinygo && unix)) || wasip2

package proc

import (
	"errors"
	"fmt"
)

// CanExec reports whether this build can replace the process with a
// program, as execve(2) does. Windows and the WebAssembly builds cannot.
const CanExec = false

// GroupLeader reports false, as the platform has no process groups that a
// wrapper can leave.
func GroupLeader() bool {
	return false
}

// Exec fails, because the platform has no execve.
func Exec(path string, argv []string, attr *Attr) error {
	return fmt.Errorf("executing %s: %w", path, errors.ErrUnsupported)
}
