package timecmd

import (
	"bytes"
	"context"
	"io/fs"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applet/applettest"
	"github.com/xo/hail/applets/cat"
	"github.com/xo/hail/applets/echo"
	"github.com/xo/hail/applets/test"
	"github.com/xo/hail/applets/truefalse"
	"github.com/xo/hail/proc"
	"github.com/xo/hail/vfs"
)

func TestGolden(t *testing.T) {
	applettest.GoldenRunner(t, Time, "time", applettest.Programs{
		"true":  truefalse.True,
		"false": truefalse.False,
		"echo":  echo.Echo,
		"test":  test.Test,
		"cat":   cat.Cat,
	})
}

// stepClock is a clock that moves only when the fake runner moves it.
type stepClock struct {
	now time.Time
}

func (c *stepClock) Now() time.Time {
	return c.now
}

func (c *stepClock) Sleep(context.Context, time.Duration) error {
	return nil
}

// fakeRunner is a runner that runs nothing. It moves the clock by elapsed,
// and gives res, usage and err.
type fakeRunner struct {
	clock   *stepClock
	elapsed time.Duration
	res     applet.Result
	usage   proc.Usage
	err     error
	argv    []string
}

func (r *fakeRunner) Run(ctx context.Context, inv *applet.Invocation, argv []string) (applet.Result, error) {
	res, _, err := r.RunUsage(ctx, inv, argv)
	return res, err
}

func (r *fakeRunner) RunUsage(_ context.Context, _ *applet.Invocation, argv []string) (applet.Result, proc.Usage, error) {
	r.argv = argv
	r.clock.now = r.clock.now.Add(r.elapsed)
	return r.res, r.usage, r.err
}

// usage is the usage of the fake runner in most tests. The time on the
// processor is 173 ticks.
var usage = proc.Usage{
	User:     1234 * time.Millisecond,
	System:   500 * time.Millisecond,
	MaxRSS:   2048,
	IXRSS:    1730,
	IDRSS:    3460,
	ISRSS:    346,
	MinFlt:   7,
	MajFlt:   3,
	NSwap:    1,
	InBlock:  8,
	OutBlock: 16,
	MsgSnd:   4,
	MsgRcv:   5,
	NSignals: 6,
	NVCSw:    9,
	NIVCSw:   11,
}

// runTime runs time with the fake runner r and the environment env.
func runTime(t *testing.T, r *fakeRunner, env []string, args ...string) (string, string, applet.Result, *vfs.Mem) {
	t.Helper()
	pageSize = func() int { return 4096 }
	t.Cleanup(func() { pageSize = syscall.Getpagesize })
	if r.clock == nil {
		r.clock = &stepClock{now: time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)}
	}
	mem := vfs.NewMemAs(0, 0, nil)
	if err := mem.Mkdir("w", 0o755); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	inv := &applet.Invocation{
		Args:   append([]string{"time"}, args...),
		Stdin:  strings.NewReader(""),
		Stdout: &stdout,
		Stderr: &stderr,
		FS:     mem,
		Dir:    "/w",
		Env:    applet.Environ(append([]string{"LC_ALL=C"}, env...)),
		Umask:  0o022,
		Host:   applet.Host{Clock: r.clock},
		Runner: r,
		Applet: "time",
		Direct: true,
	}
	res := Time.Run(context.Background(), inv)
	return stdout.String(), stderr.String(), res, mem
}

// TestResources checks each resource of the format.
func TestResources(t *testing.T) {
	tests := []struct {
		format, want string
	}{
		{"%U", "1.23"},
		{"%S", "0.50"},
		{"%e", "2.50"},
		{"%E", "0:02.50"},
		{"%P", "69%"},
		{"%M", "2048"},
		// 1730 pages of 4 kilobytes, over 173 ticks.
		{"%X", "40"},
		{"%D", "88"},
		{"%t", "80"},
		{"%p", "8"},
		{"%K", "128"},
		{"%F", "3"},
		{"%R", "7"},
		{"%W", "1"},
		{"%I", "8"},
		{"%O", "16"},
		{"%s", "4"},
		{"%r", "5"},
		{"%k", "6"},
		{"%w", "9"},
		{"%c", "11"},
		{"%Z", "4096"},
		{"%x", "0"},
		{"%C", "prog a b"},
		{"%%", "%"},
		{"%n", "?n"},
		{"%y", "?y"},
		{`\t`, "\t"},
	}
	for _, tt := range tests {
		r := &fakeRunner{elapsed: 2500 * time.Millisecond, usage: usage}
		_, stderr, res, _ := runTime(t, r, nil, "-f", tt.format, "prog", "a", "b")
		if want := tt.want + "\n"; stderr != want || res.Status != 0 {
			t.Errorf("%s: got %q (%d), want %q", tt.format, stderr, res.Status, want)
		}
		if strings.Join(r.argv, " ") != "prog a b" {
			t.Errorf("%s: ran %q", tt.format, r.argv)
		}
	}
}

