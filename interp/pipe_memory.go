//go:build wasip1 || js || wasip2

package interp

import "io"

// newPipe returns the two ends of a pipe between two stages of a pipeline.
// WebAssembly has no os.Pipe and no child, so the pipe is in memory.
func newPipe() (r, w *openFile, err error) {
	pr, pw := io.Pipe()
	return newOpenFile(pr, nil, nil, pr), newOpenFile(nil, pw, nil, pw), nil
}
