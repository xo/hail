package applet

import (
	"fmt"

	"golang.org/x/sys/windows"
)

// systemMounts is the part Mounts of Windows. Each drive that has a volume is
// a mount.
type systemMounts struct{}

// hostMounts returns the part Mounts of the system.
func hostMounts() Mounts {
	return systemMounts{}
}

// Mounts returns the drives.
func (systemMounts) Mounts() ([]MountPoint, error) {
	list, err := readVolumes()
	if err != nil {
		return nil, err
	}
	mounts := make([]MountPoint, 0, len(list))
	for _, v := range list {
		mounts = append(mounts, v.mount())
	}
	return mounts, nil
}

// readVolumes returns the drives that have a volume. A drive without one,
// such as an empty reader of cards, is not in the list.
func readVolumes() ([]windowsVolume, error) {
	mask, err := windows.GetLogicalDrives()
	if err != nil {
		return nil, fmt.Errorf("GetLogicalDrives: %w", err)
	}
	var list []windowsVolume
	for i := range 26 {
		if mask&(1<<i) == 0 {
			continue
		}
		v := windowsVolume{letter: byte('A' + i)}
		root, err := windows.UTF16PtrFromString(string(v.letter) + `:\`)
		if err != nil {
			continue
		}
		if v.kind = windows.GetDriveType(root); v.kind <= driveNoRoot {
			continue
		}
		var serial, maxLen, flags uint32
		label, fstype := make([]uint16, windows.MAX_PATH+1), make([]uint16, windows.MAX_PATH+1)
		if err := windows.GetVolumeInformation(root, &label[0], uint32(len(label)), &serial, &maxLen, &flags, &fstype[0], uint32(len(fstype))); err != nil {
			continue
		}
		v.label, v.fstype = windows.UTF16ToString(label), windows.UTF16ToString(fstype)
		v.readOnly = flags&windows.FILE_READ_ONLY_VOLUME != 0
		var avail, total, free uint64
		if err := windows.GetDiskFreeSpaceEx(root, &avail, &total, &free); err == nil {
			v.size = total
		}
		list = append(list, v)
	}
	return list, nil
}
