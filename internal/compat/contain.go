package compat

import (
	"fmt"
	"os"
	"strconv"
)

// ContainedEnv is the variable that marks a process that already runs inside
// the limits of Contain, so that it does not start itself again.
const ContainedEnv = "HAIL_CONTAINED"

// Limits are the limits that a run of shells under test gets as a whole.
//
// A shell under test can start copies of itself without end. Some YAML cases
// run "$BASH", which is the shell under test, and a shell with a fault there
// fills the process table and the memory of the host within seconds, long
// before the time limit of a case. On 2026-11-28 a run of the cases under a
// build of hail did this. The limits keep such a run from taking the host
// down.
type Limits struct {
	// Tasks is the most processes and threads that the run can hold at once.
	Tasks int
	// Memory is the most memory that the run can use, in a form that
	// systemd reads, such as "8G".
	Memory string
}

// DefaultLimits are the limits of a run of the YAML cases. The variables
// HAIL_TASKS and HAIL_MEMORY change them, as they change the limits of
// contrib/contain.sh.
var DefaultLimits = limitsFromEnv(Limits{Tasks: 4096, Memory: "8G"})

// limitsFromEnv returns l with the limits that HAIL_TASKS and HAIL_MEMORY
// give.
func limitsFromEnv(l Limits) Limits {
	if n, err := strconv.Atoi(os.Getenv("HAIL_TASKS")); err == nil && n > 0 {
		l.Tasks = n
	}
	if m := os.Getenv("HAIL_MEMORY"); m != "" {
		l.Memory = m
	}
	return l
}

// parseMemory reads a size of memory in the form that systemd reads, such
// as "8G": a number of bytes, with K, M, G or T for units of 1024.
func parseMemory(s string) (uint64, error) {
	mult := uint64(1)
	if n := len(s); n > 0 {
		switch s[n-1] {
		case 'K', 'k':
			mult = 1 << 10
		case 'M', 'm':
			mult = 1 << 20
		case 'G', 'g':
			mult = 1 << 30
		case 'T', 't':
			mult = 1 << 40
		}
		if mult != 1 {
			s = s[:n-1]
		}
	}
	v, err := strconv.ParseUint(s, 10, 64)
	if err != nil {
		return 0, fmt.Errorf("reading the size of memory %q: %w", s, err)
	}
	return v * mult, nil
}
