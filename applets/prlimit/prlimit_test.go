package prlimit

import (
	"context"
	"errors"
	"fmt"
	"os"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"testing"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applet/applettest"
	"github.com/xo/hail/proc"
)

// TestMain lets the binary of the tests be prlimit.
func TestMain(m *testing.M) {
	applettest.SelfMain(m, Prlimit)
}

// TestGolden runs the cases of prlimit and compares the answers with prlimit of
// util-linux.
func TestGolden(t *testing.T) {
	applettest.Golden(t, Prlimit)
}

// fake is a part ProcLimits where the process 7 and the pid 0 have limits. The
// limit of core files is 10:20, and each other one has no limit. It has no limit
// of locks. No limit of the process 7 can go above 1000.
type fake struct {
	set []string
}

func (f *fake) ProcLimit(pid int, r applet.Resource) (soft, hard uint64, err error) {
	switch {
	case pid != 0 && pid != 7:
		return 0, 0, syscall.ESRCH
	case r == applet.FileLocks:
		return 0, 0, errors.ErrUnsupported
	case r == applet.CoreSize:
		return 10, 20, nil
	case r == applet.OpenFiles:
		return 500, 500, nil
	}
	return applet.NoLimit, applet.NoLimit, nil
}

func (f *fake) SetProcLimit(pid int, r applet.Resource, soft, hard uint64) error {
	if pid != 7 {
		return syscall.ESRCH
	}
	if hard > 1000 {
		return syscall.EPERM
	}
	f.set = append(f.set, fmt.Sprintf("%c=%d:%d", r, soft, hard))
	return nil
}

// runner notes the limits that a program gets.
type runner struct {
	limits []applet.LimitRange
	err    error
}

func (r *runner) Run(ctx context.Context, inv *applet.Invocation, argv []string) (applet.Result, error) {
	return r.RunAttr(ctx, inv, argv, applet.ProcAttr{})
}

func (r *runner) RunAttr(_ context.Context, inv *applet.Invocation, argv []string, attr applet.ProcAttr) (applet.Result, error) {
	r.limits = attr.Limits
	if r.err != nil {
		return applet.Result{}, r.err
	}
	fmt.Fprintf(inv.Stdout, "ran %q\n", argv)
	return applet.Exit(5), nil
}

// call runs prlimit with the limits of f.
func call(t *testing.T, host applet.Host, r applet.Runner, args ...string) (stdout, stderr string, status int) {
	t.Helper()
	var out, errs strings.Builder
	res := Prlimit.Run(t.Context(), &applet.Invocation{
		Args: append([]string{"prlimit"}, args...), Applet: "prlimit", Env: applet.Environ{"LC_ALL=C"}, Dir: "/",
		Stdin: strings.NewReader(""), Stdout: &out, Stderr: &errs, Host: host, Runner: r,
	})
	return out.String(), errs.String(), res.Status
}

