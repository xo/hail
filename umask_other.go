//go:build !unix || wasip2

package main

import "io/fs"

// startUmask returns the umask that bash uses by default. A platform that is
// not Unix has no umask to read.
func startUmask() fs.FileMode {
	return 0o022
}
