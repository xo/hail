package vmstat

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applet/applettest"
	"github.com/xo/hail/vfs"
)

// TestGolden runs the cases of vmstat and compares the answers with
// procps-ng.
func TestGolden(t *testing.T) {
	applettest.Golden(t, Vmstat)
}

// memProc returns a file system in memory with the files of
// testdata/proc in /proc, and the disks of testdata/proc/diskstats in
// /sys/block.
func memProc(t *testing.T) *vfs.Mem {
	t.Helper()
	mem := vfs.NewMem()
	for _, d := range []string{"proc", "sys", "sys/block", "sys/block/nvme0n1", "sys/block/dm-0", "sys/block/zram0"} {
		if err := mem.Mkdir(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	entries, err := os.ReadDir(filepath.Join("testdata", "proc"))
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		buf, err := os.ReadFile(filepath.Join("testdata", "proc", e.Name()))
		if err != nil {
			t.Fatal(err)
		}
		writeFile(t, mem, "proc/"+e.Name(), string(buf))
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

// runVmstat runs vmstat on the file system mem with the clock clock.
func runVmstat(mem *vfs.Mem, clock applet.Clock, args ...string) (string, string, int) {
	var stdout, stderr bytes.Buffer
	inv := &applet.Invocation{
		Args: append([]string{"vmstat"}, args...), Stdin: strings.NewReader(""), Stdout: &stdout, Stderr: &stderr,
		FS: mem, Dir: "/", Env: applet.Environ{"LC_ALL=C", "TZ=UTC"},
		Host: applet.Host{Procs: &applet.FileProcs{FS: mem}, Clock: clock},
	}
	st := Vmstat.Run(context.Background(), inv).Status
	return stdout.String(), stderr.String(), st
}

// TestReports compares the reports of a /proc in memory with what
// vmstat of procps-ng 4.0.7 printed for the same files, in
// testdata/caseNN.out.
func TestReports(t *testing.T) {
	mem := memProc(t)
	for i, args := range [][]string{
		{}, {"-a"}, {"-w"}, {"-wa"}, {"-S", "M"}, {"-S", "k"}, {"-s"}, {"-f"}, {"-d"}, {"-d", "-w"},
		{"-D"}, {"-p", "nvme0n1p1"}, {"-p", "/dev/nvme0n1"}, {"-m"}, {"-S", "m", "-s"},
	} {
		want, err := os.ReadFile(filepath.Join("testdata", "case"+twoDigits(i+1)+".out"))
		if err != nil {
			t.Fatal(err)
		}
		stdout, stderr, st := runVmstat(mem, nil, args...)
		if stdout+stderr != string(want) || st != 0 {
			t.Errorf("%v:\ngot  %q, %d\nwant %q", args, stdout+stderr, st, want)
		}
	}
}

// twoDigits returns n in two digits.
func twoDigits(n int) string {
	return string([]byte{byte('0' + n/10), byte('0' + n%10)})
}

// fakeClock is a clock that starts at a fixed time. Each sleep moves it on
// and calls tick.
type fakeClock struct {
	now  time.Time
	tick func()
}

func (c *fakeClock) Now() time.Time { return c.now }

func (c *fakeClock) Sleep(_ context.Context, d time.Duration) error {
	c.now = c.now.Add(d)
	if c.tick != nil {
		c.tick()
	}
	return nil
}

// TestDelay checks the lines after a delay, which show the changes, and
// the timestamps.
func TestDelay(t *testing.T) {
	mem := memProc(t)
	stat, err := os.ReadFile(filepath.Join("testdata", "proc", "stat"))
	if err != nil {
		t.Fatal(err)
	}
	var n int64
	clock := &fakeClock{now: time.Date(2026, 12, 6, 13, 0, 0, 0, time.UTC)}
	clock.tick = func() {
		// Each second, 200 ticks of user time, 600 of idle time and 1000
		// context switches.
		n++
		s := strings.Replace(string(stat), "cpu  8430794 28474", "cpu  "+itoa(8430794+200*n)+" 28474", 1)
		s = strings.Replace(s, "363362646", itoa(363362646+600*n), 1)
		s = strings.Replace(s, "ctxt 5856491550", "ctxt "+itoa(5856491550+1000*n), 1)
		writeFile(t, mem, "proc/stat", s)
	}
	stdout, _, st := runVmstat(mem, clock, "-t", "-n", "2", "3")
	lines := strings.Split(stdout, "\n")
	if st != 0 || len(lines) != 6 {
		t.Fatalf("got %q, %d", stdout, st)
	}
	if !strings.HasSuffix(lines[1], "                 UTC") || !strings.HasSuffix(lines[2], " 2026-12-06 13:00:00") {
		t.Errorf("got %q", lines[:3])
	}
	want := " 1  6 4149200 764616   332 41622004  0    0     0     0    0  500 25  0 75  0  0  0 2026-12-06 13:00:04"
	if lines[4] != want {
		t.Errorf("got  %q\nwant %q", lines[4], want)
	}
}

// itoa returns n in decimal.
func itoa(n int64) string {
	return strconv.FormatInt(n, 10)
}

// TestUsage checks a usage error, which procps answers with its help.
func TestUsage(t *testing.T) {
	mem := memProc(t)
	for _, args := range [][]string{{"-d", "-s"}, {"1", "2", "3"}, {"-z"}} {
		stdout, stderr, st := runVmstat(mem, nil, args...)
		if stdout != "" || stderr == "" || st != 1 {
			t.Errorf("%v: got %q, %q, %d", args, stdout, stderr, st)
		}
	}
}

// TestHeaders checks that the header comes again after 21 lines.
func TestHeaders(t *testing.T) {
	mem := memProc(t)
	clock := &fakeClock{now: time.Date(2026, 12, 6, 13, 0, 0, 0, time.UTC)}
	stdout, _, _ := runVmstat(mem, clock, "1", "25")
	lines := strings.Split(stdout, "\n")
	if !strings.HasPrefix(lines[23], "procs") || strings.Count(stdout, "procs") != 2 {
		t.Errorf("got %q", stdout)
	}
}
