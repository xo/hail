//go:build unix && !linux && !tinygo

package proc

import (
	"os/signal"
	"syscall"

	"golang.org/x/sys/unix"
)

// setForeground ignores SIGTTOU for the call, as golang.org/x/sys/unix
// cannot block a signal on one thread here. It holds syscall.ForkLock for
// reading, so that no child starts while SIGTTOU is ignored and keeps it
// ignored.
func setForeground(fd, pgid int) error {
	syscall.ForkLock.RLock()
	defer syscall.ForkLock.RUnlock()
	signal.Ignore(syscall.SIGTTOU)
	defer signal.Reset(syscall.SIGTTOU)
	return unix.IoctlSetPointerInt(fd, unix.TIOCSPGRP, pgid)
}
