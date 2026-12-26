package applet

import "golang.org/x/sys/unix"

// readMounts returns the table of the mounts of the kernel. The flag
// MNT_NOWAIT keeps a server that does not answer from holding the call.
func readMounts() ([]unix.Statfs_t, error) {
	return growMounts(func(buf []unix.Statfs_t) (int, error) {
		return unix.Getfsstat(buf, unix.MNT_NOWAIT)
	})
}

// mountPoint returns the mount of the entry st.
func mountPoint(st *unix.Statfs_t) MountPoint {
	return MountPoint{
		Source:   unix.ByteSliceToString(st.F_mntfromname[:]),
		Target:   unix.ByteSliceToString(st.F_mntonname[:]),
		Type:     unix.ByteSliceToString(st.F_fstypename[:]),
		Remote:   uint64(st.F_flags)&unix.MNT_LOCAL == 0,
		ReadOnly: uint64(st.F_flags)&unix.MNT_RDONLY != 0,
		Options:  mountOptions(uint64(st.F_flags)),
		Size:     st.F_blocks * uint64(st.F_bsize),
	}
}
