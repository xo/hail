//go:build unix && !wasip2

package vfs

import "golang.org/x/sys/unix"

// processGroups returns the supplementary groups of the process, which a
// [Mem] lets its user give files to. TinyGo 0.45 has no os.Getgroups.
func processGroups() []int {
	groups, err := unix.Getgroups()
	if err != nil {
		return nil
	}
	return groups
}
