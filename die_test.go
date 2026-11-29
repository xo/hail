//go:build unix && (!tinygo || linux)

package main

import (
	"syscall"
	"testing"
	"time"
)

// TestDieOfSignal expects hail to run its EXIT trap and then end by a
// signal that it does not trap, as bash does. On macOS, FreeBSD and NetBSD the
// runtime of Go keeps a handler that ignores SIGUSR1, so hail gives the
// signal its default action with sigaction before it sends it again.
func TestDieOfSignal(t *testing.T) {
	for _, sig := range []string{"USR1", "TERM", "HUP"} {
		t.Run(sig, func(t *testing.T) {
			stdout, stderr, st := runHail(t, 10*time.Second, "-c", "trap 'echo exit-trap' EXIT; kill -"+sig+" $$; echo after")
			want := map[string]syscall.Signal{"USR1": syscall.SIGUSR1, "TERM": syscall.SIGTERM, "HUP": syscall.SIGHUP}[sig]
			if stdout != "exit-trap\n" || st.Signal != want {
				t.Errorf("hail = %q, %q, %+v, want \"exit-trap\\n\" and the signal %v", stdout, stderr, st, want)
			}
		})
	}
}
