package compat

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// oilsExample is a small spec file in the form of the spec tests of Oils.
// It is written for these tests, and holds no text of Oils.
const oilsExample = `## compare_shells: bash dash
## legacy_tmp_dir: yes

#### plain output
echo one
echo two
## STDOUT:
one
two
## END

#### one line of output, and a status
# This comment is not part of the code.
echo hi; exit 3
## stdout: hi
## status: 3

#### output in JSON, and a qualifier for two shells
printf 'a\tb'
## stdout-json: "a\tb"
## N-I bash/dash stdout-json: ""
## N-I bash/dash status: 2

#### a blank line in the code

echo x

echo y
## OK bash STDOUT:
x
y
## END
## BUG dash status: 1

#### code from metadata
## code: echo coded
## stdout: coded
`

func TestParseOilsFile(t *testing.T) {
	t.Parallel()
	f, err := ParseOilsFile("example", strings.NewReader(oilsExample))
	if err != nil {
		t.Fatal(err)
	}
	if got := f.Meta["compare_shells"]; got != "bash dash" {
		t.Errorf("compare_shells = %q", got)
	}
	if _, ok := f.Meta["legacy_tmp_dir"]; !ok {
		t.Errorf("Meta = %v, want legacy_tmp_dir", f.Meta)
	}
	if len(f.Cases) != 5 {
		t.Fatalf("got %d cases, want 5", len(f.Cases))
	}
	str := func(p *string) string {
		if p == nil {
			return "<nil>"
		}
		return *p
	}
	num := func(p *int) int {
		if p == nil {
			return -1
		}
		return *p
	}
	c := f.Cases[0]
	if c.Name != "plain output" || c.Line != 4 || c.Code != "echo one\necho two\n" || str(c.Want.Stdout) != "one\ntwo\n" {
		t.Errorf("case 0 = %+v, stdout %q", c, str(c.Want.Stdout))
	}
	c = f.Cases[1]
	if c.Code != "echo hi; exit 3\n" || str(c.Want.Stdout) != "hi\n" || num(c.Want.Status) != 3 {
		t.Errorf("case 1 = %+v", c)
	}
	c = f.Cases[2]
	if str(c.Want.Stdout) != "a\tb" || c.BashQualifier() != "N-I" {
		t.Errorf("case 2 = %+v", c)
	}
	if w := c.Shells["dash"]; w.Qualifier != "N-I" || str(w.Stdout) != "" || num(w.Status) != 2 {
		t.Errorf("case 2, dash = %+v", w)
	}
	c = f.Cases[3]
	if c.Code != "echo x\n\necho y\n" {
		t.Errorf("case 3 code = %q", c.Code)
	}
	if c.BashQualifier() != "OK" || str(c.Shells["bash"].Stdout) != "x\ny\n" || c.Shells["dash"].Qualifier != "BUG" {
		t.Errorf("case 3 = %+v", c)
	}
	c = f.Cases[4]
	if c.Code != "echo coded" || str(c.Want.Stdout) != "coded\n" || c.BashQualifier() != "" {
		t.Errorf("case 4 = %+v", c)
	}
}

func TestParseOilsFileErrors(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name, text, err string
	}{
		{"no code", "#### empty\n## stdout: x\n", "want a line of code"},
		{"bad metadata", "#### bad\necho\n## what\n", "is not metadata"},
		{"value on the block line", "#### bad\necho\n## STDOUT: x\n", "must be on the lines that follow"},
		{"two qualifiers", "#### bad\necho\n## OK bash stdout: a\n## BUG bash status: 1\n", "qualifier BUG"},
		{"bad status", "#### bad\necho\n## status: x\n", "reading the status"},
		{"bad JSON", "#### bad\necho\n## stdout-json: x\n", "reading stdout-json"},
		{"code before a case", "echo\n", "want a line ####"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			_, err := ParseOilsFile("bad", strings.NewReader(tt.text))
			if err == nil || !strings.Contains(err.Error(), tt.err) {
				t.Errorf("ParseOilsFile() error = %v, want one with %q", err, tt.err)
			}
		})
	}
}

func TestExcludeOils(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		meta map[string]string
		want bool
	}{
		{"word-split", map[string]string{"compare_shells": "bash dash"}, false},
		{"assign", map[string]string{"compare_shells": "dash bash-4.4 mksh"}, false},
		{"ysh-dict", map[string]string{"compare_shells": "bash"}, true},
		{"hay", nil, true},
		{"zsh-only", map[string]string{"compare_shells": "zsh-5.9"}, true},
		{"none", nil, true},
		{"old", map[string]string{"compare_shells": "bash", "suite": "disabled"}, true},
	}
	for _, tt := range tests {
		got := excludeOils(&OilsFile{Name: tt.name, Meta: tt.meta})
		if (got != "") != tt.want {
			t.Errorf("excludeOils(%s) = %q, want excluded %v", tt.name, got, tt.want)
		}
	}
}

