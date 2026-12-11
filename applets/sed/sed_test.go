package sed

import (
	"strings"
	"testing"

	"github.com/xo/hail/applet/applettest"
)

// TestGolden runs the cases of sed and compares the answers with GNU sed.
func TestGolden(t *testing.T) {
	applettest.Golden(t, Sed)
}

// TestWhere checks the places that the messages name.
func TestWhere(t *testing.T) {
	var s script
	s.addExpr("p")
	s.addFile("s.sed", "p\nw x")
	s.addExpr("p;r x")
	tests := []struct {
		off  int
		want string
	}{
		{0, "-e expression #1, char 1"},
		{2, "file s.sed line 1"},
		{4, "file s.sed line 2"},
		{8, "-e expression #2, char 1"},
		{10, "-e expression #2, char 3"},
	}
	for _, test := range tests {
		if got := s.where(test.off); got != test.want {
			t.Errorf("where(%d) = %q, want %q", test.off, got, test.want)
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
		{"an error at the start", "k;" + many, "", "sed: Unknown command 'k' at line 1, pos 1\n", 1},
		{"an error in the middle", many + "k;" + many, "", "sed: Unknown command 'k' at line 1, pos 701\n", 1},
		{"an error at the end", many + many + "k", "", "sed: Unknown command 'k' at line 1, pos 1401\n", 1},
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
