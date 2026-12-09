//go:build unix

package main

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"syscall"
	"time"
)

// waitDelay is how long wait reads the output of a run after the helper
// ends.
const waitDelay = 2 * time.Second

// helperPath is the path of the helper that starts each shell. buildHelper
// sets it.
var helperPath string

// buildHelper builds internal/cmd/bench/helper into the folder dir with
// the go command, and sets helperPath. bench runs from the root of the
// repository, as compat does.
func buildHelper(dir string) error {
	path := filepath.Join(dir, "helper")
	out, err := exec.Command("go", "build", "-o", path, "./internal/cmd/bench/helper").CombinedOutput()
	if err != nil {
		return fmt.Errorf("building the helper: %w\n%s", err, out)
	}
	helperPath = path
	return nil
}

// wait runs cmd through the helper, waits for it for at most timeout, and
// returns its usage and its answer. stdout is the buffer of the standard
// output of cmd, or nil when the output goes to a file. The helper leads a process group of
// its own, which holds the shell and what it starts. After the time limit,
// wait kills that group. The helper reports the wall time of the shell
// alone, and a peak of memory that holds less of the memory of its parent
// than a shell that bench started would (internal/cmd/bench/helper).
func wait(cmd *exec.Cmd, timeout time.Duration, stdout *bytes.Buffer) (usage, answer) {
	h := exec.Command(helperPath, append([]string{cmd.Path, cmd.Args[0]}, cmd.Args[1:]...)...)
	h.Dir, h.Env, h.Stdin, h.Stdout, h.Stderr = cmd.Dir, cmd.Env, cmd.Stdin, cmd.Stdout, cmd.Stderr
	h.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	// A process that the shell started in a group of its own, such as a
	// coprocess of brush, can outlive the group of the helper and hold the
	// output open. Wait then gives up on the output after waitDelay.
	h.WaitDelay = waitDelay
	r, w, err := os.Pipe()
	if err != nil {
		return usage{}, answer{err: fmt.Errorf("making a pipe: %w", err)}
	}
	defer r.Close()
	h.ExtraFiles = []*os.File{w}
	err = h.Start()
	w.Close()
	if err != nil {
		return usage{}, answer{err: fmt.Errorf("starting %s: %w", cmd.Path, err)}
	}
	pid := h.Process.Pid
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	var timedOut atomic.Bool
	if exited := waitExited(pid); exited != nil {
		select {
		case <-exited:
		case <-timer.C:
			// The helper has not been reaped, so its group is still the one
			// that wait made.
			timedOut.Store(true)
			killGroup(pid)
		}
	} else {
		done := make(chan struct{})
		go func() {
			select {
			case <-timer.C:
				timedOut.Store(true)
				_ = h.Process.Kill()
			case <-done:
			}
		}()
		defer close(done)
	}
	err = h.Wait()
	if errors.Is(err, exec.ErrWaitDelay) {
		err = nil
	}
	report, _ := io.ReadAll(r)
	var a answer
	if stdout != nil {
		a.stdout = stdout.Bytes()
	}
	var u usage
	var status, wall, user, sys, rss, floor int64
	switch {
	case timedOut.Load():
		a.err = fmt.Errorf("no answer in %v", timeout)
	case err != nil:
		a.err = fmt.Errorf("running %s: %w", cmd.Path, err)
	default:
		if _, err := fmt.Sscan(string(report), &status, &wall, &user, &sys, &rss, &floor); err != nil {
			a.err = fmt.Errorf("running %s: %s", cmd.Path, strings.TrimSpace(string(report)))
			break
		}
		a.status = int(status)
		u = usage{wall: time.Duration(wall), user: time.Duration(user), sys: time.Duration(sys), rss: rss, floor: floor}
	}
	return u, a
}
