//go:build !unix && !windows

package compat

// HostFacts puts the limits of resources of the host in want, as on Unix and
// Windows. This system runs no case and searches no PATH, so the other facts
// of the host stay as the golden file holds them.
func HostFacts(file, name, _ string, want *GoldenCase) {
	want.Stdout = HostLimits(file, name, want.Stdout)
}
