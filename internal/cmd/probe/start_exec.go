//go:build unix && !(tinygo && linux)

package main

import (
	"fmt"
	"os"
	"os/exec"
	"syscall"
)

// startForeground starts childScript through os/exec, in a process group of
// its own that has the terminal on fd as its foreground. It returns the
// process ID of the child, and a function that waits for it.
func startForeground(fd int, tty *os.File) (int, func() error, error) {
	cmd := exec.Command("sh", "-c", childScript)
	cmd.Stdin = os.Stdin
	cmd.Stdout = tty
	cmd.Stderr = os.Stderr
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true, Foreground: true, Ctty: fd}
	if err := cmd.Start(); err != nil {
		return 0, nil, fmt.Errorf("starting the child: %w", err)
	}
	return cmd.Process.Pid, cmd.Wait, nil
}

// runTrue runs true through os/exec, so that SIGCHLD arrives.
func runTrue() error {
	if err := exec.Command("true").Run(); err != nil {
		return fmt.Errorf("running true: %w", err)
	}
	return nil
}
