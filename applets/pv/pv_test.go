package pv

import (
	"bytes"
	"context"
	"io"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applet/applettest"
	"github.com/xo/hail/vfs"
)

// TestGolden runs the cases of pv and compares the answers with pv.
func TestGolden(t *testing.T) {
	applettest.Golden(t, Pv)
}

// TestUpdates writes updates at times of its own. pv 1.12.7 wrote the lines
// for a pipe that got 1000000 bytes about each second, on 2026-12-29.
func TestUpdates(t *testing.T) {
	all := options{progress: true, timer: true, eta: true, rate: true, bytes: true}
	tests := []struct {
		name string
		o    options
		size uint64
		want string
	}{
		{"with a size", all, 3000000, "" +
			" 976KiB 0:00:01 [ 976KiB/s] [==========>                      ]  33% ETA 0:00:02\r" +
			"1.91MiB 0:00:02 [ 976KiB/s] [=====================>           ]  66% ETA 0:00:01\r" +
			"2.86MiB 0:00:02 [1.14MiB/s] [================================>] 100%            \r\n"},
		{"without a size", all, 0, "" +
			" 976KiB 0:00:01 [ 976KiB/s] [<=>                                               ]\r" +
			"1.91MiB 0:00:02 [ 976KiB/s] [ <=>                                              ]\r" +
			"2.86MiB 0:00:02 [1.14MiB/s] [  <=>                                             ]\r\n"},
		{"more than the size", all, 2000000, "" +
			" 976KiB 0:00:01 [ 976KiB/s] [===============>                 ]  50% ETA 0:00:01\r" +
			"1.91MiB 0:00:02 [ 976KiB/s] [================================>] 100% ETA 0:00:00\r" +
			"2.86MiB 0:00:02 [1.14MiB/s] [=================================] 150%            \r\n"},
		{"numbers", options{numeric: true}, 3000000, "33\n67\n100\n"},
		{"numbers without a size", options{numeric: true}, 0, "2\n4\n6\n"},
		{"numbers with the time and the rate", options{numeric: true, timer: true, rate: true, bytes: true}, 3000000,
			"1.0000 1000000 1000000.0000\n2.0000 2000000 1000000.0000\n2.5000 3000000 1200000.0000\n"},
		{"the average rate", options{average: true}, 0, "( 976KiB/s)\r( 976KiB/s)\r(1.14MiB/s)\r\n"},
		{"a delay", options{bytes: true, delay: 1500 * time.Millisecond}, 0, "1.91MiB\r2.86MiB\r\n"},
		{"quiet", options{bytes: true, quiet: true}, 0, ""},
		{"a long time", options{eta: true}, 1 << 40, "ETA 12:17:25:10\rETA 12:17:25:09\r               \r\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			now := time.Unix(0, 0)
			var out bytes.Buffer
			m := &meter{o: &tt.o, now: func() time.Time { return now }, w: &out, size: tt.size, known: tt.size > 0,
				width: func() int { return 80 }, hidden: tt.o.quiet}
			m.start(true)
			for range 2 {
				m.add(1000000)
				now = now.Add(time.Second)
				m.update(false)
			}
			m.add(1000000)
			now = now.Add(time.Second / 2)
			m.finish()
			if got := out.String(); got != tt.want {
				t.Errorf("got\n%s\nwant\n%s", strings.ReplaceAll(got, "\r", "|\n"), strings.ReplaceAll(tt.want, "\r", "|\n"))
			}
		})
	}
}

