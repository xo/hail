package iostat

import (
	"bytes"
	"context"
	"errors"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applet/applettest"
	"github.com/xo/hail/vfs"
)

// The test TestGolden of applets/internal/sysstat compares the reports with
// those of sysstat, for the files of a system of Linux. The tests here cover
// the rest.

// fakeSystem is the part System of a test.
type fakeSystem struct{}

func (fakeSystem) Uname() (applet.Uname, error) {
	return applet.Uname{Sysname: "HailBSD", Nodename: "canned", Release: "1.0", Machine: "amd64"}, nil
}
func (fakeSystem) NumCPU() (int, int, error) { return 2, 2, nil }
func (fakeSystem) HostID() (uint32, error)   { return 0, nil }

// fakeDisks is the part DiskIO of a test.
type fakeDisks struct {
	disks []applet.DiskCounter
	err   error
}

func (f *fakeDisks) DiskCounters() ([]applet.DiskCounter, error) { return f.disks, f.err }

// fakeClock is a clock whose sleeps call tick.
type fakeClock struct {
	now  time.Time
	tick func()
}

func (c *fakeClock) Now() time.Time { return c.now }
func (c *fakeClock) Sleep(_ context.Context, d time.Duration) error {
	c.now = c.now.Add(d)
	c.tick()
	return nil
}

