package kill

import (
	"bytes"
	"context"
	"fmt"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applet/applettest"
	"github.com/xo/hail/applet/signame"
	"github.com/xo/hail/vfs"
)

// TestGolden runs the cases of kill and compares the answers with kill of
// util-linux.
func TestGolden(t *testing.T) {
	applettest.Golden(t, Kill)
}

// sent is one signal that the fake part Signals got.
type sent struct {
	pid int
	sig syscall.Signal
}

// signals is a part Signals that records each signal. The processes in
// live exist, and a signal other than 0 ends them.
type signals struct {
	live map[int]bool
	got  []sent
}

func (s *signals) Kill(pid int, sig syscall.Signal) error {
	if !s.live[pid] {
		return syscall.ESRCH
	}
	if sig != 0 {
		s.got = append(s.got, sent{pid, sig})
		if sig == syscall.SIGKILL {
			delete(s.live, pid)
		}
	}
	return nil
}

// fakeClock is a clock whose sleep moves the time on at once.
type fakeClock struct{ now time.Time }

func (c *fakeClock) Now() time.Time { return c.now }

func (c *fakeClock) Sleep(_ context.Context, d time.Duration) error {
	c.now = c.now.Add(d)
	return nil
}

// procs returns a /proc in memory with the processes of names, by ID, each
// of the user 1000 but 30, which is of the user 0. 20 catches SIGUSR1.
func procs(t *testing.T, names map[int]string) *applet.FileProcs {
	t.Helper()
	mem := vfs.NewMem()
	if err := mem.Mkdir("proc", 0o755); err != nil {
		t.Fatal(err)
	}
	for pid, name := range names {
		dir := fmt.Sprintf("proc/%d", pid)
		if err := mem.Mkdir(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		uid := 1000
		if pid == 30 {
			uid = 0
		}
		// The process 20 blocks CHLD and catches USR1, by the numbers of
		// the system, which differ between Linux and macOS.
		var blk, cgt uint64
		if pid == 20 {
			blk, cgt = 1<<(signal(t, "CHLD")-1), 1<<(signal(t, "USR1")-1)
		}
		files := map[string]string{
			"stat":   fmt.Sprintf("%d (%s) S 1 %d %d 0 -1 0 0 0 0 0 0 0 0 0 20 0 1 0 100 0 0\n", pid, name, pid, pid),
			"status": fmt.Sprintf("Name:\t%s\nUid:\t%d\t%d\t%d\t%d\nSigBlk:\t%016x\nSigCgt:\t%016x\n", name, uid, uid, uid, uid, blk, cgt),
		}
		for f, data := range files {
			w, err := vfs.OpenFile(mem, dir+"/"+f, vfs.O_WRONLY|vfs.O_CREATE, 0o644)
			if err != nil {
				t.Fatal(err)
			}
			w.Write([]byte(data))
			w.Close()
		}
	}
	return &applet.FileProcs{FS: mem}
}

// signal returns the number of the signal name on this system.
func signal(t *testing.T, name string) int {
	t.Helper()
	sig, ok := signame.Parse(name)
	if !ok {
		t.Fatalf("no signal %s", name)
	}
	return int(sig)
}

// users is a part Users of the user 1000.
type users struct{}

func (users) IDs() (applet.IDs, error) { return applet.IDs{UID: 1000, EUID: 1000}, nil }

func (users) LookupUser(string, int, bool) (applet.User, error) {
	return applet.User{}, applet.ErrNotFound
}

func (users) LookupGroup(string, int, bool) (applet.Group, error) {
	return applet.Group{}, applet.ErrNotFound
}

// TestSignals checks the signals that kill sends, and what it prints. The
// standard output is buffered, so a message of the standard error comes
// first in the buffer that holds both.
func TestSignals(t *testing.T) {
	names := map[int]string{10: "sleep", 11: "sleep", 20: "daemon", 30: "sleep"}
	usr1 := syscall.Signal(signal(t, "USR1"))
	tests := []struct {
		args   []string
		want   []sent
		out    string
		status int
	}{
		{[]string{"10"}, []sent{{10, 15}}, "", 0},
		{[]string{"-9", "10", "11"}, []sent{{10, 9}, {11, 9}}, "", 0},
		{[]string{"-s", "USR1", "sleep"}, []sent{{10, usr1}, {11, usr1}}, "", 0},
		{[]string{"-a", "-HUP", "sleep"}, []sent{{10, 1}, {11, 1}, {30, 1}}, "", 0},
		{[]string{"-p", "sleep"}, nil, "10\n11\n", 0},
		{[]string{"--verbose", "10", "99"}, []sent{{10, 15}}, "kill: sending signal to 99 failed: No such process\nsending signal 15 to pid 10\nsending signal 15 to pid 99\n", 64},
		{[]string{"-r", "-s", "USR1", "10", "20"}, []sent{{20, usr1}}, "", 64},
		{[]string{"-d", "20"}, nil, "Blocked: CHLD \nCaught: USR1 \n", 0},
		{[]string{"--", "-10"}, nil, "kill: sending signal to -10 failed: No such process\n", 1},
		{[]string{"--timeout", "100", "KILL", "--timeout", "100", "INT", "10"}, []sent{{10, 15}, {10, 9}}, "", 0},
	}
	for _, test := range tests {
		sigs := &signals{live: map[int]bool{10: true, 11: true, 20: true, 30: true}}
		var out bytes.Buffer
		inv := &applet.Invocation{
			Args: append([]string{"kill"}, test.args...), Stdin: strings.NewReader(""), Stdout: &out, Stderr: &out,
			Host: applet.Host{Signals: sigs, Procs: procs(t, names), Users: users{}, Clock: &fakeClock{}},
		}
		st := Kill.Run(context.Background(), inv).Status
		if !slices.Equal(sigs.got, test.want) || out.String() != test.out || st != test.status {
			t.Errorf("%v: got %v, %q, %d; want %v, %q, %d", test.args, sigs.got, out.String(), st, test.want, test.out, test.status)
		}
	}
}
