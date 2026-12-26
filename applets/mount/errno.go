//go:build !linux || wasip2

package mount

import "errors"

// errNoMedium and errNotBlock are the errors of a drive without a disc and of
// a source that has to be a block device. No call that hail makes here gives
// them, except on Linux.
var (
	errNoMedium = errors.New("no medium found")
	errNotBlock = errors.New("not a block device")
)
