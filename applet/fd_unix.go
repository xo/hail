//go:build (linux && !wasip2) || darwin || freebsd || netbsd || openbsd || dragonfly

package applet

import "syscall"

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

// descriptor returns the number of the descriptor of f, or false when f
// has none.
func descriptor(f any) (int, bool) {
	fd := -1
	_ = control(f, func(d int) error {
		fd = d
		return nil
	})
	return fd, fd >= 0
}
