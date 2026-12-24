//go:build openbsd

package vfs

import (
	"io/fs"

	"golang.org/x/sys/unix"
)

// This file holds Statfs of the os backend on OpenBSD. It is part of the os
// backend. See os.go.

// Statfs returns the statistics of the file system that holds the named
// file.
func (f *osFS) Statfs(name string) (Statfs, error) {
	p, err := f.path("statfs", name)
	if err != nil {
		return Statfs{}, err
	}
	var st unix.Statfs_t
	if err := unix.Statfs(p, &st); err != nil {
		return Statfs{}, &fs.PathError{Op: "statfs", Path: name, Err: err}
	}
	return Statfs{
		TypeName: cString(st.F_fstypename[:]),
		Bsize:    int64(st.F_iosize),
		Frsize:   int64(st.F_bsize),
		Blocks:   st.F_blocks,
		Bfree:    st.F_bfree,
		Bavail:   uint64(max(st.F_bavail, 0)),
		Files:    st.F_files,
		Ffree:    st.F_ffree,
		Namelen:  int64(st.F_namemax),
		ID:       fsidOf(st.F_fsid.Val),
		Flags:    mountFlags(uint64(st.F_flags)&unix.MNT_RDONLY != 0),
		Source:   cString(st.F_mntfromname[:]),
		Target:   cString(st.F_mntonname[:]),
	}, nil
}
