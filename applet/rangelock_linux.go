//go:build linux && !wasip2

package applet

import (
	"errors"

	"golang.org/x/sys/unix"
)

// rangeLock takes or drops a lock of an open file description on the
// descriptor fd, with fcntl(F_OFD_SETLK).
func rangeLock(fd int, l Lock) (bool, error) {
	lk := unix.Flock_t{Whence: 0, Start: l.Start, Len: l.Len, Type: unix.F_WRLCK}
	switch l.Kind {
	case LockShared:
		lk.Type = unix.F_RDLCK
	case LockUnlock:
		lk.Type = unix.F_UNLCK
	}
	for {
		err := unix.FcntlFlock(uintptr(fd), unix.F_OFD_SETLK, &lk)
		switch {
		case err == nil:
			return true, nil
		case errors.Is(err, unix.EINTR):
			continue
		case errors.Is(err, unix.EAGAIN), errors.Is(err, unix.EACCES):
			return false, nil
		}
		return false, err
	}
}
