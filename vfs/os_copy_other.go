//go:build !linux || wasip2

package vfs

// This file holds copyRange on the systems without copy_file_range(2). It
// is part of the os backend. See os.go.

// copyRange copies nothing: copyFallback sends the caller to its reads and
// writes.
func copyRange(_, _, _ int) (int, error) { return 0, errNoCopyRange }

// errNoCopyRange is the error of copyRange here.
var errNoCopyRange = unsupported("copy_file_range", "")

// copyFallback reports true: the caller copies with reads and writes.
func copyFallback(error) bool { return true }

// copyErrorOp returns "read". copyRange never fails after a start here.
func copyErrorOp(error) string { return "read" }
