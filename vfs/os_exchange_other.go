//go:build (!linux && !darwin) || wasip2

package vfs

import (
	"errors"
	"os"
)

// Exchange fails: only Linux and macOS swap two files in one step.
func (f *osFS) Exchange(name1, name2 string) error {
	return &os.LinkError{Op: "exchange", Old: name1, New: name2, Err: errors.ErrUnsupported}
}
