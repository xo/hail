//go:build unix && !wasip2

package applet

import (
	"os/exec"
	"strings"
	"testing"
)

// TestSystemUname compares uname with the program uname of the host.
func TestSystemUname(t *testing.T) {
	u, err := uname()
	if err != nil {
		t.Fatal(err)
	}
	for flag, got := range map[string]string{
		"-s": u.Sysname, "-n": u.Nodename, "-r": u.Release, "-v": u.Version, "-m": u.Machine,
	} {
		out, err := exec.Command("uname", flag).Output()
		if err != nil {
			t.Skip(err)
		}
		// The version of some systems ends with spaces or a line.
		if want := strings.Join(strings.Fields(string(out)), " "); strings.Join(strings.Fields(got), " ") != want {
			t.Errorf("uname %s = %q, want %q", flag, got, want)
		}
	}
}
