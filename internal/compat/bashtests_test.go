package compat

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestShortDiff(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name      string
		want, got string
		limit     int
		diff      string
	}{
		{"same", "a\nb\n", "a\nb\n", 10, ""},
		{"changed line", "a\nb\nc\nd\n", "a\nb\nx\nd\n", 10, "  a\n  b\n- c\n+ x"},
		{"added line", "a\nb\n", "a\nx\nb\n", 10, "  a\n+ x"},
		{"no line feed", "a\n", "a", 10, "- a\n+ a (no line feed at the end)"},
		{"control character", "a\n", "a\x01\n", 10, "- a\n+ a\\x01"},
		{"limit", "", "1\n2\n3\n4\n", 2, "+ 1\n+ 2\n  ... and 2 more lines"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := ShortDiff([]byte(tt.want), []byte(tt.got), tt.limit); got != tt.diff {
				t.Errorf("ShortDiff(%q, %q) =\n%s\nwant\n%s", tt.want, tt.got, got, tt.diff)
			}
		})
	}
}

func TestBashResultRight(t *testing.T) {
	t.Parallel()
	out := func(want, got string) BashOutput {
		return BashOutput{Right: "x.right", Want: []byte(want), Got: []byte(got)}
	}
	tests := []struct {
		name string
		r    BashResult
		want BashVerdict
	}{
		{"match", BashResult{Outputs: []BashOutput{out("a\n", "a\n")}}, BashMatches},
		{"output differs", BashResult{Outputs: []BashOutput{out("a\n", "b\n")}}, BashDiffers},
		{"second output differs", BashResult{Outputs: []BashOutput{out("a\n", "a\n"), out("a\n", "")}}, BashDiffers},
		{"printed more", BashResult{Outputs: []BashOutput{out("a\n", "a\n")}, Extra: []byte("oops\n")}, BashDiffers},
		{"no output", BashResult{}, BashDiffers},
		{"timed out", BashResult{TimedOut: true, Outputs: []BashOutput{out("a\n", "a\n")}}, BashTimedOut},
		{"skipped", BashResult{Skipped: "no helper"}, BashSkipped},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, why := tt.r.Right()
			if got != tt.want {
				t.Errorf("Right() = %v, %q, want %v", got, why, tt.want)
			}
			if (got == BashMatches) != (why == "") {
				t.Errorf("Right() = %v with the reason %q", got, why)
			}
		})
	}
}

// TestBashResultSame checks that the paths of each run count as the same,
// and that the *.right files do not count.
func TestBashResultSame(t *testing.T) {
	t.Parallel()
	ref := BashResult{
		Outputs: []BashOutput{{Right: "x.right", Want: []byte("right\n"), Got: []byte("/b/bash: /w1/tests/x: /t1/home\n")}},
		shell:   "/b/bash", work: "/w1/tests", tmp: "/t1",
	}
	got := BashResult{
		Outputs: []BashOutput{{Right: "x.right", Want: []byte("right\n"), Got: []byte("/h/hail: /w2/tests/x: /t2/home\n")}},
		shell:   "/h/hail", work: "/w2/tests", tmp: "/t2",
	}
	if v, why := got.Same(ref); v != BashMatches {
		t.Errorf("Same() = %v, %q, want %v", v, why, BashMatches)
	}
	got.Extra = []byte("more\n")
	if v, _ := got.Same(ref); v != BashDiffers {
		t.Errorf("Same() with more output = %v, want %v", v, BashDiffers)
	}
	got.Extra = nil
	got.Outputs = append(got.Outputs, got.Outputs[0])
	if v, _ := got.Same(ref); v != BashDiffers {
		t.Errorf("Same() with another output = %v, want %v", v, BashDiffers)
	}
	if v, _ := got.Same(BashResult{Skipped: "no helper"}); v != BashSkipped {
		t.Errorf("Same() of a skipped reference = %v, want %v", v, BashSkipped)
	}
}

func TestLoadBashTests(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	files := map[string]string{
		"run-all":     "for x in run-*; do sh $x; done\n",
		"run-minimal": "",
		"run-alpha":   "${THIS_SH} ./alpha.tests > ${BASH_TSTOUT} 2>&1\ndiff ${BASH_TSTOUT} alpha.right\n",
		"alpha.tests": "recho a\n${THIS_SH} ./alpha1.sub\n",
		"alpha1.sub":  "zecho b\nread x < /dev/tty\n",
		"run-beta":    "${THIS_SH} ./beta.tests > ${BASH_TSTOUT} 2>&1\n",
		"beta.tests":  "echo printenvx\nprintf '%s\\n' | ${THIS_SH} --norc -i\n",
		"run-gamma~":  "",
	}
	for name, body := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	tests, err := LoadBashTests(dir)
	if err != nil {
		t.Fatal(err)
	}
	want := []BashTest{
		{Name: "alpha", Script: "run-alpha", Helpers: []string{"recho", "zecho"}, Terminal: true},
		{Name: "beta", Script: "run-beta", Terminal: true},
	}
	if !slices.EqualFunc(tests, want, func(a, b BashTest) bool {
		return a.Name == b.Name && a.Script == b.Script && slices.Equal(a.Helpers, b.Helpers) && a.Terminal == b.Terminal
	}) {
		t.Errorf("LoadBashTests() = %+v, want %+v", tests, want)
	}
	if _, err := LoadBashTests(t.TempDir()); err == nil || !strings.Contains(err.Error(), "no script run-*") {
		t.Errorf("LoadBashTests() of an empty folder: %v, want an error", err)
	}
}

func TestDropWarnings(t *testing.T) {
	t.Parallel()
	in := "warning: a\nkeep\n  warning: indented\nwarning: b"
	if got, want := string(dropWarnings([]byte(in))), "keep\n  warning: indented\n"; got != want {
		t.Errorf("dropWarnings(%q) = %q, want %q", in, got, want)
	}
}
