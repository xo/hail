package term

import (
	"fmt"
	"os"

	"golang.org/x/sys/windows"
)

// Modes are the modes of a console.
type Modes struct{ mode uint32 }

// Get returns the modes of f. It fails when f is not a console.
func Get(f *os.File) (*Modes, error) {
	m := &Modes{}
	err := control(f, func(fd uintptr) error {
		if err := windows.GetConsoleMode(windows.Handle(fd), &m.mode); err != nil {
			return fmt.Errorf("reading the modes: %w", err)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return m, nil
}

// Set sets the modes of f at once.
func (m *Modes) Set(f *os.File) error {
	return control(f, func(fd uintptr) error {
		if err := windows.SetConsoleMode(windows.Handle(fd), m.mode); err != nil {
			return fmt.Errorf("writing the modes: %w", err)
		}
		return nil
	})
}

// SetAfterFlush drops the input that nobody read, and sets the modes of f.
func (m *Modes) SetAfterFlush(f *os.File) error {
	_ = control(f, func(fd uintptr) error { return windows.FlushConsoleInputBuffer(windows.Handle(fd)) }) //nolint:wrapcheck // an output has no input to drop
	return m.Set(f)
}

// ForControlMode returns the modes that tmux -CC gives the console: input
// that arrives at once and is not shown.
func (m *Modes) ForControlMode() *Modes {
	const cooked = windows.ENABLE_LINE_INPUT | windows.ENABLE_ECHO_INPUT | windows.ENABLE_PROCESSED_INPUT
	return &Modes{mode: m.mode&^cooked | windows.ENABLE_VIRTUAL_TERMINAL_INPUT}
}

// InForeground reports whether this process can change the console f.
func InForeground(*os.File) bool { return true }

// IsTerminal reports whether f is a console.
func IsTerminal(f *os.File) bool {
	_, err := Get(f)
	return err == nil
}

// Name returns the name of the console f, or an empty string.
func Name(f *os.File) string {
	if IsTerminal(f) {
		return "CONIN$"
	}
	return ""
}

// Characters returns nil, because a console has no control characters.
func (m *Modes) Characters() []byte { return nil }
