package awk

import (
	"context"
	"strings"
	"testing"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applet/applettest"
	"github.com/xo/hail/applets/cat"
	"github.com/xo/hail/applets/echo"
	"github.com/xo/hail/applets/tr"
)

// TestGolden runs the cases of awk and compares the answers with GNU awk.
func TestGolden(t *testing.T) {
	applettest.GoldenRunner(t, Awk, "awk", shell{applettest.Programs{"cat": cat.Cat, "echo": echo.Echo, "tr": tr.Tr}})
}

// shell is a runner for the cases of awk. It runs /bin/sh -c LINE as the
// program of the words of LINE, which is enough for the commands of the
// cases, and runs any other program through progs.
type shell struct{ progs applettest.Programs }

func (s shell) Run(ctx context.Context, inv *applet.Invocation, argv []string) (applet.Result, error) {
	if len(argv) == 3 && argv[0] == "/bin/sh" && argv[1] == "-c" {
		argv = strings.Fields(argv[2])
	}
	return s.progs.Run(ctx, inv, argv)
}

// TestOwnAnswers checks the answers where the applet differs from GNU awk
// on purpose, which the golden cases skip. Its invocations have no runner,
// so the applet runs no command.
func TestOwnAnswers(t *testing.T) {
	tests := []struct {
		name   string
		args   []string
		files  []applettest.File
		stdout string
		stderr string
		status int
	}{
		{
			name:   "system with no runner",
			args:   []string{"awk", `BEGIN { print "before"; system("echo hi") }`},
			stdout: "before\n",
			stderr: "awk: cmd. line:1: fatal: can't call system(): the applet awk does not run commands\n",
			status: 2,
		},
		{
			name:   "a pipe to a command with no runner",
			args:   []string{"awk", `BEGIN { print "x" | "cat" }`},
			stderr: "awk: cmd. line:1: fatal: can't write to pipe: the applet awk does not run commands\n",
			status: 2,
		},
		{
			name:   "a pipe from a command with no runner",
			args:   []string{"awk", `BEGIN { "date" | getline d }`},
			stderr: "awk: cmd. line:1: fatal: can't read from pipe: the applet awk does not run commands\n",
			status: 2,
		},
		{
			name:   "a syntax error at the end",
			args:   []string{"awk", "BEGIN { print"},
			stderr: "awk: cmd. line:1: BEGIN { print\nawk: cmd. line:1:              ^ expected } instead of EOF\n",
			status: 1,
		},
		{
			name:   "a syntax error in a file",
			args:   []string{"awk", "-f", "p.awk"},
			files:  []applettest.File{{Path: "p.awk", Data: "BEGIN {\n  x = = 1\n}\n"}},
			stderr: "awk: p.awk:2:   x = = 1\nawk: p.awk:2:       ^ expected expression instead of =\n",
			status: 1,
		},
		{
			name:   "no program",
			args:   []string{"awk"},
			stderr: "awk: no program: give the program as the first operand, or with -f or -e\nTry 'awk --help' for more information.\n",
			status: 1,
		},
		{
			name:   "the program from -e",
			args:   []string{"awk", "-e", `BEGIN { printf "a" }`, "-e", `BEGIN { print "b" }`},
			stdout: "ab\n",
		},
		{
			name:   "the input as CSV",
			args:   []string{"awk", "--csv", "{ print $2 }", "c"},
			files:  []applettest.File{{Path: "c", Data: "a,\"b,c\",d\n"}},
			stdout: "b,c\n",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := applettest.Run(Awk, &applettest.Case{Name: tt.name, Args: tt.args, Files: tt.files})
			if err != nil {
				t.Fatal(err)
			}
			if got.Stdout != tt.stdout || got.Stderr != tt.stderr || got.Status != tt.status {
				t.Errorf("got stdout %q, stderr %q, status %d\nwant stdout %q, stderr %q, status %d",
					got.Stdout, got.Stderr, got.Status, tt.stdout, tt.stderr, tt.status)
			}
		})
	}
}

// status is a runner whose program ends with res.
type status struct{ res applet.Result }

func (s status) Run(context.Context, *applet.Invocation, []string) (applet.Result, error) {
	return s.res, nil
}

// TestCommandStatus checks the status that system() and close() give for a
// command: its exit status, or 256 plus the signal that ended it, as in GNU
// awk.
func TestCommandStatus(t *testing.T) {
	tests := []struct {
		name string
		res  applet.Result
		want string
	}{
		{"an exit status", applet.Result{Status: 3}, "3 3\n"},
		{"a signal", applet.Result{Status: 128 + 9, Signal: 9}, "265 265\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := &applettest.Case{Args: []string{"awk", `BEGIN { a = system("x"); "y" | getline; b = close("y"); print a, b }`}}
			got, err := applettest.RunWith(Awk, c, status{tt.res})
			if err != nil {
				t.Fatal(err)
			}
			if got.Stdout != tt.want || got.Stderr != "" || got.Status != 0 {
				t.Errorf("got stdout %q, stderr %q, status %d, want stdout %q", got.Stdout, got.Stderr, got.Status, tt.want)
			}
		})
	}
}
