//go:build freebsd || netbsd

package compat

import (
	"errors"

	"golang.org/x/sys/unix"
)

// waitExited returns a channel that is closed when the process pid ends. It
// waits with a kqueue filter EVFILT_PROC for NOTE_EXIT, which does not reap
// the process. So the process stays a zombie and keeps its process ID, and
// with it the ID of its process group, until the caller reaps it. It returns
// nil when the kqueue fails, and the case then ends when its output ends,
// or at its time limit.
func waitExited(pid int) <-chan struct{} {
	kq, err := unix.Kqueue()
	if err != nil {
		return nil
	}
	var ev unix.Kevent_t
	unix.SetKevent(&ev, pid, unix.EVFILT_PROC, unix.EV_ADD|unix.EV_ONESHOT)
	ev.Fflags = unix.NOTE_EXIT
	done := make(chan struct{})
	if _, err := unix.Kevent(kq, []unix.Kevent_t{ev}, nil, nil); err != nil {
		_ = unix.Close(kq)
		// A process that ended already cannot get the filter.
		if errors.Is(err, unix.ESRCH) {
			close(done)
			return done
		}
		return nil
	}
	go func() {
		defer close(done)
		defer unix.Close(kq)
		events := make([]unix.Kevent_t, 1)
		for {
			n, err := unix.Kevent(kq, nil, events, nil)
			if n > 0 || (err != nil && !errors.Is(err, unix.EINTR)) {
				return
			}
		}
	}()
	return done
}

// killSession kills the process group sid, which the case leads. This
// system gives no list of the processes of a session through /proc, so a
// job that moved to a process group of its own is not killed.
func killSession(sid int) {
	_ = unix.Kill(-sid, unix.SIGKILL)
}
