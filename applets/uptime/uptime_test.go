package uptime

import (
	"bytes"
	"context"
	"errors"
	"io/fs"
	"path"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applet/applettest"
	"github.com/xo/hail/applets/internal/utmp"
	"github.com/xo/hail/applets/internal/utmp/utmptest"
	"github.com/xo/hail/vfs"
)

// now is the time of the runs of uptime of procps-ng 4.0.8 that gave the
// lines of TestUptime, 06:31:39 in UTC.
var now = time.Unix(1797661899, 0)

// fakeClock is a clock that stays at a time.
type fakeClock struct{ now time.Time }

func (c fakeClock) Now() time.Time { return c.now }

func (c fakeClock) Sleep(context.Context, time.Duration) error { return nil }

// write makes the file name of mem with data and the mode mode, and its
// folders.
func write(t *testing.T, mem *vfs.Mem, name, data string, mode fs.FileMode) {
	t.Helper()
	mkdirs(t, mem, path.Dir(name))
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
}

// mkdirs makes the folder dir of mem and its parents.
func mkdirs(t *testing.T, mem *vfs.Mem, dir string) {
	t.Helper()
	p := ""
	for _, part := range strings.Split(dir, "/") {
		p = path.Join(p, part)
		if err := mem.Mkdir(p, 0o755); err != nil && !errors.Is(err, fs.ErrExist) {
			t.Fatal(err)
		}
	}
}

// writeUtmp writes the records recs to the utmp file of the system in mem.
func writeUtmp(t *testing.T, mem *vfs.Mem, recs ...utmp.Record) {
	t.Helper()
	if name, data := utmptest.System(runtime.GOOS, recs...); name != "" {
		write(t, mem, strings.TrimPrefix(name, "/"), string(data), 0o664)
	}
}

// base returns a file system with /proc/uptime, /proc/loadavg and a utmp
// file of five users, as the runs of procps-ng had.
func base(t *testing.T) *vfs.Mem {
	t.Helper()
	mem := vfs.NewMemAs(0, 0, nil)
	write(t, mem, "proc/uptime", "12345.67 99999.00\n", 0o444)
	write(t, mem, "proc/loadavg", "0.50 1.25 2.00 1/100 999\n", 0o444)
	var recs []utmp.Record
	recs = append(recs, utmp.Record{Type: utmp.BootTime, Line: "~", User: "reboot", Sec: 1797000000})
	for _, u := range []string{"hailuser1", "hailuser2", "hailuser3", "hailgone", "root"} {
		recs = append(recs, utmp.Record{Type: utmp.UserProcess, PID: 1, Line: "pts/1", User: u, Sec: 1797000000})
	}
	if runtime.GOOS != "openbsd" {
		// A record of OpenBSD without a name is a logout.
		recs = append(recs, utmp.Record{Type: utmp.UserProcess, PID: 1, Line: "pts/2"})
	}
	writeUtmp(t, mem, recs...)
	return mem
}

// run runs cmd with the arguments args in the file system mem, with the
// environment env after LC_ALL=C and TZ=UTC.
func run(cmd *applet.Command, mem *vfs.Mem, env []string, args ...string) (string, string, int) {
	var out, errText bytes.Buffer
	inv := &applet.Invocation{
		Args:   args,
		Stdin:  strings.NewReader(""),
		Stdout: &out,
		Stderr: &errText,
		FS:     applettest.System(mem),
		Dir:    "/",
		Env:    applet.Environ(append([]string{"LC_ALL=C", "TZ=UTC"}, env...)),
		Applet: cmd.Name,
		Host: applet.Host{
			Clock: fakeClock{now},
			Users: &applet.FileUsers{FS: mem},
			Procs: &applet.FileProcs{FS: mem},
		},
	}
	res := cmd.Run(context.Background(), inv)
	return out.String(), errText.String(), res.Status
}

// needUtmp skips a test that needs a system with a utmp file.
func needUtmp(t *testing.T) {
	t.Helper()
	if len(utmp.Files(runtime.GOOS)) == 0 {
		t.Skip("there is no utmp file on " + runtime.GOOS)
	}
}

