//go:build unix && !linux && !wasip2

package applet

import (
	"errors"

	"golang.org/x/sys/unix"
)

// rangeLock takes or drops a lock of the process on the descriptor fd,
// with fcntl(F_SETLK). macOS and the BSD systems have no locks of an open
// file description. A lock of the process does not conflict with another
// lock of the same process, and it ends when the process closes any
// descriptor of the file. The lock of an applet that runs inside the
// shell belongs to the shell.
func rangeLock(fd int, l Lock) (bool, error) {
	lk := unix.Flock_t{Whence: 0, Start: l.Start, Len: l.Len, Type: unix.F_WRLCK}
	switch l.Kind {
	case LockShared:
		lk.Type = unix.F_RDLCK
	case LockUnlock:
		lk.Type = unix.F_UNLCK
	}
	for {
		err := unix.FcntlFlock(uintptr(fd), unix.F_SETLK, &lk)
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
