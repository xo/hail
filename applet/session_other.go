//go:build !windows && !(linux && !wasip2) && !darwin && !freebsd && !netbsd && !openbsd && !dragonfly

package applet

import "fmt"

// OpenSession fails: WASI and the browser give no terminal.
func (systemTerminals) OpenSession(any, any, SessionOptions) (TerminalSession, error) {
	return nil, fmt.Errorf("terminal session: %w", unsupported)
}
