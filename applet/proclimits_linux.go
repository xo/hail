//go:build linux && !wasip2

package applet

import "golang.org/x/sys/unix"

// systemResource returns the numbers of the resources that not every system
// has.
func systemResource(r Resource) (int, bool) {
	switch r {
	case AddressSpace:
		return unix.RLIMIT_AS, true
	case FileLocks:
		return unix.RLIMIT_LOCKS, true
	case MessageQueues:
		return unix.RLIMIT_MSGQUEUE, true
	case NicePriority:
		return unix.RLIMIT_NICE, true
	case RealtimePriority:
		return unix.RLIMIT_RTPRIO, true
	case RealtimeTime:
		return unix.RLIMIT_RTTIME, true
	case PendingSignals:
		return unix.RLIMIT_SIGPENDING, true
	}
	return 0, false
}

// prlimit calls prlimit(2) for the process pid.
func prlimit(pid, resource int, set, old *unix.Rlimit) error {
	return unix.Prlimit(pid, resource, set, old)
}

// SetProcLimit sets the limits of the process pid.
func (systemProcLimits) SetProcLimit(pid int, r Resource, soft, hard uint64) error {
	n, ok := resourceNumber(r)
	if !ok || pid <= 0 {
		return unsupported
	}
	return prlimit(pid, n, &unix.Rlimit{Cur: soft, Max: hard}, nil)
}
