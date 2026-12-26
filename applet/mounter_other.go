//go:build !darwin && !dragonfly && !freebsd && (!linux || wasip2) && !netbsd && !openbsd

package applet

import "fmt"

// systemMounter is the part Mounter of a system that has no mounts to
// change, or none that hail can change. On Windows, each volume has its
// drive.
type systemMounter struct{}

func hostMounter() Mounter {
	return systemMounter{}
}

func (systemMounter) Mount(MountRequest) error {
	return fmt.Errorf("mount: %w", unsupported)
}

func (systemMounter) Unmount(string, UnmountFlags) error {
	return fmt.Errorf("unmount: %w", unsupported)
}

func (systemMounter) AttachLoop(LoopRequest) (Loop, error) {
	return Loop{}, fmt.Errorf("loop device: %w", unsupported)
}

func (systemMounter) DetachLoop(string) error {
	return fmt.Errorf("loop device: %w", unsupported)
}
