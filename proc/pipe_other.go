//go:build !windows

package proc

import "os"

// Pipe returns the two ends of a pipe whose end w a child can get as an output.
func Pipe() (r, w *os.File, err error) { return os.Pipe() }

// OverlappedPipe is Pipe where a pipe has no overlapped ends.
func OverlappedPipe() (r, w *os.File, err error) { return os.Pipe() }
