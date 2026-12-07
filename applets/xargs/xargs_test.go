package xargs

import (
	"context"
	"io"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applet/applettest"
	"github.com/xo/hail/applets/echo"
	"github.com/xo/hail/applets/printenv"
	"github.com/xo/hail/applets/printf"
	"github.com/xo/hail/applets/truefalse"
)

// programs are the programs that the cases of xargs run.
var programs = applettest.Programs{
	"true": truefalse.True, "false": truefalse.False, "echo": echo.Echo,
	"printf": printf.Printf, "printenv": printenv.Printenv,
}

// TestGolden runs the cases of xargs and compares the answers with GNU
// xargs.
func TestGolden(t *testing.T) {
	applettest.GoldenRunner(t, Xargs, "xargs", programs)
}

// fakes are programs that end as the cases cannot ask of a real one.
var fakes = applettest.Programs{
	"exit255": &applet.Command{Name: "exit255", Run: func(context.Context, *applet.Invocation) applet.Result {
		return applet.Exit(255)
	}},
	"killed": &applet.Command{Name: "killed", Run: func(context.Context, *applet.Invocation) applet.Result {
		return applet.Killed(syscall.SIGTERM)
	}},
	"count": &applet.Command{Name: "count", Run: func(_ context.Context, inv *applet.Invocation) applet.Result {
		_, _ = io.WriteString(inv.Stdout, strconv.Itoa(len(inv.Args)-1)+"\n")
		return applet.Exit(0)
	}},
}

// TestEnds checks the statuses of a command that exits with 255 or that a
// signal ends, which stop xargs, as GNU xargs answers them.
func TestEnds(t *testing.T) {
	for _, tt := range []struct {
		args   []string
		status int
		out    string
		errOut string
	}{
		{[]string{"-n1", "exit255"}, 124, "", "xargs: exit255: exited with status 255; aborting\n"},
		{[]string{"-n1", "killed"}, 125, "", "xargs: killed: terminated by signal 15\n"},
		{[]string{"-n2", "-P3", "count"}, 0, "2\n2\n1\n", ""},
		{[]string{"-P0", "-n1", "count"}, 0, "1\n1\n1\n1\n1\n", ""},
	} {
		var out, errOut strings.Builder
		inv := &applet.Invocation{
			Args:   append([]string{"xargs"}, tt.args...),
			Stdin:  strings.NewReader("a b c d e"),
			Stdout: &syncWriter{w: &out}, Stderr: &errOut,
			Applet: "xargs", Runner: fakes,
		}
		res := Xargs.Run(context.Background(), inv)
		got := out.String()
		if strings.Contains(strings.Join(tt.args, " "), "-P") {
			got = sortLines(got)
		}
		if res.Status != tt.status || got != tt.out || errOut.String() != tt.errOut {
			t.Errorf("%q: status %d, output %q, %q, want %d, %q, %q", tt.args, res.Status, got, errOut.String(), tt.status, tt.out, tt.errOut)
		}
	}
}

// syncWriter is a writer that commands running at once can share.
type syncWriter struct {
	mu sync.Mutex
	w  io.Writer
}

func (w *syncWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.w.Write(p)
}

// sortLines sorts the lines of s, in reverse, for the output of -P.
func sortLines(s string) string {
	lines := strings.SplitAfter(s, "\n")
	sort.Sort(sort.Reverse(sort.StringSlice(lines)))
	return strings.Join(lines, "")
}

// TestShowLimits holds what GNU xargs 4.11.0 wrote for --show-limits and
// for a large -s, with the environment A=1 on Linux with a stack of 8 MiB.
// The cases cannot give it an environment as small as this one.
func TestShowLimits(t *testing.T) {
	limitsText := func(buf int) string {
		return "Your environment variables take up 4 bytes\n" +
			"POSIX upper limit on argument length (this system): 2095100\n" +
			"POSIX smallest allowable upper limit on argument length (all systems): 4096\n" +
			"Maximum length of command we could actually use: 2095096\n" +
			"Size of command buffer we are actually using: " + strconv.Itoa(buf) + "\n" +
			"Maximum parallelism (--max-procs must be no greater): 2147483647\n"
	}
	for _, tt := range []struct {
		args   []string
		out    string
		errOut string
	}{
		{[]string{"--show-limits", "count"}, "1\n", limitsText(131072)},
		{[]string{"--show-limits", "-s", "999", "count"}, "1\n", limitsText(999)},
		{[]string{"-s", "2088000", "--show-limits", "count"}, "1\n", limitsText(2088000)},
		{[]string{"-s", "99999999", "--show-limits", "count"}, "1\n",
			"xargs: value 99999999 for -s option should be <= 2095100\n" + limitsText(2095100)},
		{[]string{"-s", "99999999", "echo"}, "x\n", "xargs: value 99999999 for -s option should be <= 2095100\n"},
	} {
		var out, errOut strings.Builder
		progs := applettest.Programs{"count": fakes["count"], "echo": echo.Echo}
		inv := &applet.Invocation{
			Args:   append([]string{"xargs"}, tt.args...),
			Stdin:  strings.NewReader("x\n"),
			Stdout: &out, Stderr: &errOut,
			Env:    applet.Environ{"A=1"},
			Applet: "xargs", Runner: progs,
		}
		res := Xargs.Run(context.Background(), inv)
		if res.Status != 0 || out.String() != tt.out || errOut.String() != tt.errOut {
			t.Errorf("%q: status %d, output %q, %q, want 0, %q, %q", tt.args, res.Status, out.String(), errOut.String(), tt.out, tt.errOut)
		}
	}
}
