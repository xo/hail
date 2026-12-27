//go:build unix && !tinygo

package sigdie

import (
	"os/signal"
	"syscall"
	"testing"
)

// TestIgnored asks for each number that a system can have, also for those that
// the runtime of Go does not know there.
func TestIgnored(t *testing.T) {
	if Ignored(syscall.SIGUSR2) {
		t.Error("SIGUSR2 is ignored before signal.Ignore")
	}
	signal.Ignore(syscall.SIGUSR2)
	defer signal.Reset(syscall.SIGUSR2)
	for sig := syscall.Signal(-1); sig <= 256; sig++ {
		if got := Ignored(sig); got && sig != syscall.SIGUSR2 && sig != syscall.SIGHUP && sig != syscall.SIGINT {
			t.Errorf("Ignored(%d) is true", sig)
		}
	}
	if !Ignored(syscall.SIGUSR2) {
		t.Error("SIGUSR2 is not ignored after signal.Ignore")
	}
}
