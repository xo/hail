package uptime

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"io/fs"
	"net/netip"
	"runtime"
	"strconv"
	"testing"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applet/applettest"
	"github.com/xo/hail/applets/internal/utmp"
	"github.com/xo/hail/vfs"
)

// TestGolden runs the cases of w and compares the answers with w of
// procps-ng. The time up of a host changes, so uptime has no cases.
// TestUptime checks it with a /proc in memory.
func TestGolden(t *testing.T) {
	applettest.Golden(t, W)
}

// The numbers of the terminals pts/1 and tty2, as stat of /proc and st_rdev
// give them.
const (
	pts1 = 136<<8 | 1
	tty2 = 4<<8 | 2
)

// process is a process of the /proc of system.
type process struct {
	pid, ppid, pgrp, tty, tpgid int
	state                       byte
	comm                        string
	utime, stime, start         int
	uid                         int
	cmdline                     string
}

// system returns a file system with /proc, /dev, /etc/passwd and a utmp
// file. hailuser1 runs vim on pts/1, which sshd started, and root runs top
// on tty2.
func system(t *testing.T) *vfs.Mem {
	t.Helper()
	mem := base(t)
	write(t, mem, "proc/stat", "cpu 1 2 3 4\nbtime 1797640000\n", 0o444)
	write(t, mem, "etc/passwd", "root:x:0:0:root:/root:/bin/sh\n"+
		"hailuser1:x:1001:1001::/home/hailuser1:/bin/sh\n"+
		"hailuser2:x:1002:1002::/home/hailuser2:/bin/sh\n", 0o644)
	for _, p := range []process{
		{pid: 1, pgrp: 1, tpgid: -1, state: 'S', comm: "init", utime: 500, stime: 300, start: 1, cmdline: "/sbin/init\x00"},
		{pid: 99, ppid: 1, pgrp: 99, tpgid: -1, state: 'S', comm: "sshd", utime: 3, stime: 2, start: 900, cmdline: "sshd: hailuser1 [priv]\x00"},
		{pid: 100, ppid: 99, pgrp: 100, tty: pts1, tpgid: 120, state: 'S', comm: "bash", utime: 50, stime: 20, start: 1000, uid: 1001, cmdline: "-bash\x00"},
		{pid: 120, ppid: 100, pgrp: 120, tty: pts1, tpgid: 120, state: 'S', comm: "vim", utime: 300, stime: 5, start: 2000, uid: 1001, cmdline: "vim\x00notes.txt\x00"},
		{pid: 130, ppid: 100, pgrp: 130, tty: pts1, tpgid: 120, state: 'Z', comm: "sleep", utime: 1, start: 2500, uid: 1001},
		{pid: 200, ppid: 1, pgrp: 200, tty: tty2, tpgid: 210, state: 'S', comm: "zsh", utime: 10, stime: 10, start: 1500, cmdline: "-zsh\x00"},
		{pid: 210, ppid: 200, pgrp: 210, tty: tty2, tpgid: 210, state: 'R', comm: "top", utime: 12345, stime: 655, start: 3000, cmdline: "top\x00"},
	} {
		dir := "proc/" + strconv.Itoa(p.pid) + "/"
		write(t, mem, dir+"stat", fmt.Sprintf("%d (%s) %c %d %d %d %d %d 0 0 0 0 0 %d %d 0 0 20 0 1 0 %d 0 0\n",
			p.pid, p.comm, p.state, p.ppid, p.pgrp, p.pgrp, p.tty, p.tpgid, p.utime, p.stime, p.start), 0o444)
		write(t, mem, dir+"status", fmt.Sprintf("Name:\t%s\nUid:\t%d\t%d\t%d\t%d\n", p.comm, p.uid, p.uid, p.uid, p.uid), 0o444)
		write(t, mem, dir+"cmdline", p.cmdline, 0o444)
	}
	mkdirs(t, mem, "dev/pts")
	for _, d := range []struct {
		name     string
		dev      uint64
		uid      int
		idle     int64
		modeBits fs.FileMode
	}{
		{"dev/pts/1", pts1, 1001, 125, 0o620},
		{"dev/tty2", tty2, 0, 3 * 86400, 0o600},
	} {
		if err := mem.Mknod(d.name, fs.ModeDevice|fs.ModeCharDevice|d.modeBits, d.dev); err != nil {
			t.Fatal(err)
		}
		if err := mem.Chown(d.name, d.uid, 5); err != nil {
			t.Fatal(err)
		}
		at := now.Add(-secs(d.idle))
		if err := mem.Chtimes(d.name, at, at, true); err != nil {
			t.Fatal(err)
		}
	}
	addr := netip.MustParseAddr("10.1.2.3").As4()
	var a16 [16]byte
	copy(a16[:], addr[:])
	v6 := netip.MustParseAddr("2001:db8::7").As16()
	writeUtmp(t, mem,
		utmp.Record{Type: utmp.BootTime, Line: "~", User: "reboot", Sec: 1797640000},
		utmp.Record{Type: utmp.UserProcess, PID: 99, Line: "pts/1", User: "hailuser1", Host: "10.1.2.3:1", Sec: now.Unix() - 7200, Addr: a16},
		utmp.Record{Type: utmp.UserProcess, PID: 200, Line: "tty2", User: "root", Host: "remote host", Sec: now.Unix() - 3*86400, Addr: v6},
		utmp.Record{Type: utmp.UserProcess, PID: 4000, Line: "pts/5", User: "hailuser2", Sec: now.Unix() - 60},
		utmp.Record{Type: utmp.UserProcess, PID: 1, Line: ":0", User: "hail_nobody", Sec: now.Unix() - 60},
	)
	return mem
}

