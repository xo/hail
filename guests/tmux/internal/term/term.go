// Package term reads and sets the modes of the terminal that the user looks
// at. Package pty makes the terminals of panes.
package term

import (
	"fmt"
	"os"
)

// control calls fn with the descriptor of f. The method Fd would change the
// mode of f to blocking, and other processes share that mode.
func control(f *os.File, fn func(fd uintptr) error) error {
	raw, err := f.SyscallConn()
	if err != nil {
		return fmt.Errorf("reading the descriptor of %s: %w", f.Name(), err)
	}
	var ferr error
	if err := raw.Control(func(fd uintptr) { ferr = fn(fd) }); err != nil {
		return fmt.Errorf("using the descriptor of %s: %w", f.Name(), os.ErrClosed)
	}
	return ferr
}

// Size is the size of a terminal. XPixel and YPixel are the size of the whole
// terminal in pixels, or 0.
type Size struct{ Cols, Rows, XPixel, YPixel int }
