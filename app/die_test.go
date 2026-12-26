//go:build unix && (!tinygo || linux)

package app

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
// The program waits with builtins, because the sh of macOS can lose a SIGINT
// that comes as a child of it ends.
func TestGroupSignalToJobProgram(t *testing.T) {
	script := `d=$(mktemp -d) || exit
cd "$d" || exit
set -m -T
trap ': in the trap' DEBUG
sh -c 'trap "sleep 0.3; echo handled; exit 3" INT; : > ready; while :; do :; done' > out 2>&1 &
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

// TestSIGPIPEOfWrite checks where the signal SIGPIPE of a write to a pipe
// with no reader goes. It reaches only the process that wrote, as in bash
// 5.3. A trap of the shell at the top runs once, after the error of the
// builtin. A subshell that ignores SIGPIPE does not run the trap of the
// shell at the top, although its write raises the signal in the process of
// hail. modernish traps SIGPIPE so, and its test io:13 died before.
func TestSIGPIPEOfWrite(t *testing.T) {
	script := `trap 'echo trap PIPE >&2' PIPE
exec 3> >(exec true)
wait $!
echo a >&3
echo "a $?"
( trap '' PIPE; while echo x; do :; done; echo "b $?" >&2 ) | true
echo end
`
	stdout, stderr, st := runHail(t, 30*time.Second, "-c", script)
	wantErr := "hail: line 4: echo: write error: Broken pipe\ntrap PIPE\n" +
		"hail: line 6: echo: write error: Broken pipe\nb 0\n"
	if stdout != "a 1\nend\n" || stderr != wantErr || st.Code != 0 {
		t.Errorf("hail = %q, %q, %+v, want \"a 1\\nend\\n\", %q", stdout, stderr, st, wantErr)
	}
}

// TestIntTrapAfterProgram checks that the trap of SIGINT runs as soon as
// SIGINT ends the program that the shell waits for, before the trap ERR and
// set -e, as in bash 5.3, which prints "int 130" and "err" and ends with
// status 130. bats reads the command that SIGINT stopped from its trap
// DEBUG so.
func TestIntTrapAfterProgram(t *testing.T) {
	script := `set -e; trap 'echo int $?' INT; trap 'echo err' ERR; sh -c 'kill -INT $PPID $$; sleep 1'; echo not reached`
	stdout, stderr, st := runHail(t, 30*time.Second, "-c", script)
	if stdout != "int 130\nerr\n" || st.Code != 130 {
		t.Errorf("hail = %q, %q, %+v, want \"int 130\\nerr\\n\" and status 130", stdout, stderr, st)
	}
}
