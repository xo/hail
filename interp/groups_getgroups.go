//go:build !tinygo

package interp

// This file reads the groups of the process with os.Getgroups, which
// TinyGo does not have.

import (
	"os"
	"strconv"
)

// groupIDs returns the IDs of the groups of the process, as $GROUPS gives
// them: the group of the process first, then the other groups. It returns
// nil where the system has no groups.
func groupIDs() []string {
	gid := os.Getgid()
	if gid < 0 {
		return nil
	}
	out := []string{strconv.Itoa(gid)}
	groups, err := os.Getgroups()
	if err != nil {
		return out
	}
	for _, g := range groups {
		if g != gid {
			out = append(out, strconv.Itoa(g))
		}
	}
	return out
}