// TestWait starts the time at the first byte.
func TestWait(t *testing.T) {
	now := time.Unix(0, 0)
	var out bytes.Buffer
	m := &meter{o: &options{timer: true}, now: func() time.Time { return now }, w: &out, width: func() int { return 80 }}
	m.start(false)
	now = now.Add(time.Hour)
	m.update(false)
	m.add(1)
	now = now.Add(time.Second)
	m.finish()
	if got, want := out.String(), "0:00:01\r\n"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

// fakeClock is a clock that a sleep moves on.
type fakeClock struct{ now time.Time }

func (c *fakeClock) Now() time.Time { return c.now }

func (c *fakeClock) Sleep(ctx context.Context, d time.Duration) error {
	c.now = c.now.Add(d)
	return ctx.Err()
}

// TestLimit copies under a limit of the rate, and reads the time that the copy
// took from the clock.
func TestLimit(t *testing.T) {
	for _, tt := range []struct {
		name string
		args []string
		in   string
		want time.Duration
	}{
		{"bytes", []string{"-L", "10K"}, strings.Repeat("x", 50<<10), 5 * time.Second},
		{"one byte in a second", []string{"-L", "1"}, "abc", 3 * time.Second},
		{"lines", []string{"-l", "-L", "5"}, strings.Repeat("a line\n", 10), 2 * time.Second},
		{"no limit", []string{"-L", "0"}, "abc", 0},
	} {
		t.Run(tt.name, func(t *testing.T) {
			c := &fakeClock{now: time.Unix(0, 0)}
			var out bytes.Buffer
			res := Pv.Run(context.Background(), &applet.Invocation{
				Args: append([]string{"pv", "-q"}, tt.args...), Applet: "pv", FS: vfs.NewMem(), Dir: "/",
				Stdin: strings.NewReader(tt.in), Stdout: &out, Stderr: io.Discard, Host: applet.Host{Clock: c},
			})
			if res.Status != 0 || out.String() != tt.in {
				t.Errorf("status %d and %d bytes", res.Status, out.Len())
			}
			got := c.now.Sub(time.Unix(0, 0))
			if diff := (got - tt.want).Abs(); diff > 50*time.Millisecond {
				t.Errorf("the copy took %v, want %v", got, tt.want)
			}
		})
	}
}

// updates is a writer that closes ready after some updates.
type updates struct {
	mu    sync.Mutex
	n     int
	ready chan struct{}
}

func (u *updates) Write(p []byte) (int, error) {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.n--; u.n == 0 {
		close(u.ready)
	}
	return len(p), nil
}

// blocked is a reader that gives its end when ready closes.
type blocked struct{ ready chan struct{} }

func (b blocked) Read([]byte) (int, error) {
	<-b.ready
	return 0, io.EOF
}

// TestBlocked makes sure that the updates go on while the input gives nothing.
// Without them the input never ends.
func TestBlocked(t *testing.T) {
	u := &updates{n: 3, ready: make(chan struct{})}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	res := Pv.Run(ctx, &applet.Invocation{
		Args: []string{"pv", "-f", "-i", "0.1"}, Applet: "pv", FS: vfs.NewMem(), Dir: "/",
		Stdin: blocked{u.ready}, Stdout: io.Discard, Stderr: u, Host: applet.SystemHost(),
	})
	if res.Status != 0 || ctx.Err() != nil {
		t.Errorf("status %d and %v", res.Status, ctx.Err())
	}
}

// TestPipe ends without an error when nothing reads the output, as pv does.
func TestPipe(t *testing.T) {
	r, w := io.Pipe()
	_ = r.CloseWithError(syscall.EPIPE)
	var msg bytes.Buffer
	res := Pv.Run(context.Background(), &applet.Invocation{
		Args: []string{"pv"}, Applet: "pv", FS: vfs.NewMem(), Dir: "/", Stdin: strings.NewReader("x"), Stdout: w, Stderr: &msg,
		Host: applet.SystemHost(),
	})
	if res.Status != 0 || res.Signal != 0 || msg.Len() > 0 {
		t.Errorf("status %d, signal %d and %q", res.Status, res.Signal, msg.String())
	}
}

// TestSameFile makes sure that a file that is the input and the output stays
// as it is.
func TestSameFile(t *testing.T) {
	a, err := applettest.RunWith(Pv, &applettest.Case{Args: []string{"pv", "-o", "f", "f"}, Files: []applettest.File{{Path: "f", Data: "text"}}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if a.Status != statusSameFile || a.Stderr != "pv: f: input file is also the output\n" || a.Files[0].Data != "text" {
		t.Errorf("got %+v", a)
	}
}

// TestRefused names a flag that the applet does not have, and a name with a
// control character, which does not reach the terminal (D82).
func TestRefused(t *testing.T) {
	for _, tt := range []struct {
		args         []string
		status       int
		stderr, none string
	}{
		{[]string{"-d", "12"}, statusUsage, "pv: the flag --watchfd is not in the pv of hail\n", ""},
		{[]string{"--cursor"}, statusUsage, "pv: the flag --cursor is not in the pv of hail\n", ""},
		{[]string{"-f", "-b", "-N", "a\x1b[2J"}, 0, "", "\x1b"},
	} {
		a, err := applettest.RunWith(Pv, &applettest.Case{Args: append([]string{"pv"}, tt.args...)}, nil)
		if err != nil {
			t.Fatal(err)
		}
		if a.Status != tt.status || tt.stderr != "" && a.Stderr != tt.stderr || tt.none != "" && strings.Contains(a.Stderr, tt.none) {
			t.Errorf("%q: got %d and %q", tt.args, a.Status, a.Stderr)
		}
	}
}
