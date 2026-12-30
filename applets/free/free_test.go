package free

import (
	"bytes"
	"context"
	"strings"
	"testing"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applet/applettest"
	"github.com/xo/hail/vfs"
)

// TestGolden runs the cases of free and compares the answers with free of
// procps-ng.
func TestGolden(t *testing.T) {
	applettest.Golden(t, Free)
}

// hostMeminfo is the /proc/meminfo of the host on which free of procps-ng
// 4.0.7 gave the reports of TestReports.
const hostMeminfo = `MemTotal:       63121928 kB
MemFree:         5950940 kB
MemAvailable:   37766044 kB
Buffers:             332 kB
Cached:         33585124 kB
SwapCached:        44556 kB
SwapTotal:       4194300 kB
SwapFree:          11108 kB
Shmem:           4736972 kB
SReclaimable:    2421880 kB
CommitLimit:    35755264 kB
Committed_AS:   60833160 kB
`

// fakeClock is a clock whose sleep moves the time on at once.
type fakeClock struct{ now time.Time }

func (c *fakeClock) Now() time.Time { return c.now }

func (c *fakeClock) Sleep(_ context.Context, d time.Duration) error {
	c.now = c.now.Add(d)
	return nil
}

// TestReports holds what free of procps-ng 4.0.7 wrote for hostMeminfo. A
// value in a unit larger than the kibibyte is cut, not rounded.
func TestReports(t *testing.T) {
	head := "               total        used        free      shared  buff/cache   available\n"
	tests := []struct {
		args []string
		want string
	}{
		{nil, head +
			"Mem:        63121928    25355884     5950940     4736972    36007336    37766044\n" +
			"Swap:        4194300     4183192       11108\n"},
		{[]string{"-h", "-w", "-t", "-l"},
			"               total        used        free      shared     buffers       cache   available\n" +
				"Mem:            60Gi        24Gi       5.7Gi       4.5Gi       332Ki        34Gi        36Gi\n" +
				"Low:            60Gi        54Gi       5.7Gi\n" +
				"High:             0B          0B          0B\n" +
				"Swap:          4.0Gi       4.0Gi        10Mi\n" +
				"Total:          64Gi        28Gi       5.7Gi\n"},
		{[]string{"-v"}, head +
			"Mem:        63121928    25355884     5950940     4736972    36007336    37766044\n" +
			"Swap:        4194300     4183192       11108\n" +
			"Comm:       35755264    60833160 18014398484404088\n"},
		{[]string{"--mega", "-t"}, head +
			"Mem:           64636       25964        6093        4850       36871       38672\n" +
			"Swap:           4294        4283          11\n" +
			"Total:         68931       30248        6105\n"},
		{[]string{"-b"}, head +
			"Mem:     64636854272 25964425216  6093762560  4850659328 36871512064 38672429056\n" +
			"Swap:     4294963200  4283588608    11374592\n"},
		{[]string{"-L"}, "SwapUse     4183192 CachUse    36007336  MemUse    25355884 MemFree     5950940 \n"},
		{[]string{"-h", "--si", "-L"}, "SwapUse        4.3G CachUse         36G  MemUse         25G MemFree        6.1G \n"},
		{[]string{"-g", "-c", "2"}, head +
			"Mem:              60          24           5           4          34          36\n" +
			"Swap:              3           3           0\n\n" + head +
			"Mem:              60          24           5           4          34          36\n" +
			"Swap:              3           3           0\n"},
	}
	for _, test := range tests {
		mem := vfs.NewMem()
		if err := mem.Mkdir("proc", 0o755); err != nil {
			t.Fatal(err)
		}
		f, err := vfs.OpenFile(mem, "proc/meminfo", vfs.O_WRONLY|vfs.O_CREATE, 0o644)
		if err != nil {
			t.Fatal(err)
		}
		f.Write([]byte(hostMeminfo))
		f.Close()
		var out bytes.Buffer
		inv := &applet.Invocation{
			Args: append([]string{"free"}, test.args...), Stdin: strings.NewReader(""), Stdout: &out, Stderr: &out,
			Host: applet.Host{Procs: &applet.FileProcs{FS: mem}, Clock: &fakeClock{}},
		}
		st := Free.Run(context.Background(), inv).Status
		if out.String() != test.want || st != 0 {
			t.Errorf("%v: got\n%s, %d; want\n%s", test.args, out.String(), st, test.want)
		}
	}
}

// TestNumeric checks the sizes and the seconds of -s in a locale with a comma
// as the decimal sign.
func TestNumeric(t *testing.T) {
	mem := vfs.NewMem()
	if err := mem.Mkdir("proc", 0o755); err != nil {
		t.Fatal(err)
	}
	f, err := vfs.OpenFile(mem, "proc/meminfo", vfs.O_WRONLY|vfs.O_CREATE, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.Write([]byte(hostMeminfo)); err != nil {
		t.Fatal(err)
	}
	f.Close()
	applettest.CommaLocale(t, mem)
	for _, seconds := range []string{"0,5", "0.5"} {
		var out bytes.Buffer
		clock := &fakeClock{}
		inv := &applet.Invocation{
			Args: []string{"free", "-h", "-s", seconds, "-c", "2"}, Stdin: strings.NewReader(""), Stdout: &out, Stderr: &out,
			FS: mem, Dir: "/", Env: applettest.NumericEnv(mem),
			Host: applet.Host{Procs: &applet.FileProcs{FS: mem}, Clock: clock},
		}
		st := Free.Run(context.Background(), inv).Status
		if got := out.String(); st != 0 || strings.Count(got, " 5,7Gi ") != 2 || strings.Contains(got, ".") {
			t.Errorf("-s %s: got status %d, %q", seconds, st, got)
		}
		if d := clock.now.Sub(time.Time{}); d != 500*time.Millisecond {
			t.Errorf("-s %s: slept %v", seconds, d)
		}
	}
}
