//go:build darwin || dragonfly || freebsd || netbsd || openbsd

package applet

import (
	"fmt"
	"time"

	"golang.org/x/sys/unix"
)

// systemKernel is the part Kernel of macOS and of the BSD systems.
type systemKernel struct{}

// Read reads the whole buffer.
func (systemKernel) Read() ([]byte, error) {
	raw, err := readMessages()
	if err != nil {
		return nil, err
	}
	return linuxMessages(raw), nil
}

// Clear empties the buffer.
func (systemKernel) Clear() error {
	return clearMessages()
}

// Console fails, because these kernels have no level of the console.
func (systemKernel) Console(int) error {
	return fmt.Errorf("console level: %w", unsupported)
}

// BootTime returns the time at which the system started.
func (systemKernel) BootTime() (time.Time, error) {
	return bootTime()
}

// bootTime returns kern.boottime.
func bootTime() (time.Time, error) {
	// NetBSD gives a struct timespec here, and the other systems a struct
	// timeval. Both start with the seconds.
	b, err := unix.SysctlRaw("kern.boottime")
	if err != nil {
		return time.Time{}, fmt.Errorf("kern.boottime: %w", err)
	}
	sec, ok := timeSeconds(b)
	if !ok {
		return time.Time{}, fmt.Errorf("kern.boottime: %d bytes: %w", len(b), unsupported)
	}
	return time.Unix(sec, 0), nil
}
