//go:build !unix || wasip2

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

// pipeBlocks is the size of a pipe that ulimit -p gives, in blocks of 512
// bytes: the value that hail gives where it does not know PIPE_BUF.
const pipeBlocks = 8
