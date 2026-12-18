package main

import (
	"fmt"
	"os"
	"syscall"

	"github.com/xo/hail/applet/applettest"
	"golang.org/x/sys/unix"
)

// openPTY opens a new pseudo-terminal of the size of t, with echo and onlcr
// off on its slave, so that the reference writes a newline as a newline. It
// returns the master and the slave.
func openPTY(t *applettest.Terminal) (master, slave *os.File, err error) {
	master, err = os.OpenFile("/dev/ptmx", os.O_RDWR|unix.O_NOCTTY|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, nil, err
	}
	defer func() {
		if err != nil {
			master.Close()
			if slave != nil {
				slave.Close()
			}
		}
	}()
	// Fd would put the master in blocking mode, and then Close could not
	// end a read of it, which the hangup after the keys of a case needs.
	conn, err := master.SyscallConn()
	if err != nil {
		return nil, nil, err
	}
	var n uint32
	var ioctlErr error
	if err := conn.Control(func(mfd uintptr) {
		if ioctlErr = unix.IoctlSetPointerInt(int(mfd), unix.TIOCSPTLCK, 0); ioctlErr != nil {
			ioctlErr = fmt.Errorf("unlocking the pseudo-terminal: %w", ioctlErr)
			return
		}
		if n, ioctlErr = unix.IoctlGetUint32(int(mfd), unix.TIOCGPTN); ioctlErr != nil {
			ioctlErr = fmt.Errorf("finding the slave of the pseudo-terminal: %w", ioctlErr)
		}
	}); err != nil {
		return nil, nil, err
	}
	if ioctlErr != nil {
		return nil, nil, ioctlErr
	}
	slave, err = os.OpenFile(fmt.Sprintf("/dev/pts/%d", n), os.O_RDWR|unix.O_NOCTTY|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, nil, err
	}
	sfd := int(slave.Fd())
	mode, err := unix.IoctlGetTermios(sfd, unix.TCGETS)
	if err != nil {
		return nil, nil, fmt.Errorf("reading the mode of the pseudo-terminal: %w", err)
	}
	mode.Lflag &^= unix.ECHO
	mode.Oflag &^= unix.ONLCR
	if err := unix.IoctlSetTermios(sfd, unix.TCSETS, mode); err != nil {
		return nil, nil, fmt.Errorf("setting the mode of the pseudo-terminal: %w", err)
	}
	ws := t.Size()
	if err := unix.IoctlSetWinsize(sfd, unix.TIOCSWINSZ, &unix.Winsize{Row: ws.Rows, Col: ws.Cols}); err != nil {
		return nil, nil, fmt.Errorf("setting the size of the pseudo-terminal: %w", err)
	}
	return master, slave, nil
}

// sessionAttr returns the attributes that start the reference in a session
// of its own. The descriptor ctty of the child becomes its controlling
// terminal when ctty is not negative.
func sessionAttr(ctty int) *syscall.SysProcAttr {
	attr := &syscall.SysProcAttr{Setsid: true}
	if ctty >= 0 {
		attr.Setctty = true
		attr.Ctty = ctty
	}
	return attr
}

// hasPTY is true: openPTY opens a pseudo-terminal.
const hasPTY = true
