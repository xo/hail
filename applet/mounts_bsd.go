//go:build darwin || dragonfly || freebsd || netbsd || openbsd

package applet

import (
	"fmt"

	"golang.org/x/sys/unix"
)

// maxMounts bounds the number of mounts that hail reads.
const maxMounts = 1 << 16

// systemMounts is the part Mounts of macOS and of the BSD systems.
type systemMounts struct{}

// hostMounts returns the part Mounts of the system.
func hostMounts() Mounts {
	return systemMounts{}
}

// Mounts returns the mounts.
func (systemMounts) Mounts() ([]MountPoint, error) {
	list, err := readMounts()
	if err != nil {
		return nil, fmt.Errorf("getfsstat: %w", err)
	}
	mounts := make([]MountPoint, 0, len(list))
	for i := range list {
		mounts = append(mounts, mountPoint(&list[i]))
	}
	return mounts, nil
}

// growMounts reads the table of the mounts with call, which fills buf and
// returns the number of its entries, or the number of the mounts for a nil
// buf. A table that fills buf can have more entries, so growMounts reads it
// again with a larger one.
func growMounts[T any](call func(buf []T) (int, error)) ([]T, error) {
	n, err := call(nil)
	if err != nil {
		return nil, err
	}
	for {
		if n > maxMounts {
			return nil, unix.ENOMEM
		}
		buf := make([]T, n+8)
		got, err := call(buf)
		if err != nil {
			return nil, err
		}
		if got < len(buf) {
			return buf[:max(got, 0)], nil
		}
		n = 2 * len(buf)
	}
}
