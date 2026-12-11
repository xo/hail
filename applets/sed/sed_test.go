package sed

import (
	"context"
	"strings"
	"testing"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applet/applettest"
	"github.com/xo/hail/applets/cat"
	"github.com/xo/hail/applets/echo"
	"github.com/xo/hail/applets/printf"
)

// TestGolden runs the cases of sed and compares the answers with GNU sed.
// The command e of a case runs through the shell of [shRunner].
func TestGolden(t *testing.T) {
	progs := applettest.Programs{"cat": cat.Cat, "echo": echo.Echo, "printf": printf.Printf}
	applettest.GoldenRunner(t, Sed, "sed", shRunner{progs})
}

// shRunner runs sh -c COMMAND for the command e of a case. It splits
// COMMAND into commands at each semicolon, and each command into words at
// blanks, and runs each command in turn through progs. A command that
// progs does not have ends with the status 127 and writes nothing. Every
// other program runs through progs.
type shRunner struct {
	progs applettest.Programs
}

func (r shRunner) Run(ctx context.Context, inv *applet.Invocation, argv []string) (applet.Result, error) {
	if len(argv) != 3 || argv[0] != "sh" || argv[1] != "-c" {
		return r.progs.Run(ctx, inv, argv)
	}
	var res applet.Result
	for _, c := range strings.Split(argv[2], ";") {
		words := strings.Fields(c)
		if len(words) == 0 {
			continue
		}
		var err error
		if res, err = r.progs.Run(ctx, inv, words); err != nil {
			res = applet.Exit(127)
		}
	}
	return res, nil
}

// TestWhere checks the places that the messages name.
func TestWhere(t *testing.T) {
	var s script
	s.addExpr("p", false, false)
	s.addFile("s.sed", "p\nw x\n", false, false)
	s.addExpr("p;r é", false, false)
	tests := []struct {
		off  int
		end  bool
		want string
	}{
		{1, false, "-e expression #1, char 1"},
		{1, true, "-e expression #1, char 0"},
		{3, false, "file s.sed line 1"},
		{5, false, "file s.sed line 2"},
		{8, true, "file s.sed line 3"},
		{10, false, "-e expression #2, char 1"},
		{16, false, "-e expression #2, char 6"},
		{16, true, "-e expression #2, char 0"},
	}
	for _, test := range tests {
		if got := s.where(test.off, test.end); got != test.want {
			t.Errorf("where(%d, %v) = %q, want %q", test.off, test.end, got, test.want)
		}
	}
}

// TestBackupName checks the names of the backups of -i.
func TestBackupName(t *testing.T) {
	tests := []struct {
		name, suffix, want string
	}{
		{"f", ".bak", "f.bak"},
		{"d/f", ".bak", "d/f.bak"},
		{"d/f", "old_*", "d/old_f"},
		{"d/f", "*.*", "d/f.f"},
		{"d/f", "bak/*", "bak/f"},
	}
	for _, test := range tests {
		if got := backupName(test.name, test.suffix); got != test.want {
			t.Errorf("backupName(%q, %q) = %q, want %q", test.name, test.suffix, got, test.want)
		}
	}
}

// TestLongScript checks scripts with more than 128 tokens. Go.Sed sent
// its tokens on a channel of 128, and an error before the last 128 tokens
// blocked it for ever.
func TestLongScript(t *testing.T) {
	many := strings.Repeat("s/a/a/;", 100)
	tests := []struct {
		name, script, stdout, stderr string
		status                       int
	}{
		{"an error at the start", "k;" + many, "", "sed: -e expression #1, char 1: unknown command: 'k'\n", 1},
		{"an error in the middle", many + "k;" + many, "", "sed: -e expression #1, char 701: unknown command: 'k'\n", 1},
		{"an error at the end", many + many + "k", "", "sed: -e expression #1, char 1401: unknown command: 'k'\n", 1},
		{"a regular expression at the start", `s/\(/x/;` + many, "", "", 1},
		{"blocks and labels across the parts", "/q/b end\n1{\n" + many + many + "\n}\n" + many + "s/a/b/\n:end", "b\nq\n", "", 0},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got, err := applettest.Run(Sed, &applettest.Case{
				Name:  test.name,
				Args:  []string{"sed", test.script},
				Stdin: "a\nq\n",
			})
			if err != nil {
				t.Fatal(err)
			}
			if got.Status != test.status || got.Stdout != test.stdout {
				t.Errorf("status %d, stdout %q, stderr %q, want status %d, stdout %q", got.Status, got.Stdout, got.Stderr, test.status, test.stdout)
			}
			if test.stderr != "" && got.Stderr != test.stderr {
				t.Errorf("stderr %q, want %q", got.Stderr, test.stderr)
			}
		})
	}
}