// TestLimits reads and sets the limits of a fake process.
func TestLimits(t *testing.T) {
	const head = "RESOURCE DESCRIPTION        SOFT HARD UNITS\n"
	for _, tt := range []struct {
		args            string
		stdout, stderr  string
		status          int
		set, forProgram string
	}{
		{args: "-p 7 -c", stdout: head + "CORE     max core file size   10   20 bytes\n"},
		{args: "-p 7 --raw --noheadings -o RESOURCE,SOFT -c -n -v", stdout: "CORE 10\nNOFILE 500\nAS unlimited\n"},
		{args: "-p 7 -c=5", set: "c=5:5"},
		{args: "-p 7 -c=5:", set: "c=5:20"},
		{args: "-p 7 -c=:15", set: "c=10:15"},
		{args: "-p 7 --core=5:unlimited", stderr: "prlimit: failed to set the CORE resource limit: Operation not permitted\n", status: 1},
		{args: "-p 7 -c=:5", stderr: "prlimit: the soft limit CORE cannot exceed the hard limit\n", status: 1},
		{args: "-p 7 --verbose -c=5 -n=7:8", stdout: "New CORE limit for pid 7: <5:5>\nNew NOFILE limit for pid 7: <7:8>\n", set: "c=5:5 n=7:8"},
		{args: "-p 8 -c", stderr: "prlimit: failed to get the CORE resource limit: No such process\n", status: 1},
		{args: "-p 8", stderr: "prlimit: failed to get the AS resource limit: No such process\n", status: 1},
		{args: "-c=3 prog -x", stdout: "ran [\"prog\" \"-x\"]\n", status: 5, forProgram: "c=3:3"},
		{args: "-c=3: -c -v=unlimited prog", stdout: head + "CORE     max core file size    3   20 bytes\nran [\"prog\"]\n", status: 5, forProgram: "c=3:20 v=18446744073709551615:18446744073709551615"},
		{args: "--verbose -c=-1 prog", stdout: "New CORE limit for the program: <unlimited:unlimited>\nran [\"prog\"]\n", status: 5, forProgram: "c=18446744073709551615:18446744073709551615"},
		// The runtime of Go raised the soft limit to 500 (D35).
		{args: "-n=:100 prog", stdout: "ran [\"prog\"]\n", status: 5, forProgram: "n=100:100"},
	} {
		f, r := &fake{}, &runner{}
		stdout, stderr, status := call(t, applet.Host{ProcLimits: f}, r, strings.Fields(tt.args)...)
		var prog []string
		for _, l := range r.limits {
			prog = append(prog, fmt.Sprintf("%c=%d:%d", l.Resource, l.Soft, l.Hard))
		}
		if stdout != tt.stdout || stderr != tt.stderr || status != tt.status {
			t.Errorf("prlimit %s = %d, %q, %q\nwant %d, %q, %q", tt.args, status, stdout, stderr, tt.status, tt.stdout, tt.stderr)
		}
		if got := strings.Join(f.set, " "); got != tt.set {
			t.Errorf("prlimit %s set %q, want %q", tt.args, got, tt.set)
		}
		if got := strings.Join(prog, " "); got != tt.forProgram {
			t.Errorf("prlimit %s gave the program %q, want %q", tt.args, got, tt.forProgram)
		}
	}
}

// TestAll shows every limit that the system has.
func TestAll(t *testing.T) {
	stdout, stderr, status := call(t, applet.Host{ProcLimits: &fake{}}, nil, "-o", "RESOURCE", "--noheadings")
	want := "AS CORE CPU DATA FSIZE MEMLOCK MSGQUEUE NICE NOFILE NPROC RSS RTPRIO RTTIME SIGPENDING STACK"
	if got := strings.Join(strings.Fields(stdout), " "); got != want || stderr != "" || status != 0 {
		t.Errorf("prlimit = %d, %q, %q, want %q", status, got, stderr, want)
	}
}

// TestNoLimits gives a message where the system has no limits, and does not run
// the program without them.
func TestNoLimits(t *testing.T) {
	for _, args := range [][]string{nil, {"-c=1", "prog"}, {"-p", "1", "-c"}} {
		stdout, stderr, status := call(t, applet.Host{}, &runner{}, args...)
		if stdout != "" || status != 1 || stderr != "prlimit: this system has no limits of processes\n" {
			t.Errorf("prlimit %q = %d, %q, %q", args, status, stdout, stderr)
		}
	}
}

// TestRefused names the limit that the system did not take.
func TestRefused(t *testing.T) {
	r := &runner{err: &proc.LimitError{Err: syscall.EPERM}}
	_, stderr, status := call(t, applet.Host{ProcLimits: &fake{}}, r, "-t=1", "-c=1:21", "prog")
	if want := "prlimit: failed to set the CORE resource limit: Operation not permitted\n"; stderr != want || status != 1 {
		t.Errorf("prlimit = %d, %q, want %q", status, stderr, want)
	}
}

