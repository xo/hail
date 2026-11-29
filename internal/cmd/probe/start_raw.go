//go:build tinygo && linux

package main

import (
	"fmt"
	"os"
)

// startForeground starts childScript through spawn, because os/exec under
// TinyGo 0.44.0 refuses the SysProcAttr that puts a child in the
// foreground. It returns the process ID of the child, and a function that
// waits for it.
func startForeground(fd int, tty *os.File) (int, func() error, error) {
	pid, err := spawn("/bin/sh", []string{"sh", "-c", childScript}, os.Environ(), spawnAttr{
		fds:   []int{int(os.Stdin.Fd()), int(tty.Fd()), int(os.Stderr.Fd())},
		group: true,
		tty:   fd,
	})
	if err != nil {
		return 0, nil, fmt.Errorf("starting the child: %w", err)
	}
	wait := func() error {
		ws, err := wait4(pid)
		switch {
		case err != nil:
			return err
		case ws.ExitStatus() != 0:
			return fmt.Errorf("the child ended with status %d", ws.ExitStatus())
		}
		return nil
	}
	return pid, wait, nil
}

// runTrue runs true through spawn, so that SIGCHLD arrives.
func runTrue() error {
	pid, err := spawn("/bin/true", []string{"true"}, os.Environ(), spawnAttr{fds: []int{0, 1, 2}, tty: -1})
	if err != nil {
		return fmt.Errorf("running true: %w", err)
	}
	if _, err := wait4(pid); err != nil {
		return fmt.Errorf("waiting for true: %w", err)
	}
	return nil
}
