package dmesg

import (
	"bytes"
	"context"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applet/applettest"
	"github.com/xo/hail/applets/cat"
	"github.com/xo/hail/vfs"
)

// TestGolden runs the cases of dmesg and compares the answers with dmesg of
// util-linux. The pager of a case is cat, through the shell of [shRunner].
func TestGolden(t *testing.T) {
	applettest.GoldenRunner(t, Dmesg, "dmesg", shRunner{applettest.Programs{"cat": cat.Cat}})
}

// shRunner runs sh -c COMMAND for the pager of a case. It splits COMMAND
// into commands at each semicolon, and each command into words at blanks,
// and runs each command in turn through progs. Every other program runs
// through progs.
type shRunner struct {
	progs applettest.Programs
}

func (r shRunner) Run(ctx context.Context, inv *applet.Invocation, argv []string) (applet.Result, error) {
	if len(argv) != 3 || argv[0] != "sh" || argv[1] != "-c" {
		return r.progs.Run(ctx, inv, argv)
	}
	var res applet.Result
	for _, c := range strings.Split(argv[2], ";") {
		words := strings.Fields(c)
		if len(words) == 0 {
			continue
		}
		var err error
		if res, err = r.progs.Run(ctx, inv, words); err != nil {
			return applet.Exit(127), nil
		}
	}
	return res, nil
}

// fakeKernel is a ring buffer of the kernel in memory.
type fakeKernel struct {
	buf     string
	console int
	err     error
}

func (k *fakeKernel) Read() ([]byte, error) {
	if k.err != nil {
		return nil, k.err
	}
	return []byte(k.buf), nil
}

func (k *fakeKernel) Clear() error {
	if k.err != nil {
		return k.err
	}
	k.buf = ""
	return nil
}

func (k *fakeKernel) Console(level int) error {
	if k.err != nil {
		return k.err
	}
	k.console = level
	return nil
}

// fakeProcs gives /proc/uptime.
type fakeProcs struct{ uptime string }

func (fakeProcs) PIDs() ([]int, error) { return nil, nil }

func (p fakeProcs) ReadFile(pid int, name string) ([]byte, error) {
	if pid == 0 && name == "uptime" {
		return []byte(p.uptime), nil
	}
	return nil, syscall.ENOENT
}

func (fakeProcs) ReadLink(int, string) (string, error) { return "", syscall.ENOENT }

// fakeClock is a clock that does not move.
type fakeClock struct{ now time.Time }

func (c fakeClock) Now() time.Time { return c.now }

func (fakeClock) Sleep(context.Context, time.Duration) error { return nil }

// runFake runs dmesg with the arguments args on the kernel k, and returns what
// it wrote and its status.
func runFake(k *fakeKernel, args ...string) (string, int) {
	var out bytes.Buffer
	inv := &applet.Invocation{
		Args:   append([]string{"dmesg"}, args...),
		Stdin:  strings.NewReader(""),
		Stdout: &out,
		Stderr: &out,
		FS:     applettest.System(vfs.NewMem()),
		Dir:    "/",
		Host: applet.Host{
			Kernel: k,
			Procs:  fakeProcs{uptime: "100.50 300.00\n"},
			Clock:  fakeClock{now: time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC)},
		},
	}
	st := Dmesg.Run(context.Background(), inv).Status
	return out.String(), st
}

// klog is the buffer of the fake kernel.
const klog = "<6>[    0.000000] Linux version 6.1\n<4>[    1.500000] warn here\nmore\n"