// TestProgram runs a program of the system with limits, as a standalone binary and
// as a link to hail.
func TestProgram(t *testing.T) {
	for _, way := range []string{applettest.Alone, applettest.Link} {
		stdout, stderr, status := applettest.SelfRun(t, way, "prlimit", nil, "-n=60:70", "--core=0", "/bin/sh", "-c", "ulimit -Sn; ulimit -Hn; ulimit -c; exit 3")
		if runtime.GOOS == "windows" {
			if status != 1 || stderr != "prlimit: this system has no NOFILE resource limit that hail can set\n" {
				t.Errorf("%s: %d, %q, %q", way, status, stdout, stderr)
			}
			continue
		}
		if stdout != "60\n70\n0\n" || stderr != "" || status != 3 {
			t.Errorf("%s: %d, %q, %q", way, status, stdout, stderr)
		}
		// A user who is not root cannot raise a hard limit. macOS and OpenBSD
		// lower a limit that is too large.
		if os.Geteuid() == 0 || runtime.GOOS != "linux" {
			continue
		}
		stdout, stderr, status = applettest.SelfRun(t, way, "prlimit", nil, "-n=60:9999999999", "/bin/sh", "-c", "echo ran")
		if stdout != "" || !strings.HasPrefix(stderr, "prlimit: ") || !strings.Contains(stderr, "NOFILE") || status != 1 {
			t.Errorf("%s: %d, %q, %q", way, status, stdout, stderr)
		}
	}
}

// TestProcess reads and sets the limits of another process. Only Linux has a call
// for that.
func TestProcess(t *testing.T) {
	s := applettest.Sleeper(t)
	pid := strconv.Itoa(s.Pid)
	host := applet.SystemHost()
	stdout, stderr, status := call(t, host, nil, "-p", pid, "-c=0", "-s=1048576:")
	if runtime.GOOS != "linux" {
		if stdout != "" || status != 1 || !strings.HasPrefix(stderr, "prlimit: this system ") {
			t.Errorf("prlimit = %d, %q, %q", status, stdout, stderr)
		}
		return
	}
	if stdout != "" || stderr != "" || status != 0 {
		t.Fatalf("prlimit = %d, %q, %q", status, stdout, stderr)
	}
	stdout, stderr, status = call(t, host, nil, "-p", pid, "--raw", "--noheadings", "-o", "RESOURCE,SOFT", "-c", "-s")
	if stdout != "CORE 0\nSTACK 1048576\n" || stderr != "" || status != 0 {
		t.Errorf("prlimit = %d, %q, %q", status, stdout, stderr)
	}
	s.End()
	if _, stderr, status = call(t, host, nil, "-p", pid, "-c"); status != 1 || !strings.Contains(stderr, "No such process") {
		t.Errorf("prlimit of a process that ended = %d, %q", status, stderr)
	}
}

// TestParse reads limits.
func TestParse(t *testing.T) {
	for text, want := range map[string]string{
		"5": "5:5", "5:": "5:-", ":5": "-:5", "5:6": "5:6", "unlimited": "max:max", "-1": "max:max", " 5": "5:5", "+5": "5:5",
		"0:unlimited": "0:max", "18446744073709551616": "error", "5k": "error", ":": "error", "0x5": "error", "5 ": "error", "Unlimited": "error",
	} {
		q := request{text: "=" + text}
		got := "error"
		if err := q.parse(); err == nil {
			part := func(n uint64, has bool) string {
				switch {
				case !has:
					return "-"
				case n == applet.NoLimit:
					return "max"
				}
				return strconv.FormatUint(n, 10)
			}
			got = part(q.soft, q.hasSoft) + ":" + part(q.hard, q.hasHard)
		}
		if got != want {
			t.Errorf("the limit %q is %s, want %s", text, got, want)
		}
	}
}
