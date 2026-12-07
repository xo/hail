//go:build unix && !wasip2

package proc

import (
	"sync"
	"syscall"
)

// umaskMu keeps two starts with their own umask from changing the umask
// of the process at once.
var umaskMu sync.Mutex

// withUmask runs start with the umask of the process set to mask, and puts
// the old umask back after it. A child takes the umask of the process at
// the fork. Rule 4 of AGENTS.md allows this in a process that holds only
// an applet (D57).
func withUmask(mask uint32, start func()) {
	umaskMu.Lock()
	defer umaskMu.Unlock()
	old := syscall.Umask(int(mask))
	defer syscall.Umask(old)
	start()
}
