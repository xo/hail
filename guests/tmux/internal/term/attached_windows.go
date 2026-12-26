package term

import (
	"errors"
	"os"
)

var errNotHeld = errors.New("the server does not hold a terminal on Windows")

// ForAttachedClient returns the modes. On Windows the client holds its console,
// and the server needs none.
func (m *Modes) ForAttachedClient() *Modes { return m }

// Erase returns the character of the backspace key, or 0 when there is none.
func (m *Modes) Erase() byte { return 0 }

// GetSize returns the size of the terminal f.
func GetSize(*os.File) (Size, error) { return Size{}, errNotHeld }

// DropOutput drops the output that the terminal f did not show yet.
func DropOutput(*os.File) error { return errNotHeld }
