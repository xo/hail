//go:build darwin || freebsd || netbsd || openbsd || dragonfly

package applet

import "golang.org/x/sys/unix"

// oxtabs is the flag that writes a tab as spaces. The package unix has no name
// for it on NetBSD. sys/termios.h gives it this value on each system of this
// file.
const oxtabs = 0x4

// The flags that Linux and this system both have, in the bits of each. The
// value of Linux for oxtabs is XTABS.
var (
	inputBits = []bitPair{
		{0x1, unix.IGNBRK}, {0x2, unix.BRKINT}, {0x4, unix.IGNPAR}, {0x8, unix.PARMRK}, {0x10, unix.INPCK},
		{0x20, unix.ISTRIP}, {0x40, unix.INLCR}, {0x80, unix.IGNCR}, {0x100, unix.ICRNL}, {0x400, unix.IXON},
		{0x800, unix.IXANY}, {0x1000, unix.IXOFF}, {0x2000, unix.IMAXBEL},
	}
	outputBits = []bitPair{
		{0x1, unix.OPOST}, {0x4, unix.ONLCR}, {0x8, unix.OCRNL}, {0x10, unix.ONOCR}, {0x20, unix.ONLRET},
		{0x1800, oxtabs},
	}
	controlBits = []bitPair{
		{0x40, unix.CSTOPB}, {0x80, unix.CREAD}, {0x100, unix.PARENB}, {0x200, unix.PARODD}, {0x400, unix.HUPCL},
		{0x800, unix.CLOCAL},
	}
	localBits = []bitPair{
		{0x1, unix.ISIG}, {0x2, unix.ICANON}, {0x8, unix.ECHO}, {0x10, unix.ECHOE}, {0x20, unix.ECHOK},
		{0x40, unix.ECHONL}, {0x80, unix.NOFLSH}, {0x100, unix.TOSTOP}, {0x200, unix.ECHOCTL}, {0x400, unix.ECHOPRT},
		{0x800, unix.ECHOKE}, {0x1000, unix.FLUSHO}, {0x4000, unix.PENDIN}, {0x8000, unix.IEXTEN},
	}
)

// The field of the size of a character on Linux, and the smallest size above 0
// of this system. The four sizes have the same order everywhere.
const (
	linuxSizeShift = 4
	linuxSizeMask  = 0x30
	sizeUnit       = unix.CS6
)

// controlChars holds the place of each control character, on Linux and on this
// system.
var controlChars = [...][2]int{
	{0, unix.VINTR}, {1, unix.VQUIT}, {2, unix.VERASE}, {3, unix.VKILL}, {4, unix.VEOF}, {5, unix.VTIME}, {6, unix.VMIN},
	{8, unix.VSTART}, {9, unix.VSTOP}, {10, unix.VSUSP}, {11, unix.VEOL}, {12, unix.VREPRINT}, {13, unix.VDISCARD},
	{14, unix.VWERASE}, {15, unix.VLNEXT}, {16, unix.VEOL2},
}

// The places of the two entries of controlChars that are numbers and not
// characters.
const (
	linuxTime = 5
	linuxMin  = 6
)

// disabled is the value of a control character that is off. Linux has 0.
const disabled = 0xff

// linuxTermios returns the settings u in the bits of Linux.
func linuxTermios(u *unix.Termios) Termios {
	t := Termios{
		Iflag: toLinux(uint64(u.Iflag), inputBits), Oflag: toLinux(uint64(u.Oflag), outputBits),
		Cflag: toLinux(uint64(u.Cflag), controlBits), Lflag: toLinux(uint64(u.Lflag), localBits),
		Ispeed: uint32(u.Ispeed), Ospeed: uint32(u.Ospeed),
	}
	t.Cflag |= uint32(uint64(u.Cflag)&unix.CSIZE/sizeUnit) << linuxSizeShift
	for _, c := range controlChars {
		v := u.Cc[c[1]]
		if v == disabled && c[0] != linuxTime && c[0] != linuxMin {
			v = 0
		}
		t.Cc[c[0]] = v
	}
	return t
}

// setLinuxTermios changes the settings u to t, which holds the bits of Linux.
// The speeds stay as they are.
func setLinuxTermios(u *unix.Termios, t Termios) {
	iflag := fromLinux(uint64(u.Iflag), t.Iflag, inputBits)
	oflag := fromLinux(uint64(u.Oflag), t.Oflag, outputBits)
	cflag := fromLinux(uint64(u.Cflag), t.Cflag, controlBits)&^unix.CSIZE | uint64(t.Cflag&linuxSizeMask>>linuxSizeShift)*sizeUnit
	lflag := fromLinux(uint64(u.Lflag), t.Lflag, localBits)
	setFlags(u, iflag, oflag, cflag, lflag)
	for _, c := range controlChars {
		v := t.Cc[c[0]]
		if v == 0 && c[0] != linuxTime && c[0] != linuxMin {
			v = disabled
		}
		u.Cc[c[1]] = v
	}
}

// LinuxAttr reads the settings with TIOCGETA.
func (systemTerminals) LinuxAttr(f any) (Termios, error) {
	var t Termios
	err := control(f, func(fd int) error {
		u, err := unix.IoctlGetTermios(fd, unix.TIOCGETA)
		if err != nil {
			return err
		}
		t = linuxTermios(u)
		return nil
	})
	return t, err
}

// SetLinuxAttr changes the settings with TIOCSETA, TIOCSETAW or TIOCSETAF.
func (systemTerminals) SetLinuxAttr(f any, when int, t Termios) error {
	req := uint(unix.TIOCSETA)
	switch when {
	case SetDrain:
		req = unix.TIOCSETAW
	case SetFlush:
		req = unix.TIOCSETAF
	}
	return control(f, func(fd int) error {
		u, err := unix.IoctlGetTermios(fd, unix.TIOCGETA)
		if err != nil {
			return err
		}
		setLinuxTermios(u, t)
		return unix.IoctlSetTermios(fd, req, u)
	})
}
