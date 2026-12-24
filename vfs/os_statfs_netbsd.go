//go:build netbsd

package vfs

import (
	"io/fs"

	"golang.org/x/sys/unix"
)

// This file holds Statfs of the os backend on NetBSD. It is part of the os
// backend. See os.go.

// Statfs returns the statistics of the file system that holds the named
// file.
func (f *osFS) Statfs(name string) (Statfs, error) {
	p, err := f.path("statfs", name)
	if err != nil {
		return Statfs{}, err
	}
	var st unix.Statvfs_t
	if err := unix.Statvfs1(p, &st, unix.ST_WAIT); err != nil {
		return Statfs{}, &fs.PathError{Op: "statfs", Path: name, Err: err}
	}
	return Statfs{
		TypeName: cString(st.Fstypename[:]),
		Bsize:    int64(st.Iosize),
		Frsize:   int64(st.Frsize),
		Blocks:   st.Blocks,
		Bfree:    st.Bfree,
		Bavail:   st.Bavail,
		Files:    st.Files,
		Ffree:    st.Ffree,
		Namelen:  int64(st.Namemax),
		ID:       fsidOf(st.Fsidx.X__fsid_val),
		Flags:    mountFlags(uint64(st.Flag)&unix.MNT_RDONLY != 0),
		Source:   cString(st.Mntfromname[:]),
		Target:   cString(st.Mntonname[:]),
	}, nil
}
