package applet

import "golang.org/x/sys/unix"

// readMounts returns the table of the mounts of the kernel. The flag
// MNT_NOWAIT keeps a server that does not answer from holding the call.
func readMounts() ([]unix.Statvfs_t, error) {
	return growMounts(func(buf []unix.Statvfs_t) (int, error) {
		return unix.Getvfsstat(buf, unix.MNT_NOWAIT)
	})
}

// mountPoint returns the mount of the entry st.
func mountPoint(st *unix.Statvfs_t) MountPoint {
	return MountPoint{
		Source:   unix.ByteSliceToString(st.Mntfromname[:]),
		Target:   unix.ByteSliceToString(st.Mntonname[:]),
		Type:     unix.ByteSliceToString(st.Fstypename[:]),
		Remote:   uint64(st.Flag)&unix.MNT_LOCAL == 0,
		ReadOnly: uint64(st.Flag)&unix.MNT_RDONLY != 0,
		Options:  mountOptions(uint64(st.Flag)),
		Size:     st.Blocks * uint64(st.Frsize),
	}
}
