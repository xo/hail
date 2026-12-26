package pty

import (
	"fmt"
	"os"

	"golang.org/x/sys/windows"
)

const wantSystem = "console"

// The code of a program that Ctrl-C ended is STATUS_CONTROL_C_EXIT. Go ends
// with 2 when its own handler runs.
var (
	statusCtrlC  = []Status{{Code: 0xC000013A}, {Code: 2}}
	statusClosed = []Status{{Code: 0xC000013A}, {Code: 2}}
)

func childSize() (cols, rows int, err error) {
	var i windows.ConsoleScreenBufferInfo
	if err := windows.GetConsoleScreenBufferInfo(windows.Handle(os.Stdout.Fd()), &i); err != nil {
		return 0, 0, fmt.Errorf("reading the size: %w", err)
	}
	return int(i.Window.Right-i.Window.Left) + 1, int(i.Window.Bottom-i.Window.Top) + 1, nil
}

func childSystem() string { return "console" }

// childStop does nothing, because a process of Windows cannot stop.
func childStop() error { return nil }
