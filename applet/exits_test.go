package applet_test

import (
	"errors"
	"os"
	"runtime"
	"slices"
	"syscall"
	"testing"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applet/applettest"
)

// watch returns an empty set of processes of the system. It skips the test where
// the system has none, and fails on the systems that must have one.
func watch(t *testing.T) applet.ExitSet {
	t.Helper()
	set, err := applet.SystemHost().Exits.Watch()
	if err != nil {
		switch runtime.GOOS {
		case "linux", "darwin", "windows", "freebsd", "netbsd", "openbsd":
			t.Fatal(err)
		}
		t.Skip(err)
	}
	t.Cleanup(func() { _ = set.Close() })
	return set
}

// waitFor calls Wait until count processes ended, or for half a minute.
func waitFor(t *testing.T, set applet.ExitSet, count int) []int {
	t.Helper()
	var all []int
	for end := time.Now().Add(30 * time.Second); len(all) < count && time.Now().Before(end); {
		ended, err := set.Wait(100 * time.Millisecond)
		if err != nil {
			t.Fatal(err)
		}
		all = append(all, ended...)
	}
	return all
}

// TestExits watches processes of the system, more of them than one call of
// Windows takes.
func TestExits(t *testing.T) {
	const count = 70
	set := watch(t)
	list := make([]*applettest.Sleep, count)
	for i := range list {
		list[i] = applettest.Sleeper(t)
		inode, err := set.Add(list[i].Pid)
		if err != nil {
			t.Fatalf("Add of the process %d: %v", i, err)
		}
		if (inode != 0) != (runtime.GOOS == "linux") {
			t.Errorf("the process %d has the inode %d", i, inode)
		}
	}
	if ended, err := set.Wait(10 * time.Millisecond); len(ended) != 0 || err != nil {
		t.Fatalf("Wait = %v, %v before a process ended", ended, err)
	}
	for _, i := range []int{69, 0, 33} {
		list[i].End()
		if got := waitFor(t, set, 1); !slices.Equal(got, []int{i}) {
			t.Fatalf("Wait = %v after the process %d ended", got, i)
		}
	}
	for _, s := range list {
		s.End()
	}
	got := waitFor(t, set, count-3)
	slices.Sort(got)
	if len(slices.Compact(got)) != count-3 || slices.Contains(got, 0) {
		t.Errorf("Wait gave %d processes: %v", len(got), got)
	}
	if ended, err := set.Wait(0); len(ended) != 0 || err != nil {
		t.Errorf("Wait = %v, %v after every process ended", ended, err)
	}
}

// TestExitsMissing adds processes that are not there.
func TestExitsMissing(t *testing.T) {
	set := watch(t)
	s := applettest.Sleeper(t)
	s.End()
	for _, pid := range []int{s.Pid, 1<<31 - 1} {
		if _, err := set.Add(pid); !errors.Is(err, syscall.ESRCH) {
			t.Errorf("Add(%d) = %v, want an error that wraps ESRCH", pid, err)
		}
	}
	if ended, err := set.Wait(10 * time.Millisecond); len(ended) != 0 || err != nil {
		t.Errorf("Wait of an empty set = %v, %v", ended, err)
	}
	// A process that ended after Add counts, also when Wait comes later.
	s = applettest.Sleeper(t)
	if _, err := set.Add(s.Pid); err != nil {
		t.Fatal(err)
	}
	s.End()
	if got := waitFor(t, set, 1); !slices.Equal(got, []int{0}) {
		t.Errorf("Wait = %v", got)
	}
}

// TestProcLimits reads the limits of the caller and of another process, and
// changes the ones of the other process on Linux.
func TestProcLimits(t *testing.T) {
	part := applet.SystemHost().ProcLimits
	soft, hard, err := part.ProcLimit(0, applet.OpenFiles)
	if runtime.GOOS == "windows" || runtime.GOOS == "js" || runtime.GOOS == "wasip1" {
		if !errors.Is(err, errors.ErrUnsupported) {
			t.Errorf("ProcLimit = %d, %d, %v, want an error that wraps ErrUnsupported", soft, hard, err)
		}
		return
	}
	if err != nil || soft == 0 || soft > hard {
		t.Errorf("ProcLimit(0) = %d, %d, %v", soft, hard, err)
	}
	if s, h, err := part.ProcLimit(os.Getpid(), applet.OpenFiles); err != nil || s != soft || h != hard {
		t.Errorf("ProcLimit of the own process = %d, %d, %v, want %d, %d", s, h, err, soft, hard)
	}
	pid := applettest.Sleeper(t).Pid
	_, hard, err = part.ProcLimit(pid, applet.StackSize)
	if runtime.GOOS != "linux" {
		if err2 := part.SetProcLimit(pid, applet.StackSize, 1, 1); !errors.Is(err, errors.ErrUnsupported) || !errors.Is(err2, errors.ErrUnsupported) {
			t.Errorf("the errors for another process are %v and %v", err, err2)
		}
		return
	}
	if err != nil {
		t.Fatal(err)
	}
	if err := part.SetProcLimit(pid, applet.StackSize, 1<<20, hard); err != nil {
		t.Fatal(err)
	}
	if s, h, err := part.ProcLimit(pid, applet.StackSize); err != nil || s != 1<<20 || h != hard {
		t.Errorf("ProcLimit = %d, %d, %v after the change", s, h, err)
	}
	if err := part.SetProcLimit(1<<31-1, applet.StackSize, 1, 1); !errors.Is(err, syscall.ESRCH) {
		t.Errorf("SetProcLimit of no process = %v", err)
	}
}
