//go:build linux && !wasip2

package applet

import "golang.org/x/sys/unix"

// affinityCPUs returns the number of processors in the affinity of the
// process, as sched_getaffinity(2) gives it.
func affinityCPUs() int {
	var set unix.CPUSet
	if err := unix.SchedGetaffinity(0, &set); err != nil {
		return numCPU()
	}
	if n := set.Count(); n > 0 {
		return n
	}
	return numCPU()
}
