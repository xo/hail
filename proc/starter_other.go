//go:build !(linux || (!tinygo && unix)) || wasip2

package proc

// Windows has no umask and no limits of resources that a child takes, and
// the other builds of this file cannot start a child (D24). So no child
// starts through a starter here.

import (
	"os"
	"syscall"
)

// needsStarter reports false: the umask and the limits of attr are left
// out.
func needsStarter(string, []string, *Attr) bool {
	return false
}

// runStarter fails, because this build has no starter.
func runStarter(st starter) {
	failStarter(st.fd, starterUsage, syscall.EINVAL)
}

// failStarter ends the starter with status 127.
func failStarter(int, byte, syscall.Errno) {
	os.Exit(127)
}
