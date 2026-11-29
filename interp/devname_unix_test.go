//go:build unix

package interp

import (
	"io"
	"os"
	"testing"
)

// TestDevName expects devName to find a device by its number in /dev, as
// ttyname(3) finds a terminal on a system without /proc. /dev/null stands
// in for a terminal, which the test does not have.
func TestDevName(t *testing.T) {
	f, err := os.Open(os.DevNull)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	sh := New(Config{Name: "bash", Stdout: io.Discard, Stderr: io.Discard, Dir: "/", Path: "/bin/hail"})
	defer sh.close()
	if got := sh.devName(f, "/nonexistent", "/dev"); got != "/dev/null" {
		t.Errorf("devName of %s = %q, want /dev/null", os.DevNull, got)
	}
}
