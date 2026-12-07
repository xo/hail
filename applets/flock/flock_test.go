package flock

import (
	"bytes"
	"context"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applet/applettest"
	"github.com/xo/hail/applets/truefalse"
	"github.com/xo/hail/vfs"
)

// programs are the programs that the cases of flock run.
var programs = applettest.Programs{"true": truefalse.True, "false": truefalse.False}

// TestGolden runs the cases of flock and compares the answers with flock of
// util-linux.
func TestGolden(t *testing.T) {
	applettest.GoldenRunner(t, Flock, "flock", programs)
}

// heldLocks is a part Locks in which the lock on every file is held by
// another process, until free is set.
type heldLocks struct {
	tries int
	free  int
	last  applet.Lock
}

func (h *heldLocks) TryLock(_ any, l applet.Lock) (bool, error) {
	h.tries++
	h.last = l
	return h.free > 0 && h.tries >= h.free, nil
}

// fakeClock is a clock whose sleep moves the time on at once.
type fakeClock struct {
	now time.Time
}

func (c *fakeClock) Now() time.Time {
	return c.now
}

func (c *fakeClock) Sleep(_ context.Context, d time.Duration) error {
	c.now = c.now.Add(d)
	return nil
}

// recorder is a runner that records the program that it runs.
type recorder struct {
	argv []string
	res  applet.Result
}

func (r *recorder) Run(_ context.Context, _ *applet.Invocation, argv []string) (applet.Result, error) {
	r.argv = argv
	return r.res, nil
}

// runFlock runs flock with the arguments args on a file system in memory.
func runFlock(t *testing.T, locks applet.Locker, runner applet.Runner, env []string, args ...string) (string, int) {
	t.Helper()
	mem := vfs.NewMem()
	if err := mem.Mkdir("w", 0o755); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	inv := &applet.Invocation{
		Args: append([]string{"flock"}, args...), Stdin: strings.NewReader(""),
		Stdout: &out, Stderr: &out, FS: mem, Dir: "/w", Env: env,
		Host:   applet.Host{Locks: locks, Clock: &fakeClock{now: time.Unix(1e9, 0)}},
		Runner: runner,
	}
	st := Flock.Run(context.Background(), inv).Status
	return out.String(), st
}

// TestConflict checks what flock does when another holder has the lock:
// util-linux 2.42.4 printed these messages and statuses.
func TestConflict(t *testing.T) {
	tests := []struct {
		args   []string
		free   int
		out    string
		status int
	}{
		{[]string{"-n", "f", "true"}, 0, "", 1},
		{[]string{"-n", "-E", "7", "f", "true"}, 0, "", 7},
		{[]string{"--verbose", "-n", "f", "true"}, 0, "flock: failed to get lock\n", 1},
		{[]string{"--verbose", "-w", "0.3", "f", "true"}, 0, "flock: timeout while waiting to get lock\n", 1},
		{[]string{"--verbose", "-w", "0", "f", "true"}, 0, "flock: failed to get lock\n", 1},
		{[]string{"-n", "-w", "5", "f", "true"}, 0, "", 1},
		{[]string{"--verbose", "f", "true"}, 4, "flock: getting lock took 0.035000 seconds\nflock: executing true\n", 0},
		{[]string{"-w", "10", "f", "true"}, 20, "", 0},
	}
	for _, test := range tests {
		locks := &heldLocks{free: test.free}
		out, st := runFlock(t, locks, programs, nil, test.args...)
		if out != test.out || st != test.status {
			t.Errorf("%v: got %q, %d; want %q, %d", test.args, out, st, test.out, test.status)
		}
	}
}

// TestLockKind checks the lock that the flags ask for.
func TestLockKind(t *testing.T) {
	tests := []struct {
		args []string
		want applet.Lock
	}{
		{[]string{"f"}, applet.Lock{}},
		{[]string{"-s", "f"}, applet.Lock{Kind: applet.LockShared}},
		{[]string{"-s", "-u", "f"}, applet.Lock{Kind: applet.LockUnlock}},
		{[]string{"--fcntl", "f"}, applet.Lock{Range: true}},
		{[]string{"--start", "4", "--length", "8", "f"}, applet.Lock{Range: true, Start: 4, Len: 8}},
	}
	for _, test := range tests {
		locks := &heldLocks{free: 1}
		args := append(slices.Clone(test.args), "true")
		if out, st := runFlock(t, locks, programs, nil, args...); st != 0 || out != "" {
			t.Errorf("%v: got %q, %d", test.args, out, st)
		}
		if locks.last != test.want {
			t.Errorf("%v: lock %+v, want %+v", test.args, locks.last, test.want)
		}
	}
}

// TestCommand checks the program that flock runs, and its status.
func TestCommand(t *testing.T) {
	tests := []struct {
		env  []string
		args []string
		res  applet.Result
		argv []string
		st   int
	}{
		{nil, []string{"f", "-c", "exit 3"}, applet.Exit(3), []string{"/bin/sh", "-c", "exit 3"}, 3},
		{[]string{"SHELL=/bin/bash"}, []string{"f", "--command", "x"}, applet.Exit(0), []string{"/bin/bash", "-c", "x"}, 0},
		{nil, []string{"f", "sh", "-c", "kill $$"}, applet.Killed(15), []string{"sh", "-c", "kill $$"}, 143},
	}
	for _, test := range tests {
		r := &recorder{res: test.res}
		_, st := runFlock(t, &heldLocks{free: 1}, r, test.env, test.args...)
		if st != test.st || !slices.Equal(r.argv, test.argv) {
			t.Errorf("%v: got %v, %d; want %v, %d", test.args, r.argv, st, test.argv, test.st)
		}
	}
}

// TestSystemLock takes a real lock on a file while another open file of
// the same file holds it. A lock of flock belongs to an open file, so two
// opens in one process conflict as two processes do.
func TestSystemLock(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("locks of the system are tested on Linux")
	}
	dir := t.TempDir()
	host := applet.SystemHost()
	opener := &applet.Invocation{FS: vfs.OS(), Dir: dir}
	held, err := opener.OpenFile("lock", vfs.O_RDWR|vfs.O_CREATE, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	defer held.Close()
	if got, err := host.Locks.TryLock(held, applet.Lock{}); !got || err != nil {
		t.Fatalf("first lock: %v, %v", got, err)
	}
	run := func(args ...string) int {
		var out bytes.Buffer
		inv := &applet.Invocation{
			Args: append([]string{"flock"}, args...), Stdin: strings.NewReader(""),
			Stdout: &out, Stderr: &out, FS: vfs.OS(), Dir: dir, Host: host, Runner: programs,
		}
		return Flock.Run(context.Background(), inv).Status
	}
	if st := run("-n", "lock", "true"); st != 1 {
		t.Errorf("held lock: status %d, want 1", st)
	}
	if st := run("-s", "-w", "0.05", "lock", "true"); st != 1 {
		t.Errorf("held lock, shared: status %d, want 1", st)
	}
	if st := run("--fcntl", "-n", "lock", "true"); st != 0 {
		t.Errorf("a lock of fcntl beside a lock of flock: status %d, want 0", st)
	}
	if got, err := host.Locks.TryLock(held, applet.Lock{Kind: applet.LockUnlock}); !got || err != nil {
		t.Fatalf("unlock: %v, %v", got, err)
	}
	if st := run("-n", "lock", "true"); st != 0 {
		t.Errorf("released lock: status %d, want 0", st)
	}
}
