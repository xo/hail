//go:build !no_applets && !no_applet_tmux && !no_applet_less && !tinygo

package app

import (
	"os"
	"strings"
	"testing"
)

// TestManualPager checks that hail --manual=tmux shows the manual in less on a
// terminal: it scrolls, searches and quits.
func TestManualPager(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Skipf("finding the test binary: %v", err)
	}
	rec, err := record(self, t.TempDir(), session{
		args: []string{"--manual=tmux"}, env: []string{realApplets + "=1"}, ready: "TMUX IN HAIL",
		steps: []step{
			{send: "/^DIFFERENCES IN HAIL" + keyEnter, expect: "The hail project wrote"},
			{send: "g", expect: "terminal multiplexer"},
			{send: "q", expect: ended},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if rec.status.Code != 0 {
		t.Errorf("the status is %d, want 0", rec.status.Code)
	}
	if !strings.Contains(string(rec.raw), "\x1b[1mNAME") {
		t.Error("the headings are not bold")
	}
	for i, want := range []string{"TMUX(1) ", "DIFFERENCES IN HAIL\n", "TMUX(1) "} {
		if got := rec.frames[i].screen; !strings.HasPrefix(got, want) {
			t.Errorf("screen %d is\n%s\nwant %q first", i, got, want)
		}
	}
}
