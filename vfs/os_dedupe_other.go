//go:build !linux || wasip2

package vfs

import (
	"errors"
	"io/fs"
)

// dedupe fails: hail knows no call of the system that compares and shares the
// blocks of two files.
func dedupe(File, File, int64) (bool, error) {
	return false, &fs.PathError{Op: "dedupe", Err: errors.ErrUnsupported}
}

// sharesBlocks fails: hail does not read the blocks of a file here.
func sharesBlocks(File, File) (bool, error) {
	return false, &fs.PathError{Op: "fiemap", Err: errors.ErrUnsupported}
}
