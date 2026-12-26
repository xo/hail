package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
)

// TestExpectedFile reads the table that the repository holds.
func TestExpectedFile(t *testing.T) {
	t.Parallel()
	want, err := readExpected(filepath.Join("..", "..", "..", "test", "regress", "expected.tsv"))
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}
	if len(want) == 0 {
		t.Fatal("the table names no script")
	}
}

// TestParseExpected checks the lines that the table refuses.
func TestParseExpected(t *testing.T) {
	t.Parallel()
	const head = "script\twant\tnote\n"
	for name, tt := range map[string]struct {
		text string
		ok   bool
	}{
		"good":            {head + "a\tpass\t\nb\ttodo\t\nc\tnever\tD3\n", true},
		"no header":       {"a\tpass\t\n", false},
		"unknown":         {head + "a\tmaybe\t\n", false},
		"never, no note":  {head + "a\tnever\t\n", false},
		"wrong order":     {head + "b\tpass\t\na\tpass\t\n", false},
		"twice":           {head + "a\tpass\t\na\tpass\t\n", false},
		"missing columns": {head + "a\tpass\n", false},
	} {
		if _, err := parseExpected(name, tt.text); (err == nil) != tt.ok {
			t.Errorf("%s: expected ok to be %v, got the error: %v", name, tt.ok, err)
		}
	}
}

// TestJudge checks that one script that stops passing is a problem, even when
// another one starts to pass.
func TestJudge(t *testing.T) {
	t.Parallel()
	want := map[string]expectation{"a": {want: wantPass}, "b": {want: wantTodo}, "c": {want: wantNever}}
	results := []result{{script: "a", verdict: verdictFail}, {script: "b", verdict: verdictPass}, {script: "c", verdict: verdictFail}}
	if got := judge(results, want, false); len(got) != 2 {
		t.Errorf("expected 2 problems, got: %q", got)
	}
	if got := judge(results, want, true); len(got) != 2 {
		t.Errorf("expected 2 problems for the reference, got: %q", got)
	}
	got := compareLists([]string{"a", "b", "new"}, want)
	if exp := 2; len(got) != exp {
		t.Errorf("expected %d problems, got: %q", exp, got)
	}
}

// TestParts checks that each script is in exactly one part.
func TestParts(t *testing.T) {
	t.Parallel()
	scripts := []string{"a", "b", "c", "d", "e"}
	for _, parts := range []string{"1", "2", "4", "5", "7"} {
		var all []string
		for i := range 7 {
			part, n, err := parsePart(string(rune('1'+i)) + "/" + parts)
			if (err == nil) != (string(rune('1'+i)) <= parts) {
				t.Errorf("part %d of %s gives the error: %v", i+1, parts, err)
			}
			if err == nil {
				all = append(all, selectPart(scripts, part, n)...)
			}
		}
		if slices.Sort(all); !slices.Equal(all, scripts) {
			t.Errorf("expected %v in %s parts, got: %v", scripts, parts, all)
		}
	}
	for _, s := range []string{"", "1", "0/4", "5/4", "a/4", "1/", "1/4/2"} {
		if _, _, err := parsePart(s); err == nil {
			t.Errorf("expected an error for %q", s)
		}
	}
}

// TestRun runs small scripts, with and without namespaces.
func TestRun(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("the scripts need a POSIX system")
	}
	if _, err := exec.LookPath("sh"); err != nil {
		t.Skip("no sh on PATH")
	}
	dir := t.TempDir()
	for name, text := range map[string]string{
		"env":  `[ "$TEST_TMUX" = /x/tmux ] && [ -z "$TMUX_TMPDIR" ]`,
		"fail": "echo why; exit 1",
		"skip": "exit 101",
		"slow": "sleep 60",
		// The child is an orphan, which process 1 must reap.
		"reap": `p=$(sh -c 'sleep 0.2 >/dev/null 2>&1 & echo $!'); i=0
while kill -0 "$p" 2>/dev/null; do i=$((i+1)); [ $i -lt 100 ] || exit 1; sleep 0.05; done`,
	} {
		if err := os.WriteFile(filepath.Join(dir, name+".sh"), []byte(text+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	scripts, err := listScripts(dir)
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}
	modes := []bool{false}
	if canIsolate(t.Context()) {
		modes = append(modes, true)
	}
	for _, isolated := range modes {
		r := runner{tmux: "/x/tmux", dir: dir, logs: filepath.Join(t.TempDir(), "logs"), timeout: 5 * time.Second, isolated: isolated}
		results, err := r.runAll(t.Context(), scripts, 5)
		if err != nil {
			t.Fatalf("isolated %v: expected no error, got: %v", isolated, err)
		}
		got := make([]verdict, 0, len(results))
		for _, res := range results {
			got = append(got, res.verdict)
		}
		if exp := []verdict{verdictPass, verdictFail, verdictPass, verdictSkip, verdictTimeout}; !slices.Equal(got, exp) {
			t.Errorf("isolated %v: expected %v for %v, got: %v", isolated, exp, scripts, got)
		}
		log, err := os.ReadFile(filepath.Join(r.logs, "fail.log"))
		if err != nil || !strings.Contains(string(log), "why") {
			t.Errorf("isolated %v: expected the output in the log, got: %q, %v", isolated, log, err)
		}
	}
}