// sessions adds the sessions of systemd-logind to mem: hailuser1 on pts/1
// from host.example, a manager, and root, whose session has no terminal.
func sessions(t *testing.T, mem *vfs.Mem) {
	t.Helper()
	write(t, mem, "run/systemd/sessions/5", fmt.Sprintf("UID=1001\nUSER=hailuser1\nCLASS=user\nTTY=pts/1\nREMOTE_HOST=host.example\nLEADER=99\nREALTIME=%d000000\n", now.Unix()-7200), 0o644)
	write(t, mem, "run/systemd/sessions/2", "UID=0\nUSER=root\nCLASS=manager\nLEADER=1\n", 0o644)
	write(t, mem, "run/systemd/sessions/8", fmt.Sprintf("UID=0\nUSER=root\nCLASS=user\nLEADER=200\nREALTIME=%d000000\n", now.Unix()-8*86400), 0o644)
	for _, pid := range []string{"200", "210"} {
		write(t, mem, "proc/"+pid+"/cgroup", "0::/user.slice/user-0.slice/session-8.scope\n", 0o444)
	}
}

// secs returns n seconds.
func secs(n int64) time.Duration {
	return time.Duration(n) * time.Second
}

// TestW checks the reports of w, in the format of procps-ng 4.0.8.
func TestW(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("the utmp files of other systems hold no address or no process")
	}
	up := " 06:31:39 up  3:25,  4 users,  load average: 0.50, 1.25, 2.00\n"
	head := "USER     TTY       LOGIN@   IDLE   JCPU   PCPU  WHAT\n"
	tests := []struct {
		sessions bool
		env      []string
		args     []string
		want     string
	}{
		{false, nil, []string{"w"}, up + head +
			"hailuser pts/1     04:31    2:05   3.76s  3.05s vim notes.txt\n" +
			"root     tty2      Wed06    3days  2:10   2:10  top\n"},
		{false, nil, []string{"w", "-h", "-s"},
			"hailuser pts/1      2:05  vim notes.txt\n" +
				"root     tty2       3days top\n"},
		{false, nil, []string{"w", "-h", "-o", "root"},
			"root     tty2      Wed06    3days  2:10m  2:10m top\n"},
		{false, nil, []string{"w", "-h", "-f"},
			"hailuser pts/1    10.1.2.3:1       04:31    2:05   3.76s  3.05s vim notes.txt\n" +
				"root     tty2     remote-          Wed06    3days  2:10   2:10  top\n"},
		{false, nil, []string{"w", "-h", "-i"},
			"hailuser pts/1    10.1.2.3:1       04:31    2:05   3.76s  3.05s vim notes.txt\n" +
				"root     tty2     2001:db8::7      Wed06    3days  2:10   2:10  top\n"},
		{false, nil, []string{"w", "-h", "-p", "-s"},
			"hailuser pts/1      2:05  99/120 vim notes.txt\n" +
				"root     tty2       3days 200/210 top\n"},
		{false, []string{"COLUMNS=40"}, []string{"w", "-h", "-s"},
			"hailuser pts/1      2:05  vim notes.t\n" +
				"root     tty2       3days top\n"},
		{false, []string{"PROCPS_USERLEN=9"}, []string{"w", "-h", "-s", "hailuser1"},
			"hailuser1 pts/1      2:05  vim notes.txt\n"},
		{false, nil, []string{"w", "-h", "-t"},
			"root     tty2      00:27    3days  2:10   2:10  top\n" +
				"hailuser pts/1     00:26    2:05   3.76s  0.70s [sleep] <defunct>\n"},
		{false, nil, []string{"w", "-h", "-t", "-p", "-s"},
			"root     tty2       3days    200/   210 top\n" +
				"hailuser pts/1      2:05      99/   130 [sleep] <defunct>\n"},
		{true, nil, []string{"w"},
			" 06:31:39 up  3:25,  2 users,  load average: 0.50, 1.25, 2.00\n" + head +
				"hailuser pts/1     04:31    2:05   3.76s  3.05s vim notes.txt\n" +
				"root     tty2      11Dec26  3days  2:10   2:10  top\n"},
		{true, nil, []string{"w", "-h", "-f", "-i"},
			"hailuser pts/1    host.example     04:31    2:05   3.76s  3.05s vim notes.txt\n" +
				"root     tty2     -                11Dec26  3days  2:10   2:10  top\n"},
		{true, nil, []string{"w", "-h", "-t", "-f", "-p"},
			"root     tty2     -                11Dec26  3days  2:10   2:10     200/   210 top\n" +
				"hailuser pts/1    10.1.2.3:1       00:26    2:05   3.76s  0.70s     99/   130 [sleep] <defunct>\n"},
	}
	for _, test := range tests {
		mem := system(t)
		if test.sessions {
			sessions(t, mem)
		}
		out, errText, st := run(W, mem, test.env, test.args...)
		if out != test.want || errText != "" || st != 0 {
			t.Errorf("%v %v (sessions %t): got\n%s%q, %d; want\n%s", test.env, test.args, test.sessions, out, errText, st, test.want)
		}
	}
}

