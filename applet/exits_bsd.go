//go:build darwin || freebsd || netbsd || openbsd

package applet

import (
	"errors"
	"time"

	"golang.org/x/sys/unix"
)

// exitSet is a kqueue with a filter for the end of each process.
type exitSet struct {
	kq int
	// n is the number of processes, and byPid holds the numbers of a
	// process ID.
	n     int
	byPid map[int][]int
}

// Watch returns an empty set.
func (systemExits) Watch() (ExitSet, error) {
	kq, err := unix.Kqueue()
	if err != nil {
		return nil, err
	}
	unix.CloseOnExec(kq)
	return &exitSet{kq: kq, byPid: map[int][]int{}}, nil
}

// Add adds the filter of the process pid. The system gives no number that is
// for one process alone.
func (s *exitSet) Add(pid int) (uint64, error) {
	if len(s.byPid[pid]) == 0 {
		var ev unix.Kevent_t
		unix.SetKevent(&ev, pid, unix.EVFILT_PROC, unix.EV_ADD|unix.EV_ONESHOT)
		ev.Fflags = unix.NOTE_EXIT
		for {
			_, err := unix.Kevent(s.kq, []unix.Kevent_t{ev}, nil, nil)
			if err == nil {
				break
			}
			if !errors.Is(err, unix.EINTR) {
				return 0, err
			}
		}
	}
	s.byPid[pid] = append(s.byPid[pid], s.n)
	s.n++
	return 0, nil
}

// Wait reads the events of the kqueue.
func (s *exitSet) Wait(d time.Duration) ([]int, error) {
	events := make([]unix.Kevent_t, min(max(len(s.byPid), 1), 64))
	for end := time.Now().Add(d); ; {
		left := max(time.Until(end), 0)
		ts := unix.NsecToTimespec(int64(left))
		n, err := unix.Kevent(s.kq, nil, events, &ts)
		if errors.Is(err, unix.EINTR) {
			if left > 0 {
				continue
			}
			return nil, nil
		}
		if err != nil {
			return nil, err
		}
		var ended []int
		for _, ev := range events[:n] {
			pid := int(ev.Ident)
			ended = append(ended, s.byPid[pid]...)
			delete(s.byPid, pid)
		}
		return ended, nil
	}
}

// Close closes the kqueue.
func (s *exitSet) Close() error { return unix.Close(s.kq) }
