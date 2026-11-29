//go:build linux || freebsd || netbsd

package compat

import (
	"bytes"
	"os/exec"
	"strconv"
	"sync"

	"golang.org/x/sys/unix"
)

// systemLimit is a limit of resources of the system, and the unit in bytes
// in which ulimit prints it.
type systemLimit struct {
	resource int
	unit     uint64
}

// hostLimit returns the limit of the process for the flag of ulimit, as
// ulimit prints it: the hard limit when hard is true, and the soft limit
// otherwise. It knows the flags of systemLimits.
func hostLimit(flag byte, hard bool) (string, bool) {
	l, ok := systemLimits[flag]
	if !ok {
		return "", false
	}
	if flag == 'n' && !hard {
		return childOpenFiles()
	}
	var lim unix.Rlimit
	if err := unix.Getrlimit(l.resource, &lim); err != nil {
		return "", false
	}
	v := lim.Cur
	if hard {
		v = lim.Max
	}
	if v == unix.RLIM_INFINITY {
		return "unlimited", true
	}
	// The type of a limit is int64 on FreeBSD, and no limit is below 0.
	return strconv.FormatUint(uint64(v)/l.unit, 10), true
}

// childOpenFiles returns the soft limit of open files that a child of the
// process gets. The runtime of Go raises the soft limit of its own process
// to the hard limit as it starts, and gives each child the soft limit that
// the process got (D35). So the soft limit of the process is not the limit
// of the shell under test, and a child, sh, reports the right one.
var childOpenFiles = sync.OnceValues(func() (string, bool) {
	out, err := exec.Command("/bin/sh", "-c", "ulimit -n").Output()
	if err != nil {
		return "", false
	}
	v := string(bytes.TrimSpace(out))
	if v != "unlimited" {
		if _, err := strconv.ParseUint(v, 10, 64); err != nil {
			return "", false
		}
	}
	return v, true
})
