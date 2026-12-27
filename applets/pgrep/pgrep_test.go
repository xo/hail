package pgrep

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
	"github.com/xo/hail/regex"
	"github.com/xo/hail/vfs"
)

// TestGolden runs the cases of pgrep and compares the answers with pgrep of
// procps-ng.
func TestGolden(t *testing.T) {
	applettest.Golden(t, Pgrep)
}

// TestGoldenPkill runs the cases of pkill and compares the answers with
// pkill of procps-ng.
func TestGoldenPkill(t *testing.T) {
	applettest.Golden(t, Pkill)
}

// task is a process of the /proc in memory.
type task struct {
	pid, ppid, pgrp, sid, uid int
	comm, state               string
	tty, start                int
	cmdline                   []string
}

// tasks are the processes of the tests.
var tasks = []task{
	{1, 0, 1, 1, 0, "init", "S", 0, 1, []string{"/sbin/init"}},
	{100, 1, 100, 100, 1000, "bash", "S", 34817, 500, []string{"-bash"}},
	{200, 100, 200, 100, 1000, "sleep", "S", 34817, 900, []string{"sleep", "30"}},
	{201, 100, 201, 100, 1000, "sleep", "R", 34817, 950, []string{"sleep", "it's 1"}},
	{300, 1, 300, 300, 0, "kworker/0:1", "I", 0, 2, nil},
	{400, 1, 400, 400, 33, "nginx", "Z", 0, 700, nil},
}

// fakeProcs returns a /proc in memory with the tasks.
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
	write("proc/uptime", "1000.00 2000.00\n")
	for _, k := range tasks {
		dir := fmt.Sprintf("proc/%d", k.pid)
		if err := mem.Mkdir(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		write(dir+"/stat", fmt.Sprintf("%d (%s) %s %d %d %d %d -1 0 0 0 0 0 0 0 0 0 20 0 1 0 %d 0 0\n",
			k.pid, k.comm, k.state, k.ppid, k.pgrp, k.sid, k.tty, k.start*100))
		write(dir+"/status", fmt.Sprintf("Name:\t%s\nUid:\t%d\t%d\t%d\t%d\nGid:\t%d\t%d\t%d\t%d\n", k.comm, k.uid, k.uid, k.uid, k.uid, k.uid, k.uid, k.uid, k.uid))
		var cmd string
		for _, a := range k.cmdline {
			cmd += a + "\x00"
		}
		write(dir+"/cmdline", cmd)
	}
	return &applet.FileProcs{FS: mem}
}

// sent is one signal that the fake part Signals got.
type sent struct {
	pid int
	sig syscall.Signal
}

// signals records the signals, and refuses them for the processes of root.
type signals struct{ got []sent }

func (s *signals) Kill(pid int, sig syscall.Signal) error {
	if pid == 1 || pid == 300 {
		return syscall.EPERM
	}
	s.got = append(s.got, sent{pid, sig})
	return nil
}

// TestMatch checks what pgrep and pkill find in the /proc in memory, and
// the signals that pkill sends.
func TestMatch(t *testing.T) {
	tests := []struct {
		cmd    *applet.Command
		args   []string
		out    string
		status int
		sigs   []sent
	}{
		{Pgrep, []string{"sleep"}, "200\n201\n", 0, nil},
		{Pgrep, []string{"-d,", "sleep"}, "200,201\n", 0, nil},
		{Pgrep, []string{"-l", "^k"}, "300 kworker/0:1\n", 0, nil},
		{Pgrep, []string{"-a", "sleep|init"}, "1 /sbin/init\n200 sleep 30\n201 sleep it's 1\n", 0, nil},
		{Pgrep, []string{"-a", "-Q", "sleep"}, "200 sleep 30\n201 sleep 'it'\\''s 1'\n", 0, nil},
		{Pgrep, []string{"-a", "kworker"}, "300 kworker/0:1\n", 0, nil},
		{Pgrep, []string{"-c", "-u", "1000"}, "3\n", 0, nil},
		{Pgrep, []string{"-n", "sleep"}, "201\n", 0, nil},
		{Pgrep, []string{"-o", "-u", "1000"}, "100\n", 0, nil},
		{Pgrep, []string{"-x", "sleep"}, "200\n201\n", 0, nil},
		{Pgrep, []string{"-x", "slee"}, "", 1, nil},
		{Pgrep, []string{"-i", "BASH"}, "100\n", 0, nil},
		{Pgrep, []string{"-f", "30$"}, "200\n", 0, nil},
		{Pgrep, []string{"-P", "100"}, "200\n201\n", 0, nil},
		{Pgrep, []string{"-s", "100", "-v", "sleep"}, "1\n100\n300\n400\n", 0, nil},
		{Pgrep, []string{"-t", "pts/1"}, "100\n200\n201\n", 0, nil},
		{Pgrep, []string{"-r", "RZ"}, "201\n400\n", 0, nil},
		{Pgrep, []string{"-O", "400", "-u", "1000"}, "100\n", 0, nil},
		{Pgrep, []string{"-g", "200,201", "-r", "S"}, "200\n", 0, nil},
		{Pgrep, []string{"-p", "1,400"}, "1\n400\n", 0, nil},
		{Pkill, []string{"sleep"}, "", 0, []sent{{200, 15}, {201, 15}}},
		{Pkill, []string{"-9", "-e", "bash"}, "bash killed (pid 100)\n", 0, []sent{{100, 9}}},
		{Pkill, []string{"-HUP", "-c", "-P", "100"}, "2\n", 0, []sent{{200, 1}, {201, 1}}},
		{Pkill, []string{"-c", "-P", "100", "-HUP"}, "2\n", 0, []sent{{200, 1}, {201, 1}}},
		{Pkill, []string{"-e", "-9", "bash"}, "bash killed (pid 100)\n", 0, []sent{{100, 9}}},
		{Pkill, []string{"--signal", "USR1", "init"}, "pkill: killing pid 1 failed: Operation not permitted\n", 3, nil},
	}
	for _, test := range tests {
		sigs := &signals{}
		var out bytes.Buffer
		inv := &applet.Invocation{
			Args: append([]string{test.cmd.Name}, test.args...), Stdin: strings.NewReader(""), Stdout: &out, Stderr: &out,
			Env: applet.Environ{"LC_ALL=C"}, Host: applet.Host{Procs: fakeProcs(t), Signals: sigs},
		}
		st := test.cmd.Run(context.Background(), inv).Status
		if out.String() != test.out || st != test.status || !slices.Equal(sigs.got, test.sigs) {
			t.Errorf("%s %v: got %q, %d, %v; want %q, %d, %v", test.cmd.Name, test.args, out.String(), st, sigs.got, test.out, test.status, test.sigs)
		}
	}
}

