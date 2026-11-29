//go:build linux && !tinygo

package compat

// The tests in this file start bash or sh. Run them inside limits, as
// AGENTS.md says: contrib/contain.sh go test ./internal/compat.
//
// The harness and the recorder run under Go. Under TinyGo, os/exec cannot
// start a child (W2), so these tests do not build there.

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// leftoverArg is the argument of the sleep that a test leaves behind, so
// that the test knows the process by its command line.
const leftoverArg = "4242"

// TestRunKillsLeftovers runs cases that leave a sleep running after the
// shell ends: one in the process group of the shell, and one, under job
// control on a pseudo-terminal, in a process group of its own. Run must kill
// both before it returns.
func TestRunKillsLeftovers(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name  string
		shell string
		c     Case
	}{
		{
			name:  "pipes",
			shell: "sh",
			c: Case{
				RemovedDefaultArgs: DefaultArgs,
				Stdin: ptr(`sleep ` + leftoverArg + ` </dev/null >/dev/null 2>&1 &
echo $! > "$PIDFILE"
`),
			},
		},
		{
			name:  "pty",
			shell: "bash",
			c: Case{
				Pty: true,
				Stdin: ptr(`#expect-prompt
sleep ` + leftoverArg + ` </dev/null >/dev/null 2>&1 & echo $! > "$PIDFILE"
#send:Enter
#expect-prompt
#send:Ctrl+D
`),
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			path, err := exec.LookPath(tt.shell)
			if err != nil {
				t.Skipf("no %s on the path", tt.shell)
			}
			pidFile := filepath.Join(t.TempDir(), "pid")
			c := tt.c
			c.Name = tt.name
			c.Env = map[string]string{"PIDFILE": pidFile}
			got, err := Shell{Path: path}.Run(&CaseSet{}, &c, t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			if got.ExitCode != 0 || len(got.Stderr) != 0 {
				t.Fatalf("the case ended with %d and %q", got.ExitCode, got.Stderr)
			}
			data, err := os.ReadFile(pidFile)
			if err != nil {
				t.Fatalf("the case wrote no process ID: %v", err)
			}
			pid, err := strconv.Atoi(strings.TrimSpace(string(data)))
			if err != nil {
				t.Fatal(err)
			}
			// The kill is sent before Run returns, and the process ends a
			// moment later.
			stop := time.Now().Add(5 * time.Second)
			for isAlive(pid) {
				if time.Now().After(stop) {
					// The test started it, so the test ends it, if the
					// process ID still names that sleep.
					if isLeftover(pid) {
						_ = unix.Kill(pid, unix.SIGKILL)
					}
					t.Fatalf("process %d outlived its case", pid)
				}
				time.Sleep(10 * time.Millisecond)
			}
		})
	}
}

// isAlive reports whether pid is a process that has not ended. The process
// that a case starts in the background can still be a copy of the shell,
// before it runs sleep, so the test does not look at its command line.
func isAlive(pid int) bool {
	state, _, ok := procStat(pid)
	return ok && state != 'Z' && state != 'X'
}

// isLeftover reports whether pid is a live process that runs the sleep of
// TestRunKillsLeftovers.
func isLeftover(pid int) bool {
	cmdline, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/cmdline")
	return isAlive(pid) && err == nil && bytes.Equal(cmdline, []byte("sleep\x00"+leftoverArg+"\x00"))
}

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

// ptr returns a pointer to s.
func ptr(s string) *string {
	return &s
}
