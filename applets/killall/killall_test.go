package killall

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"testing"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applet/applettest"
	"github.com/xo/hail/applet/signame"
	"github.com/xo/hail/regex"
	"github.com/xo/hail/vfs"
)

// TestGolden runs the cases of killall and compares the answers with
// killall of psmisc.
func TestGolden(t *testing.T) {
	applettest.Golden(t, Killall)
}

// fakeProcs returns a /proc in memory with a few processes.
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
	if err := mem.Mkdir("proc", 0o755); err != nil {
		t.Fatal(err)
	}
	write("proc/uptime", "1000.00 1.00\n")
	for _, p := range []struct {
		pid, pgrp, uid, start int
		comm, exe, cmdline    string
	}{
		{10, 10, 1000, 100, "sleep", "/usr/bin/sleep", "sleep\x0030\x00"},
		{11, 10, 1000, 990, "sleep", "/usr/bin/sleep", "sleep\x0031\x00"},
		{20, 20, 0, 5, "averylongproces", "/opt/averylongprocessname", "/opt/averylongprocessname\x00"},
		{30, 30, 1000, 500, "Vim", "/usr/bin/vim", "Vim\x00"},
	} {
		dir := fmt.Sprintf("proc/%d", p.pid)
		if err := mem.Mkdir(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		write(dir+"/stat", fmt.Sprintf("%d (%s) S 1 %d %d 0 -1 0 0 0 0 0 0 0 0 0 20 0 1 0 %d 0 0\n", p.pid, p.comm, p.pgrp, p.pgrp, p.start*100))
		write(dir+"/status", fmt.Sprintf("Name:\t%s\nUid:\t%d\t%d\t%d\t%d\n", p.comm, p.uid, p.uid, p.uid, p.uid))
		write(dir+"/cmdline", p.cmdline)
		if err := mem.Symlink(p.exe, dir+"/exe"); err != nil {
			t.Fatal(err)
		}
	}
	return &applet.FileProcs{FS: mem}
}

// sent is one signal that the fake part Signals got.
type sent struct {
	pid int
	sig syscall.Signal
}

// signals records the signals, and refuses them for the process 20.
type signals struct{ got []sent }

func (s *signals) Kill(pid int, sig syscall.Signal) error {
	if pid == 20 {
		return syscall.EPERM
	}
	if sig == 0 {
		// Every process has ended when killall -w asks.
		return syscall.ESRCH
	}
	s.got = append(s.got, sent{pid, sig})
	return nil
}

// users is a part Users with the user ken, 1000.
type users struct{}

func (users) IDs() (applet.IDs, error) { return applet.IDs{UID: 1000, EUID: 1000}, nil }

func (users) LookupUser(name string, _ int, _ bool) (applet.User, error) {
	if name == "ken" {
		return applet.User{Name: "ken", UID: 1000}, nil
	}
	return applet.User{}, applet.ErrNotFound
}

func (users) LookupGroup(string, int, bool) (applet.Group, error) {
	return applet.Group{}, applet.ErrNotFound
}

// TestSignals checks the signals that killall sends.
func TestSignals(t *testing.T) {
	// USR1 has the number 10 on Linux and 30 on macOS.
	usr1, ok := signame.Parse("USR1")
	if !ok {
		t.Fatal("no signal USR1")
	}
	// Windows does not tell vim from Vim.
	vim, noVim, vimStatus := []sent(nil), "vim: no process found\n", 1
	if runtime.GOOS == "windows" {
		vim, noVim, vimStatus = []sent{{30, 15}}, "", 0
	}
	tests := []struct {
		args   []string
		want   []sent
		errOut string
		status int
	}{
		{[]string{"sleep"}, []sent{{10, 15}, {11, 15}}, "", 0},
		{[]string{"-9", "-v", "sleep"}, []sent{{10, 9}, {11, 9}}, "Killed sleep(10) with signal 9\nKilled sleep(11) with signal 9\n", 0},
		{[]string{"-g", "sleep"}, []sent{{-10, 15}}, "", 0},
		{[]string{"-o", "10m", "sleep"}, []sent{{10, 15}}, "", 0},
		{[]string{"-y", "1m", "sleep"}, []sent{{11, 15}}, "", 0},
		{[]string{"vim"}, vim, noVim, vimStatus},
		{[]string{"-I", "vim"}, []sent{{30, 15}}, "", 0},
		{[]string{"-r", "sl.*"}, []sent{{10, 15}, {11, 15}}, "", 0},
		{[]string{"/usr/bin/vim"}, nil, "/usr/bin/vim: No such file or directory\n", 1},
		{[]string{"-u", "ken", "-s", "USR1", "sleep", "Vim"}, []sent{{10, usr1}, {11, usr1}, {30, usr1}}, "", 0},
		{[]string{"averylongprocessname"}, nil, "averylongproces(20): Operation not permitted\naverylongprocessname: no process found\n", 1},
		{[]string{"averylongprocessname_other"}, nil, "averylongprocessname_other: no process found\n", 1},
		{[]string{"-i", "sleep"}, []sent{{11, 15}}, "Kill sleep(10) ? (y/N) Kill sleep(11) ? (y/N) ", 0},
	}
	for _, test := range tests {
		sigs := &signals{}
		var out, errOut bytes.Buffer
		inv := &applet.Invocation{
			Args: append([]string{"killall"}, test.args...), Stdin: strings.NewReader("n\ny\n"), Stdout: &out, Stderr: &errOut,
			FS: vfs.NewMem(), Dir: "/", Host: applet.Host{Procs: fakeProcs(t), Signals: sigs, Users: users{}},
		}
		st := Killall.Run(context.Background(), inv).Status
		if !slices.Equal(sigs.got, test.want) || errOut.String() != test.errOut || st != test.status || out.Len() > 0 {
			t.Errorf("%v: got %v, %q, %d; want %v, %q, %d", test.args, sigs.got, errOut.String(), st, test.want, test.errOut, test.status)
		}
	}
}

