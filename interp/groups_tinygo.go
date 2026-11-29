//go:build tinygo

package interp

// This file gives $GROUPS under TinyGo, whose package os has no
// Getgroups. $GROUPS then holds the group of the process alone.

import (
	"os"
	"strconv"
)

// groupIDs returns the ID of the group of the process, or nil where the
// system has no groups.
func groupIDs() []string {
	gid := os.Getgid()
	if gid < 0 {
		return nil
	}
	return []string{strconv.Itoa(gid)}
}
