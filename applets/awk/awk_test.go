package awk

import (
	"testing"

	"github.com/xo/hail/applet/applettest"
)

// TestGolden runs the cases of awk and compares the answers with GNU awk.
func TestGolden(t *testing.T) {
	applettest.Golden(t, Awk)
}

// TestOwnAnswers checks the answers where the applet differs from GNU awk
// on purpose, which the golden cases skip.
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
			name:   "system is off",
			args:   []string{"awk", `BEGIN { print "before"; system("echo hi") }`},
			stdout: "before\n",
			stderr: "awk: fatal: can't call system(): the applet awk does not run commands\n",
			status: 2,
		},
		{
			name:   "a pipe to a command is off",
			args:   []string{"awk", `BEGIN { print "x" | "cat" }`},
			stderr: "awk: fatal: can't write to pipe: the applet awk does not run commands\n",
			status: 2,
		},
		{
			name:   "a pipe from a command is off",
			args:   []string{"awk", `BEGIN { "date" | getline d }`},
			stderr: "awk: fatal: can't read from pipe: the applet awk does not run commands\n",
			status: 2,
		},
		{
			name:   "a file that does not open to write",
			args:   []string{"awk", `BEGIN { print "x" > "nodir/x" }`},
			stderr: "awk: fatal: cannot redirect to `nodir/x': No such file or directory\n",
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
			name:   "a directory operand",
			args:   []string{"awk", "{ print }", "d"},
			files:  []applettest.File{{Path: "d", Dir: true}},
			stderr: "awk: fatal: cannot open file `d' for reading: Is a directory\n",
			status: 2,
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
