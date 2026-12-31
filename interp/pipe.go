//go:build !wasip1 && !js && !wasip2

package interp

import "github.com/xo/hail/proc"

// newPipe returns the two ends of a pipe between two stages of a pipeline.
// The ends are real descriptors, so that a child gets them as they are.
func newPipe() (r, w *openFile, err error) {
	pr, pw, err := proc.Pipe()
	if err != nil {
		return nil, nil, err
	}
	return fileOf(pr, true, false), fileOf(pw, false, true), nil
}
