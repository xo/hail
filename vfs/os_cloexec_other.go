//go:build !unix || wasip2

package vfs

// openCloexec is 0 where the system has no close-on-exec flag for open.
const openCloexec = 0
