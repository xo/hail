//go:build !linux || wasip2

package systemd

import "errors"

// NewScope fails, because only Linux has systemd.
func NewScope(int, func(string) string) error {
	return errors.New("the system has no systemd")
}
