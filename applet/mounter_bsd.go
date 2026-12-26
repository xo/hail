//go:build darwin || dragonfly || freebsd || netbsd || openbsd

package applet

import (
	"fmt"

	"golang.org/x/sys/unix"
)

// systemMounter is the part Mounter of macOS and of the BSD systems. They
// have no loop device of the kind of Linux.
type systemMounter struct{}

func hostMounter() Mounter {
	return systemMounter{}
}

// Unmount calls unmount(2). The systems have no lazy unmount.
func (systemMounter) Unmount(target string, how UnmountFlags) error {
	if how&UnmountLazy != 0 {
		return fmt.Errorf("lazy unmount: %w", unsupported)
	}
	flags := 0
	if how&UnmountForce != 0 {
		flags |= unix.MNT_FORCE
	}
	return unix.Unmount(target, flags)
}

func (systemMounter) AttachLoop(LoopRequest) (Loop, error) {
	return Loop{}, fmt.Errorf("loop device: %w", unsupported)
}

func (systemMounter) DetachLoop(string) error {
	return fmt.Errorf("loop device: %w", unsupported)
}