// TestUptime holds what uptime of procps-ng 4.0.8 wrote for the same
// files on Linux, in a namespace of mounts with the files over
// /proc/uptime, /proc/loadavg and /run/utmp. The lines of -r and -s
// follow from the clock.
func TestUptime(t *testing.T) {
	needUtmp(t)
	tests := []struct {
		args []string
		want string
	}{
		{[]string{"uptime"}, " 06:31:39 up  3:25,  5 users,  load average: 0.50, 1.25, 2.00\n"},
		{[]string{"uptime", "-p"}, "up 3 hours, 25 minutes\n"},
		{[]string{"uptime", "--pretty"}, "up 3 hours, 25 minutes\n"},
		{[]string{"uptime", "-r"}, "1797661899 12345.670000 5 0.50 1.25 2.00\n"},
		{[]string{"uptime", "-s"}, "2026-12-19 03:05:53\n"},
		{[]string{"uptime", "-s", "-p", "x"}, "2026-12-19 03:05:53\n"},
		{[]string{"uptime", "-p", "-r"}, "1797661899 12345.670000 5 0.50 1.25 2.00\n"},
	}
	for _, test := range tests {
		out, errText, st := run(Uptime, base(t), nil, test.args...)
		if out != test.want || errText != "" || st != 0 {
			t.Errorf("%v: got %q, %q, %d; want %q", test.args, out, errText, st, test.want)
		}
	}
}

// TestUpText holds the times up that uptime of procps-ng 4.0.8 wrote, in
// the short format and in words, for times up from 0 to 68 years.
func TestUpText(t *testing.T) {
	tests := []struct {
		secs          float64
		short, pretty string
	}{
		{0, "0 min", "0 minute"},
		{59.99, "0 min", "0 minute"},
		{61, "1 min", "1 minute"},
		{3599, "59 min", "59 minutes"},
		{3600, " 1:00", "1 hour, 0 minute"},
		{7200, " 2:00", "2 hours, 0 minute"},
		{86399, "23:59", "23 hours, 59 minutes"},
		{86400, "1 day, 0 min", "1 day, 0 minute"},
		{90061, "1 day,  1:01", "1 day, 1 hour, 1 minute"},
		{176400, "2 days,  1:00", "2 days, 1 hour, 0 minute"},
		{604800, "7 days, 0 min", "1 week, 0 minute"},
		{694861, "8 days,  1:01", "1 week, 1 day, 1 hour, 1 minute"},
		{31536000, "365 days, 0 min", "1 year, 0 minute"},
		{315359999, "3649 days, 23:59", "9 years, 52 weeks, 23 hours, 59 minutes"},
		{315360061, "3650 days, 1 min", "1 decade, 1 minute"},
		{700000000, "8101 days, 20:26", "2 decades, 2 years, 10 weeks, 1 day, 20 hours, 26 minutes"},
		{2147483647, "24855 days,  3:14", "6 decades, 8 years, 5 weeks, 3 hours, 14 minutes"},
	}
	for _, test := range tests {
		if got := upText(test.secs, false); got != test.short {
			t.Errorf("upText(%v, false) = %q, want %q", test.secs, got, test.short)
		}
		if got := upText(test.secs, true); got != test.pretty {
			t.Errorf("upText(%v, true) = %q, want %q", test.secs, got, test.pretty)
		}
	}
}