// TestKernel reads and controls the fake kernel.
func TestKernel(t *testing.T) {
	tests := []struct {
		args    []string
		err     error
		want    string
		status  int
		buf     string
		console int
	}{
		{nil, nil, "[    0.000000] Linux version 6.1\n[    1.500000] warn here\n               more\n", 0, klog, 0},
		{[]string{"-c", "-t"}, nil, "Linux version 6.1\nwarn here\nmore\n", 0, "", 0},
		{[]string{"-C"}, nil, "", 0, "", 0},
		{[]string{"-D"}, nil, "", 0, klog, applet.ConsoleOff},
		{[]string{"-E"}, nil, "", 0, klog, applet.ConsoleOn},
		{[]string{"-n", "warn"}, nil, "", 0, klog, 5},
		{[]string{"--console-level", "8"}, nil, "", 0, klog, 8},
		{nil, syscall.EPERM, "dmesg: read kernel buffer failed: Operation not permitted\n", 1, klog, 0},
		{[]string{"-C"}, syscall.EPERM, "dmesg: clear kernel buffer failed: Operation not permitted\n", 1, klog, 0},
		{[]string{"-n", "1"}, syscall.EPERM, "dmesg: klogctl failed: Operation not permitted\n", 1, klog, 0},
		{[]string{"-T"}, nil, "[Sat Dec  5 09:58:19 2026] Linux version 6.1\n" +
			"[Sat Dec  5 09:58:21 2026] warn here\n" +
			"                           more\n", 0, klog, 0},
		{[]string{"--time-format=iso", "-x"}, nil, "kern  :info  : 2026-12-05T09:58:19,500000+00:00 Linux version 6.1\n" +
			"kern  :warn  : 2026-12-05T09:58:21,000000+00:00 warn here\n" +
			"                                                more\n", 0, klog, 0},
		{[]string{"-T", "-d"}, nil, "[Sat Dec  5 09:58:19 2026 <    0.000000>] Linux version 6.1\n" +
			"[Sat Dec  5 09:58:21 2026 <    0.000000>] warn here\n" +
			"                                          more\n", 0, klog, 0},
		{[]string{"--time-format=iso", "-d"}, nil, "2026-12-05T09:58:19,500000+00:00 [    0.000000 <    0.000000>] Linux version 6.1\n" +
			"2026-12-05T09:58:21,000000+00:00 [    1.500000 <    0.000000>] warn here\n" +
			"                              more\n", 0, klog, 0},
		{[]string{"--time-format=iso", "-d", "-x"}, nil, "kern  :info  : 2026-12-05T09:58:19,500000+00:00 [    0.000000 <    0.000000>] Linux version 6.1\n" +
			"kern  :warn  : 2026-12-05T09:58:21,000000+00:00 [    1.500000 <    0.000000>] warn here\n" +
			"                                             more\n", 0, klog, 0},
		{[]string{"-T", "--color=always"}, nil, "\x1b[32m[Sat Dec  5 09:58:19 2026] \x1b[0mLinux version 6.1\n" +
			"\x1b[32m[Sat Dec  5 09:58:21 2026] \x1b[0m\x1b[1mwarn here\n" +
			"                           more\x1b[0m\n", 0, klog, 0},
		{[]string{"--time-format=iso", "-d", "--color=always"}, nil, "\x1b[32m2026-12-05T09:58:19,500000+00:00 [    0.000000 <    0.000000>] \x1b[0mLinux version 6.1\n" +
			"\x1b[32m2026-12-05T09:58:21,000000+00:00 [    1.500000 <    0.000000>] \x1b[0m\x1b[1mwarn here\n" +
			"                              more\x1b[0m\n", 0, klog, 0},
		{[]string{"-e"}, nil, "[Dec 5 09:58] Linux version 6.1\n[  +0.000000] warn here\n              more\n", 0, klog, 0},
	}
	for _, test := range tests {
		k := &fakeKernel{buf: klog, err: test.err}
		got, st := runFake(k, test.args...)
		if got != test.want || st != test.status || k.buf != test.buf || k.console != test.console {
			t.Errorf("%v: got\n%q, %d, buffer %q, console %d; want\n%q, %d, buffer %q, console %d",
				test.args, got, st, k.buf, k.console, test.want, test.status, test.buf, test.console)
		}
	}
}

