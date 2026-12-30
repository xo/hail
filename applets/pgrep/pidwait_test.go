package pgrep

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applet/applettest"
	"github.com/xo/hail/vfs"
)

// TestMain lets the binary of the tests be a process that pidwait waits for.
func TestMain(m *testing.M) {
	applettest.SelfMain(m, Pidwait)
}

// TestPidwaitGolden runs the cases of pidwait and compares the answers with
// pidwait of procps-ng.
func TestPidwaitGolden(t *testing.T) {
	applettest.Golden(t, Pidwait)
}

// exits is a part Exits with the tasks. The task 400 ended before Add, and
// another process has the ID of the task 201. Each Wait ends one process, and out
// shows what the user sees at the first one.
type exits struct {
	mem   *vfs.Mem
	out   *strings.Builder
	seen  string
	pids  []int
	waits int
}

func (e *exits) Watch() (applet.ExitSet, error) { return e, nil }

func (e *exits) Add(pid int) (uint64, error) {
	switch pid {
	case 1:
		return 0, syscall.EPERM
	case 400:
		return 0, syscall.ESRCH
	case 201:
		f, err := vfs.OpenFile(e.mem, "proc/201/stat", vfs.O_WRONLY|vfs.O_TRUNC, 0)
		if err != nil {
			return 0, err
		}
		_, _ = f.Write([]byte("201 (other) S 1 201 201 0 -1 0 0 0 0 0 0 0 0 0 20 0 1 0 99900 0 0\n"))
		_ = f.Close()
	}
	e.pids = append(e.pids, pid)
	return 0, nil
}

func (e *exits) Wait(time.Duration) ([]int, error) {
	if e.waits++; e.waits == 1 {
		e.seen = e.out.String()
	}
	if e.waits > len(e.pids) {
		return nil, errors.New("too many waits")
	}
	return []int{len(e.pids) - e.waits}, nil
}

func (*exits) Close() error { return nil }

// TestPidwait waits for the tasks of the /proc in memory.
func TestPidwait(t *testing.T) {
	for _, tt := range []struct {
		args, out, errs string
		status          int
		pids            []int
		waits           int
	}{
		{args: "bash", pids: []int{100}, waits: 1},
		{args: "-e bash", out: "waiting for bash (pid 100)\n", pids: []int{100}, waits: 1},
		{args: "-c -e bash|kworker", out: "2\nwaiting for bash (pid 100)\nwaiting for kworker/0:1 (pid 300)\n", pids: []int{100, 300}, waits: 2},
		// The process 201 is another one now, and pidwait does not wait
		// for it.
		{args: "sleep", pids: []int{200, 201}, waits: 2},
		{args: "-n sleep", pids: []int{201}},
		{args: "nginx", status: 1},
		{args: "init|bash", errs: "pidwait: opening pid 1 failed: Operation not permitted\n", pids: []int{100}, waits: 1},
		{args: "init", errs: "pidwait: opening pid 1 failed: Operation not permitted\n", status: 1},
		{args: "nothing", status: 1},
	} {
		procs := fakeProcs(t)
		var out, errs strings.Builder
		e := &exits{mem: procs.FS.(*vfs.Mem), out: &out}
		st := Pidwait.Run(t.Context(), &applet.Invocation{
			Args: append([]string{"pidwait"}, strings.Fields(tt.args)...), Stdin: strings.NewReader(""), Stdout: &out, Stderr: &errs,
			Env: applet.Environ{"LC_ALL=C"}, Host: applet.Host{Procs: procs, Exits: e},
		}).Status
		if out.String() != tt.out || errs.String() != tt.errs || st != tt.status || !slices.Equal(e.pids, tt.pids) || e.waits != tt.waits {
			t.Errorf("pidwait %s = %d, %q, %q, waits for %v %d times\nwant %d, %q, %q, %v, %d",
				tt.args, st, out.String(), errs.String(), e.pids, e.waits, tt.status, tt.out, tt.errs, tt.pids, tt.waits)
		}
		if e.waits > 0 && e.seen != tt.out {
			t.Errorf("pidwait %s showed %q before the wait, want %q", tt.args, e.seen, tt.out)
		}
	}
}

// TestPidfile reads the IDs of -F from the standard input, for each program.
func TestPidfile(t *testing.T) {
	for _, tt := range []struct {
		in, args, want string
		status         int
	}{
		{in: "200\n", args: "-F -", want: "200\n"},
		{in: "x\n", args: "-F -", want: "pgrep: pidfile not valid\nTry `pgrep --help' for more information.\n", status: 1},
		{in: "200\n", args: "-L -F -", want: "pgrep: Locking check for pidfile failed: Bad file descriptor\n", status: 1},
	} {
		var out strings.Builder
		st := Pgrep.Run(t.Context(), &applet.Invocation{
			Args: append([]string{"pgrep"}, strings.Fields(tt.args)...), Stdin: strings.NewReader(tt.in), Stdout: &out, Stderr: &out,
			Env: applet.Environ{"LC_ALL=C"}, Host: applet.Host{Procs: fakeProcs(t)},
		}).Status
		if out.String() != tt.want || st != tt.status {
			t.Errorf("pgrep %s with %q = %d, %q, want %d, %q", tt.args, tt.in, st, out.String(), tt.status, tt.want)
		}
	}
}

// TestPidwaitSystem waits for a process of the system that is a child of the
// test, and gives a message where hail cannot wait for one.
func TestPidwaitSystem(t *testing.T) {
	s := applettest.Sleeper(t)
	host := applet.SystemHost()
	if host.Procs == nil {
		t.Skip("hail does not read the processes of this system")
	}
	run := func(ctx context.Context) (string, int) {
		var out strings.Builder
		st := Pidwait.Run(ctx, &applet.Invocation{
			Args: []string{"pidwait", "-c", "-p", strconv.Itoa(s.Pid)}, Stdin: strings.NewReader(""), Stdout: &out, Stderr: &out,
			FS: vfs.OS(), Dir: "/", Env: applet.Environ{"LC_ALL=C"}, Host: host,
		}).Status
		return out.String(), st
	}
	if set, err := host.Exits.Watch(); err != nil {
		if out, st := run(t.Context()); st != 3 || !strings.Contains(out, "not a child") {
			t.Errorf("pidwait = %d, %q", st, out)
		}
		return
	} else {
		_ = set.Close()
	}
	// The wait ends with the context.
	ctx, cancel := context.WithTimeout(t.Context(), 200*time.Millisecond)
	defer cancel()
	if out, st := run(ctx); st == 0 || out != "1\n" {
		t.Errorf("pidwait that was canceled = %d, %q", st, out)
	}
	type answer struct {
		out string
		st  int
	}
	done := make(chan answer, 1)
	go func() {
		out, st := run(t.Context())
		done <- answer{out, st}
	}()
	select {
	case got := <-done:
		t.Fatalf("pidwait did not wait: %+v", got)
	case <-time.After(200 * time.Millisecond):
	}
	s.End()
	if got := <-done; got != (answer{"1\n", 0}) {
		t.Errorf("pidwait = %+v", got)
	}
}