// TestTimes checks how time cuts and shows times.
func TestTimes(t *testing.T) {
	tests := []struct {
		elapsed time.Duration
		cpu     time.Duration
		format  string
		want    string
	}{
		{999 * time.Millisecond, 0, "%e %E", "0.99 0:00.99"},
		{61 * time.Second, 0, "%E", "1:01.00"},
		{59*time.Minute + 59990*time.Millisecond, 0, "%E", "59:59.99"},
		{time.Hour + 2*time.Minute + 3450*time.Millisecond, 0, "%E %e", "1:02:03 3723.45"},
		{25 * time.Hour, 0, "%E", "25:00:00"},
		{0, 0, "%P", "?%"},
		{500 * time.Microsecond, 0, "%P", "?%"},
		{time.Second, 3 * time.Second, "%P", "300%"},
		{time.Second, 9 * time.Millisecond, "%U %P %X", "0.00 0% 0"},
	}
	for _, tt := range tests {
		r := &fakeRunner{elapsed: tt.elapsed, usage: proc.Usage{User: tt.cpu, IXRSS: 100}}
		_, stderr, _, _ := runTime(t, r, nil, "-f", tt.format, "prog")
		if want := tt.want + "\n"; stderr != want {
			t.Errorf("%v %v %s: got %q, want %q", tt.elapsed, tt.cpu, tt.format, stderr, want)
		}
	}
}

// TestFormats checks the default format, the format of POSIX and the
// verbose format, and which of them wins.
func TestFormats(t *testing.T) {
	def := "1.23user 0.50system 0:02.50elapsed 69%CPU (40avgtext+88avgdata 2048maxresident)k\n" +
		"8inputs+16outputs (3major+7minor)pagefaults 1swaps\n"
	posix := "real 2.50\nuser 1.23\nsys 0.50\n"
	verbose := "\tCommand being timed: \"prog a\"\n" +
		"\tUser time (seconds): 1.23\n" +
		"\tSystem time (seconds): 0.50\n" +
		"\tPercent of CPU this job got: 69%\n" +
		"\tElapsed (wall clock) time (h:mm:ss or m:ss): 0:02.50\n" +
		"\tAverage shared text size (kbytes): 40\n" +
		"\tAverage unshared data size (kbytes): 88\n" +
		"\tAverage stack size (kbytes): 8\n" +
		"\tAverage total size (kbytes): 128\n" +
		"\tMaximum resident set size (kbytes): 2048\n" +
		"\tAverage resident set size (kbytes): 80\n" +
		"\tMajor (requiring I/O) page faults: 3\n" +
		"\tMinor (reclaiming a frame) page faults: 7\n" +
		"\tVoluntary context switches: 9\n" +
		"\tInvoluntary context switches: 11\n" +
		"\tSwaps: 1\n" +
		"\tFile system inputs: 8\n" +
		"\tFile system outputs: 16\n" +
		"\tSocket messages sent: 4\n" +
		"\tSocket messages received: 5\n" +
		"\tSignals delivered: 6\n" +
		"\tPage size (bytes): 4096\n" +
		"\tExit status: %s\n"
	failed := "Command exited with non-zero status 2\n"
	tests := []struct {
		env    []string
		args   []string
		status int
		want   string
	}{
		{nil, nil, 0, def},
		{nil, nil, 2, failed + def},
		{[]string{"TIME=%x"}, nil, 0, "0\n"},
		{[]string{"TIME="}, nil, 0, "\n"},
		{nil, []string{"-f", ""}, 0, "\n"},
		{nil, []string{"-p"}, 0, posix},
		{nil, []string{"--portability"}, 2, posix},
		{[]string{"TIME=%x"}, []string{"-p"}, 0, posix},
		{nil, []string{"-f", "%x", "-p"}, 0, posix},
		{nil, []string{"-p", "-f", "%x"}, 2, failed + "2\n"},
		{nil, []string{"-v"}, 0, strings.Replace(verbose, "%s", "0", 1)},
		{nil, []string{"-v"}, 2, failed + strings.Replace(verbose, "%s", "2", 1)},
		{nil, []string{"-v", "-q"}, 2, strings.Replace(verbose, "%s", "2", 1)},
		{nil, []string{"-v", "-f", "%x"}, 0, strings.Replace(verbose, "%s", "0", 1)},
		{nil, []string{"-f", "%x", "--verbose"}, 0, strings.Replace(verbose, "%s", "0", 1)},
		{nil, []string{"-p", "-v"}, 2, failed + strings.Replace(verbose, "%s", "2", 1)},
	}
	for _, tt := range tests {
		r := &fakeRunner{elapsed: 2500 * time.Millisecond, usage: usage, res: applet.Exit(tt.status)}
		args := append(append([]string{}, tt.args...), "prog", "a")
		_, stderr, res, _ := runTime(t, r, tt.env, args...)
		if stderr != tt.want || res.Status != tt.status {
			t.Errorf("%q %q: got %q (%d), want %q (%d)", tt.env, tt.args, stderr, res.Status, tt.want, tt.status)
		}
	}
}

