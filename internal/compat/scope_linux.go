//go:build linux

package compat

import (
	"bufio"
	"bytes"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"golang.org/x/sys/unix"
)

// KillLeftovers kills every other process in the scope of systemd that
// Contain made for this program, and does nothing when Contain made none.
// Call it when the run ends.
//
// Run kills what a case leaves in its session. A process that started a
// session of its own escapes that, and lives on in the scope. The scope that
// Contain makes holds only this program and what it started, so every other
// process in it is left over from a case.
func KillLeftovers() {
	if os.Getenv(ownScopeEnv) != "1" {
		return
	}
	procs, ok := scopeProcs()
	if !ok {
		return
	}
	self := os.Getpid()
	// A process that the loop has not reached yet can start another, so the
	// loop runs until it finds no process, or for at most two seconds.
	stop := time.Now().Add(2 * time.Second)
	for time.Now().Before(stop) {
		n := 0
		for _, pid := range readPids(procs) {
			if state, _, ok := procStat(pid); pid == self || !ok || state == 'Z' || state == 'X' {
				continue
			}
			n++
			_ = unix.Kill(pid, unix.SIGKILL)
		}
		if n == 0 {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// scopeProcs returns the path of the file cgroup.procs of the control group
// of this program, when that group is a scope of systemd in the unified
// hierarchy of cgroup v2.
func scopeProcs() (string, bool) {
	data, err := os.ReadFile("/proc/self/cgroup")
	if err != nil {
		return "", false
	}
	for line := range strings.Lines(string(data)) {
		group, ok := strings.CutPrefix(strings.TrimSpace(line), "0::")
		if !ok || !strings.HasSuffix(group, ".scope") {
			continue
		}
		return filepath.Join("/sys/fs/cgroup", group, "cgroup.procs"), true
	}
	return "", false
}

// readPids returns the process IDs in a file cgroup.procs.
func readPids(path string) []int {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var pids []int
	sc := bufio.NewScanner(bytes.NewReader(data))
	for sc.Scan() {
		if pid, err := strconv.Atoi(strings.TrimSpace(sc.Text())); err == nil {
			pids = append(pids, pid)
		}
	}
	return pids
}
