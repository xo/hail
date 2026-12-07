//go:build unix && !wasip2

package applet

import (
	"io/fs"
	"syscall"

	"github.com/xo/hail/internal/sigdie"
)

// processUmask reads the umask of the process. syscall.Umask reads the
// umask only by setting it, so processUmask sets it back at once. It runs
// once, at the start of a whole process, which D7 allows.
func processUmask() fs.FileMode {
	m := syscall.Umask(0)
	syscall.Umask(m)
	return fs.FileMode(m)
}

// pipeIgnored reports whether the process started with SIGPIPE ignored.
// A build with Go cannot tell, and says false (W79).
func pipeIgnored() bool {
	return sigdie.Ignored(syscall.SIGPIPE)
}