// TestUsers checks the count of users: the sessions of systemd-logind
// whose class is a user when there are sessions, and the utmp file
// otherwise.
func TestUsers(t *testing.T) {
	needUtmp(t)
	mem := base(t)
	write(t, mem, "run/systemd/sessions/1", "CLASS=manager\n", 0o644)
	write(t, mem, "run/systemd/sessions/3", "CLASS=user\nUSER=root\n", 0o644)
	write(t, mem, "run/systemd/sessions/7", "CLASS=user-early\n", 0o644)
	write(t, mem, "run/systemd/sessions/.hidden", "CLASS=user\n", 0o644)
	write(t, mem, "run/systemd/sessions/9~", "CLASS=user\n", 0o644)
	write(t, mem, "run/systemd/sessions/11", "USER=nobody\n", 0o644)
	mkdirs(t, mem, "run/systemd/sessions/12")
	out, _, _ := run(Uptime, mem, nil, "uptime")
	if want := " 06:31:39 up  3:25,  2 users,  load average: 0.50, 1.25, 2.00\n"; out != want {
		t.Errorf("got %q, want %q", out, want)
	}
	// A manager session alone counts no user, and the utmp file is not
	// read.
	mem = base(t)
	write(t, mem, "run/systemd/sessions/1", "CLASS=manager\n", 0o644)
	out, _, _ = run(Uptime, mem, nil, "uptime")
	if want := " 06:31:39 up  3:25,  0 users,  load average: 0.50, 1.25, 2.00\n"; out != want {
		t.Errorf("got %q, want %q", out, want)
	}
	mem = base(t)
	writeUtmp(t, mem, utmp.Record{Type: utmp.UserProcess, PID: 1, Line: "pts/1", User: "root"})
	out, _, _ = run(Uptime, mem, nil, "uptime")
	if want := " 06:31:39 up  3:25,  1 user,  load average: 0.50, 1.25, 2.00\n"; out != want {
		t.Errorf("got %q, want %q", out, want)
	}
}

// TestContainer checks -c and PROCPS_CONTAINER: the time since the
// process 1 started.
func TestContainer(t *testing.T) {
	mem := base(t)
	write(t, mem, "proc/1/stat", "1 (init) S 0 1 1 0 -1 4194560 0 0 0 0 0 0 0 0 20 0 1 0 234567 0 0\n", 0o444)
	for _, test := range []struct {
		env  []string
		args []string
	}{
		{nil, []string{"uptime", "-c", "-p"}},
		{[]string{"PROCPS_CONTAINER="}, []string{"uptime", "-p"}},
	} {
		out, _, _ := run(Uptime, mem, test.env, test.args...)
		if want := "up 2 hours, 46 minutes\n"; out != want {
			t.Errorf("%v %v: got %q, want %q", test.env, test.args, out, want)
		}
	}
}

// TestErrors checks the messages of a system without /proc, as macOS and
// the BSD systems are.
func TestErrors(t *testing.T) {
	mem := vfs.NewMem()
	for _, test := range []struct {
		args    []string
		errText string
	}{
		{[]string{"uptime"}, "uptime: Cannot get system uptime: No such file or directory\n"},
		{[]string{"uptime", "-c"}, "uptime: Cannot get container uptime: No such file or directory\n"},
		{[]string{"uptime", "-s"}, "uptime: Cannot get system uptime: No such file or directory\n"},
		{[]string{"uptime", "-r"}, "uptime: procps_uptime_secs\n"},
	} {
		out, errText, st := run(Uptime, mem, nil, test.args...)
		if out != "" || errText != test.errText || st != 1 {
			t.Errorf("%v: got %q, %q, %d; want %q", test.args, out, errText, st, test.errText)
		}
	}
	out, errText, st := run(W, mem, nil, "w")
	if want := "w: Unable to load process information\n"; out != "" || errText != want || st != 1 {
		t.Errorf("w: got %q, %q, %d; want %q", out, errText, st, want)
	}
}

// TestNumeric checks the load in a locale with a comma as the decimal sign.
func TestNumeric(t *testing.T) {
	needUtmp(t)
	mem := base(t)
	applettest.CommaLocale(t, mem)
	const want = " 06:31:39 up  3:25,  5 users,  load average: 0,50, 1,25, 2,00\n"
	if out, errText, st := run(Uptime, mem, applettest.NumericEnv(mem), "uptime"); out != want || errText != "" || st != 0 {
		t.Errorf("got %q, %q, %d, want %q", out, errText, st, want)
	}
}
