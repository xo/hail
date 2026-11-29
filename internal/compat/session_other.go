//go:build unix && !linux && !freebsd && !netbsd

package compat

import "golang.org/x/sys/unix"

// waitExited returns nil, because this system has no portable way to wait
// for a process without reaping it. The case then ends when its output ends,
// or at its time limit.
func waitExited(int) <-chan struct{} {
	return nil
}

// killSession kills the process group sid, which the case leads. This
// system gives no list of the processes of a session, so a job that moved to
// a process group of its own is not killed.
func killSession(sid int) {
	_ = unix.Kill(-sid, unix.SIGKILL)
}
