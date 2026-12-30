package top

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applet/applettest"
	"github.com/xo/hail/vfs"
)

// TestGolden runs the cases of top and compares the answers with
// procps-ng.
func TestGolden(t *testing.T) {
	applettest.Golden(t, Top)
}

// statLine returns a line of /proc/PID/stat with the fields that top
// reads.
func statLine(pid, comm, state string, utime, start, vsize int64) string {
	f := []string{pid, "(" + comm + ")", state, "0", "1", "1", "0", "-1", "4194304", "0", "0", "0", "0",
		itoa(utime), "0", "0", "0", "20", "0", "1", "0", itoa(start), itoa(vsize), "0"}
	return strings.Join(f, " ") + "\n"
}

// itoa returns n in decimal.
func itoa(n int64) string {
	return strconv.FormatInt(n, 10)
}

// fakeClock is a clock that moves only when top sleeps. Each sleep calls
// step.
type fakeClock struct {
	now  time.Time
	step func()
}

func (c *fakeClock) Now() time.Time {
	return c.now
}

func (c *fakeClock) Sleep(ctx context.Context, d time.Duration) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	c.now = c.now.Add(d)
	if c.step != nil {
		c.step()
	}
	return nil
}

// memProc returns a /proc in memory with two processes: sh, which used a
// second of the processor in the 5.5 seconds since it started, and sleep, which holds 15 GiB of memory.
func memProc(t *testing.T) *vfs.Mem {
	t.Helper()
	mem := vfs.NewMem()
	for _, d := range []string{"etc", "proc", "proc/sys", "proc/sys/kernel", "proc/1", "proc/2"} {
		if err := mem.Mkdir(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	files := map[string]string{
		"etc/passwd":              "root:x:0:0:root:/root:/bin/sh\n",
		"proc/uptime":             "3725.50 1000.00\n",
		"proc/loadavg":            "0.50 0.25 0.10 1/100 200\n",
		"proc/stat":               "cpu  100 0 50 800 50 0 0 0 0 0\nbtime 0\n",
		"proc/meminfo":            "MemTotal:       16777216 kB\nMemFree:          262144 kB\nMemAvailable:     524288 kB\nBuffers:               0 kB\nCached:           131072 kB\nSReclaimable:          0 kB\nSwapTotal:             0 kB\nSwapFree:              0 kB\n",
		"proc/sys/kernel/pid_max": "4194304\n",
		"proc/1/stat":             statLine("1", "sh", "S", 100, 372000, 10485760),
		"proc/1/status":           "Uid:\t0\t0\t0\t0\nVmRSS:\t    2048 kB\nRssFile:\t    1024 kB\nRssShmem:\t       0 kB\n",
		"proc/1/cmdline":          "sh\x00-c\x00loop\x00",
		"proc/2/stat":             statLine("2", "sleep", "R", 0, 100000, 16106127360),
		"proc/2/status":           "Uid:\t1000\t1000\t1000\t1000\nVmRSS:\t 3145728 kB\nRssFile:\t       0 kB\nRssShmem:\t       0 kB\n",
		"proc/2/cmdline":          "",
	}
	for name, data := range files {
		writeFile(t, mem, name, data)
	}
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

// runTop runs top on the file system mem with the clock clock.
func runTop(mem *vfs.Mem, clock *fakeClock, args ...string) (string, string, int) {
	var stdout, stderr bytes.Buffer
	inv := &applet.Invocation{
		Args: append([]string{"top"}, args...), Stdin: strings.NewReader(""), Stdout: &stdout, Stderr: &stderr,
		FS: mem, Dir: "/", Env: applet.Environ{"LC_ALL=C", "TZ=UTC"},
		Host: applet.Host{Procs: &applet.FileProcs{FS: mem}, Clock: clock, Users: &applet.FileUsers{FS: mem, Process: &applet.IDs{}}},
	}
	st := Top.Run(context.Background(), inv).Status
	return stdout.String(), stderr.String(), st
}

// TestUsers checks that top counts the sessions of systemd-logind, as uptime
// does.
func TestUsers(t *testing.T) {
	t.Parallel()
	mem := memProc(t)
	for _, d := range []string{"run", "run/systemd", "run/systemd/sessions"} {
		if err := mem.Mkdir(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	writeFile(t, mem, "run/systemd/sessions/1", "CLASS=manager\n")
	writeFile(t, mem, "run/systemd/sessions/2", "CLASS=user\n")
	stdout, stderr, status := runTop(mem, &fakeClock{}, "-b", "-n", "1")
	if first, _, _ := strings.Cut(stdout, "\n"); !strings.Contains(first, ",  1 user,  load") || status != 0 {
		t.Errorf("expected 1 user, got: %q, %q, status %d", first, stderr, status)
	}
}

// The lines of the first frame of memProc.
const (
	summary1 = "top - 12:00:00 up  1:02,  0 users,  load average: 0.50, 0.25, 0.10\n" +
		"Tasks: 2 total, 1 running, 1 sleep, 0 d-sleep, 0 stopped, 0 zombie\n" +
		"%Cpu(s): 10.0 us,  5.0 sy,  0.0 ni, 80.0 id,  5.0 wa,  0.0 hi,  0.0 si,  0.0 st \n" +
		"MiB Mem :  16384.0 total,    256.0 free,  15872.0 used,    128.0 buff/cache     \n" +
		"MiB Swap:      0.0 total,      0.0 free,      0.0 used.    512.0 avail Mem \n\n"
	header = "    PID USER      PR  NI    VIRT    RES    SHR S  %CPU  %MEM     TIME+ COMMAND\n"
	row1   = "      1 root      20   0   10240   2048   1024 S  18.2   0.0   0:01.00 sh\n"
	row2   = "      2 1000      20   0   15.0g   3.0g      0 R   0.0  18.8   0:00.00 sleep\n"
)

// cutLines cuts each line of s at width bytes.
func cutLines(s string, width int) string {
	lines := strings.SplitAfter(s, "\n")
	for i, l := range lines {
		l = strings.TrimSuffix(l, "\n")
		if len(l) > width {
			lines[i] = l[:width] + "\n"
		}
	}
	return strings.Join(lines, "")
}

// TestBatch checks the frames of -b on a /proc in memory.
func TestBatch(t *testing.T) {
	now := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	for _, tt := range []struct {
		args []string
		want string
	}{
		{[]string{"-b", "-n", "1"}, summary1 + header + row1 + row2 + "\n"},
		{[]string{"-b", "-n", "1", "-o", "-PID", "-p", "2,1"}, summary1 + header + row1 + row2 + "\n"},
		{[]string{"-b", "-n", "1", "-o", "%MEM"}, summary1 + header + row2 + row1 + "\n"},
		{[]string{"-b", "-n", "1", "-i", "-c"}, summary1 + header + strings.Replace(row1, " sh\n", " sh -c l+\n", 1) + "\n"},
		{[]string{"-b", "-n", "1", "-u", "root", "-c", "-w", "79"}, cutLines(strings.Replace(summary1, "Tasks: 2 total, 1 running", "Tasks: 1 total, 0 running", 1), 79) +
			header + "      1 root      20   0   10240   2048   1024 S  18.2   0.0   0:01.00 sh -c +\n\n"},
		{[]string{"-b", "-n", "1", "-w", "60", "-E", "g"}, cutLines(strings.ReplaceAll(strings.NewReplacer(
			"MiB", "GiB", "  16384.0", "     16.0", "    256.0", "      0.2", "  15872.0", "     15.5", "    128.0", "      0.1", "    512.0", "      0.5").Replace(summary1), "\n\n", "\n"), 60) + "\n" +
			"    PID USER      PR  NI    VIRT    RES    SHR S  %CPU\n" +
			"      1 root      20   0   10240   2048   1024 S  18.2\n" +
			"      2 1000      20   0   15.0g   3.0g      0 R   0.0\n\n"},
	} {
		mem := memProc(t)
		got, stderr, st := runTop(mem, &fakeClock{now: now}, tt.args...)
		if got != tt.want || stderr != "" || st != 0 {
			t.Errorf("top %q: status %d, stderr %q\ngot:\n%s\nwant:\n%s", tt.args, st, stderr, got, tt.want)
		}
	}

	// The second frame counts the time since the first.
	mem := memProc(t)
	clock := &fakeClock{now: now}
	clock.step = func() {
		writeFile(t, mem, "proc/1/stat", statLine("1", "sh", "S", 150, 372000, 10485760))
		writeFile(t, mem, "proc/stat", "cpu  150 0 50 850 50 0 0 0 0 0\nbtime 0\n")
	}
	got, _, st := runTop(mem, clock, "-b", "-n", "2", "-d", "1")
	frame2 := strings.Replace(strings.Replace(summary1, "12:00:00", "12:00:01", 1),
		"%Cpu(s): 10.0 us,  5.0 sy,  0.0 ni, 80.0 id,  5.0 wa", "%Cpu(s): 50.0 us,  0.0 sy,  0.0 ni, 50.0 id,  0.0 wa", 1) +
		header + strings.Replace(row1, "S  18.2   0.0   0:01.00", "S  50.0   0.0   0:01.50", 1) + row2 + "\n"
	if want := summary1 + header + row1 + row2 + "\n" + frame2; got != want || st != 0 {
		t.Errorf("-n 2: status %d\ngot:\n%s\nwant:\n%s", st, got, want)
	}
}

// TestUsage checks the errors of the options.
func TestUsage(t *testing.T) {
	for _, tt := range []struct {
		args   []string
		stderr string
	}{
		{[]string{"-n", "x"}, "top: bad iterations argument 'x'\n"},
		{[]string{"-n", "0"}, "top: bad iterations argument '0'\n"},
		{[]string{"-d", "x"}, "top: bad delay interval 'x'\n"},
		{[]string{"-d", "-1"}, "top: -d requires positive argument\n"},
		{[]string{"-p", "x"}, "top: bad pid 'x'\n"},
		{[]string{"-u", "nosuch"}, "top: Invalid user\n"},
		{[]string{"-w", "x"}, "top: bad width arg 'x'\n"},
		{[]string{"-o", "bogus"}, "top: unrecognized field name 'bogus'\n"},
		{[]string{"-E", "x"}, "top: bad memory scaling arg 'x'\n"},
		{[]string{"foo"}, "top: unknown option 'foo'\n"},
	} {
		got, stderr, st := runTop(memProc(t), &fakeClock{}, tt.args...)
		if got != "" || stderr != tt.stderr || st != 1 {
			t.Errorf("top %q: got %q, %q, %d, want %q", tt.args, got, stderr, st, tt.stderr)
		}
	}
}

// runTopEnv runs top as runTop does, with the variables env, and with the
// standard output on a terminal of rows by cols when cols is above 0.
func runTopEnv(mem *vfs.Mem, clock *fakeClock, env []string, rows, cols int, args ...string) (string, string, int) {
	var stdout, stderr bytes.Buffer
	var terms applet.Terminals
	if cols > 0 {
		terms = applettest.NewTerms(applet.WinSize{Rows: uint16(rows), Cols: uint16(cols)}, &stdout)
	}
	inv := &applet.Invocation{
		Args: append([]string{"top"}, args...), Stdin: strings.NewReader(""), Stdout: &stdout, Stderr: &stderr,
		FS: mem, Dir: "/", Env: slices.Concat(applet.Environ{"LC_ALL=C", "TZ=UTC"}, applettest.NumericEnv(mem), env),
		Host: applet.Host{Procs: &applet.FileProcs{FS: mem}, Clock: clock, Terms: terms, Users: &applet.FileUsers{FS: mem, Process: &applet.IDs{}}},
	}
	st := Top.Run(context.Background(), inv).Status
	return stdout.String(), stderr.String(), st
}

// TestSize checks the width and the rows of a frame: the size of a
// terminal, COLUMNS, and -w without a width, which takes COLUMNS and
// LINES. top of procps-ng 4.0.7 dropped the lines of memory, and then
// the lines of tasks and processors, when LINES left no room for them.
// Each case gives the width of -w that it matches, and the lines of that
// frame that it keeps.
func TestSize(t *testing.T) {
	now := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	all := []int{0, 1, 2, 3, 4, 5, 6, 7, 8, 9}
	for _, tt := range []struct {
		env        []string
		rows, cols int
		args       []string
		width      string
		keep       []int
	}{
		{[]string{"COLUMNS=50"}, 0, 0, nil, "50", all},
		{[]string{"COLUMNS=600"}, 0, 0, nil, "512", all},
		{[]string{"COLUMNS=x"}, 0, 0, nil, "80", all},
		{[]string{"COLUMNS=40"}, 30, 60, nil, "60", all},
		{[]string{"COLUMNS=40"}, 30, 60, []string{"-w", "70"}, "70", all},
		{[]string{"COLUMNS=40", "LINES=8"}, 30, 60, []string{"-w"}, "40", []int{0, 1, 2, 3, 4, 5, 6, 7, 9}},
		{nil, 30, 60, []string{"-w"}, "512", all},
		{[]string{"LINES=8"}, 0, 0, []string{"-w"}, "512", []int{0, 1, 2, 3, 4, 5, 6, 7, 9}},
		{[]string{"LINES=7"}, 0, 0, []string{"-w"}, "512", []int{0, 1, 2, 3, 4, 5, 6, 9}},
		{[]string{"LINES=6"}, 0, 0, []string{"-w"}, "512", []int{0, 1, 2, 5, 6, 7, 9}},
		{[]string{"LINES=5"}, 0, 0, []string{"-w"}, "512", []int{0, 1, 2, 5, 6, 9}},
		{[]string{"LINES=4"}, 0, 0, []string{"-w"}, "512", []int{0, 5, 6, 7, 9}},
		{[]string{"LINES=1"}, 0, 0, []string{"-w"}, "512", []int{0, 5, 6, 9}},
		{[]string{"LINES=1"}, 0, 0, nil, "80", all},
	} {
		full, _, _ := runTop(memProc(t), &fakeClock{now: now}, "-b", "-n", "1", "-w", tt.width)
		lines := strings.SplitAfter(full, "\n")
		var want strings.Builder
		for _, i := range tt.keep {
			want.WriteString(lines[i])
		}
		args := append([]string{"-b", "-n", "1"}, tt.args...)
		got, stderr, st := runTopEnv(memProc(t), &fakeClock{now: now}, tt.env, tt.rows, tt.cols, args...)
		if got != want.String() || stderr != "" || st != 0 {
			t.Errorf("top %q with %q on %dx%d: status %d, stderr %q\ngot:\n%s\nwant:\n%s", args, tt.env, tt.cols, tt.rows, st, stderr, got, want.String())
		}
	}
}

// TestRC reads the file of configuration, from a file that top of
// procps-ng 4.0.7 wrote with its command W, in testdata/toprc. Its delay
// is half a second.
func TestRC(t *testing.T) {
	base, err := os.ReadFile(filepath.Join("testdata", "toprc"))
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	firstWindow := func(old, new string) func(string) string {
		return func(s string) string { return strings.Replace(s, old, new, 1) }
	}
	replace := func(old, new string) func(string) string {
		return func(s string) string { return strings.ReplaceAll(s, old, new) }
	}
	same := func(s string) string { return s }
	kib := strings.NewReplacer("MiB", "KiB", "  16384.0 total", " 16777216 total", "    256.0 free", "   262144 free",
		"  15872.0 used", " 16252928 used", "    128.0 buff", "   131072 buff", "      0.0", "        0", "    512.0 avail", "   524288 avail")
	for _, tt := range []struct {
		name string
		edit func(string) string
		env  []string
		args []string
		want string
	}{
		{".config", same, nil, nil, summary1 + header + row1 + row2 + "\n"},
		{".config", firstWindow("winflags=193844, sortindx=18", "winflags=193972, sortindx=0"), nil, nil,
			summary1 + header + strings.Replace(row2, " sleep\n", " [sleep]\n", 1) + strings.Replace(row1, " sh\n", " sh -c l+\n", 1) + "\n"},
		{".config", firstWindow("winflags=193844, sortindx=18", "winflags=193972, sortindx=0"), nil, []string{"-c"},
			summary1 + header + row2 + row1 + "\n"},
		{".config", firstWindow("winflags=193844, sortindx=18", "winflags=193840, sortindx=0"), nil, nil,
			summary1 + header + row1 + row2 + "\n"},
		{".config", firstWindow("winflags=193844, sortindx=18", "winflags=193840, sortindx=0"), nil, []string{"-o", "+PID"},
			summary1 + header + row2 + row1 + "\n"},
		{".config", firstWindow("winflags=193844", "winflags=193812"), nil, nil, summary1 + header + row1 + "\n"},
		{".config", firstWindow("winflags=193844", "winflags=193812"), nil, []string{"-i"}, summary1 + header + row1 + row2 + "\n"},
		{".config", firstWindow("maxtasks=0", "maxtasks=1"), nil, nil, summary1 + header + row1 + "\n"},
		{".config", replace("Summ_mscale=1", "Summ_mscale=0"), nil, nil, kib.Replace(summary1) + header + row1 + row2 + "\n"},
		{".config", replace("Summ_mscale=1", "Summ_mscale=9"), nil, nil, kib.Replace(summary1) + header + row1 + row2 + "\n"},
		{".config", replace("Summ_mscale=1", "Summ_mscale=0"), nil, []string{"-E", "m"}, summary1 + header + row1 + row2 + "\n"},
		{".config", replace("Mode_irixps=1", "Mode_irixps=0"), nil, nil,
			summary1 + header + strings.Replace(row1, "18.2", " 9.1", 1) + row2 + "\n"},
		{".toprc", firstWindow("sortindx=18", "sortindx=0"), nil, nil, summary1 + header + row2 + row1 + "\n"},
		{"xdg", firstWindow("sortindx=18", "sortindx=21"), []string{"XDG_CONFIG_HOME=/home/u/xdg"}, nil, summary1 + header + row2 + row1 + "\n"},
		{".config", firstWindow("sortindx=18", "sortindx=33"), nil, nil, summary1 + header + row1 + row2 + "\n"},
		{".config", replace("\n", "\r\n"), nil, nil, summary1 + header + row1 + row2 + "\n"},
	} {
		mem := memProc(t)
		writeFile(t, mem, "proc/stat", "cpu  100 0 50 800 50 0 0 0 0 0\ncpu0 1\ncpu1 1\nbtime 0\n")
		writeRC(t, mem, tt.name, tt.edit(string(base)))
		env := append([]string{"HOME=/home/u"}, tt.env...)
		got, stderr, st := runTopEnv(mem, &fakeClock{now: now}, env, 0, 0, append([]string{"-b", "-n", "1"}, tt.args...)...)
		if got != tt.want || stderr != "" || st != 0 {
			t.Errorf("%s %q: status %d, stderr %q\ngot:\n%s\nwant:\n%s", tt.name, tt.args, st, stderr, got, tt.want)
		}
	}

	// The delay of the file sets the time between frames, and -d wins.
	for _, tt := range []struct {
		args []string
		want time.Duration
	}{
		{nil, 500 * time.Millisecond},
		{[]string{"-d", "2"}, 2 * time.Second},
	} {
		mem := memProc(t)
		writeRC(t, mem, ".config", string(base))
		clock := &fakeClock{now: now}
		_, _, st := runTopEnv(mem, clock, []string{"HOME=/home/u"}, 0, 0, append([]string{"-b", "-n", "2"}, tt.args...)...)
		if got := clock.now.Sub(now); got != tt.want || st != 0 {
			t.Errorf("delay with %q: %v, status %d, want %v", tt.args, got, st, tt.want)
		}
	}
}

// writeRC writes the file of configuration s into the home folder
// /home/u of mem: in .config/procps, in xdg/procps or as .toprc.
func writeRC(t *testing.T, mem *vfs.Mem, where, s string) {
	t.Helper()
	for _, d := range []string{"home", "home/u", "home/u/.config", "home/u/.config/procps", "home/u/xdg", "home/u/xdg/procps"} {
		_ = mem.Mkdir(d, 0o755)
	}
	switch where {
	case ".config":
		writeFile(t, mem, "home/u/.config/procps/toprc", s)
	case "xdg":
		writeFile(t, mem, "home/u/xdg/procps/toprc", s)
	case ".toprc":
		writeFile(t, mem, "home/u/.toprc", s)
	}
}

// TestRCErrors checks the files of configuration that top refuses. top of
// procps-ng 4.0.7 refused each before it read the options.
func TestRCErrors(t *testing.T) {
	base, err := os.ReadFile(filepath.Join("testdata", "toprc"))
	if err != nil {
		t.Fatal(err)
	}
	rc := string(base)
	const incompatible = "top: incompatible rcfile, you should delete '/home/u/.config/procps/toprc'\n"
	const window1 = "top: window entry #1 corrupt, please delete '/home/u/.config/procps/toprc'\n"
	first := func(old, new string) string { return strings.Replace(rc, old, new, 1) }
	lines := strings.SplitAfter(rc, "\n")
	for _, tt := range []struct {
		name, data, want string
	}{
		{"garbage", "garbage\n", incompatible},
		{"empty", "", incompatible},
		{"two lines", lines[0] + lines[1], window1},
		{"a newer form", first("Id:n", "Id:z"), incompatible},
		{"an older form", first("Id:n", "Id:a"), window1},
		{"a delay of 0", first("Delay_time=0.500", "Delay_time=0"), incompatible},
		{"a bad delay", first("Delay_time=0.500", "Delay_time=x"), incompatible},
		{"a bad window", first("Curwin=0", "Curwin=9"), incompatible},
		{"bad flags", first("winflags=193844", "winflags=x"), window1},
		{"a bad sort field", first("sortindx=18", "sortindx=81"), window1},
		{"a sort field below 0", first("sortindx=18", "sortindx=-1"), window1},
		{"too few tasks", first("maxtasks=0", "maxtasks=-1"), window1},
		{"a bad field", first("fieldscur=  75", "fieldscur= 300"), window1},
		{"no colors", strings.Replace(rc, "\tsummclr", "\tsummx", 1), window1},
		{"a bad second window", strings.Replace(rc, "Job\tfieldscur", "Job\tfieldsx", 1),
			"top: window entry #2 corrupt, please delete '/home/u/.config/procps/toprc'\n"},
	} {
		for _, args := range [][]string{{"-b", "-n", "1"}, {"-h"}, {"-n", "x"}} {
			mem := memProc(t)
			writeRC(t, mem, ".config", tt.data)
			got, stderr, st := runTopEnv(mem, &fakeClock{}, []string{"HOME=/home/u"}, 0, 0, args...)
			if got != "" || stderr != tt.want || st != 1 {
				t.Errorf("%s with %q: got %q, %q, %d, want %q", tt.name, args, got, stderr, st, tt.want)
			}
		}
	}
	// A folder in the place of the file cannot be read.
	mem := memProc(t)
	writeRC(t, mem, "", "")
	_ = mem.Mkdir("home/u/.config/procps/toprc", 0o755)
	if _, stderr, st := runTopEnv(mem, &fakeClock{}, []string{"HOME=/home/u"}, 0, 0, "-b", "-n", "1"); stderr != incompatible || st != 1 {
		t.Errorf("a folder: got %q, %d", stderr, st)
	}
}

// TestScaleMem checks the units of the memory of a process against what
// top of procps-ng 4.0.7 showed for processes of a live system, for each
// Task_mscale of its file of configuration.
func TestScaleMem(t *testing.T) {
	for _, tt := range []struct {
		kib         int64
		width, unit int
		want        string
	}{
		{20448, 7, 0, "20448"},
		{532604, 6, 0, "532604"},
		{1526705964, 7, 0, "1456.0g"},
		{14377784, 7, 0, "13.7g"},
		{1702072, 6, 0, "1.6g"},
		{20448, 7, 1, "20.0m"},
		{11048, 6, 1, "10.8m"},
		{7368, 6, 1, "7.2m"},
		{3742716, 7, 1, "3655.0m"},
		{920972, 6, 1, "899.4m"},
		{14377784, 7, 1, "13.7g"},
		{1702072, 6, 1, "1.6g"},
		{532604, 6, 1, "520.1m"},
		{1526705964, 7, 1, "1456.0g"},
		{284, 6, 1, "0.3m"},
		{12, 6, 1, "0.0m"},
		{0, 6, 1, "0.0m"},
		{3742716, 7, 2, "3.6g"},
		{920972, 6, 2, "0.9g"},
		{532604, 6, 2, "0.5g"},
		{12, 6, 2, "0.0g"},
		{1526705964, 7, 2, "1456.0g"},
		{1526705964, 7, 3, "1.4t"},
		{14377784, 7, 3, "0.0t"},
		{1526705964, 7, 4, "0.0p"},
		{0, 6, 4, "0.0p"},
	} {
		if got := scaleMem(tt.kib, tt.width, tt.unit); got != tt.want {
			t.Errorf("scaleMem(%d, %d, %d) = %q, want %q", tt.kib, tt.width, tt.unit, got, tt.want)
		}
	}
}

// TestTaskScale reads the unit of the memory of each process from
// Task_mscale of the file of configuration. top of procps-ng 4.0.7 took a
// unit out of range as kilobytes, and -E changed only the summary.
func TestTaskScale(t *testing.T) {
	base, err := os.ReadFile(filepath.Join("testdata", "toprc"))
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	rowsOf := func(row1, row2 string) string { return header + row1 + row2 + "\n" }
	g := rowsOf(
		"      1 root      20   0    0.0g   0.0g   0.0g S  18.2   0.0   0:01.00 sh\n",
		"      2 1000      20   0   15.0g   3.0g   0.0g R   0.0  18.8   0:00.00 sleep\n")
	for _, tt := range []struct {
		scale string
		args  []string
		want  string
	}{
		{"0", nil, rowsOf(row1, row2)},
		{"1", nil, rowsOf(
			"      1 root      20   0   10.0m   2.0m   1.0m S  18.2   0.0   0:01.00 sh\n",
			"      2 1000      20   0   15.0g   3.0g   0.0m R   0.0  18.8   0:00.00 sleep\n")},
		{"2", nil, g},
		{"3", nil, rowsOf(
			"      1 root      20   0    0.0t   0.0t   0.0t S  18.2   0.0   0:01.00 sh\n",
			"      2 1000      20   0    0.0t   0.0t   0.0t R   0.0  18.8   0:00.00 sleep\n")},
		{"4", nil, rowsOf(
			"      1 root      20   0    0.0p   0.0p   0.0p S  18.2   0.0   0:01.00 sh\n",
			"      2 1000      20   0    0.0p   0.0p   0.0p R   0.0  18.8   0:00.00 sleep\n")},
		{"5", nil, rowsOf(row1, row2)},
		{"-1", nil, rowsOf(row1, row2)},
		{"2", []string{"-E", "k"}, g},
	} {
		m := memProc(t)
		writeFile(t, m, "proc/stat", "cpu  100 0 50 800 50 0 0 0 0 0\ncpu0 1\nbtime 0\n")
		writeRC(t, m, ".config", strings.Replace(string(base), "Task_mscale=0", "Task_mscale="+tt.scale, 1))
		got, stderr, st := runTopEnv(m, &fakeClock{now: now}, []string{"HOME=/home/u"}, 0, 0, append([]string{"-b", "-n", "1"}, tt.args...)...)
		_, rows, _ := strings.Cut(got, "\n\n")
		if rows != tt.want || stderr != "" || st != 0 {
			t.Errorf("Task_mscale=%s %q: status %d, stderr %q\ngot:\n%s\nwant:\n%s", tt.scale, tt.args, st, stderr, rows, tt.want)
		}
	}
}

// childProc returns memProc with the time of children that ended: 0.75
// seconds for sh and 4.5 seconds for sleep.
func childProc(t *testing.T) *vfs.Mem {
	t.Helper()
	m := memProc(t)
	for _, p := range []struct {
		name, line string
		cutime     int64
	}{
		{"proc/1/stat", statLine("1", "sh", "S", 100, 372000, 10485760), 50},
		{"proc/2/stat", statLine("2", "sleep", "R", 0, 100000, 16106127360), 300},
	} {
		f := strings.Fields(p.line)
		f[15], f[16] = itoa(p.cutime), itoa(p.cutime/2)
		writeFile(t, m, p.name, strings.Join(f, " ")+"\n")
	}
	return m
}

// TestCumulative checks -S and the bit 0x40 of winflags, which top of
// procps-ng 4.0.7 set with its key S. Each adds the time of the children
// that ended to TIME+, and -S turns the bit around. The share of the
// processors stays the share of the process alone.
func TestCumulative(t *testing.T) {
	base, err := os.ReadFile(filepath.Join("testdata", "toprc"))
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	sum1 := strings.Replace(row1, "0:01.00", "0:01.75", 1)
	sum2 := strings.Replace(row2, "0:00.00", "0:04.50", 1)
	for _, tt := range []struct {
		rc   bool
		args []string
		want string
	}{
		{false, nil, row1 + row2},
		{false, []string{"-S"}, sum1 + sum2},
		{false, []string{"--accum-time-toggle"}, sum1 + sum2},
		{true, nil, sum1 + sum2},
		{true, []string{"-S"}, row1 + row2},
		{false, []string{"-o", "TIME+"}, row1 + row2},
		{false, []string{"-o", "TIME+", "-S"}, sum2 + sum1},
	} {
		m := childProc(t)
		writeFile(t, m, "proc/stat", "cpu  100 0 50 800 50 0 0 0 0 0\ncpu0 1\nbtime 0\n")
		rc := string(base)
		if tt.rc {
			rc = strings.Replace(rc, "winflags=193844", "winflags=193908", 1)
		}
		writeRC(t, m, ".config", rc)
		got, stderr, st := runTopEnv(m, &fakeClock{now: now}, []string{"HOME=/home/u"}, 0, 0, append([]string{"-b", "-n", "1"}, tt.args...)...)
		want := summary1 + header + tt.want + "\n"
		if got != want || stderr != "" || st != 0 {
			t.Errorf("rc %v %q: status %d, stderr %q\ngot:\n%s\nwant:\n%s", tt.rc, tt.args, st, stderr, got, want)
		}
	}
}

// keyClock is a clock whose sleep waits for its context to end, so that
// only a key ends it. It gives up after two seconds, so that a test ends
// when top ignores a key.
type keyClock struct {
	now time.Time
}

func (c *keyClock) Now() time.Time {
	return c.now
}

func (c *keyClock) Sleep(ctx context.Context, d time.Duration) error {
	select {
	case <-ctx.Done():
		c.now = c.now.Add(time.Second)
		return ctx.Err()
	case <-time.After(2 * time.Second):
		c.now = c.now.Add(d)
		return nil
	}
}

// TestKeys drives top on a terminal with the keys e, E and S, which top of
// procps-ng 4.0.7 took for the unit of the memory of each process, the
// unit of the summary and the time of children. Each key draws a frame at
// once, and q ends top. -n bounds the frames when top ignores the keys.
func TestKeys(t *testing.T) {
	m := childProc(t)
	r, w := io.Pipe()
	defer r.Close()
	go func() {
		_, _ = w.Write([]byte("eESxq"))
		_ = w.Close()
	}()
	var stdout, stderr bytes.Buffer
	inv := &applet.Invocation{
		Args: []string{"top", "-n", "8"}, Stdin: r, Stdout: &stdout, Stderr: &stderr,
		FS: m, Dir: "/", Env: applet.Environ{"LC_ALL=C", "TZ=UTC"},
		Host: applet.Host{
			Procs: &applet.FileProcs{FS: m}, Clock: &keyClock{now: time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)},
			Terms: applettest.NewTerms(applet.WinSize{Rows: 24, Cols: 100}, &stdout),
			Users: &applet.FileUsers{FS: m, Process: &applet.IDs{}},
		},
	}
	if st := Top.Run(context.Background(), inv).Status; st != 0 || stderr.Len() != 0 {
		t.Fatalf("status %d, stderr %q", st, stderr.String())
	}
	frames := strings.Split(stdout.String(), "\x1b[H\x1b[2J")[1:]
	if len(frames) != 5 {
		t.Fatalf("got %d frames, want 5:\n%q", len(frames), stdout.String())
	}
	for i, want := range []struct {
		unit, row string
	}{
		{"MiB Mem", "   10240   2048   1024 S"},
		{"MiB Mem", "   10.0m   2.0m   1.0m S"},
		{"GiB Mem", "   10.0m   2.0m   1.0m S"},
		{"GiB Mem", "   0:01.75 sh"},
		{"GiB Mem", "   0:01.75 sh"},
	} {
		if !strings.Contains(frames[i], want.unit) || !strings.Contains(frames[i], want.row) {
			t.Errorf("frame %d lacks %q or %q:\n%s", i+1, want.unit, want.row, frames[i])
		}
	}
}

// TestSession drives top on a console. A resize ends the wait between
// frames, so that the next frame comes at once in the new size, and a stop
// leaves the screen of full-screen programs and gives the terminal back its
// mode until top goes on.
func TestSession(t *testing.T) {
	const wait = 5 * time.Second
	m := childProc(t)
	tty := applettest.NewConsole(applet.WinSize{Rows: 24, Cols: 100})
	var stderr bytes.Buffer
	inv := &applet.Invocation{
		Args: []string{"top", "-n", "6"}, Stdin: tty, Stdout: tty, Stderr: &stderr,
		FS: m, Dir: "/", Env: applet.Environ{"LC_ALL=C", "TZ=UTC"},
		Host: applet.Host{
			Procs: &applet.FileProcs{FS: m}, Clock: &keyClock{now: time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)},
			Terms: tty.Terms,
			Users: &applet.FileUsers{FS: m, Process: &applet.IDs{}},
		},
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan applet.Result, 1)
	go func() { done <- Top.Run(ctx, inv) }()
	t.Cleanup(func() {
		cancel()
		tty.Hangup()
		select {
		case res := <-done:
			done <- res
		case <-time.After(wait):
			t.Error("top did not end at the end of the test")
		}
	})
	frames := func() int { return strings.Count(tty.Output(), "\x1b[H\x1b[2J") }
	if err := tty.WaitIdle(wait); err != nil {
		t.Fatal(err)
	}
	if m, raw := tty.Mode(); !raw || m != (applet.Mode{Signals: true, Newline: true, Flow: true}) {
		t.Errorf("mode = %+v, %v, want the mode of top", m, raw)
	}
	// keyClock waits two seconds for each frame, so only the resize can
	// draw the second frame at once.
	start := time.Now()
	tty.Resize(applet.WinSize{Rows: 30, Cols: 120})
	if err := tty.WaitIdle(wait); err != nil {
		t.Fatal(err)
	}
	if n := frames(); n != 2 || time.Since(start) > time.Second {
		t.Errorf("after the resize got %d frames in %v, want 2 at once", n, time.Since(start))
	}
	tty.Stop()
	if err := tty.WaitStopped(wait); err != nil {
		t.Fatal(err)
	}
	if out := tty.Output(); !strings.HasSuffix(out, leaveScreen) {
		t.Errorf("top did not leave the screen before the stop: %q", out[max(len(out)-40, 0):])
	}
	if _, raw := tty.Mode(); raw {
		t.Error("the terminal kept the mode of top while top is stopped")
	}
	n := len(tty.Output())
	tty.Continue()
	if err := tty.WaitIdle(wait); err != nil {
		t.Fatal(err)
	}
	if out := tty.Output()[n:]; !strings.HasPrefix(out, enterScreen+"\x1b[H\x1b[2J") {
		t.Errorf("top did not draw its screen again after the stop: %q", out[:min(len(out), 40)])
	}
	if _, raw := tty.Mode(); !raw {
		t.Error("the terminal is not in the mode of top after the stop")
	}
	tty.Type("q")
	select {
	case res := <-done:
		done <- res
		if res.Status != 0 || stderr.Len() != 0 {
			t.Errorf("status %d, stderr %q", res.Status, stderr.String())
		}
	case <-time.After(wait):
		t.Fatal("top did not end on q")
	}
	if _, raw := tty.Mode(); raw {
		t.Error("the terminal kept the mode of top after its end")
	}
	if out := tty.Output(); !strings.HasSuffix(out, leaveScreen) {
		t.Errorf("top did not leave the screen at its end: %q", out[max(len(out)-40, 0):])
	}
}

// The sequences that enter and leave the screen of full-screen programs.
const (
	enterScreen = "\x1b[?1049h"
	leaveScreen = "\x1b[?1049l"
)

// namedProcs is a part Procs that names the user of the process 1, as that
// of Windows names a user without a number.
type namedProcs struct{ *applet.FileProcs }

func (namedProcs) UserName(pid int) (string, bool) { return "DWM-1", pid == 1 }

// TestUserName checks the users of processes without the number of a user.
func TestUserName(t *testing.T) {
	mem := memProc(t)
	writeFile(t, mem, "proc/1/status", "Uid:\t-1\t-1\t-1\t-1\n")
	writeFile(t, mem, "proc/2/status", "Uid:\t-1\t-1\t-1\t-1\n")
	var out bytes.Buffer
	inv := &applet.Invocation{
		Args: []string{"top", "-b", "-n", "1"}, Stdin: strings.NewReader(""), Stdout: &out, Stderr: &out,
		FS: mem, Dir: "/", Env: applet.Environ{"LC_ALL=C", "TZ=UTC"},
		Host: applet.Host{Procs: namedProcs{&applet.FileProcs{FS: mem}}, Clock: &fakeClock{now: time.Unix(0, 0)}},
	}
	st := Top.Run(context.Background(), inv).Status
	if s := out.String(); st != 0 || !strings.Contains(s, "\n      1 DWM-1 ") || !strings.Contains(s, "\n      2 ? ") {
		t.Errorf("status %d, got:\n%s", st, s)
	}
}

// TestNumeric checks the decimal sign of a locale with a comma. The time of a
// process and the load keep the point where top of procps-ng 4.0.8 keeps it.
func TestNumeric(t *testing.T) {
	mem := memProc(t)
	applettest.CommaLocale(t, mem)
	clock := &fakeClock{now: time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)}
	got, stderr, st := runTopEnv(mem, clock, nil, 0, 0, "-b", "-n", "1", "-d", "0,5")
	if stderr != "" || st != 0 {
		t.Fatalf("got status %d, %q", st, stderr)
	}
	for _, want := range []string{" 10,0 us,", " 16384,0 total,", " 18,2   0,0   0:01.00 "} {
		if !strings.Contains(got, want) {
			t.Errorf("got\n%s\nwithout %q", got, want)
		}
	}
	if _, stderr, st := runTopEnv(mem, clock, nil, 0, 0, "-b", "-n", "1", "-d", "0.5"); stderr != "" || st != 0 {
		t.Errorf("-d 0.5: got status %d, %q", st, stderr)
	}
}
