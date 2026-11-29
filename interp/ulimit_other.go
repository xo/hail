//go:build !unix

package interp

// This file stands in for ulimit_unix.go where the system has no limits
// that hail reads.

import "errors"

// resources returns the size of a pipe alone.
func resources() []resource {
	return []resource{{'p', "pipe size", "512 bytes", 1, -1}}
}

// getLimit fails: this system has no limits that hail reads.
func getLimit(int) (rlimit, error) {
	return rlimit{}, errors.ErrUnsupported
}

// isRoot returns false.
func isRoot() bool {
	return false
}
