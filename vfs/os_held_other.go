//go:build !unix || wasip2

package vfs

// HoldDir does nothing. Only Unix has a working directory that the process
// cannot enter again.
func HoldDir() {}

// fromHeldDir reports false.
func fromHeldDir(string) (string, bool) {
	return "", false
}
