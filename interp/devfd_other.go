//go:build !freebsd

package interp

// devFdNamesAll reports whether /dev/fd names each descriptor of a process.
// Linux, macOS and NetBSD name each one.
func devFdNamesAll() bool {
	return true
}
