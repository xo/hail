package applet

import "github.com/xo/hail/proc"

// The values of which for the I/O priority of a [Scheduler], as
// ioprio_get(2) takes them.
const (
	// IOPrioProcess names one process.
	IOPrioProcess = 1
	// IOPrioGroup names a process group.
	IOPrioGroup = 2
	// IOPrioUser names every process of a user.
	IOPrioUser = 3
)

// Scheduler reads and changes the CPU affinity, the scheduling policy and
// the I/O priority of a process that already runs, for taskset -p, chrt -p
// and ionice -p. A pid of 0 names the process of hail. A wrapper gives
// these attributes to the program that it runs through its runner, and
// not through a Scheduler (D57).
type Scheduler interface {
	// Affinity returns the affinity of the thread pid, as a mask of 64
	// processors in each word, the lowest first.
	Affinity(pid int) ([]uint64, error)
	// SetAffinity sets the affinity of the thread pid.
	SetAffinity(pid int, cpus []uint64) error
	// Policy returns the scheduling policy of the thread pid.
	Policy(pid int) (proc.Sched, error)
	// SetPolicy sets the scheduling policy of the thread pid.
	SetPolicy(pid int, s proc.Sched) error
	// IOPrio returns the I/O priority of the process, group or user who,
	// by which, as ioprio_get(2) gives it.
	IOPrio(which, who int) (int, error)
	// SetIOPrio sets the I/O priority of the process, group or user who.
	SetIOPrio(which, who, prio int) error
}

// systemSched is the part Sched of the system.
type systemSched struct{}