// TestNoKernel runs dmesg on a host without a kernel log.
func TestNoKernel(t *testing.T) {
	var out bytes.Buffer
	inv := &applet.Invocation{
		Args: []string{"dmesg"}, Stdin: strings.NewReader(""), Stdout: &out, Stderr: &out,
	}
	if st := Dmesg.Run(context.Background(), inv).Status; st != 1 || !strings.Contains(out.String(), "read kernel buffer failed") {
		t.Errorf("got %q, %d", out.String(), st)
	}
}

// bootKernel is a kernel of a BSD system, which knows when it started.
type bootKernel struct{ fakeKernel }

func (*bootKernel) BootTime() (time.Time, error) {
	return time.Date(2026, 12, 5, 9, 0, 0, 0, time.UTC), nil
}

// TestSystems runs dmesg on the buffers that the part Kernel gives on the BSD
// systems and on macOS. FreeBSD and DragonFly BSD hide what programs log.
func TestSystems(t *testing.T) {
	const freebsd = "<5>CPU: Intel\n<30>dhclient[5]: bound\n<6>ada0: <disk>\n"
	const netbsd = "<5>[    2.277000] wd0 at atabus0\n<30>[    3.000000] cron: start\n"
	for _, tt := range []struct {
		sysname, buf, args, want string
		status                   int
	}{
		{"FreeBSD", freebsd, "", "CPU: Intel\nada0: <disk>\n", 0},
		{"DragonFly", freebsd, "", "CPU: Intel\nada0: <disk>\n", 0},
		{"FreeBSD", freebsd, "-a", "CPU: Intel\ndhclient[5]: bound\nada0: <disk>\n", 0},
		{"FreeBSD", freebsd, "-u", "dhclient[5]: bound\n", 0},
		{"FreeBSD", freebsd, "-r", "<5>CPU: Intel\n<6>ada0: <disk>\n", 0},
		{"FreeBSD", freebsd, "-ar", freebsd, 0},
		{"FreeBSD", freebsd, "-x", "kern  :notice: CPU: Intel\nkern  :info  : ada0: <disk>\n", 0},
		{"FreeBSD", "<5>[    1.500000] a\n", "-T", "[Sat Dec  5 09:00:01 2026] a\n", 0},
		{"NetBSD", netbsd, "", "[    2.277000] wd0 at atabus0\n[    3.000000] cron: start\n", 0},
		{"NetBSD", netbsd, "-T", "[Sat Dec  5 09:00:02 2026] wd0 at atabus0\n[Sat Dec  5 09:00:03 2026] cron: start\n", 0},
		{"NetBSD", netbsd, "-a", "dmesg: invalid option -- 'a'\nTry 'dmesg --help' for more information.\n", 1},
		{"Linux", "<5>a\n<30>b\n", "", "[    0.000000] a\n[    0.000000] b\n", 0},
		{"Linux", netbsd, "-a", "dmesg: invalid option -- 'a'\nTry 'dmesg --help' for more information.\n", 1},
	} {
		var out bytes.Buffer
		inv := &applet.Invocation{
			Args: append([]string{"dmesg"}, strings.Fields(tt.args)...), Stdin: strings.NewReader(""),
			Stdout: &out, Stderr: &out, FS: applettest.System(vfs.NewMem()), Dir: "/", Applet: "dmesg",
			Host: applet.Host{
				Kernel: &bootKernel{fakeKernel{buf: tt.buf}},
				System: &applet.FixedSystem{Info: applet.Uname{Sysname: tt.sysname}},
				Clock:  fakeClock{now: time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC)},
			},
		}
		st := Dmesg.Run(context.Background(), inv).Status
		if st != tt.status || out.String() != tt.want {
			t.Errorf("%s %q: got %d %q, want %q", tt.sysname, tt.args, st, out.String(), tt.want)
		}
	}
}
