//go:build linux

package compat

import (
	"bytes"
	"errors"
	"os"
	"strconv"
	"time"

	"golang.org/x/sys/unix"
)

// waitExited returns a channel that is closed when the process pid ends. It
// does not reap the process, so that the process stays a zombie and keeps
// its process ID, and with it the ID of its session, until the caller
// reaps it. So no other process can take that ID before killSession runs.
func waitExited(pid int) <-chan struct{} {
	done := make(chan struct{})
	go func() {
		defer close(done)
		var info unix.Siginfo
		for {
			err := unix.Waitid(unix.P_PID, pid, &info, unix.WEXITED|unix.WNOWAIT, nil)
			if !errors.Is(err, unix.EINTR) {
				return
			}
		}
	}()
	return done
}

// killSession kills every process of the session sid, the jobs that moved
// to process groups of their own among them, as /proc gives the session of
// each process. The caller made the session for one case, and has not reaped
// its leader, so no other session can hold the ID. Only the processes that
// the case started are in it. A process that started a session of its own
// is not, and KillLeftovers ends it when the run ends.
//
// A process that the scan has not reached yet can start another, so the
// scan runs again until it finds no process, or for at most a second.
func killSession(sid int) {
	_ = unix.Kill(-sid, unix.SIGKILL)
	stop := time.Now().Add(time.Second)
	for time.Now().Before(stop) {
		if sessionKill(sid) == 0 {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// sessionKill sends SIGKILL to each live process of the session sid, and
// returns how many it found.
func sessionKill(sid int) int {
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return 0
	}
	n := 0
	for _, e := range entries {
		pid, err := strconv.Atoi(e.Name())
		if err != nil {
			continue
		}
		state, session, ok := procStat(pid)
		// A zombie has ended already, and only waits for its parent.
		if !ok || session != sid || state == 'Z' || state == 'X' {
			continue
		}
		n++
		_ = unix.Kill(pid, unix.SIGKILL)
	}
	return n
}

// procStat returns the state and the session of the process pid, from
// /proc/pid/stat.
func procStat(pid int) (byte, int, bool) {
	data, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if err != nil {
		return 0, 0, false
	}
	// The name ends at the last ')'. The fields after it are the state, the
	// parent, the process group and the session.
	i := bytes.LastIndexByte(data, ')')
	if i < 0 {
		return 0, 0, false
	}
	f := bytes.Fields(data[i+1:])
	if len(f) < 4 || len(f[0]) != 1 {
		return 0, 0, false
	}
	sid, err := strconv.Atoi(string(f[3]))
	if err != nil {
		return 0, 0, false
	}
	return f[0][0], sid, true
}
