//go:build !wasip2

package applet

import (
	"fmt"

	"golang.org/x/sys/unix"
)

// systemKernel is the part Kernel of the system, through syslog(2).
type systemKernel struct{}

// Read reads the whole buffer.
func (systemKernel) Read() ([]byte, error) {
	n, err := unix.Klogctl(unix.SYSLOG_ACTION_SIZE_BUFFER, nil)
	if err != nil {
		return nil, fmt.Errorf("syslog: %w", err)
	}
	if n < 1 {
		n = 1 << 14
	}
	buf := make([]byte, n)
	n, err = unix.Klogctl(unix.SYSLOG_ACTION_READ_ALL, buf)
	if err != nil {
		return nil, fmt.Errorf("syslog: %w", err)
	}
	return buf[:n], nil
}

// Clear empties the buffer.
func (systemKernel) Clear() error {
	if _, err := unix.Klogctl(unix.SYSLOG_ACTION_CLEAR, nil); err != nil {
		return fmt.Errorf("syslog: %w", err)
	}
	return nil
}

// Console sets the level of the console, or stops or starts its messages.
func (systemKernel) Console(level int) error {
	action := unix.SYSLOG_ACTION_CONSOLE_LEVEL
	switch level {
	case ConsoleOff:
		action, level = unix.SYSLOG_ACTION_CONSOLE_OFF, 0
	case ConsoleOn:
		action, level = unix.SYSLOG_ACTION_CONSOLE_ON, 0
	}
	// The level goes in the argument of the length, which unix.Klogctl
	// takes from a slice.
	if _, _, e := unix.Syscall(unix.SYS_SYSLOG, uintptr(action), 0, uintptr(level)); e != 0 {
		return fmt.Errorf("syslog: %w", e)
	}
	return nil
}
