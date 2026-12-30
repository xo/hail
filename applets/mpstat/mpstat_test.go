package mpstat

import (
	"bytes"
	"context"
	"os"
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

// newFS returns a file system with the files of a system that has no files
// but those that the part Procs makes.
func newFS(t *testing.T, stat string) *vfs.Mem {
	t.Helper()
	mem := vfs.NewMem()
	if err := mem.Mkdir("proc", 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, mem, "proc/uptime", "100.00 100.00\n")
	writeFile(t, mem, "proc/stat", stat)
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

// runMpstat runs mpstat on the host.
func runMpstat(ctx context.Context, fsys vfs.Namespace, host applet.Host, args ...string) (string, string, int) {
	var stdout, stderr bytes.Buffer
	inv := &applet.Invocation{
		Args: append([]string{"mpstat"}, args...), Stdin: strings.NewReader(""), Stdout: &stdout, Stderr: &stderr,
		FS: fsys, Dir: "/", Env: append(applet.Environ{"LC_ALL=C", "TZ=UTC", "S_COLORS=never"}, applettest.NumericEnv(fsys)...), Host: host,
	}
	st := Mpstat.Run(ctx, inv).Status
	return stdout.String(), stderr.String(), st
}

// rows returns the fields of the lines of out that have a time and more than
// one number.
func rows(out string) []string {
	var got []string
	for line := range strings.Lines(out) {
		if f := strings.Fields(line); len(f) > 2 && strings.Contains(f[0], ":") && !strings.Contains(line, "/s") && !strings.Contains(line, "%") {
			got = append(got, strings.Join(f[1:], " "))
		}
	}
	return got
}

// TestNoFiles checks a system that has no files but uptime and stat.
func TestNoFiles(t *testing.T) {
	const each = "cpu  200 0 200 1600 0 0 0 0 0 0\ncpu0 150 0 50 800 0 0 0 0 0 0\ncpu1 50 0 150 800 0 0 0 0 0 0\nintr 0\n"
	const total = "cpu  200 0 200 1600 0 0 0 0 0 0\nintr 500\n"
	for _, c := range []struct {
		name, stat, args string
		// want is the text of the rows, or a part of the message for the
		// status status.
		want   string
		status int
	}{
		{"all", each, "", "all 10.00 0.00 10.00 0.00 0.00 0.00 0.00 0.00 0.00 80.00", 0},
		{"one", each, "-P 1", "1 5.00 0.00 15.00 0.00 0.00 0.00 0.00 0.00 0.00 80.00", 0},
		{"only a total", total, "", "all 10.00 0.00 10.00 0.00 0.00 0.00 0.00 0.00 0.00 80.00", 0},
		{"one of a total", total, "-P 1", "does not give the times of each processor", 2},
		{"interrupts", total, "-I SUM", "all 5.00", 0},
		{"no interrupts", each, "-I SUM", "does not count its interrupts", 2},
		{"the interrupts of a processor", each, "-I CPU", "Cannot open /proc/interrupts", 2},
		{"software interrupts", each, "-I SCPU", "Cannot open /proc/softirqs", 2},
		{"topology", each, "-T", "does not say where a processor is", 1},
	} {
		t.Run(c.name, func(t *testing.T) {
			mem := newFS(t, c.stat)
			host := applet.Host{System: fakeSystem{}, Procs: &applet.FileProcs{FS: mem}}
			stdout, stderr, st := runMpstat(context.Background(), mem, host, strings.Fields(c.args)...)
			got := strings.Join(rows(stdout), "\n")
			if c.status != 0 {
				got = stderr
			}
			if st != c.status || !strings.Contains(got, c.want) || c.status == 0 && (got != c.want || stderr != "") {
				t.Errorf("got status %d, %q, %q, want %d, %q", st, stdout, stderr, c.status, c.want)
			}
		})
	}
}

// screen is a terminal of 6 lines.
type screen struct {
	applet.Terminals
}

func (screen) IsTerminal(any) bool              { return true }
func (screen) Size(any) (applet.WinSize, error) { return applet.WinSize{Rows: 6, Cols: 80}, nil }

// sleeper is a clock that stops the applet at the sleep number stop.
type sleeper struct {
	now  time.Time
	stop int
	end  context.CancelFunc
}

func (s *sleeper) Now() time.Time { return s.now }
func (s *sleeper) Sleep(ctx context.Context, d time.Duration) error {
	s.now = s.now.Add(d)
	if s.stop--; s.stop == 0 {
		s.end()
	}
	return ctx.Err()
}

// TestPages counts the headers on a terminal, and ends the applet by its
// context, as SIGTERM does.
func TestPages(t *testing.T) {
	if runtime.GOOS == "js" {
		t.Skip("the browser has no descriptors")
	}
	mem := newFS(t, "cpu  1 0 0 1\ncpu0 1 0 0 1\n")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	host := applet.Host{System: fakeSystem{}, Procs: &applet.FileProcs{FS: mem}, Terms: screen{}, Clock: &sleeper{stop: 10, end: cancel}}
	var stderr bytes.Buffer
	out, err := os.CreateTemp(t.TempDir(), "out")
	if err != nil {
		t.Fatal(err)
	}
	defer out.Close()
	inv := &applet.Invocation{
		Args: []string{"mpstat", "1"}, Stdin: strings.NewReader(""), Stdout: out, Stderr: &stderr,
		FS: mem, Dir: "/", Env: applet.Environ{"S_COLORS=never"}, Host: host,
	}
	if st := Mpstat.Run(ctx, inv).Status; st != 1 {
		t.Errorf("got status %d", st)
	}
	buf, err := os.ReadFile(out.Name())
	if err != nil {
		t.Fatal(err)
	}
	// Four rows fit a page, and there are 9 of them.
	if n, r := strings.Count(string(buf), "%usr"), strings.Count(string(buf), " all "); n != 3 || r != 9 {
		t.Errorf("got %d headers and %d rows in %q", n, r, buf)
	}
}

// TestLists checks the values of -P and -N.
func TestLists(t *testing.T) {
	for s, ok := range map[string]bool{
		"0": true, "0,,3": true, "1-": true, "0-3": true, "all,2": true, "ALL": true, "": true,
		"4": false, "-1": false, "2-1": false, "x": false, "0-4": false, "99999999999999999999": false, "all-": false, "1-2-3": false,
	} {
		var l list
		if got := l.parse(s, 4); got != ok {
			t.Errorf("%q: got %v", s, got)
		}
	}
}

// TestSystem reads the counters of the system of the test.
func TestSystem(t *testing.T) {
	if runtime.GOOS == "js" || runtime.GOOS == "wasip1" {
		t.Skip("WebAssembly has no counters")
	}
	for _, args := range [][]string{nil, {"-P", "ALL"}} {
		stdout, stderr, st := runMpstat(context.Background(), vfs.OS(), applet.SystemHost(), args...)
		t.Log(stdout)
		got := rows(stdout)
		if st != 0 || stderr != "" || len(got) == 0 || !strings.HasPrefix(got[0], "all ") || args != nil && len(got) < 2 {
			t.Errorf("%q: got status %d, %q, %q", args, st, stdout, stderr)
		}
	}
}

// TestNumeric checks the decimal sign of a locale with a comma. JSON keeps the
// point.
func TestNumeric(t *testing.T) {
	mem := newFS(t, "cpu  200 0 200 1600 0 0 0 0 0 0\nintr 500\n")
	applettest.CommaLocale(t, mem)
	host := applet.Host{System: fakeSystem{}, Procs: &applet.FileProcs{FS: mem}}
	for _, tt := range []struct{ args, want string }{
		{"", "all 10,00 0,00 10,00 0,00 0,00 0,00 0,00 0,00 0,00 80,00"},
		{"-I SUM", "all 5,00"},
		{"-o JSON", `"idle": 80.00`},
	} {
		stdout, stderr, st := runMpstat(context.Background(), mem, host, strings.Fields(tt.args)...)
		if got := strings.Join(strings.Fields(stdout), " "); st != 0 || stderr != "" || !strings.Contains(got, tt.want) {
			t.Errorf("%s: got status %d, %q, %q, want %q", tt.args, st, stdout, stderr, tt.want)
		}
	}
}
