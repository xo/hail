package who

import (
	"bytes"
	"context"
	"errors"
	"io/fs"
	"path"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applet/applettest"
	"github.com/xo/hail/applets/internal/utmp"
	"github.com/xo/hail/applets/internal/utmp/utmptest"
	"github.com/xo/hail/vfs"
)

// TestGolden runs the cases of who, users and pinky, and compares the
// answers with GNU coreutils.
func TestGolden(t *testing.T) {
	applettest.Golden(t, Who)
	applettest.Golden(t, Users)
	applettest.Golden(t, Pinky)
}

// now is the time of the runs of the references that gave the answers of
// TestHost. The times of the terminals are relative to it.
var now = time.Unix(1797661899, 0)

// fakeClock is a clock that stays at a time.
type fakeClock struct{ now time.Time }

func (c fakeClock) Now() time.Time { return c.now }

func (c fakeClock) Sleep(context.Context, time.Duration) error { return nil }

// fakeSignals says that the process 4194000 does not exist, and that every
// other process does.
type fakeSignals struct{}

func (fakeSignals) Kill(pid int, _ syscall.Signal) error {
	if pid == 4194000 {
		return syscall.ESRCH
	}
	return nil
}

// write makes the file name of mem with data and the mode mode, and its
// folders.
func write(t *testing.T, mem *vfs.Mem, name, data string, mode fs.FileMode) {
	t.Helper()
	dir := ""
	for _, p := range strings.Split(path.Dir(name), "/") {
		dir = path.Join(dir, p)
		if err := mem.Mkdir(dir, 0o755); err != nil && !errors.Is(err, fs.ErrExist) {
			t.Fatal(err)
		}
	}
	f, err := vfs.OpenFile(mem, name, vfs.O_WRONLY|vfs.O_CREATE|vfs.O_TRUNC, mode)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.Write([]byte(data)); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	if err := mem.Chmod(name, mode); err != nil {
		t.Fatal(err)
	}
}

// host returns the file system of the runs of the references: a utmp file
// with a record of the boot when boot is true, the users, their homes and
// their terminals.
func host(t *testing.T, boot bool) *vfs.Mem {
	t.Helper()
	mem := vfs.NewMem()
	base := int64(1797000000)
	var recs []utmp.Record
	if boot {
		recs = append(recs, utmp.Record{Type: utmp.BootTime, Line: "~", User: "reboot", Sec: base})
	}
	recs = append(recs,
		utmp.Record{Type: utmp.UserProcess, PID: 1, Line: "pts/1", User: "hailuser1", Host: "10.1.2.3", Sec: base + 3600},
		utmp.Record{Type: utmp.UserProcess, PID: 1, Line: "pts/2", User: "hailuser2", Host: "remote.example:0", Sec: base + 7200},
		utmp.Record{Type: utmp.UserProcess, PID: 1, Line: "pts/3", User: "hailuser3", Sec: base + 9000},
		utmp.Record{Type: utmp.UserProcess, PID: 4194000, Line: "pts/4", User: "hailgone", Sec: base + 9100},
		utmp.Record{Type: utmp.UserProcess, PID: 1, Line: "pts/7", User: "root", Host: ":0", Sec: base + 9200},
	)
	var b bytes.Buffer
	for i := range recs {
		b.Write(recs[i].Bytes())
	}
	write(t, mem, "var/run/utmp", b.String(), 0o664)
	write(t, mem, "etc/passwd", "root:x:0:0:root:/root:/bin/sh\n"+
		"hailuser1:x:1001:1001:ann &erson,Room 1,555:/home/hailuser1:/bin/hail\n"+
		"hailuser2:x:1002:1002:A full name that is longer than nineteen:/home/hailuser2:/bin/sh\n", 0o644)
	write(t, mem, "home/hailuser1/.project", "a project\n", 0o644)
	write(t, mem, "home/hailuser1/.plan", "line 1\nline 2\n", 0o644)
	write(t, mem, "var/lib/systemd/random-seed", "", 0o600)
	if err := mem.Chtimes("var/lib/systemd/random-seed", time.Time{}, time.Unix(1797500000, 0), true); err != nil {
		t.Fatal(err)
	}
	terms := []struct {
		name         string
		mode         fs.FileMode
		atime, mtime time.Duration
	}{
		{"dev/pts/1", 0o620, 125 * time.Second, 4000 * time.Second},
		{"dev/pts/2", 0o600, (2*86400 + 10) * time.Second, 3 * 86400 * time.Second},
		{"dev/pts/7", 0o620, 30 * time.Second, 30 * time.Second},
	}
	for _, term := range terms {
		write(t, mem, term.name, "", term.mode)
		if err := mem.Chtimes(term.name, now.Add(-term.atime), now.Add(-term.mtime), true); err != nil {
			t.Fatal(err)
		}
	}
	return mem
}

