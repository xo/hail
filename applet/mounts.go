package applet

import (
	"strings"

	"github.com/xo/hail/vfs"
)

// Mounts reads the table of the file systems that are mounted, for df, lsblk,
// mount, umount and mountpoint.
type Mounts interface {
	// Mounts returns the mounts, in the order of the system.
	Mounts() ([]MountPoint, error)
}

// MountPoint is a file system that is mounted.
type MountPoint struct {
	// Source is the device, the server or the name that the file system
	// comes from, such as /dev/ada0p2, host:/x or C:.
	Source string
	// Target is the folder that the file system is mounted on, in the form
	// of the shell.
	Target string
	// Type is the name of the kind of file system, such as ufs.
	Type string
	// Remote is true for a file system on another host.
	Remote bool
	// ReadOnly is true for a file system that nobody can write.
	ReadOnly bool
	// Options holds the options that the system names, such as nosuid, with
	// a comma between them. The option ro is not among them, because
	// ReadOnly holds it.
	Options string
	// Size is the size in bytes, or 0 when the table does not give it.
	Size uint64
}

// The types of the drives of Windows, as GetDriveType gives them.
const (
	driveNoRoot = 1
	driveRemote = 4
	driveCDROM  = 5
)

// windowsVolume is what Windows says about a drive.
type windowsVolume struct {
	// letter is the letter of the drive, in upper case.
	letter byte
	// kind is the type of the drive, from GetDriveType.
	kind uint32
	// fstype and label are the names of the file system and of the volume.
	fstype, label string
	readOnly      bool
	size          uint64
}

// mount returns the mount of the volume v in the form of the shell, as df
// of Git Bash shows it: C: on /c.
func (v windowsVolume) mount() MountPoint {
	drive := string(v.letter) + ":"
	return MountPoint{
		Source:   drive,
		Target:   vfs.MSYS{}.Shell(drive),
		Type:     strings.ToLower(v.fstype),
		Remote:   v.kind == driveRemote,
		ReadOnly: v.readOnly,
		Size:     v.size,
	}
}
