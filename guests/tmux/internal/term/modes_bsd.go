//go:build darwin || freebsd || netbsd || openbsd || dragonfly

package term

import (
	"os"

	"golang.org/x/sys/unix"
)

const (
	getTermios      = unix.TIOCGETA
	setTermios      = unix.TIOCSETA
	setTermiosFlush = unix.TIOCSETAF
	// speedMask is 0, because these systems keep the speed in its own field.
	speedMask = 0
	// disabledCharacter stands for a control character that is off.
	disabledCharacter = 0xff
	// controlKeep and controlSet make the local flags of the control mode. The
	// only one is NOKERNINFO, which x/sys does not have for NetBSD.
	controlKeep = 0
	controlSet  = 0x02000000
)

// linkName returns nothing, because these systems have no such link.
func linkName(*os.File) string { return "" }

func dropOutput(fd int) error {
	const write = 2                                           // FWRITE
	return unix.IoctlSetPointerInt(fd, unix.TIOCFLUSH, write) //nolint:wrapcheck // the caller adds the text
}
