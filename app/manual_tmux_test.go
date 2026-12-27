//go:build unix && (!no_applets || applet_tmux) && !no_applet_tmux && !tinygo

package app

import (
	"os"
	"strings"
	"testing"
	"time"

	"github.com/xo/hail/guests/tmux/manual"
)

// TestManual checks that hail --manual=tmux writes the manual as plain text when
// the standard output is not a terminal.
func TestManual(t *testing.T) {
	styled, err := manual.Text()
	if err != nil {
		t.Fatal(err)
	}
	want := styled
	for _, seq := range []string{"\x1b[0m", "\x1b[1m", "\x1b[4m", "\x1b[22m", "\x1b[24m"} {
		want = strings.ReplaceAll(want, seq, "")
	}
	self, err := os.Executable()
	if err != nil {
		t.Skipf("finding the test binary: %v", err)
	}
	env := append(os.Environ(), asHail+"=1", realApplets+"=1")
	stdout, stderr, st := runProgram(t, 30*time.Second, self, env, "hail", "--manual=tmux")
	if stdout != want || strings.Contains(stdout, "\x1b") || stderr != "" || st.Code != 0 {
		t.Errorf("hail --manual=tmux wrote %d bytes, %q, %d, want %d bytes", len(stdout), stderr, st.Code, len(want))
	}
}
