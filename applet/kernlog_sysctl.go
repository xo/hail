//go:build dragonfly || freebsd || netbsd

package applet

import (
	"encoding/binary"
	"fmt"

	"golang.org/x/sys/unix"
)

// readMessages returns the buffer of the messages from kern.msgbuf, which
// gives it from the oldest message to the newest.
func readMessages() ([]byte, error) {
	var b []byte
	var err error
	// The buffer can grow between the call that asks for its size and the
	// call that reads it. The kernel then gives ENOMEM.
	for range 5 {
		if b, err = unix.SysctlRaw("kern.msgbuf"); err != unix.ENOMEM {
			break
		}
	}
	if err != nil {
		return nil, fmt.Errorf("kern.msgbuf: %w", err)
	}
	return b, nil
}

// clearMessages empties the buffer, by a write of 1 to its parameter.
func clearMessages() error {
	mib, err := clearMIB()
	if err != nil {
		return fmt.Errorf("kern.msgbuf: %w", err)
	}
	if err := setParam(mib, binary.NativeEndian.AppendUint32(nil, 1)); err != nil {
		return fmt.Errorf("kern.msgbuf: %w", err)
	}
	return nil
}
