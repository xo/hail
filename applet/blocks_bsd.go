//go:build darwin || dragonfly || freebsd || netbsd || openbsd

package applet

import "golang.org/x/sys/unix"

// systemBlocks is the part Blocks of macOS and of the BSD systems.
type systemBlocks struct{}

// hostBlocks returns the part Blocks of the system.
func hostBlocks() Blocks {
	return systemBlocks{}
}

// BlockDevices returns the devices, with the numbers of their nodes.
func (systemBlocks) BlockDevices() ([]BlockDevice, error) {
	mounts, err := systemMounts{}.Mounts()
	if err != nil {
		return nil, err
	}
	devs, err := readDevices(mounts)
	if err != nil {
		return nil, err
	}
	for _, d := range devs {
		var st unix.Stat_t
		if err := unix.Stat("/dev/"+d.Name, &st); err == nil {
			d.Major, d.Minor = uint64(unix.Major(uint64(st.Rdev))), uint64(unix.Minor(uint64(st.Rdev)))
		}
		if d.Size == 0 {
			// Only root can ask a disk for its size. Every user can see
			// the size of a file system on it.
			for _, m := range mounts {
				if m.Source == "/dev/"+d.Name {
					d.Size = m.Size
				}
			}
		}
	}
	return values(devs), nil
}
