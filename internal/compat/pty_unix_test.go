//go:build (linux || freebsd || netbsd) && !tinygo

package compat

// The tests in this file start bash or sleep. Run them inside limits, as
// AGENTS.md says: contrib/contain.sh go test ./internal/compat.

import (
	"bytes"
	"os/exec"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// TestPtyProtocol runs cases on a pseudo-terminal: one that types a line and
// waits for its output and for the prompt, and one whose wait fails.
func TestPtyProtocol(t *testing.T) {
	t.Parallel()
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("no bash on the path")
	}
	t.Run("expect", func(t *testing.T) {
		t.Parallel()
		c := &Case{
			Name: "expect",
			Pty:  true,
			// The output is computed, so that the echo of the typed line
			// does not hold it.
			Stdin: ptr("#expect-prompt\necho \"hi$((1 + 1))\"; touch ran.txt\n#send:Enter\n#expect:hi2\n#expect-prompt\nexit 3\n#send:Enter\n"),
		}
		got, err := Shell{Path: bash}.Run(&CaseSet{}, c, t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		if got.ExitCode != 3 || len(got.Stderr) != 0 {
			t.Errorf("the case ended with %d and %q, want 3 and no errors", got.ExitCode, got.Stderr)
		}
		if !bytes.Contains(got.Stdout, []byte("\nhi2\n")) || bytes.ContainsAny(got.Stdout, "\r\x1b") {
			t.Errorf("the output is %q, want hi2 on a line, and no carriage return or escape", got.Stdout)
		}
		if len(got.Files) != 1 || string(got.Files[0].Path) != "ran.txt" {
			t.Errorf("the case left %v, want ran.txt", got.Files)
		}
	})
	t.Run("timeout", func(t *testing.T) {
		t.Parallel()
		c := &Case{
			Name:             "timeout",
			Pty:              true,
			TimeoutInSeconds: 1,
			Stdin:            ptr("#expect-prompt\n#expect:never-there\n"),
		}
		start := time.Now()
		got, err := Shell{Path: bash}.Run(&CaseSet{}, c, t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		want := "failed to expect 'never-there': Reached a timeout for expect type of command"
		if got.ExitCode != 1 || string(got.Stderr) != want {
			t.Errorf("the case ended with %d and %q, want 1 and %q", got.ExitCode, got.Stderr, want)
		}
		if d := time.Since(start); d > 5*time.Second {
			t.Errorf("the case took %v, want about a second", d)
		}
	})
}

// TestOpenPty checks that the pseudo-terminal of a case has the size that
// ptyprocess gives it, and carries text from the leader side to the
// follower side.
func TestOpenPty(t *testing.T) {
	t.Parallel()
	leader, follower, err := openPty()
	if err != nil {
		t.Fatal(err)
	}
	defer follower.Close()
	term := &ptyTerm{fd: leader, timeout: 5 * time.Second}
	defer unix.Close(leader)
	stty := exec.Command("stty", "size")
	stty.Stdin, stty.Stdout = follower, follower
	if err := stty.Run(); err != nil {
		t.Fatal(err)
	}
	if err := term.expect("24 80"); err != nil {
		t.Errorf("stty size: %v, after %q", err, term.log)
	}
}

// TestWaitExited checks that the channel of waitExited closes when the
// process ends, and that the process can still be reaped after it.
func TestWaitExited(t *testing.T) {
	t.Parallel()
	cmd := exec.Command("sleep", "0.2")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	exited := waitExited(cmd.Process.Pid)
	if exited == nil {
		t.Fatal("waitExited gave no channel")
	}
	select {
	case <-exited:
	case <-time.After(5 * time.Second):
		t.Fatal("the channel did not close within 5 seconds of a sleep of 0.2 seconds")
	}
	if err := cmd.Wait(); err != nil {
		t.Errorf("reaping the sleep: %v", err)
	}
}

// ptr returns a pointer to s.
func ptr(s string) *string {
	return &s
}
