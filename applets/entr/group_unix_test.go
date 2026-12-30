//go:build unix

package entr

import (
	"os"
	"strings"
	"syscall"
	"testing"
	"time"
)

// TestRealRestart starts a shell with a child of its own again and again, and
// checks that -r ends the child too.
func TestRealRestart(t *testing.T) {
	if _, err := os.Stat("/bin/sh"); err != nil {
		t.Skip("this system has no /bin/sh")
	}
	j := real(t, "f")
	j.start("-n", "-r", "/bin/sh", "-c", "sleep 600 & echo pid $!.; wait")
	j.must(j.out.Wait(".\n", 1, bound))
	// A change just after a start belongs to that start, so the test writes
	// until the next one comes.
	for i := range 2 {
		var err error
		for k := range 100 {
			j.write("f", strings.Repeat("x", k+1))
			if err = j.out.Wait(".\n", i+2, bound/100); err == nil {
				break
			}
		}
		j.must(err)
	}
	j.quit()
	for line := range strings.Lines(j.out.String()) {
		pid := 0
		for _, c := range strings.TrimSuffix(strings.TrimPrefix(line, "pid "), ".\n") {
			pid = pid*10 + int(c-'0')
		}
		if pid < 2 {
			t.Fatalf("the command wrote %q", line)
		}
		gone := false
		for end := time.Now().Add(bound); !gone && time.Now().Before(end); time.Sleep(time.Millisecond) {
			gone = syscall.Kill(pid, 0) != nil
		}
		if !gone {
			t.Errorf("the child %d of the shell still runs", pid)
			_ = syscall.Kill(pid, syscall.SIGKILL)
		}
	}
}
