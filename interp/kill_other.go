//go:build (!unix && (!windows || tinygo)) || wasip2

package interp

// This file stands in for kill_unix.go and kill_windows.go where hail
// cannot send a signal: WebAssembly, and a build of TinyGo for Windows,
// which cannot call the system.

import "errors"

// sendSignal fails: this system has no signals that hail sends.
func sendSignal(pid, sig int) error {
	return errors.ErrUnsupported
}
