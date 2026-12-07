//go:build !unix || wasip2

package applet

import "io/fs"

// processUmask returns the umask that bash uses by default. A platform that
// is not Unix has no umask to read.
func processUmask() fs.FileMode {
	return 0o022
}

// pipeIgnored reports whether the process started with SIGPIPE ignored.
// This platform has no SIGPIPE to ignore.
func pipeIgnored() bool {
	return false
}
