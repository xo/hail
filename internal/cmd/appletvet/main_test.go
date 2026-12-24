package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/tools/go/analysis/analysistest"
)

// TestAnalyzer runs the analyzer of hail on the packages of testdata. A
// comment "// want" in a file of testdata holds each message that the
// analyzer must give on its line.
func TestAnalyzer(t *testing.T) {
	linuxPackages(t)
	analysistest.Run(t, analysistest.TestData(), Analyzer,
		"github.com/xo/hail/applets/bad",
		"github.com/xo/hail/applets/good",
		"example.com/outside",
	)
}

// TestExceptions checks that an exception allows a use only in the files
// and for the rules that it names, and that a skipped package is not
// checked.
func TestExceptions(t *testing.T) {
	linuxPackages(t)
	p := &policy{
		scope: []string{"github.com/xo/hail/applets/..."},
		skip: map[string]string{
			"github.com/xo/hail/applets/skipped": "a test",
		},
		exceptions: []exception{{
			pkg:    "github.com/xo/hail/applets/except",
			files:  []string{"allowed.go"},
			rules:  []string{"exit", "go"},
			reason: "a test",
		}},
	}
	analysistest.Run(t, analysistest.TestData(), newAnalyzer(p),
		"github.com/xo/hail/applets/except",
		"github.com/xo/hail/applets/skipped",
	)
}

// linuxPackages makes analysistest load the packages of testdata as they
// build on Linux, where the applets that the tool checks run. The files of
// testdata call functions of syscall that Windows lacks, such as Umask.
func linuxPackages(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("analysistest loads the packages with the go command")
	}
	t.Setenv("GOOS", "linux")
}

// TestScope checks the patterns of the scope.
func TestScope(t *testing.T) {
	for _, test := range []struct {
		path string
		exp  bool
	}{
		{"github.com/xo/hail/applet", true},
		{"github.com/xo/hail/applet/signame", true},
		{"github.com/xo/hail/applets/cat", true},
		{"github.com/xo/hail/applets/internal/num", true},
		{"github.com/xo/hail/applets/cmd/cat", true},
		{"github.com/xo/hail/applettest", false},
		{"github.com/xo/hail/applet/applettest", false},
		{"github.com/xo/hail/interp", false},
		{"github.com/xo/hail", false},
	} {
		if got := hail.inScope(test.path); got != test.exp {
			t.Errorf("inScope(%q) = %t, expected %t", test.path, got, test.exp)
		}
	}
}

// TestPolicy checks that each table names known rules, and that each
// exception of hail has a reason and names files that exist.
func TestPolicy(t *testing.T) {
	known := func(where, rule string) {
		t.Helper()
		if _, ok := rules[rule]; !ok {
			t.Errorf("%s names the unknown rule %q", where, rule)
		}
	}
	for path, m := range members {
		for name, rule := range m.deny {
			known(path+"."+name, rule)
		}
		if m.other != "" {
			known(path, m.other)
		}
	}
	for path, rule := range denyImports {
		known(path, rule)
	}
	for name, rule := range methods {
		known(name, rule)
	}
	for name, rule := range builtins {
		known(name, rule)
	}
	for path, reason := range hail.skip {
		if reason == "" || !hail.matches(path) {
			t.Errorf("the skip of %s has no reason, or is not in the scope", path)
		}
	}
	root := filepath.Join("..", "..", "..")
	for _, e := range hail.exceptions {
		if strings.TrimSpace(e.reason) == "" {
			t.Errorf("an exception of %s has no reason", e.pkg)
		}
		if len(e.files) == 0 {
			t.Errorf("an exception of %s names no files", e.pkg)
		}
		for _, rule := range e.rules {
			known("an exception of "+e.pkg, rule)
		}
		dir, ok := strings.CutPrefix(e.pkg, "github.com/xo/hail/")
		if !ok || !hail.inScope(e.pkg) {
			t.Errorf("the exception of %s is not in the scope", e.pkg)
			continue
		}
		for _, name := range e.files {
			if _, err := os.Stat(filepath.Join(root, dir, name)); err != nil {
				t.Errorf("an exception names a file that does not exist: %v", err)
			}
		}
	}
}
