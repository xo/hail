//go:build unix

package pty

import (
	"fmt"
	"os"

	"golang.org/x/sys/unix"
)

const wantSystem = "terminal true leader true erase 8"

var (
	statusCtrlC  = []Status{{Signal: int(unix.SIGINT)}}
	statusClosed = []Status{{Signal: int(unix.SIGHUP)}}
)

func childSize() (cols, rows int, err error) {
	ws, err := unix.IoctlGetWinsize(0, unix.TIOCGWINSZ)
	if err != nil {
		return 0, 0, fmt.Errorf("reading the size: %w", err)
	}
	return int(ws.Col), int(ws.Row), nil
}

// childStop stops this process, as a shell does for the command suspend.
func childStop() error { return unix.Kill(os.Getpid(), unix.SIGSTOP) } //nolint:wrapcheck // the test prints it

// childSystem says whether the child has a controlling terminal and leads a
// session, and what its erase character is.
func childSystem() string {
	f, err := os.Open("/dev/tty")
	if err == nil {
		_ = f.Close()
	}
	sid, _ := unix.Getsid(0)
	erase := -1
	if m, err := unix.IoctlGetTermios(0, getTermios); err == nil {
		erase = int(m.Cc[unix.VERASE])
	}
	return fmt.Sprintf("terminal %v leader %v erase %d", err == nil, sid == os.Getpid(), erase)
}