// TestUsage checks the status of a usage error, whose help pgrep writes to
// the standard error.
func TestUsage(t *testing.T) {
	for _, args := range [][]string{{"--bogus"}, {"-z"}, {"-n", "-o", "x"}, {"--signal", "x", "y"}} {
		var out, errOut bytes.Buffer
		inv := &applet.Invocation{Args: append([]string{"pgrep"}, args...), Stdin: strings.NewReader(""), Stdout: &out, Stderr: &errOut}
		if st := Pgrep.Run(context.Background(), inv).Status; st != 2 || out.Len() > 0 || errOut.Len() == 0 {
			t.Errorf("%v: status %d, %q, %q", args, st, out.String(), errOut.String())
		}
	}
}

// TestSearchLimit checks that a search that takes too many steps is an error,
// and that pkill sends no signal then (D120).
func TestSearchLimit(t *testing.T) {
	old := regex.SetDefaultLimit(1)
	defer regex.SetDefaultLimit(old)
	for _, test := range []struct {
		cmd  *applet.Command
		args []string
	}{
		{Pgrep, []string{`(.)\1`}}, {Pgrep, []string{"-v", `(.)\1`}}, {Pgrep, []string{"-f", `(.)\1`}},
		{Pkill, []string{`(.)\1`}}, {Pkill, []string{"-f", `(.)\1`}},
	} {
		sigs := &signals{}
		var out bytes.Buffer
		inv := &applet.Invocation{
			Args: append([]string{test.cmd.Name}, test.args...), Stdin: strings.NewReader(""), Stdout: &out, Stderr: &out,
			Env: applet.Environ{"LC_ALL=C"}, Host: applet.Host{Procs: fakeProcs(t), Signals: sigs},
		}
		st := test.cmd.Run(context.Background(), inv).Status
		want := test.cmd.Name + ": the regular expression takes too many steps\n"
		if out.String() != want || st != statusFailure || len(sigs.got) != 0 {
			t.Errorf("%s %v: got %q, %d, %v, want %q, %d and no signal", test.cmd.Name, test.args, out.String(), st, sigs.got, want, statusFailure)
		}
	}
}

// TestWindowsNames checks how a pattern matches the name of a command on
// Windows: without the suffix ".exe" and in any case.
func TestWindowsNames(t *testing.T) {
	for _, tt := range []struct {
		pat     string
		exact   bool
		comm    string
		want    bool
		windows bool
	}{
		{"ping", true, "PING.EXE", true, true},
		{"ping.exe", true, "PING.EXE", true, true},
		{`Ping\.exe$`, false, "PING.EXE", true, true},
		{"ng$", false, "PING.EXE", true, true},
		{"pin", true, "PING.EXE", false, true},
		{"System", true, "System", true, true},
		{"system", true, "System", true, true},
		// "exe" does not match every program.
		{"exe", false, "PING.EXE", false, true},
		{"e$", false, "PING.EXE", false, true},
		{"exe", false, "exeter.exe", true, true},
		{"ping", true, "PING.EXE", false, false},
		{"ping", true, "ping.exe", false, false},
		{"exe", false, "ping.exe", true, false},
	} {
		m := &matcher{inv: &applet.Invocation{}, o: options{exact: tt.exact}}
		if err := m.compile(tt.pat, tt.windows); err != nil {
			t.Fatal(err)
		}
		if got := m.matchName(tt.comm); got != tt.want || m.err != nil {
			t.Errorf("%q, exact %v, windows %v: %s gives %v, %v", tt.pat, tt.exact, tt.windows, tt.comm, got, m.err)
		}
	}
}
