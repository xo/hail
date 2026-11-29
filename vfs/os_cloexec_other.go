//go:build !unix

package vfs

// openCloexec is 0 where the system has no close-on-exec flag for open.
const openCloexec = 0
