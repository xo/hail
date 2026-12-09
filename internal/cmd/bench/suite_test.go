//go:build unix

package main

import (
	"strings"
	"testing"
)

func TestFirstDiff(t *testing.T) {
	tests := []struct {
		a, b, want string
	}{
		{"x\ny\n", "x\ny\n", ""},
		{"x\ny\n", "x\nz\n", `line 2: bash "y\n", got "z\n"`},
		{"x\n", "x\ny\n", `line 2: bash end, got "y\n"`},
		{"x\ny", "x\ny\n", `line 2: bash "y", got "y\n"`},
	}
	for _, tt := range tests {
		if got := firstDiff([]byte(tt.a), []byte(tt.b)); got != tt.want {
			t.Errorf("firstDiff(%q, %q) = %q, want %q", tt.a, tt.b, got, tt.want)
		}
	}
}

func TestCompareAnswers(t *testing.T) {
	want := answer{stdout: []byte("a\n"), stderr: []byte("e\n")}
	if got := compareAnswers(want, want); got != "" {
		t.Errorf("compareAnswers of equal answers = %q", got)
	}
	got := compareAnswers(want, answer{stdout: []byte("a\n"), stderr: []byte("f\n"), status: 1})
	if !strings.HasPrefix(got, "exit status 1, bash 0; stderr line 1") {
		t.Errorf("compareAnswers = %q", got)
	}
}

func TestCapWriter(t *testing.T) {
	w := &capWriter{max: 5}
	for _, s := range []string{"abc", "defg", "hij"} {
		if n, err := w.Write([]byte(s)); n != len(s) || err != nil {
			t.Fatalf("Write(%q) = %d, %v", s, n, err)
		}
	}
	if got := w.buf.String(); got != "abcde" {
		t.Errorf("kept %q, want %q", got, "abcde")
	}
}

// TestSuiteScripts checks that each script of the suite starts with a
// comment that says what it does, and that it holds no tab after a space
// at the start of a line, as the scripts indent with tabs.
func TestSuiteScripts(t *testing.T) {
	entries, err := suite.ReadDir("testdata/suite")
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) < 15 {
		t.Errorf("the suite holds %d scripts, want at least 15", len(entries))
	}
	for _, e := range entries {
		data, err := suite.ReadFile("testdata/suite/" + e.Name())
		if err != nil {
			t.Fatal(err)
		}
		if !strings.HasPrefix(string(data), "# ") {
			t.Errorf("%s does not start with a comment", e.Name())
		}
		for i, line := range strings.Split(string(data), "\n") {
			if strings.HasPrefix(line, " \t") {
				t.Errorf("%s:%d: a space before a tab", e.Name(), i+1)
			}
		}
	}
}
