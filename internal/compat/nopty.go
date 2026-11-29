//go:build !linux && !freebsd && !netbsd

package compat

// ptySupported is true where the harness can run a case on a
// pseudo-terminal. The harness opens one on Linux, FreeBSD and NetBSD.
const ptySupported = false
