package fuser

import (
	"bytes"
	"context"
	"fmt"
	"slices"
	"strings"
	"syscall"
	"testing"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applet/applettest"
	"github.com/xo/hail/vfs"
)

// TestGolden runs the cases of fuser and compares the answers with fuser of
// psmisc.
func TestGolden(t *testing.T) {
	applettest.Golden(t, Fuser)
}

// fakeProcs returns a /proc in memory in which the process 2400 has its
// working folder in /w, and the process 3100 has /w/f open to write.
func fakeProcs(t *testing.T) *applet.FileProcs {
	t.Helper()
	mem := vfs.NewMem()
	write := func(name, data string) {
		f, err := vfs.OpenFile(mem, name, vfs.O_WRONLY|vfs.O_CREATE, 0o644)
		if err != nil {
			t.Fatal(err)
		}
		f.Write([]byte(data))
		f.Close()
	}
	link := func(target, name string) {
		if err := mem.Symlink(target, name); err != nil {
			t.Fatal(err)
		}
	}
	for _, d := range []string{"proc", "proc/net", "proc/2400", "proc/2400/fd", "proc/3100", "proc/3100/fd", "proc/3100/fdinfo"} {
		if err := mem.Mkdir(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	write("proc/2400/stat", "2400 (bash) S 1 2400 2400 0 -1 0\n")
	write("proc/2400/status", "Name:\tbash\nUid:\t1000\t1000\t1000\t1000\n")
	link("/w", "proc/2400/cwd")
	link("/", "proc/2400/root")
	link("/usr/bin/bash", "proc/2400/exe")
	write("proc/3100/stat", "3100 (sleep) S 1 3100 3100 0 -1 0\n")
	write("proc/3100/status", "Name:\tsleep\nUid:\t0\t0\t0\t0\n")
	link("/", "proc/3100/cwd")
	link("/w/f", "proc/3100/fd/1")
	link("socket:[777]", "proc/3100/fd/3")
	write("proc/3100/fdinfo/1", "pos:\t0\nflags:\t0100001\n")
	write("proc/net/tcp", "  sl  local_address rem_address   st tx_queue rx_queue tr tm->when retrnsmt   uid  timeout inode\n"+
		"   0: 00000000:0050 00000000:0000 0A 00000000:00000000 00:00000000 00000000     0        0 777 1\n")
	return &applet.FileProcs{FS: mem}
}

// users names the users 0 and 1000.
type users struct{}

func (users) IDs() (applet.IDs, error) { return applet.IDs{}, nil }

func (users) LookupUser(_ string, uid int, _ bool) (applet.User, error) {
	switch uid {
	case 0:
		return applet.User{Name: "root"}, nil
	case 1000:
		return applet.User{Name: "ken", UID: 1000}, nil
	}
	return applet.User{}, applet.ErrNotFound
}

func (users) LookupGroup(string, int, bool) (applet.Group, error) {
	return applet.Group{}, applet.ErrNotFound
}

// signals records the processes that get a signal.
type signals struct{ got []int }

func (s *signals) Kill(pid int, _ syscall.Signal) error {
	s.got = append(s.got, pid)
	return nil
}

// TestUses checks what fuser writes for the processes in memory: the IDs
// to the standard output, the rest to the standard error, as psmisc 23.7
// writes them.
func TestUses(t *testing.T) {
	tests := []struct {
		args        []string
		out, errOut string
		status      int
		killed      []int
	}{
		{[]string{"."}, "  2400", "/w:                 c\n", 0, nil},
		{[]string{"f"}, "  3100", "/w/f:               \n", 0, nil},
		{[]string{"-u", ".", "f"}, "  2400  3100", "/w:                 c(ken)\n/w/f:               (root)\n", 0, nil},
		{[]string{"-v", "f"}, "", "                     USER        PID ACCESS COMMAND\n/w/f:                root       3100 F.... sleep\n", 0, nil},
		{[]string{"80/tcp"}, "  3100", "80/tcp:             \n", 0, nil},
		{[]string{"-n", "tcp", "81"}, "", "", 1, nil},
		{[]string{"-k", "f"}, "  3100", "/w/f:               \n", 0, []int{3100}},
		{[]string{"-k", "-w", "."}, "  2400", "/w:                 c\n", 0, nil},
		{[]string{"-s", "f"}, "", "", 0, nil},
	}
	for _, test := range tests {
		mem := vfs.NewMem()
		if err := mem.Mkdir("w", 0o755); err != nil {
			t.Fatal(err)
		}
		f, err := vfs.OpenFile(mem, "w/f", vfs.O_WRONLY|vfs.O_CREATE, 0o644)
		if err != nil {
			t.Fatal(err)
		}
		f.Close()
		sigs := &signals{}
		var out, errOut bytes.Buffer
		inv := &applet.Invocation{
			Args: append([]string{"fuser"}, test.args...), Stdin: strings.NewReader(""), Stdout: &out, Stderr: &errOut,
			FS: mem, Dir: "/w", Host: applet.Host{Procs: fakeProcs(t), Users: users{}, Signals: sigs},
		}
		st := Fuser.Run(context.Background(), inv).Status
		if out.String() != test.out || errOut.String() != test.errOut || st != test.status || !slices.Equal(sigs.got, test.killed) {
			t.Errorf("%v: got %q, %q, %d, %v; want %q, %q, %d, %v", test.args, out.String(), errOut.String(), st, sigs.got,
				test.out, test.errOut, test.status, test.killed)
		}
	}
}

// TestUsage checks the status of a usage error.
func TestUsage(t *testing.T) {
	for _, args := range [][]string{{}, {"--bogus", "f"}, {"-z", "f"}, {"-a", "-s", "f"}} {
		var out, errOut bytes.Buffer
		inv := &applet.Invocation{Args: append([]string{"fuser"}, args...), Stdin: strings.NewReader(""), Stdout: &out, Stderr: &errOut}
		if st := Fuser.Run(context.Background(), inv).Status; st != 1 || out.Len() > 0 || errOut.Len() == 0 {
			t.Errorf("%v: status %d, %q, %q", args, st, out.String(), fmt.Sprint(errOut.String()))
		}
	}
}
