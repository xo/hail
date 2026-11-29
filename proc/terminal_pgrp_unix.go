//go:build unix && (linux || !tinygo) && !wasip2

package proc

import (
	"syscall"

	"golang.org/x/sys/unix"
)

// foreground reads the group of the terminal with TIOCGPGRP.
func foreground(fd int) (int, error) {
	return unix.IoctlGetInt(fd, unix.TIOCGPGRP)
}

// getpgrp returns the process group of hail.
func getpgrp() int {
	return syscall.Getpgrp()
}

// setOwnGroup calls setpgid(0, 0).
func setOwnGroup() error {
	return syscall.Setpgid(0, 0)
}
