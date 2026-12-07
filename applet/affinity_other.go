//go:build !linux || wasip2

package applet

// affinityCPUs returns the number of processors that Go finds, because
// this platform has no sched_getaffinity(2).
func affinityCPUs() int {
	return numCPU()
}
