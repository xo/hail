//go:build unix && !wasip2

package applet

import (
	"errors"
	"runtime"
	"syscall"

	"golang.org/x/sys/unix"
)

// systemLocks is the part Locks of the system.
type systemLocks struct{}

// TryLock takes or drops a lock of the system on f. A file without a
// descriptor, such as a file in memory, has no locks of the system, and
// every lock on it succeeds.
func (systemLocks) TryLock(f any, l Lock) (bool, error) {
	d, ok := f.(interface{ Fd() uintptr })
	if !ok {
		return true, nil
	}
	if l.Range {
		return rangeLock(int(d.Fd()), l)
	}
	how := unix.LOCK_EX
	switch l.Kind {
	case LockShared:
		how = unix.LOCK_SH
	case LockUnlock:
		how = unix.LOCK_UN
	}
	for {
		err := unix.Flock(int(d.Fd()), how|unix.LOCK_NB)
		switch {
		case err == nil:
			return true, nil
		case errors.Is(err, unix.EINTR):
			continue
		case errors.Is(err, unix.EWOULDBLOCK):
			return false, nil
		}
		return false, err
	}
}

// systemSignals is the part Signals of the system.
type systemSignals struct{}

// Kill sends the signal sig to pid.
func (systemSignals) Kill(pid int, sig syscall.Signal) error {
	return unix.Kill(pid, sig)
}

// systemPriority is the part Priority of the system.
type systemPriority struct{}

// Priority returns the nice value of who.
func (systemPriority) Priority(which, who int) (int, error) {
	prio, err := unix.Getpriority(which, who)
	if err != nil {
		return 0, err
	}
	if runtime.GOOS == "linux" {
		// The kernel of Linux gives 20 less the nice value, so that the
		// value is never below 0, and glibc turns it back.
		return 20 - prio, nil
	}
	return prio, nil
}

// SetPriority sets the nice value of who.
func (systemPriority) SetPriority(which, who, prio int) error {
	return unix.Setpriority(which, who, prio)
}
