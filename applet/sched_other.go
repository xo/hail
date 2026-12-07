//go:build !linux || wasip2

package applet

import "github.com/xo/hail/proc"

// The affinity, the policies and the I/O priorities are features of Linux.

func (systemSched) Affinity(int) ([]uint64, error) {
	return nil, unsupported
}

func (systemSched) SetAffinity(int, []uint64) error {
	return unsupported
}

func (systemSched) Policy(int) (proc.Sched, error) {
	return proc.Sched{}, unsupported
}

func (systemSched) SetPolicy(int, proc.Sched) error {
	return unsupported
}

func (systemSched) IOPrio(int, int) (int, error) {
	return 0, unsupported
}

func (systemSched) SetIOPrio(int, int, int) error {
	return unsupported
}
