package interp

import (
	"fmt"
	"os"
	"strings"
	"testing"
	"time"
)

// runCapped runs script as run does, and stops the test binary when the
// script runs longer than limit. A script that ran away would go on
// growing in a goroutine after the test failed, so the binary exits.
func runCapped(t *testing.T, script string, limit time.Duration) result {
	t.Helper()
	dir := t.TempDir()
	done := make(chan result, 1)
	go func() { done <- run(t, dir, script, "") }()
	select {
	case r := <-done:
		return r
	case <-time.After(limit):
		fmt.Fprintf(os.Stderr, "%s: the script ran for more than %v, and can run away: %s\n", t.Name(), limit, script)
		os.Exit(2)
		return result{}
	}
}

// TestRunaways runs each kind of subshell in a recursion that bash ends
// only when the system refuses to start more processes. hail must refuse
// at its limits of subshells, and end soon.
func TestRunaways(t *testing.T) {
	const fork = "fork: Resource temporarily unavailable"
	tests := []struct {
		name, script string
	}{
		{"command substitution", `f() { echo $(f); }; f`},
		{"backquotes", "f() { x=`f`; }; f"},
		{"subshell", `f() { (f); }; f`},
		{"pipeline", `f() { f | :; }; f`},
		{"job", `f() { f & wait; }; f`},
		{"process substitution", `f() { cat <(f); }; f`},
		{"coprocess", `f() { coproc f; wait; }; f`},
		{"script file", "echo ./s >s; chmod +x s; ./s"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := runCapped(t, tt.script, 60*time.Second)
			if !strings.Contains(got.stderr, fork) {
				t.Errorf("stderr = %.200q, want it to hold %q", got.stderr, fork)
			}
		})
	}
}

// TestTrapRecursion runs traps whose action starts subshells that could run
// the same trap again, without end.
func TestTrapRecursion(t *testing.T) {
	tests := []scriptTest{
		{name: "DEBUG with a command substitution", script: `set -T; trap 'x=$(echo y)' DEBUG; echo hi`, stdout: "hi\n"},
		{name: "DEBUG with a pipeline", script: `set -T; trap 'echo d | cat >/dev/null' DEBUG; echo hi`, stdout: "hi\n"},
		{name: "DEBUG with a process substitution", script: `set -T; trap 'cat <(:)' DEBUG; echo hi`, stdout: "hi\n"},
		{name: "DEBUG with a job", script: `set -T; trap ': & wait' DEBUG; echo hi`, stdout: "hi\n"},
		{name: "ERR with a failing substitution", script: `set -E; trap 'x=$(false)' ERR; false; echo $?`, stdout: "1\n"},
		{name: "RETURN with a function", script: `set -T; f() { :; }; trap 'x=$(f)' RETURN; f; echo hi`, stdout: "hi\n"},
		{name: "EXIT in a substitution", script: `trap 'echo $(exit 3) $?' EXIT; echo hi`, stdout: "hi\n3\n"},
		{name: "signal to itself", script: `n=0; trap 'n=$((n+1)); ((n<5)) && x=$(kill -USR1 $$)' USR1; kill -USR1 $$; echo $n`, stdout: "5\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := runCapped(t, tt.script, 30*time.Second)
			if got.stdout != tt.stdout || got.status != tt.status {
				t.Errorf("got stdout %q and status %d, want %q and %d (stderr %.200q)", got.stdout, got.status, tt.stdout, tt.status, got.stderr)
			}
		})
	}
}

// TestJobThatNeverEnds checks that a job that never ends does not keep the
// shell from ending, and that kill ends it.
func TestJobThatNeverEnds(t *testing.T) {
	got := runCapped(t, `while :; do :; done & p=$!; echo started; kill $p; wait $p; echo $?`, 30*time.Second)
	if got.stdout != "started\n143\n" {
		t.Errorf("stdout = %q", got.stdout)
	}
}
