package awk

import (
	"bytes"
	"context"
	"io"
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
		{
			name:   "a newline in the value of an operand",
			args:   []string{"awk", "{ print x }", "x=a\nb", "f"},
			files:  []applettest.File{{Path: "f", Data: "1\n"}},
			stdout: "a\nb\n",
		},
		{
			name:   "a new RS holds from the next record",
			args:   []string{"awk", `NR == 1 { RS = ";" } { print NR ":" $0 }`, "f"},
			files:  []applettest.File{{Path: "f", Data: "a\nb;c;"}},
			stdout: "1:a\n2:b\n3:c\n",
		},
		{
			name:   "sub with no match keeps a number",
			args:   []string{"awk", `{ x = $1; sub(/z/, "", x); print (x < 10) }`, "f"},
			files:  []applettest.File{{Path: "f", Data: "9\n"}},
			stdout: "1\n",
		},
		{
			name:   "a directory that the program adds to ARGV",
			args:   []string{"awk", `BEGIN { ARGV[1] = "./d"; ARGC = 2 } { print }`},
			files:  []applettest.File{{Path: "d", Dir: true}},
			stderr: "awk: warning: command line argument `./d' is a directory: skipped\n",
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

// filesOf is a runner that keeps the invocation of each command, by its name.
// The command reads its input to the end.
type filesOf map[string]*applet.Invocation

func (f filesOf) Run(_ context.Context, inv *applet.Invocation, argv []string) (applet.Result, error) {
	_, err := io.Copy(io.Discard, inv.Stdin)
	f[argv[2]] = inv
	return applet.Exit(0), err
}

// TestCommandFiles checks that a command gets the files of the invocation
// themselves, and not a reader or a writer of GoAWK around them, so that the
// runner can give a terminal or a descriptor to a program.
func TestCommandFiles(t *testing.T) {
	seen := filesOf{}
	stdin, stdout, stderr := strings.NewReader("in\n"), new(bytes.Buffer), new(bytes.Buffer)
	inv := &applet.Invocation{
		Args:   []string{"awk", `BEGIN { system("s"); "in" | getline; close("in"); print "x" | "out"; close("out"); system("again") }`},
		Stdin:  stdin,
		Stdout: stdout,
		Stderr: stderr,
		Runner: seen,
	}
	if res := Awk.Run(t.Context(), inv); res.Status != 0 {
		t.Fatalf("got status %d and stderr %q", res.Status, stderr)
	}
	tests := []struct {
		name          string
		stdin, stdout bool
	}{
		{"s", true, true},
		{"in", true, false},
		{"out", false, true},
		{"again", true, true},
	}
	for _, tt := range tests {
		got := seen[tt.name]
		if got == nil {
			t.Errorf("command %q did not run", tt.name)
			continue
		}
		if (got.Stdin == stdin) != tt.stdin || (got.Stdout == stdout) != tt.stdout || got.Stderr != stderr {
			t.Errorf("command %q: got stdin %T, stdout %T, stderr %T", tt.name, got.Stdin, got.Stdout, got.Stderr)
		}
	}
}

// panics is a runner whose program panics.
type panics struct{}

func (panics) Run(context.Context, *applet.Invocation, []string) (applet.Result, error) {
	panic("a panic of a command")
}

// TestCommandPanic checks that a panic of a command of a pipe reaches the
// goroutine of the applet, where the shell recovers it. The invocation is that
// of a whole process, as in TestCommandClosed.
func TestCommandPanic(t *testing.T) {
	for _, src := range []string{`BEGIN { "x" | getline }`, `BEGIN { print "y" | "x" }`} {
		t.Run(src, func(t *testing.T) {
			defer func() {
				if got := recover(); got != "a panic of a command" {
					t.Errorf("got the panic %v", got)
				}
			}()
			Awk.Run(t.Context(), &applet.Invocation{
				Args:   []string{"awk", src},
				Stdin:  strings.NewReader(""),
				Stdout: io.Discard,
				Stderr: io.Discard,
				Runner: panics{},
				Whole:  true,
			})
		})
	}
}

// TestCommandClosed checks the message for a command that ends before it reads
// the output of the program. The invocation is that of a whole process, which
// under TinyGo has to keep SIGPIPE from ending it.
func TestCommandClosed(t *testing.T) {
	var stderr bytes.Buffer
	res := Awk.Run(t.Context(), &applet.Invocation{
		Args:   []string{"awk", `BEGIN { for (i = 0; i < 100000; i++) print "a line of output" | "x" }`},
		Stdin:  strings.NewReader(""),
		Stdout: io.Discard,
		Stderr: &stderr,
		Runner: status{applet.Exit(0)},
		Whole:  true,
	})
	if !strings.HasPrefix(stderr.String(), "awk: fatal: print to a command failed: ") || res.Status != 2 {
		t.Errorf("got stderr %q, status %d", stderr.String(), res.Status)
	}
}
