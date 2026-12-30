package waitpid

import (
	"context"
	"errors"
	"fmt"
	"runtime"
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

// TestMain lets the binary of the tests be a process that waitpid waits for.
func TestMain(m *testing.M) {
	applettest.SelfMain(m, Waitpid)
}

// TestGolden runs the cases of waitpid and compares the answers with waitpid of
// util-linux.
func TestGolden(t *testing.T) {
	applettest.Golden(t, Waitpid)
}

// fake is a part Exits with the processes 10 to 19, whose inodes are 110 to 119.
// Each call of Wait ends the processes of the next element of ends.
type fake struct {
	inodes bool
	ends   [][]int
	pids   []int
	waits  int
}

func (f *fake) Watch() (applet.ExitSet, error) { return f, nil }

func (f *fake) Add(pid int) (uint64, error) {
	switch {
	case pid == 9:
		return 0, syscall.EPERM
	case pid < 10 || pid > 19:
		return 0, syscall.ESRCH
	}
	f.pids = append(f.pids, pid)
	if f.inodes {
		return uint64(pid + 100), nil
	}
	return 0, nil
}

func (f *fake) Wait(time.Duration) ([]int, error) {
	if f.waits++; f.waits > 1000 {
		return nil, errors.New("too many waits")
	}
	if len(f.ends) == 0 {
		return nil, nil
	}
	var out []int
	for i, pid := range f.pids {
		if slices.Contains(f.ends[0], pid) {
			out = append(out, i)
		}
	}
	f.ends = f.ends[1:]
	return out, nil
}

func (*fake) Close() error { return nil }

// call runs waitpid.
func call(ctx context.Context, exits applet.Exits, args ...string) (stdout, stderr string, status int) {
	return callIn(ctx, vfs.NewMem(), exits, args...)
}

// callIn runs waitpid on a system with the files of mem.
func callIn(ctx context.Context, mem *vfs.Mem, exits applet.Exits, args ...string) (stdout, stderr string, status int) {
	var out, errs strings.Builder
	res := Waitpid.Run(ctx, &applet.Invocation{
		Args: append([]string{"waitpid"}, args...), Applet: "waitpid", Env: append(applet.Environ{"LC_ALL=C"}, applettest.NumericEnv(mem)...), FS: mem, Dir: "/",
		Stdin: strings.NewReader(""), Stdout: &out, Stderr: &errs, Host: applet.Host{Exits: exits},
	})
	return out.String(), errs.String(), res.Status
}

// TestWait waits for fake processes.
func TestWait(t *testing.T) {
	for _, tt := range []struct {
		args, stdout, stderr string
		ends                 [][]int
		status, waits        int
		noInodes             bool
	}{
		{args: "10", ends: [][]int{{}, {10}}, waits: 2},
		{args: "-v 10 11", ends: [][]int{{11}, {}, {10}}, stdout: "PID 11 finished\nPID 10 finished\n", waits: 3},
		{args: "-v -c 1 10 11", ends: [][]int{{11}}, stdout: "PID 11 finished\n", waits: 1},
		{args: "-v -c 2 10 11 12", ends: [][]int{{10, 11, 12}}, stdout: "PID 10 finished\nPID 11 finished\n", waits: 1},
		{args: "-v -e 10 30", ends: [][]int{{10}}, stdout: "PID 10 finished\n", stderr: "waitpid: PID 30 has exited, skipping\n", waits: 1},
		{args: "-e 30 31"},
		{args: "10 30", stderr: "waitpid: could not open PID 30: No such process\n", status: 1},
		{args: "9", stderr: "waitpid: could not open PID 9: Operation not permitted\n", status: 1},
		{args: "10:110", ends: [][]int{{10}}, waits: 1},
		{args: "10:111", stderr: "waitpid: could not open PID 10: No such process\n", status: 1},
		// The process that has the ID now is another one, and does not
		// count.
		{args: "-v -e 10:111 11", ends: [][]int{{10}, {11}}, stdout: "PID 11 finished\n", stderr: "waitpid: PID 10 has exited, skipping\n", waits: 2},
		{args: "10:110", noInodes: true, stderr: "waitpid: this system has no inode for a process, so PID:INODE does not work\n", status: 2},
	} {
		f := &fake{ends: tt.ends, inodes: !tt.noInodes}
		stdout, stderr, status := call(t.Context(), f, strings.Fields(tt.args)...)
		if stdout != tt.stdout || stderr != tt.stderr || status != tt.status || f.waits != tt.waits {
			t.Errorf("waitpid %s = %d, %q, %q after %d waits\nwant %d, %q, %q after %d", tt.args, status, stdout, stderr, f.waits, tt.status, tt.stdout, tt.stderr, tt.waits)
		}
	}
}

// TestStops ends the wait with the context, and gives a message on a system that
// cannot wait.
func TestStops(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, _, status := call(ctx, &fake{}, "10"); status == 0 {
		t.Error("a canceled wait ended with the status 0")
	}
	if _, stderr, status := call(t.Context(), nil, "10"); status != 2 || stderr != "waitpid: this system does not tell when a process ends that is not a child\n" {
		t.Errorf("waitpid without the part Exits = %d, %q", status, stderr)
	}
}

// waits reports whether the system can wait for a process that is no child.
func waits() bool {
	switch runtime.GOOS {
	case "linux", "darwin", "windows", "freebsd", "netbsd", "openbsd":
		return true
	}
	return false
}

// TestProcess waits for processes of the system. waitpid is a process of its own,
// so they are not its children.
func TestProcess(t *testing.T) {
	a, b := applettest.Sleeper(t), applettest.Sleeper(t)
	pidA, pidB := strconv.Itoa(a.Pid), strconv.Itoa(b.Pid)
	if !waits() {
		if _, stderr, status := applettest.SelfRun(t, applettest.Alone, "waitpid", nil, pidA); status != 2 {
			t.Errorf("waitpid = %d, %q", status, stderr)
		}
		return
	}
	stdout, stderr, status := applettest.SelfRun(t, applettest.Alone, "waitpid", nil, "-v", "-t", "0.2", pidA, pidB)
	if stdout != "Timeout expired\n" || stderr != "" || status != 3 {
		t.Errorf("waitpid -t = %d, %q, %q", status, stdout, stderr)
	}
	type answer struct {
		stdout, stderr string
		status         int
	}
	done := make(chan answer, 1)
	go func() {
		stdout, stderr, status := call(t.Context(), applet.SystemHost().Exits, "-v", "-c", "1", pidA, pidB)
		done <- answer{stdout, stderr, status}
	}()
	// waitpid waits at least for a moment. When it does not, the test sees it
	// here on most runs, and never fails without a reason.
	select {
	case got := <-done:
		t.Fatalf("waitpid did not wait: %+v", got)
	case <-time.After(200 * time.Millisecond):
	}
	b.End()
	if got, want := <-done, (answer{fmt.Sprintf("PID %s finished\n", pidB), "", 0}); got != want {
		t.Errorf("waitpid -c 1 = %+v, want %+v", got, want)
	}
	stdout, stderr, status = call(t.Context(), applet.SystemHost().Exits, "-v", "-e", pidB)
	if stdout != "" || stderr != "waitpid: PID "+pidB+" has exited, skipping\n" || status != 0 {
		t.Errorf("waitpid -e = %d, %q, %q", status, stdout, stderr)
	}
	stdout, stderr, status = call(t.Context(), applet.SystemHost().Exits, pidB)
	if want := "waitpid: could not open PID " + pidB + ": No such process\n"; stdout != "" || stderr != want || status != 1 {
		t.Errorf("waitpid = %d, %q, %q, want %q", status, stdout, stderr, want)
	}
}

// TestInode waits for a process by its inode on Linux.
func TestInode(t *testing.T) {
	s := applettest.Sleeper(t)
	set, err := applet.SystemHost().Exits.Watch()
	if err != nil {
		t.Skip(err)
	}
	defer set.Close()
	inode, err := set.Add(s.Pid)
	if err != nil {
		t.Fatal(err)
	}
	if inode == 0 {
		t.Skip("this system has no inode for a process")
	}
	for n, want := range map[uint64]int{inode: 3, inode + 1: 1} {
		if _, stderr, status := call(t.Context(), applet.SystemHost().Exits, "-t", "0.1", fmt.Sprintf("%d:%d", s.Pid, n)); status != want {
			t.Errorf("waitpid with the inode %d of %d = %d, %q, want %d", n, inode, status, stderr, want)
		}
	}
}

// TestNumeric reads the seconds of -t in a locale with a comma as the decimal
// sign. util-linux takes no point there.
func TestNumeric(t *testing.T) {
	mem := vfs.NewMem()
	applettest.CommaLocale(t, mem)
	if stdout, stderr, status := callIn(t.Context(), mem, &fake{ends: [][]int{{10}}}, "-t", "60,5", "10"); stdout != "" || stderr != "" || status != 0 {
		t.Errorf("a comma = %d, %q, %q", status, stdout, stderr)
	}
	if _, stderr, status := callIn(t.Context(), mem, &fake{}, "-t", "0.2", "10"); stderr != "waitpid: invalid timeout: '0.2'\n" || status != 1 {
		t.Errorf("a point = %d, %q", status, stderr)
	}
}