// TestNoPID checks w with a record that has no process, as those of OpenBSD
// have none. The user shows while the terminal exists, as in w of OpenBSD.
func TestNoPID(t *testing.T) {
	mem := system(t)
	login := func(line, user string) utmp.Record {
		return utmp.Record{Type: utmp.UserProcess, Line: line, User: user, Host: "192.0.2.7", Sec: now.Unix() - 7200, NoPID: true}
	}
	var out, errText bytes.Buffer
	inv := &applet.Invocation{Stdout: &out, Stderr: &errText, FS: applettest.System(mem), Dir: "/",
		Host: applet.Host{Users: &applet.FileUsers{FS: mem}, Procs: &applet.FileProcs{FS: mem}}}
	l := &lister{ctx: context.Background(), inv: inv, out: bufio.NewWriter(&out), o: &wOptions{long: true, from: true, pids: true},
		maxCmd: 40, userLen: 8, fromLen: 16, now: now, loc: time.UTC}
	if err := l.readProcs(); err != nil {
		t.Fatal(err)
	}
	for _, r := range []utmp.Record{login("pts/1", "hailuser1"), login("pts/5", "hailuser2"), login("tty2", "hail_nobody")} {
		l.show(nil, r.User, &r)
	}
	l.out.Flush()
	want := "hailuser pts/1    192.0.2.7        04:31    2:05   3.76s  3.05s -1/120 vim notes.txt\n"
	if out.String() != want || errText.Len() != 0 {
		t.Errorf("got\n%s%s\nwant\n%s", out.String(), errText.String(), want)
	}
}

// TestSessionErrors checks the messages of a session of a user with no
// class or no name.
func TestSessionErrors(t *testing.T) {
	mem := system(t)
	write(t, mem, "run/systemd/sessions/4", "USER=root\n", 0o644)
	_, errText, st := run(W, mem, nil, "w", "-h")
	if want := "w: session get class failed: No such device or address\n"; errText != want || st != 1 {
		t.Errorf("got %q, %d; want %q", errText, st, want)
	}
	mem = system(t)
	write(t, mem, "run/systemd/sessions/4", "CLASS=user\n", 0o644)
	_, errText, st = run(W, mem, nil, "w", "-h")
	if want := "w: get user name failed: No such device or address\n"; errText != want || st != 1 {
		t.Errorf("got %q, %d; want %q", errText, st, want)
	}
}