// run runs cmd with the arguments args in the file system mem.
func run(cmd *applet.Command, mem *vfs.Mem, args ...string) (string, int) {
	var out bytes.Buffer
	inv := &applet.Invocation{
		Args:   args,
		Stdin:  strings.NewReader(""),
		Stdout: &out,
		Stderr: &out,
		FS:     applettest.System(mem),
		Dir:    "/",
		Env:    applet.Environ([]string{"LC_ALL=C", "TZ=UTC"}),
		Applet: cmd.Name,
		Host: applet.Host{
			Clock:   fakeClock{now},
			Users:   &applet.FileUsers{FS: mem},
			Signals: fakeSignals{},
		},
	}
	res := cmd.Run(context.Background(), inv)
	return out.String(), res.Status
}

// TestHost holds what who, users and pinky of GNU coreutils 9.12 wrote for
// the same files on Linux, in a namespace of mounts with the files of host
// over /run/utmp, /etc/passwd, /home, /dev/pts and the boot file of
// systemd.
func TestHost(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("the files are those of Linux. TestSystemFile runs on the other systems")
	}
	who := "hailuser1 + pts/1        Dec 11 15:40 00:02           1 (10.1.2.3)\n" +
		"hailuser2 - pts/2        Dec 11 16:40  old            1 (remote.example:0)\n" +
		"hailuser3 ? pts/3        Dec 11 17:10   ?             1\n" +
		"root     + pts/7        Dec 11 17:13   .             1 (:0)\n"
	pinkyUser1 := "Login name: hailuser1                   In real life:  ann Hailuser1erson\n"
	tests := []struct {
		cmd  *applet.Command
		boot bool
		args []string
		want string
	}{
		{Who, true, []string{"who", "-u", "-T", "-H"}, "NAME       LINE         TIME         IDLE          PID COMMENT\n" + who},
		{Who, true, []string{"who", "-a"}, "           system boot  Dec 11 14:40\n" + who},
		{Who, false, []string{"who", "-b"}, "         system boot  Dec 17 09:33\n"},
		{Who, false, []string{"who", "-a"}, who + "           system boot  Dec 17 09:33\n"},
		{Who, false, []string{"who", "-q"}, "hailuser1 hailuser2 hailuser3 root\n# users=4\n"},
		{Who, false, []string{"who", "-u", "/var/run/utmp"},
			"hailuser1 pts/1        Dec 11 15:40 00:02           1 (10.1.2.3)\n" +
				"hailuser2 pts/2        Dec 11 16:40  old            1 (remote.example:0)\n" +
				"hailuser3 pts/3        Dec 11 17:10   ?             1\n" +
				"hailgone pts/4        Dec 11 17:11   ?       4194000\n" +
				"root     pts/7        Dec 11 17:13   .             1 (:0)\n"},
		{Users, true, []string{"users"}, "hailuser1 hailuser2 hailuser3 root\n"},
		{Users, false, []string{"users", "/var/run/utmp"}, "hailgone hailuser1 hailuser2 hailuser3 root\n"},
		{Pinky, true, []string{"pinky"},
			"Login    Name                 TTY      Idle   When         Where\n" +
				"hailuser1 ann Hailuser1erson   pts/1    00:02  Dec 11 15:40 10.1.2.3\n" +
				"hailuser2 A full name that is *pts/2    2d     Dec 11 16:40 remote.example:0\n" +
				"hailuser3                 ??? ?pts/3    ?????  Dec 11 17:10\n" +
				"hailgone                 ??? ?pts/4    ?????  Dec 11 17:11\n" +
				"root     root                 pts/7           Dec 11 17:13 :0\n"},
		{Pinky, true, []string{"pinky", "-w"},
			"Login     TTY      Idle   When         Where\n" +
				"hailuser1  pts/1    00:02  Dec 11 15:40 10.1.2.3\n" +
				"hailuser2 *pts/2    2d     Dec 11 16:40 remote.example:0\n" +
				"hailuser3 ?pts/3    ?????  Dec 11 17:10\n" +
				"hailgone ?pts/4    ?????  Dec 11 17:11\n" +
				"root      pts/7           Dec 11 17:13 :0\n"},
		{Pinky, true, []string{"pinky", "-i", "hailuser2", "root"},
			"Login     TTY      Idle   When        \n" +
				"hailuser2 *pts/2    2d     Dec 11 16:40\n" +
				"root      pts/7           Dec 11 17:13\n"},
		{Pinky, true, []string{"pinky", "-l", "hailuser1", "hailuser2", "root", "hail_nobody"},
			pinkyUser1 +
				"Directory: /home/hailuser1              Shell:  /bin/hail\n" +
				"Project: a project\nPlan:\nline 1\nline 2\n\n" +
				"Login name: hailuser2                   In real life:  A full name that is longer than nineteen\n" +
				"Directory: /home/hailuser2              Shell:  /bin/sh\n\n" +
				"Login name: root                        In real life:  root\n" +
				"Directory: /root                        Shell:  /bin/sh\n\n" +
				"Login name: hail_nobody                 In real life:  ???\n"},
		{Pinky, true, []string{"pinky", "-l", "-p", "hailuser1"},
			pinkyUser1 + "Directory: /home/hailuser1              Shell:  /bin/hail\nProject: a project\n\n"},
		{Pinky, true, []string{"pinky", "-l", "-h", "-b", "hailuser1"},
			pinkyUser1 + "Plan:\nline 1\nline 2\n\n"},
	}
	for _, test := range tests {
		got, st := run(test.cmd, host(t, test.boot), test.args...)
		if got != test.want || st != 0 {
			t.Errorf("%v (boot %t): got\n%s, %d; want\n%s", test.args, test.boot, got, st, test.want)
		}
	}
}

