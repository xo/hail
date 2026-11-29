//go:build linux

package main

import (
	"errors"

	"golang.org/x/sys/unix"
)

// waitExited returns a channel that is closed when the process pid ends. It
// does not reap the process, so that the process keeps its ID, and with it
// the ID of its process group, until the caller reaps it. So no other
// process can take that ID before killGroup runs.
func waitExited(pid int) <-chan struct{} {
	done := make(chan struct{})
	go func() {
		defer close(done)
		var info unix.Siginfo
		for {
			err := unix.Waitid(unix.P_PID, pid, &info, unix.WEXITED|unix.WNOWAIT, nil)
			if !errors.Is(err, unix.EINTR) {
				return
			}
		}
	}()
	return done
}

// killGroup kills the process group pgid, which runOnce made for one run,
// and whose leader it has not reaped.
func killGroup(pgid int) {
	_ = unix.Kill(-pgid, unix.SIGKILL)
}
