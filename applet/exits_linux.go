//go:build linux && !wasip2

package applet

import (
	"errors"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

// exitSet holds a descriptor of each process, a pidfd, which is ready to read
// when the process ends.
type exitSet struct {
	fds []unix.PollFd
}

// Watch returns an empty set.
func (systemExits) Watch() (ExitSet, error) { return &exitSet{}, nil }

// Add opens the process pid.
func (s *exitSet) Add(pid int) (uint64, error) {
	fd, err := unix.PidfdOpen(pid, 0)
	switch {
	case errors.Is(err, syscall.ENOSYS):
		return 0, unsupported
	case errors.Is(err, syscall.EINVAL):
		// The number of a thread that does not lead its process.
		return 0, syscall.ESRCH
	case err != nil:
		return 0, err
	}
	var st unix.Stat_t
	if err := unix.Fstat(fd, &st); err != nil {
		_ = unix.Close(fd)
		return 0, err
	}
	s.fds = append(s.fds, unix.PollFd{Fd: int32(fd), Events: unix.POLLIN})
	return uint64(st.Ino), nil
}

// Wait polls the descriptors.
func (s *exitSet) Wait(d time.Duration) ([]int, error) {
	for end := time.Now().Add(d); ; {
		left := max(time.Until(end), 0)
		n, err := unix.Poll(s.fds, int((left+time.Millisecond-1)/time.Millisecond))
		if errors.Is(err, unix.EINTR) {
			if left > 0 {
				continue
			}
			return nil, nil
		}
		if err != nil || n == 0 {
			return nil, err
		}
		var ended []int
		for i := range s.fds {
			if p := &s.fds[i]; p.Fd >= 0 && p.Revents != 0 {
				_ = unix.Close(int(p.Fd))
				// Poll leaves out a negative descriptor.
				p.Fd, p.Revents = -1, 0
				ended = append(ended, i)
			}
		}
		return ended, nil
	}
}

// Close closes the descriptors.
func (s *exitSet) Close() error {
	for _, p := range s.fds {
		if p.Fd >= 0 {
			_ = unix.Close(int(p.Fd))
		}
	}
	s.fds = nil
	return nil
}