// TestSystemFile checks that who, users and pinky read the utmp file that the
// system has, in its own form.
func TestSystemFile(t *testing.T) {
	name, data := utmptest.System(runtime.GOOS,
		utmp.Record{Type: utmp.BootTime, Line: "~", User: "reboot", Sec: 1797000000},
		utmp.Record{Type: utmp.UserProcess, PID: 1, Line: "pts/1", User: "hailuser2", Host: "192.0.2.7", Sec: 1797003600},
		utmp.Record{Type: utmp.UserProcess, PID: 1, Line: "pts/2", User: "hailuser1", Sec: 1797007200},
		utmp.Record{Type: utmp.DeadProcess, PID: 1, Line: "pts/3", Sec: 1797007300},
	)
	if name == "" {
		t.Skip("there is no utmp file on " + runtime.GOOS)
	}
	for _, test := range []struct {
		cmd  *applet.Command
		args []string
		want string
	}{
		{Who, []string{"who"}, "hailuser2 pts/1        Dec 11 15:40 (192.0.2.7)\nhailuser1 pts/2        Dec 11 16:40\n"},
		{Who, []string{"who", "-b"}, "         system boot  Dec 11 14:40\n"},
		{Who, []string{"who", "-r"}, ""},
		{Who, []string{"who", "-q"}, "hailuser2 hailuser1\n# users=2\n"},
		{Who, []string{"who", "-q", name}, "hailuser2 hailuser1\n# users=2\n"},
		{Users, []string{"users"}, "hailuser1 hailuser2\n"},
		{Users, []string{"users", name}, "hailuser1 hailuser2\n"},
		{Pinky, []string{"pinky", "-f", "-w"}, "hailuser2 ?pts/1    ?????  Dec 11 15:40 192.0.2.7\nhailuser1 ?pts/2    ?????  Dec 11 16:40\n"},
	} {
		mem := vfs.NewMem()
		write(t, mem, strings.TrimPrefix(name, "/"), string(data), 0o664)
		got, st := run(test.cmd, mem, test.args...)
		if got != test.want || st != 0 {
			t.Errorf("%v: got\n%s, %d; want\n%s", test.args, got, st, test.want)
		}
	}
}

// TestNoUtmp checks that a system with no utmp file, such as one with
// only systemd-logind, gives no users and the status 0, as glibc gives.
func TestNoUtmp(t *testing.T) {
	for _, test := range []struct {
		cmd  *applet.Command
		args []string
		want string
	}{
		{Who, []string{"who"}, ""},
		{Who, []string{"who", "-q"}, "\n# users=0\n"},
		{Users, []string{"users"}, ""},
		{Pinky, []string{"pinky", "-f"}, ""},
	} {
		got, st := run(test.cmd, vfs.NewMem(), test.args...)
		if got != test.want || st != 0 {
			t.Errorf("%v: got %q, %d; want %q", test.args, got, st, test.want)
		}
	}
}

// TestFullName checks the full name from the field GECOS.
func TestFullName(t *testing.T) {
	for _, test := range []struct{ gecos, name, want string }{
		{"", "x", ""},
		{"Ann Smith,Room 1", "ann", "Ann Smith"},
		{"& &,x", "bob", "Bob Bob"},
		{"&", "Zed", "Zed"},
		{"&", "1ab", "1ab"},
	} {
		if got := fullName(test.gecos, test.name); got != test.want {
			t.Errorf("fullName(%q, %q) = %q, want %q", test.gecos, test.name, got, test.want)
		}
	}
}
