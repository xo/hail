package main

import (
	"errors"
	"io/fs"
	"syscall"

	"golang.org/x/sys/windows"
)

// badName reports whether err says that Windows refuses the name of a
// file of the tree of a case, such as a name with a newline or a "?", or
// a name of a device such as "nul", which Go refuses as an invalid
// argument. Such a case cannot run there, and counts as skipped.
func badName(err error) bool {
	return errors.Is(err, windows.ERROR_INVALID_NAME) || errors.Is(err, syscall.EINVAL) || errors.Is(err, fs.ErrInvalid)
}
