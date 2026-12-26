//go:build darwin || dragonfly || freebsd || netbsd || openbsd

package applet

import (
	"fmt"
	"strings"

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

// mountOptions returns the names of the options in the flags of a mount, in
// the words of mount(8) of the system.
func mountOptions(flags uint64) string {
	var list []string
	for _, o := range append(mountFlags[:], mountFlagsOfSystem[:]...) {
		if flags&o.flag != 0 {
			list = append(list, o.name)
		}
	}
	return strings.Join(list, ",")
}

// mountFlag is a flag of a mount with its name.
type mountFlag struct {
	flag uint64
	name string
}

// mountFlags holds the flags that all the systems have.
var mountFlags = [...]mountFlag{
	{unix.MNT_ASYNC, "async"},
	{unix.MNT_SYNCHRONOUS, "sync"},
	{unix.MNT_NOEXEC, "noexec"},
	{unix.MNT_NOSUID, "nosuid"},
	{unix.MNT_NOATIME, "noatime"},
	{unix.MNT_LOCAL, "local"},
	{unix.MNT_QUOTA, "quota"},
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
