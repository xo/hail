//go:build !linux && !tinygo && unix && !(freebsd && (amd64 || arm64 || riscv64))

package proc

import "errors"

// setPersonality gives the process the personality p of Linux. The system has
// no such setting, so only the personality 0, which changes nothing, works.
func setPersonality(p uint32) error {
	if p == 0 {
		return nil
	}
	return errors.ErrUnsupported
}