// noPrograms is a part Procs of a system that does not tell the program of a
// process, such as OpenBSD.
type noPrograms struct{ applet.Procs }

func (noPrograms) ReadLink(int, string) (string, error) {
	return "", errors.ErrUnsupported
}

// TestNoPrograms checks that killall does not say that no process runs a
// program when the system does not tell the programs.
func TestNoPrograms(t *testing.T) {
	mem := vfs.NewMem()
	f, err := vfs.OpenFile(mem, "vim", vfs.O_WRONLY|vfs.O_CREATE, 0o755)
	if err != nil {
		t.Fatal(err)
	}
	f.Close()
	sigs := &signals{}
	var out, errOut bytes.Buffer
	inv := &applet.Invocation{
		Args: []string{"killall", "/vim", "sleep"}, Stdin: strings.NewReader(""), Stdout: &out, Stderr: &errOut,
		FS: mem, Dir: "/", Host: applet.Host{Procs: noPrograms{fakeProcs(t)}, Signals: sigs, Users: users{}},
	}
	st := Killall.Run(context.Background(), inv).Status
	if want := "/vim: cannot read the programs of the processes: Unsupported operation\n"; errOut.String() != want || st != 1 {
		t.Errorf("got %q, status %d, want %q", errOut.String(), st, want)
	}
	if want := []sent{{10, 15}, {11, 15}}; !slices.Equal(sigs.got, want) {
		t.Errorf("sent %v, want %v", sigs.got, want)
	}
}

// TestUsage checks the status of a usage error, whose help killall writes
// to the standard error.
func TestUsage(t *testing.T) {
	for _, args := range [][]string{{}, {"--bogus"}, {"-o", "1q", "x"}} {
		var out, errOut bytes.Buffer
		inv := &applet.Invocation{Args: append([]string{"killall"}, args...), Stdin: strings.NewReader(""), Stdout: &out, Stderr: &errOut}
		if st := Killall.Run(context.Background(), inv).Status; st != 1 || out.Len() > 0 || errOut.Len() == 0 {
			t.Errorf("%v: status %d, %q, %q", args, st, out.String(), errOut.String())
		}
	}
}

// TestSearchLimit checks that killall sends no signal after a search that
// takes too many steps (D120).
func TestSearchLimit(t *testing.T) {
	old := regex.SetDefaultLimit(1)
	defer regex.SetDefaultLimit(old)
	const msg = ": the regular expression takes too many steps\n"
	for _, args := range [][]string{{"-r", `(.).*\2`}, {"-r", "-g", `(.)\2`}} {
		want := args[len(args)-1] + msg
		sigs := &signals{}
		var out bytes.Buffer
		inv := &applet.Invocation{
			Args: append([]string{"killall"}, args...), Stdin: strings.NewReader(""), Stdout: &out, Stderr: &out,
			FS: vfs.NewMem(), Dir: "/", Host: applet.Host{Procs: fakeProcs(t), Signals: sigs, Users: users{}},
		}
		st := Killall.Run(context.Background(), inv).Status
		if len(sigs.got) != 0 || out.String() != want || st != 1 {
			t.Errorf("%v: got %v, %q, %d, want no signal, %q, 1", args, sigs.got, out.String(), st, want)
		}
	}
}