// TestKilled checks a program that a signal ends.
func TestKilled(t *testing.T) {
	tests := []struct {
		args []string
		want string
	}{
		{[]string{"-f", "%x"}, "Command terminated by signal 9\n0\n"},
		{[]string{"-q", "-f", "%x"}, "0\n"},
		{[]string{"-p"}, "real 0.00\nuser 0.00\nsys 0.00\n"},
	}
	for _, tt := range tests {
		r := &fakeRunner{res: applet.Killed(syscall.SIGKILL)}
		_, stderr, res, _ := runTime(t, r, nil, append(tt.args, "prog")...)
		if stderr != tt.want || res.Status != 137 || res.Signal != 0 {
			t.Errorf("%q: got %q (%+v), want %q (137)", tt.args, stderr, res, tt.want)
		}
	}
}

// TestCannotRun checks a program that is not found and one that cannot
// run.
func TestCannotRun(t *testing.T) {
	tests := []struct {
		err    error
		status int
		want   string
	}{
		{&fs.PathError{Op: "exec", Path: "prog", Err: syscall.ENOENT}, 127,
			"time: cannot run prog: No such file or directory\nCommand exited with non-zero status 127\n127\n"},
		{&fs.PathError{Op: "exec", Path: "prog", Err: syscall.EACCES}, 126,
			"time: cannot run prog: Permission denied\nCommand exited with non-zero status 126\n126\n"},
		{&fs.PathError{Op: "exec", Path: "prog", Err: syscall.ENOEXEC}, 126,
			"time: cannot run prog: Exec format error\nCommand exited with non-zero status 126\n126\n"},
	}
	for _, tt := range tests {
		r := &fakeRunner{err: tt.err}
		_, stderr, res, _ := runTime(t, r, nil, "-f", "%x", "prog")
		if stderr != tt.want || res.Status != tt.status {
			t.Errorf("%v: got %q (%d), want %q (%d)", tt.err, stderr, res.Status, tt.want, tt.status)
		}
	}
}

// TestOutputFile checks that the report goes to the file of -o, and that
// the output of the program does not.
func TestOutputFile(t *testing.T) {
	r := &fakeRunner{elapsed: time.Second, usage: usage, res: applet.Exit(1)}
	_, stderr, res, mem := runTime(t, r, nil, "-o", "out", "-p", "prog")
	if stderr != "" || res.Status != 1 {
		t.Errorf("got %q (%d)", stderr, res.Status)
	}
	b, err := fs.ReadFile(mem, "w/out")
	if err != nil {
		t.Fatal(err)
	}
	if want := "real 1.00\nuser 1.23\nsys 0.50\n"; string(b) != want {
		t.Errorf("file: got %q, want %q", b, want)
	}
}

// TestHelp checks that --help and -V write to the standard output.
func TestHelp(t *testing.T) {
	stdout, stderr, res, _ := runTime(t, &fakeRunner{}, nil, "--help")
	if !strings.Contains(stdout, "--format") || stderr != "" || res.Status != 0 {
		t.Errorf("--help: %q %q %d", stdout, stderr, res.Status)
	}
	stdout, _, res, _ = runTime(t, &fakeRunner{}, nil, "-V")
	if !strings.HasPrefix(stdout, "time (GNU Time) 1.10") || res.Status != 0 {
		t.Errorf("-V: %q %d", stdout, res.Status)
	}
}
