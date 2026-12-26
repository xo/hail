//go:build !wasip2

package term

import (
	"fmt"
	"os"

	"golang.org/x/sys/unix"
)

const (
	getTermios      = unix.TCGETS
	setTermios      = unix.TCSETS
	setTermiosFlush = unix.TCSETSF
	// speedMask is the part of Cflag that holds the speed of the line.
	speedMask = unix.CBAUD
	// disabledCharacter stands for a control character that is off.
	disabledCharacter = 0
	// controlKeep and controlSet make the local flags of the control mode,
	// which are those that cfmakeraw leaves.
	controlKeep = ^uint32(unix.ECHO | unix.ECHONL | unix.ICANON | unix.ISIG | unix.IEXTEN)
	controlSet  = 0
)

// linkName returns what the kernel calls f.
func linkName(f *os.File) string {
	var name string
	_ = control(f, func(fd uintptr) error {
		var err error
		if name, err = os.Readlink(fmt.Sprintf("/proc/self/fd/%d", fd)); err != nil {
			return fmt.Errorf("reading the name: %w", err)
		}
		return nil
	})
	return name
}

func dropOutput(fd int) error {
	return unix.IoctlSetInt(fd, unix.TCFLSH, unix.TCOFLUSH) //nolint:wrapcheck // the caller adds the text
}
