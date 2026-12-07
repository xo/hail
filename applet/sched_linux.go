//go:build linux && !wasip2

package applet

import (
	"syscall"
	"unsafe"

	"github.com/xo/hail/proc"
	"golang.org/x/sys/unix"
)

// The values of the kernel for the policies.
const (
	schedDeadline    = 6
	schedResetOnFork = 0x40000000
)

func (systemSched) Affinity(pid int) ([]uint64, error) {
	var set unix.CPUSet
	if err := unix.SchedGetaffinity(pid, &set); err != nil {
		return nil, err
	}
	cpus := make([]uint64, len(set))
	for i := range len(set) * 64 {
		if set.IsSet(i) {
			cpus[i/64] |= 1 << (i % 64)
		}
	}
	return cpus, nil
}

func (systemSched) SetAffinity(pid int, cpus []uint64) error {
	var set unix.CPUSet
	for i, w := range cpus {
		for b := range 64 {
			if w&(1<<b) == 0 {
				continue
			}
			if i*64+b >= len(set)*64 {
				return syscall.EINVAL
			}
			set.Set(i*64 + b)
		}
	}
	return unix.SchedSetaffinity(pid, &set)
}

func (systemSched) Policy(pid int) (proc.Sched, error) {
	attr, err := unix.SchedGetAttr(pid, 0)
	if err != nil {
		return proc.Sched{}, err
	}
	return proc.Sched{
		Policy:      int(attr.Policy),
		Priority:    int(attr.Priority),
		ResetOnFork: attr.Flags&1 != 0,
		Runtime:     attr.Runtime,
		Deadline:    attr.Deadline,
		Period:      attr.Period,
	}, nil
}

func (systemSched) SetPolicy(pid int, s proc.Sched) error {
	if s.Policy == schedDeadline {
		attr := unix.SchedAttr{
			Size: unix.SizeofSchedAttr, Policy: uint32(s.Policy), Priority: uint32(s.Priority),
			Runtime: s.Runtime, Deadline: s.Deadline, Period: s.Period,
		}
		if s.ResetOnFork {
			attr.Flags = 1
		}
		return unix.SchedSetAttr(pid, &attr, 0)
	}
	policy := s.Policy
	if s.ResetOnFork {
		policy |= schedResetOnFork
	}
	param := int32(s.Priority)
	if _, _, e := unix.RawSyscall(unix.SYS_SCHED_SETSCHEDULER, uintptr(pid), uintptr(policy), uintptr(unsafe.Pointer(&param))); e != 0 {
		return e
	}
	return nil
}

func (systemSched) IOPrio(which, who int) (int, error) {
	r, _, e := unix.RawSyscall(unix.SYS_IOPRIO_GET, uintptr(which), uintptr(who), 0)
	if e != 0 {
		return 0, e
	}
	return int(r), nil
}

func (systemSched) SetIOPrio(which, who, prio int) error {
	if _, _, e := unix.RawSyscall(unix.SYS_IOPRIO_SET, uintptr(which), uintptr(who), uintptr(prio)); e != 0 {
		return e
	}
	return nil
}