func TestOilsResultVerdict(t *testing.T) {
	t.Parallel()
	run := func(out string, status int) OilsRun {
		return OilsRun{Stdout: []byte(out), Stderr: []byte("err\n"), Status: status}
	}
	other := run("a\n", 0)
	other.Stderr = []byte("other\n")
	tests := []struct {
		name   string
		r      OilsResult
		stderr bool
		want   OilsVerdict
	}{
		{"same", OilsResult{run("a\n", 0), run("a\n", 0), run("a\n", 0)}, false, OilsSame},
		{"stdout differs", OilsResult{run("a\n", 0), run("a\n", 0), run("b\n", 0)}, false, OilsDiffers},
		{"status differs", OilsResult{run("a\n", 0), run("a\n", 0), run("a\n", 1)}, false, OilsDiffers},
		{"stderr does not count", OilsResult{run("a\n", 0), run("a\n", 0), other}, false, OilsSame},
		{"stderr counts", OilsResult{run("a\n", 0), run("a\n", 0), other}, true, OilsDiffers},
		{"bash unstable", OilsResult{run("1\n", 0), run("2\n", 0), run("1\n", 0)}, false, OilsUnstable},
		{"bash timed out", OilsResult{OilsRun{TimedOut: true}, OilsRun{TimedOut: true}, run("a\n", 0)}, false, OilsUnstable},
		{"timed out", OilsResult{run("a\n", 0), run("a\n", 0), OilsRun{TimedOut: true}}, false, OilsTimedOut},
		{"error", OilsResult{run("a\n", 0), run("a\n", 0), OilsRun{Err: errors.New("no shell")}}, false, OilsDiffers},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got, why := tt.r.Verdict(tt.stderr); got != tt.want {
				t.Errorf("Verdict() = %v, %q, want %v", got, why, tt.want)
			}
		})
	}
}

// TestOilsFetchNamesThePin fails when contrib/fetch-oils.sh fetches another
// commit than OilsCommit.
func TestOilsFetchNamesThePin(t *testing.T) {
	t.Parallel()
	body, err := os.ReadFile(filepath.Join("..", "..", "contrib", "fetch-oils.sh"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"commit=" + OilsCommit + "\n", "release=" + OilsRelease + "\n"} {
		if !strings.Contains(string(body), want) {
			t.Errorf("contrib/fetch-oils.sh holds no line %q", strings.TrimSpace(want))
		}
	}
}

// TestLoadOilsFiles reads every spec file of the copy of Oils that
// HAIL_OILS_SPECS names, and checks that the harness runs a part of them.
// contrib/fetch-oils.sh fetches the copy. Without the variable, the test
// skips.
func TestLoadOilsFiles(t *testing.T) {
	t.Parallel()
	root := os.Getenv("HAIL_OILS_SPECS")
	if root == "" {
		t.Skip("set HAIL_OILS_SPECS to a copy of Oils that contrib/fetch-oils.sh fetched")
	}
	files, err := LoadOilsFiles(root)
	if err != nil {
		t.Fatal(err)
	}
	run, cases := 0, 0
	for _, f := range files {
		if f.Excluded == "" {
			run++
			cases += len(f.Cases)
		}
	}
	// A test that reads nothing passes, so guard the counts.
	if run < 100 || cases < 2000 {
		t.Errorf("the harness runs %d files of %d, with %d cases, want more than 100 files and 2000 cases", run, len(files), cases)
	}
	t.Logf("read %d files, and the harness runs %d of them, with %d cases", len(files), run, cases)
}

// TestLoadOilsFilesChecksTheCommit checks that LoadOilsFiles refuses a copy
// without the file HAIL-COMMIT, or of another commit.
func TestLoadOilsFilesChecksTheCommit(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	if _, err := LoadOilsFiles(root); err == nil || !strings.Contains(err.Error(), "fetch-oils.sh") {
		t.Errorf("LoadOilsFiles() of a copy without %s: error = %v", OilsStamp, err)
	}
	if err := os.WriteFile(filepath.Join(root, OilsStamp), []byte("0123\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadOilsFiles(root); err == nil || !strings.Contains(err.Error(), "0123") {
		t.Errorf("LoadOilsFiles() of another commit: error = %v", err)
	}
}
