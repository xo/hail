// Package unix is a stub of golang.org/x/sys/unix, for the tests of
// appletvet.
package unix

// ENOENT is the error of a missing file.
const ENOENT = 2

// Getpagesize returns the size of a page.
func Getpagesize() int {
	return 4096
}

// Chroot changes the root of the process.
func Chroot(path string) error {
	return nil
}

// Kill sends a signal.
func Kill(pid, sig int) error {
	return nil
}