// newFS returns the file system of a system that started 100 s ago.
func newFS(t *testing.T) *vfs.Mem {
	t.Helper()
	mem := vfs.NewMem()
	for _, dir := range []string{"proc", "alt", "alt/block", "alt/block/vd0"} {
		if err := mem.Mkdir(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	writeFile(t, mem, "proc/uptime", "100.00 100.00\n")
	writeFile(t, mem, "proc/stat", "cpu  100 0 100 800 0 0 0 0 0 0\n")
	return mem
}

// writeFile writes the file name of mem.
func writeFile(t *testing.T, mem *vfs.Mem, name, data string) {
	t.Helper()
	f, err := vfs.OpenFile(mem, name, vfs.O_WRONLY|vfs.O_CREATE|vfs.O_TRUNC, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.Write([]byte(data)); err != nil {
		t.Fatal(err)
	}
	f.Close()
}

// runIostat runs iostat on the host.
func runIostat(mem vfs.Namespace, host applet.Host, args ...string) (string, string, int) {
	var stdout, stderr bytes.Buffer
	inv := &applet.Invocation{
		Args: append([]string{"iostat"}, args...), Stdin: strings.NewReader(""), Stdout: &stdout, Stderr: &stderr,
		FS: mem, Dir: "/", Env: append(applet.Environ{"LC_ALL=C", "TZ=UTC"}, applettest.NumericEnv(mem)...), Host: host,
	}
	st := Iostat.Run(context.Background(), inv).Status
	return stdout.String(), stderr.String(), st
}

// tableOf returns the lines after the header of the disks in out, and the
// header.
func tableOf(t *testing.T, out string) (head string, rows []string) {
	t.Helper()
	_, rest, ok := strings.Cut(out, "Device ")
	if !ok {
		t.Fatalf("no table in %q", out)
	}
	lines := strings.Split(strings.TrimSpace(rest), "\n")
	return strings.Join(strings.Fields(lines[0]), " "), lines[1:]
}

// TestCounters checks that a report has only the columns that the counters
// of the system give.
func TestCounters(t *testing.T) {
	d := applet.DiskCounter{
		Name: "wd0", Reads: 100, ReadBytes: 409600, Writes: 50, WriteBytes: 102400,
		ReadTime: time.Second, WriteTime: time.Second, QueueTime: 3 * time.Second, BusyTime: 10 * time.Second,
	}
	for _, c := range []struct {
		name      string
		has       applet.DiskCounts
		args      []string
		head, row string
	}{
		{
			"basic", 0, []string{"-d"},
			"tps kB_read/s kB_wrtn/s kB_read kB_wrtn", "wd0 1.50 4.00 1.00 400 100",
		},
		{
			"NetBSD", applet.DiskQueue | applet.DiskBusy, []string{"-d", "-x"},
			"r/s rkB/s rareq-sz w/s wkB/s wareq-sz aqu-sz %util", "wd0 1.00 4.00 4.00 0.50 1.00 2.00 0.03 10.00",
		},
		{
			"NetBSD short", applet.DiskQueue | applet.DiskBusy, []string{"-d", "-x", "-s"},
			"tps kB/s await areq-sz aqu-sz %util", "wd0 1.50 5.00 20.00 3.33 0.03 10.00",
		},
		{
			"OpenBSD", applet.DiskBusy, []string{"-d", "-x"},
			"r/s rkB/s rareq-sz w/s wkB/s wareq-sz %util", "wd0 1.00 4.00 4.00 0.50 1.00 2.00 10.00",
		},
		{
			"Windows", applet.DiskTimes | applet.DiskQueue | applet.DiskBusy, []string{"-d", "-x"},
			"r/s rkB/s r_await rareq-sz w/s wkB/s w_await wareq-sz aqu-sz %util", "wd0 1.00 4.00 10.00 4.00 0.50 1.00 20.00 2.00 0.03 10.00",
		},
	} {
		t.Run(c.name, func(t *testing.T) {
			mem := newFS(t)
			d.Has = c.has
			host := applet.Host{
				System: fakeSystem{}, Procs: &applet.FileProcs{FS: mem},
				DiskIO: &fakeDisks{disks: []applet.DiskCounter{d}},
			}
			stdout, stderr, st := runIostat(mem, host, c.args...)
			if st != 0 || stderr != "" || !strings.HasPrefix(stdout, "HailBSD 1.0 (canned) ") {
				t.Fatalf("got status %d, %q, %q", st, stdout, stderr)
			}
			head, rows := tableOf(t, stdout)
			if len(rows) != 1 || head != c.head || strings.Join(strings.Fields(rows[0]), " ") != c.row {
				t.Errorf("got\n%s\n%q\nwant\n%s\n%s", head, rows, c.head, c.row)
			}
		})
	}
}

// TestNoDisks checks the message of a system without counters of disks,
// where the processors still work.
func TestNoDisks(t *testing.T) {
	mem := newFS(t)
	host := applet.Host{System: fakeSystem{}, Procs: &applet.FileProcs{FS: mem}, DiskIO: &fakeDisks{err: errors.ErrUnsupported}}
	stdout, stderr, st := runIostat(mem, host)
	if st != 1 || stdout != "" || !strings.Contains(stderr, "-c shows the processors") {
		t.Errorf("got status %d, %q, %q", st, stdout, stderr)
	}
	stdout, stderr, st = runIostat(mem, host, "-c")
	if st != 0 || stderr != "" || !strings.Contains(stdout, "10.00    0.00   10.00    0.00    0.00   80.00") {
		t.Errorf("-c: got status %d, %q, %q", st, stdout, stderr)
	}
}

// TestComeBack checks a disk that goes away and comes back, and a disk whose
// counters start again.
func TestComeBack(t *testing.T) {
	mem := newFS(t)
	disks := &fakeDisks{disks: []applet.DiskCounter{{Name: "sd0", Reads: 1000}, {Name: "sd1", Reads: 1000}}}
	clock := &fakeClock{}
	n := 0
	clock.tick = func() {
		n++
		writeFile(t, mem, "proc/uptime", []string{"", "110.00", "120.00", "130.00"}[n])
		disks.disks = [][]applet.DiskCounter{
			nil,
			{{Name: "sd1", Reads: 20}},
			{{Name: "sd0", Reads: 1030}, {Name: "sd1", Reads: 20}},
			{{Name: "sd0", Reads: 1040}, {Name: "sd1", Reads: 60}},
		}[n]
	}
	host := applet.Host{System: fakeSystem{}, Procs: &applet.FileProcs{FS: mem}, DiskIO: disks, Clock: clock}
	stdout, stderr, st := runIostat(mem, host, "-d", "-y", "10", "3")
	if st != 0 || stderr != "" {
		t.Fatalf("got status %d, %q", st, stderr)
	}
	var got []string
	for line := range strings.Lines(stdout) {
		if f := strings.Fields(line); len(f) > 2 && strings.HasPrefix(f[0], "sd") {
			got = append(got, f[0]+" "+f[1])
		}
	}
	want := "sd1 2.00, sd0 3.00, sd1 0.00, sd0 1.00, sd1 4.00"
	if s := strings.Join(got, ", "); s != want {
		t.Errorf("got %s, want %s", s, want)
	}
}

// TestAlternative reads counters from a folder.
func TestAlternative(t *testing.T) {
	mem := newFS(t)
	writeFile(t, mem, "alt/block/vd0/stat", "100 0 800 5 0 0 0 0 0 9 9\n")
	writeFile(t, mem, "alt/diskstats", "8 0 vd0 100 0 800 5 0 0 0 0 0 9 9\n8 1 vd0p1 50 0 800 5 0 0 0 0 0 9 9\n")
	host := applet.Host{System: fakeSystem{}, Procs: &applet.FileProcs{FS: mem}, DiskIO: &fakeDisks{disks: []applet.DiskCounter{{Name: "wd0", Reads: 100}}}}
	for args, want := range map[string]string{
		"-d -f alt":    "vd0",
		"-d +f alt":    "vd0 wd0",
		"-d -f alt -p": "vd0 vd0p1",
	} {
		stdout, stderr, st := runIostat(mem, host, strings.Fields(args)...)
		if st != 0 || stderr != "" {
			t.Fatalf("%s: got status %d, %q", args, st, stderr)
		}
		_, rows := tableOf(t, stdout)
		var names []string
		for _, r := range rows {
			names = append(names, strings.Fields(r)[0])
		}
		if s := strings.Join(names, " "); s != want {
			t.Errorf("%s: got %s, want %s", args, s, want)
		}
	}
	if _, stderr, st := runIostat(mem, host, "-f", "nosuch"); st != 1 || !strings.Contains(stderr, "--help") {
		t.Errorf("a folder that does not exist: got status %d, %q", st, stderr)
	}
}

// TestErrors checks the messages of files that are not there, and of names
// with control characters.
func TestErrors(t *testing.T) {
	mem := newFS(t)
	host := applet.Host{System: fakeSystem{}, Procs: &applet.FileProcs{FS: mem}, DiskIO: &fakeDisks{disks: []applet.DiskCounter{{Name: "a\x1b[2J", Reads: 1}}}}
	if stdout, _, st := runIostat(mem, host, "-d"); st != 0 || strings.Contains(stdout, "\x1b") || !strings.Contains(stdout, "a?[2J") {
		t.Errorf("a control character: got status %d, %q", st, stdout)
	}
	if _, stderr, st := runIostat(mem, host, "-j", "ID"); st != 1 || stderr != "Invalid type of persistent device name\n" {
		t.Errorf("-j: got status %d, %q", st, stderr)
	}
	if err := mem.Remove("proc/stat"); err != nil {
		t.Fatal(err)
	}
	if _, stderr, st := runIostat(mem, host); st != 2 || stderr != "Cannot open /proc/stat: No such file or directory\n" {
		t.Errorf("no stat: got status %d, %q", st, stderr)
	}
	if err := mem.Remove("proc/uptime"); err != nil {
		t.Fatal(err)
	}
	if _, stderr, st := runIostat(mem, host); st != 2 || stderr != "Cannot read /proc/uptime\n" {
		t.Errorf("no uptime: got status %d, %q", st, stderr)
	}
}

// TestSystem reads the counters of the system of the test.
func TestSystem(t *testing.T) {
	host := applet.SystemHost()
	args := []string{"-x"}
	switch runtime.GOOS {
	case "js", "wasip1":
		t.Skip("WebAssembly has no counters")
	case "darwin":
		args = []string{"-c"}
	}
	stdout, stderr, st := runIostat(vfs.OS(), host, args...)
	if st != 0 || stderr != "" {
		t.Fatalf("got status %d, %q, %q", st, stdout, stderr)
	}
	t.Log(stdout)
	if !strings.Contains(stdout, "avg-cpu: ") {
		t.Errorf("got %q", stdout)
	}
	if runtime.GOOS == "darwin" {
		if _, stderr, st := runIostat(vfs.OS(), host); st != 1 || stderr == "" {
			t.Errorf("the disks: got status %d, %q", st, stderr)
		}
		return
	}
	if _, rows := tableOf(t, stdout); len(rows) == 0 {
		t.Errorf("got no disk in %q", stdout)
	}
}

// TestNumeric checks the decimal sign of a locale with a comma. JSON keeps the
// point.
func TestNumeric(t *testing.T) {
	mem := newFS(t)
	applettest.CommaLocale(t, mem)
	host := applet.Host{
		System: fakeSystem{}, Procs: &applet.FileProcs{FS: mem},
		DiskIO: &fakeDisks{disks: []applet.DiskCounter{{Name: "wd0", Reads: 100, ReadBytes: 409600, Writes: 50, WriteBytes: 102400}}},
	}
	for _, tt := range []struct{ args, want string }{
		{"-d", "wd0 1,50 4,00 1,00 400 100"},
		{"-c", "10,00 0,00 10,00 0,00 0,00 80,00"},
		{"-d -o JSON", `"tps": 1.50`},
	} {
		stdout, stderr, st := runIostat(mem, host, strings.Fields(tt.args)...)
		if got := strings.Join(strings.Fields(stdout), " "); st != 0 || stderr != "" || !strings.Contains(got, tt.want) {
			t.Errorf("%s: got status %d, %q, %q, want %q", tt.args, st, stdout, stderr, tt.want)
		}
	}
}
