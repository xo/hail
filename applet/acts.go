package applet

import "syscall"

// LockKind is the kind of an advisory lock.
type LockKind int

// The kinds of a lock.
const (
	// LockExclusive is a lock that no other holder can share.
	LockExclusive LockKind = iota
	// LockShared is a lock that other shared locks can share.
	LockShared
	// LockUnlock drops a lock.
	LockUnlock
)

// Lock describes an advisory lock on an open file.
type Lock struct {
	// Kind is the kind of the lock.
	Kind LockKind
	// Range takes a lock of an open file description with fcntl, on the
	// bytes from Start, Len bytes long, in place of a lock of flock on the
	// whole file. A Len of 0 runs to the end of the file. On macOS and the
	// BSD systems, which have no locks of an open file description, it is
	// a lock of the process.
	Range      bool
	Start, Len int64
}

// Locker takes and drops the advisory locks of open files, as flock(2) and
// fcntl(F_OFD_SETLK) do.
type Locker interface {
	// TryLock takes the lock l on the open file f, or drops it, once and
	// without a wait. It reports false when another holder has a lock
	// that conflicts. f has a method Fd() uintptr where the lock is a
	// lock of the system.
	TryLock(f any, l Lock) (bool, error)
}

// Signaler sends signals to processes.
type Signaler interface {
	// Kill sends the signal sig to the process pid, as kill(2) does: a
	// pid of 0 or below names a process group, and a pid of -1 names
	// every process that the caller can reach. A sig of 0 only checks
	// that the process exists.
	Kill(pid int, sig syscall.Signal) error
}

// The values of which for a Prioritizer, as getpriority(2) takes them.
const (
	// PrioProcess names one process.
	PrioProcess = 0
	// PrioGroup names a process group.
	PrioGroup = 1
	// PrioUser names every process of a user.
	PrioUser = 2
)

// Prioritizer reads and changes the nice values of processes, as
// getpriority(2) and setpriority(2) do.
type Prioritizer interface {
	// Priority returns the nice value of the process, group or user who,
	// from -20 to 19, by which.
	Priority(which, who int) (int, error)
	// SetPriority sets the nice value of the process, group or user who
	// to prio, by which.
	SetPriority(which, who, prio int) error
}
