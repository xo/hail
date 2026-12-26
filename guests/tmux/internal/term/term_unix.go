//go:build unix && !wasip2

package term

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"syscall"

	"golang.org/x/sys/unix"
)

// Modes are the modes of a terminal.
type Modes struct{ termios unix.Termios }

// Get returns the modes of f. It fails when f is not a terminal.
func Get(f *os.File) (*Modes, error) {
	m := &Modes{}
	err := control(f, func(fd uintptr) error {
		t, err := unix.IoctlGetTermios(int(fd), getTermios)
		if err != nil {
			return fmt.Errorf("reading the modes: %w", err)
		}
		m.termios = *t
		return nil
	})
	if err != nil {
		return nil, err
	}
	return m, nil
}

// Characters returns the control characters, for pty.Command.
func (m *Modes) Characters() []byte { return slices.Clone(m.termios.Cc[:]) }

// Set sets the modes of f at once.
func (m *Modes) Set(f *os.File) error { return m.set(f, setTermios) }

// SetAfterFlush sets the modes of f after it wrote its output, and drops the
// input that nobody read.
func (m *Modes) SetAfterFlush(f *os.File) error { return m.set(f, setTermiosFlush) }

func (m *Modes) set(f *os.File, request uint) error {
	return control(f, func(fd uintptr) error {
		if err := unix.IoctlSetTermios(int(fd), request, &m.termios); err != nil {
			return fmt.Errorf("writing the modes: %w", err)
		}
		return nil
	})
}

// ForControlMode returns the modes that tmux -CC gives the terminal: raw input
// that ends a line at a carriage return, and output with line ends.
func (m *Modes) ForControlMode() *Modes {
	t := m.termios
	speed := t.Cflag & speedMask
	t.Iflag = unix.ICRNL | unix.IXANY
	t.Oflag = unix.OPOST | unix.ONLCR
	t.Lflag = t.Lflag&controlKeep | controlSet
	t.Cflag = unix.CREAD | unix.CS8 | unix.HUPCL | speed
	t.Cc[unix.VMIN], t.Cc[unix.VTIME] = 1, 0
	return &Modes{termios: t}
}

// InForeground reports whether this process can change the terminal f. A process
// in the background gets SIGTTOU for each try, without an end when it catches
// that signal.
func InForeground(f *os.File) bool {
	group := 0
	err := control(f, func(fd uintptr) (err error) {
		group, err = unix.IoctlGetInt(int(fd), unix.TIOCGPGRP)
		return err //nolint:wrapcheck // the caller only asks for success
	})
	return err != nil || group == unix.Getpgrp()
}

// IsTerminal reports whether f is a terminal.
func IsTerminal(f *os.File) bool {
	_, err := Get(f)
	return err == nil
}

// Name returns the path of the terminal f, or an empty string.
func Name(f *os.File) string {
	if !IsTerminal(f) {
		return ""
	}
	info, err := f.Stat()
	if err != nil {
		return ""
	}
	want, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return ""
	}
	same := func(path string) bool {
		var s unix.Stat_t
		return unix.Stat(path, &s) == nil && s.Mode&unix.S_IFMT == unix.S_IFCHR &&
			uint64(s.Rdev) == uint64(want.Rdev) && uint64(s.Ino) == uint64(want.Ino) //nolint:unconvert // the types differ between systems
	}
	if link := linkName(f); link != "" && same(link) {
		return link
	}
	for _, pattern := range []string{"/dev/pts/*", "/dev/tty*", "/dev/*"} {
		paths, _ := filepath.Glob(pattern)
		for _, p := range paths {
			if same(p) {
				return p
			}
		}
	}
	return ""
}
