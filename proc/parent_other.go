//go:build !linux || wasip2

package proc

// starterPath returns the path of the copy of hail that starts a starter or
// a keeper. Only Linux has /proc/self/exe.
func starterPath(path string) string {
	return path
}

// checkParent passes. Without /proc/PID/exe, the check of the name of the
// binary holds alone (D48): a link named after an applet never reads
// starterArg.
func checkParent() error {
	return nil
}
