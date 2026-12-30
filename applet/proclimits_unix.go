//go:build unix && !wasip2

package applet

import (
	"math"
	"os"

	"golang.org/x/sys/unix"
)

// resourceNumber returns the number of the resource r in the calls of the
// system.
func resourceNumber(r Resource) (int, bool) {
	switch r {
	case CoreSize:
		return unix.RLIMIT_CORE, true
	case CPUTime:
		return unix.RLIMIT_CPU, true
	case DataSize:
		return unix.RLIMIT_DATA, true
	case FileSize:
		return unix.RLIMIT_FSIZE, true
	case LockedMemory:
		return unix.RLIMIT_MEMLOCK, true
	case OpenFiles:
		return unix.RLIMIT_NOFILE, true
	case Processes:
		return unix.RLIMIT_NPROC, true
	case ResidentSize:
		return unix.RLIMIT_RSS, true
	case StackSize:
		return unix.RLIMIT_STACK, true
	}
	return systemResource(r)
}

// ProcLimit returns the limits of the resource r.
func (systemProcLimits) ProcLimit(pid int, r Resource) (soft, hard uint64, err error) {
	n, ok := resourceNumber(r)
	if !ok {
		return 0, 0, unsupported
	}
	var l unix.Rlimit
	if pid == 0 || pid == os.Getpid() {
		err = unix.Getrlimit(n, &l)
	} else {
		err = prlimit(pid, n, nil, &l)
	}
	if err != nil {
		return 0, 0, err
	}
	return fromSystem(uint64(l.Cur)), fromSystem(uint64(l.Max)), nil
}

// fromSystem returns the limit n of the system, where the largest number, with
// a sign or without one, means that there is no limit.
func fromSystem(n uint64) uint64 {
	if n >= math.MaxInt64 {
		return NoLimit
	}
	return n
}
