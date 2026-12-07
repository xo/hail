//go:build linux && !wasip2

package applet

import (
	"os"
	"strconv"
	"syscall"

	"golang.org/x/sys/unix"
)

// systemTerminals is the part Terminals of Linux.
type systemTerminals struct{}

// control runs fn on the descriptor of f. It reaches the descriptor through
// SyscallConn where it can, because Fd puts a file in blocking mode under
// Go.
func control(f any, fn func(fd int) error) error {
	if sc, ok := f.(syscall.Conn); ok {
		if rc, err := sc.SyscallConn(); err == nil {
			var ferr error
			if err := rc.Control(func(fd uintptr) { ferr = fn(int(fd)) }); err != nil {
				return err
			}
			return ferr
		}
	}
	if d, ok := f.(interface{ Fd() uintptr }); ok {
		return fn(int(d.Fd()))
	}
	return syscall.ENOTTY
}

// IsTerminal asks for the settings with TCGETS, as isatty of glibc does.
func (systemTerminals) IsTerminal(f any) bool {
	return control(f, func(fd int) error {
		_, err := unix.IoctlGetTermios(fd, unix.TCGETS)
		return err
	}) == nil
}

// Name reads the link of the descriptor of f in /proc/self/fd.
func (systemTerminals) Name(f any) (string, error) {
	var name string
	err := control(f, func(fd int) error {
		if _, err := unix.IoctlGetTermios(fd, unix.TCGETS); err != nil {
			return err
		}
		target, err := os.Readlink("/proc/self/fd/" + strconv.Itoa(fd))
		if err != nil || len(target) == 0 || target[0] != '/' {
			return syscall.ENOTTY
		}
		name = target
		return nil
	})
	return name, err
}

// Attr reads the settings with TCGETS2, which gives the speeds too.
func (systemTerminals) Attr(f any) (Termios, error) {
	var t Termios
	err := control(f, func(fd int) error {
		u, err := unix.IoctlGetTermios(fd, reqGetAttr)
		if err != nil {
			return err
		}
		t = Termios{Iflag: u.Iflag, Oflag: u.Oflag, Cflag: u.Cflag, Lflag: u.Lflag, Line: u.Line, Ispeed: u.Ispeed, Ospeed: u.Ospeed}
		copy(t.Cc[:], u.Cc[:])
		return nil
	})
	return t, err
}

// SetAttr changes the settings with TCSETS2, TCSETSW2 or TCSETSF2.
func (systemTerminals) SetAttr(f any, when int, t Termios) error {
	req := uint(reqSetAttr)
	switch when {
	case SetDrain:
		req = reqSetAttrDrain
	case SetFlush:
		req = reqSetAttrFlush
	}
	return control(f, func(fd int) error {
		u := unix.Termios{Iflag: t.Iflag, Oflag: t.Oflag, Cflag: t.Cflag, Lflag: t.Lflag, Line: t.Line, Ispeed: t.Ispeed, Ospeed: t.Ospeed}
		copy(u.Cc[:], t.Cc[:])
		return unix.IoctlSetTermios(fd, req, &u)
	})
}

// Size reads the size with TIOCGWINSZ.
func (systemTerminals) Size(f any) (WinSize, error) {
	var ws WinSize
	err := control(f, func(fd int) error {
		w, err := unix.IoctlGetWinsize(fd, unix.TIOCGWINSZ)
		if err != nil {
			return err
		}
		ws = WinSize{Rows: w.Row, Cols: w.Col, XPixel: w.Xpixel, YPixel: w.Ypixel}
		return nil
	})
	return ws, err
}

// SetSize changes the size with TIOCSWINSZ.
func (systemTerminals) SetSize(f any, ws WinSize) error {
	return control(f, func(fd int) error {
		return unix.IoctlSetWinsize(fd, unix.TIOCSWINSZ, &unix.Winsize{Row: ws.Rows, Col: ws.Cols, Xpixel: ws.XPixel, Ypixel: ws.YPixel})
	})
}
