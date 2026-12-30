package applet

import "github.com/xo/hail/proc"

// ProcLimits reads and sets the limits of a process, for prlimit.
type ProcLimits interface {
	// ProcLimit returns the soft and the hard limit of the resource r for
	// the process pid, or for a program that the caller starts when pid is
	// 0. A limit is NoLimit when there is none. ProcLimit fails with an
	// error that wraps errors.ErrUnsupported for a resource that the system
	// does not limit, and for a process that hail cannot ask about here.
	ProcLimit(pid int, r Resource) (soft, hard uint64, err error)
	// SetProcLimit sets the limits of the process pid. ProcAttr.Limits sets
	// those of a program that the caller starts.
	SetProcLimit(pid int, r Resource, soft, hard uint64) error
}

// The resources that only ProcLimits has, by the letter of their option of
// ulimit. Each of them is in bytes, unless its comment says otherwise.
const (
	// AddressSpace is the size of the address space.
	AddressSpace Resource = 'v'
	// CoreSize is the size of a core file.
	CoreSize Resource = 'c'
	// CPUTime is the time on the processor, in seconds.
	CPUTime Resource = 't'
	// DataSize is the size of the data.
	DataSize Resource = 'd'
	// FileSize is the size of a file that the process writes.
	FileSize Resource = 'f'
	// LockedMemory is the memory that the process locks.
	LockedMemory Resource = 'l'
	// ResidentSize is the memory that the process uses.
	ResidentSize Resource = 'm'
	// FileLocks is the number of locks on files. Only Linux has this limit
	// and the ones after it.
	FileLocks Resource = 'x'
	// MessageQueues is the size of the POSIX message queues of the user.
	MessageQueues Resource = 'q'
	// NicePriority is the highest priority of nice, as 20 less the niceness.
	NicePriority Resource = 'e'
	// RealtimePriority is the highest priority of a real-time policy.
	RealtimePriority Resource = 'r'
	// RealtimeTime is the time without a wait of a real-time process, in
	// microseconds.
	RealtimeTime Resource = 'R'
)

// LimitRange is a limit for [ProcAttr].
type LimitRange struct {
	Resource   Resource
	Soft, Hard uint64
}

// procLimits returns the limits of list as proc takes them.
func procLimits(list []LimitRange) ([]proc.Limit, error) {
	var out []proc.Limit
	for _, l := range list {
		n, ok := resourceNumber(l.Resource)
		if !ok {
			return nil, &proc.LimitError{Err: unsupported}
		}
		out = append(out, proc.Limit{Resource: n, Soft: l.Soft, Hard: l.Hard})
	}
	return out, nil
}

// systemProcLimits is the part ProcLimits of the system.
type systemProcLimits struct{}
