package choom

import (
	"context"
	"fmt"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"testing"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applet/applettest"
	"github.com/xo/hail/proc"
)

// TestMain lets the binary of the tests be choom.
func TestMain(m *testing.M) {
	applettest.SelfMain(m, Choom)
}

// TestGolden runs the cases of choom and compares the answers with choom of
// util-linux.
func TestGolden(t *testing.T) {
	applettest.Golden(t, Choom)
}

// fake is a part OOMScores with the process 7 alone, whose adjustment cannot go
// below 0.
type fake struct{ adjust int }

func (f *fake) OOMScore(pid int) (score, adjust int, err error) {
	if pid != 7 {
		return 0, 0, syscall.ESRCH
	}
	return 666 + f.adjust, f.adjust, nil
}

func (f *fake) SetOOMAdjust(pid, adjust int) error {
	switch {
	case adjust < 0:
		return syscall.EACCES
	case adjust > 1000:
		return syscall.EINVAL
	}
	f.adjust = adjust
	return nil
}

// runner writes the adjustment that a program gets.
type runner struct{ err error }

func (r runner) Run(ctx context.Context, inv *applet.Invocation, argv []string) (applet.Result, error) {
	return r.RunAttr(ctx, inv, argv, applet.ProcAttr{})
}

func (r runner) RunAttr(_ context.Context, inv *applet.Invocation, argv []string, attr applet.ProcAttr) (applet.Result, error) {
	if r.err != nil {
		return applet.Result{}, r.err
	}
	fmt.Fprintf(inv.Stdout, "ran %q with %v %d\n", argv, attr.Settings.SetOOMScore, attr.Settings.OOMScore)
	return applet.Exit(5), nil
}

// call runs choom.
func call(t *testing.T, host applet.Host, r applet.Runner, args ...string) (stdout, stderr string, status int) {
	t.Helper()
	var out, errs strings.Builder
	res := Choom.Run(t.Context(), &applet.Invocation{
		Args: append([]string{"choom"}, args...), Applet: "choom", Env: applet.Environ{"LC_ALL=C"}, Dir: "/",
		Stdin: strings.NewReader(""), Stdout: &out, Stderr: &errs, Host: host, Runner: r,
	})
	return out.String(), errs.String(), res.Status
}

// TestScores reads and sets the adjustment of a fake process.
func TestScores(t *testing.T) {
	f := &fake{adjust: 10}
	for _, tt := range []struct {
		args, stdout, stderr string
		status               int
		err                  error
	}{
		{args: "-p 7", stdout: "pid 7's current OOM score: 676\npid 7's current OOM score adjust value: 10\n"},
		{args: "-p 7 -n 200", stdout: "pid 7's OOM score adjust value changed from 10 to 200\n"},
		{args: "-p 7 -n -5", stderr: "choom: failed to set score adjust value: Permission denied\n", status: 1},
		{args: "-p 7 -n 1001", stderr: "choom: failed to set score adjust value: Invalid argument\n", status: 1},
		{args: "-p 8", stderr: "choom: failed to read OOM score value: No such process\n", status: 1},
		{args: "-n 5 prog -n 6", stdout: "ran [\"prog\" \"-n\" \"6\"] with true 5\n", status: 5},
		{args: "-n 0 -- prog", stdout: "ran [\"prog\"] with true 0\n", status: 5},
		{args: "-n -5 prog", err: &proc.AttrError{Setting: proc.SettingOOMScore, Err: syscall.EACCES}, stderr: "choom: failed to set score adjust value: Permission denied\n", status: 1},
	} {
		stdout, stderr, status := call(t, applet.Host{OOMScores: f}, runner{tt.err}, strings.Fields(tt.args)...)
		if stdout != tt.stdout || stderr != tt.stderr || status != tt.status {
			t.Errorf("choom %s = %d, %q, %q\nwant %d, %q, %q", tt.args, status, stdout, stderr, tt.status, tt.stdout, tt.stderr)
		}
	}
}

// TestSystem changes the adjustment of a process and of a program on Linux, and
// gives a message elsewhere.
func TestSystem(t *testing.T) {
	host := applet.SystemHost()
	if runtime.GOOS != "linux" {
		for _, args := range [][]string{{"-p", "1"}, {"-n", "1", "prog"}} {
			stdout, stderr, status := call(t, host, runner{}, args...)
			if stdout != "" || stderr != "choom: this system has no OOM scores, which only Linux has\n" || status != 1 {
				t.Errorf("choom %q = %d, %q, %q", args, status, stdout, stderr)
			}
		}
		return
	}
	pid := strconv.Itoa(applettest.Sleeper(t).Pid)
	_, now, err := host.OOMScores.OOMScore(0)
	if err != nil {
		t.Skip(err)
	}
	next := strconv.Itoa(min(now+7, 1000))
	stdout, stderr, status := call(t, host, nil, "-p", pid, "-n", next)
	if want := fmt.Sprintf("pid %s's OOM score adjust value changed from %d to %s\n", pid, now, next); stdout != want || stderr != "" || status != 0 {
		t.Errorf("choom = %d, %q, %q, want %q", status, stdout, stderr, want)
	}
	stdout, stderr, status = call(t, host, nil, "-p", pid)
	if want := "score adjust value: " + next + "\n"; !strings.HasSuffix(stdout, want) || stderr != "" || status != 0 {
		t.Errorf("choom = %d, %q, %q, want %q", status, stdout, stderr, want)
	}
	for _, way := range []string{applettest.Alone, applettest.Link} {
		stdout, stderr, status := applettest.SelfRun(t, way, "choom", nil, "-n", next, "/bin/sh", "-c", "read n </proc/self/oom_score_adj; echo $n; exit 3")
		if stdout != next+"\n" || stderr != "" || status != 3 {
			t.Errorf("%s: %d, %q, %q", way, status, stdout, stderr)
		}
		stdout, stderr, status = applettest.SelfRun(t, way, "choom", nil, "-n", "1001", "/bin/sh", "-c", "echo ran")
		if stdout != "" || stderr != "choom: failed to set score adjust value: Invalid argument\n" || status != 1 {
			t.Errorf("%s: %d, %q, %q", way, status, stdout, stderr)
		}
	}
}
