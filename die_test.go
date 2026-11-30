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
// TestGroupSignalToJobProgram checks that a signal to the process group of
// a job of one program, with set -m, leaves the job to its program, when
// the trap DEBUG runs a builtin in the job first. The program catches the
// signal and ends later, and wait waits for it, as in bash 5.3, which
// prints "wait 3" and "handled". The tests of bats send SIGINT so.
func TestGroupSignalToJobProgram(t *testing.T) {
	script := `d=$(mktemp -d) || exit
cd "$d" || exit
set -m -T
trap ': in the trap' DEBUG
sh -c 'trap "sleep 0.3; echo handled; exit 3" INT; : > ready; while :; do sleep 0.05; done' > out 2>&1 &
pid=$!
n=0
while [ ! -e ready ] && [ $n -lt 200 ]; do sleep 0.05; n=$((n + 1)); done
kill -INT -- -$pid
wait $pid
echo "wait $?"
cat out
cd / && rm -rf "$d"
`
	stdout, stderr, st := runHail(t, 30*time.Second, "-c", script)
	if stdout != "wait 3\nhandled\n" || st.Code != 0 {
		t.Errorf("hail = %q, %q, %+v, want \"wait 3\\nhandled\\n\"", stdout, stderr, st)
	}
}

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
