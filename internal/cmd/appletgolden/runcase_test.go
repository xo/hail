// The test starts the program true through os/exec, which works under Go on
// a system of the Unix family only.

//go:build unix && !tinygo

package main

import (
	"os/exec"
	"testing"

	"github.com/xo/hail/applet/applettest"
)

// TestSpecialBits records a case whose tree holds the set-user-ID,
// set-group-ID and sticky bits, and checks that the answer keeps them.
func TestSpecialBits(t *testing.T) {
	if _, err := exec.LookPath("true"); err != nil {
		t.Skip(err)
	}
	c := &applettest.Case{
		Name: "special bits",
		Args: []string{"true"},
		Files: []applettest.File{
			{Path: "su", Mode: "4755"},
			{Path: "sg", Mode: "2755"},
			{Path: "st", Dir: true, Mode: "1777"},
			{Path: "plain", Mode: "640"},
		},
	}
	a, err := runCase(c)
	if err != nil {
		t.Fatal(err)
	}
	modes := make(map[string]string)
	for _, f := range a.Files {
		modes[f.Path] = f.Mode
	}
	for _, f := range c.Files {
		if modes[f.Path] != f.Mode {
			t.Errorf("%s: mode %q, want %q", f.Path, modes[f.Path], f.Mode)
		}
	}
}
