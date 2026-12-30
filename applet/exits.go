package applet

import "time"

// Exits tells when processes end that are no children of the caller, for
// waitpid and pidwait.
type Exits interface {
	// Watch returns an empty set of processes. It fails with an error that
	// wraps errors.ErrUnsupported on a system that cannot tell it.
	Watch() (ExitSet, error)
}

// ExitSet is a set of processes whose end the caller waits for. A process is
// known by its number in the set, and the first one has the number 0.
type ExitSet interface {
	// Add adds the process pid. From then on, the set holds that process,
	// also when it ends and another one gets its process ID. Add fails with
	// an error that wraps syscall.ESRCH when there is no such process.
	//
	// inode is the number of the file of the process on Linux, and 0 on the
	// other systems. Each process has another number, also when two of them
	// have one process ID.
	Add(pid int) (inode uint64, err error)
	// Wait waits until a process ends, but not longer than d. It returns the
	// numbers of the processes that ended since the last call, in their
	// order, and none after the time d.
	Wait(d time.Duration) ([]int, error)
	// Close frees the set.
	Close() error
}

// systemExits is the part Exits of the system.
type systemExits struct{}
