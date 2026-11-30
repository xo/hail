package compat

import (
	"slices"
	"testing"
)

func TestLoadSmooshTests(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{
		"tests/shell/semantics.b.test": "echo b\n",
		"tests/shell/semantics.b.out":  "b\n",
		"tests/shell/builtin.a.test":   "exit 3\n",
		"tests/shell/builtin.a.ec":     "3\n",
		"tests/shell/builtin.a.err":    "",
	})
	tests, err := LoadSmooshTests(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(tests) != 2 {
		t.Fatalf("LoadSmooshTests gave %d tests, want 2", len(tests))
	}
	a, b := tests[0], tests[1]
	if a.Name != "builtin.a" || a.Code != 3 || a.Stdout != nil || a.Stderr == nil || len(a.Stderr) != 0 {
		t.Errorf("the test builtin.a is %+v", a)
	}
	if b.Name != "semantics.b" || b.Code != 0 || string(b.Stdout) != "b\n" || b.Stderr != nil {
		t.Errorf("the test semantics.b is %+v", b)
	}
}

func TestSmooshJudge(t *testing.T) {
	t.Parallel()
	test := SmooshTest{Name: "builtin.a", Code: 2, Stdout: []byte("x\n")}
	tests := []struct {
		name    string
		got     GoldenCase
		verdict SuiteVerdict
	}{
		{"passes", GoldenCase{ExitCode: 2, Stdout: []byte("x\n"), Stderr: []byte("ignored\n")}, SuitePassed},
		{"wrong status", GoldenCase{ExitCode: 0, Stdout: []byte("x\n")}, SuiteFailed},
		{"wrong output", GoldenCase{ExitCode: 2, Stdout: []byte("y\n")}, SuiteFailed},
		{"out of time", GoldenCase{ExitCode: 2, Stdout: []byte("x\n"), TimedOut: true}, SuiteFailed},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			c := test.judge(tt.got)
			if c.Verdict != tt.verdict {
				t.Errorf("verdict %v, want %v (%s)", c.Verdict, tt.verdict, c.Why)
			}
			if c.File != "builtin" || c.Name != "builtin.a" {
				t.Errorf("the case is %s: %s", c.File, c.Name)
			}
			var parts []string
			for _, p := range c.Parts {
				parts = append(parts, p.Name)
			}
			if want := []string{"status", "stdout"}; !slices.Equal(parts, want) {
				t.Errorf("parts %q, want %q", parts, want)
			}
		})
	}
}
