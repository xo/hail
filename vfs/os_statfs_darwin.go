//go:build darwin

package vfs

import (
	"io/fs"

	"golang.org/x/sys/unix"
)

// This file holds Statfs of the os backend on macOS. It is part of the os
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
		Type:     int64(st.Type),
		TypeName: cString(st.Fstypename[:]),
		Bsize:    int64(st.Iosize),
		Frsize:   int64(st.Bsize),
		Blocks:   st.Blocks,
		Bfree:    st.Bfree,
		Bavail:   st.Bavail,
		Files:    st.Files,
		Ffree:    st.Ffree,
		// statfs of macOS has no longest name. APFS and HFS+ take 255
		// bytes, as statvfs(3) of macOS says.
		Namelen: 255,
		ID:      fsidOf(st.Fsid.Val),
		Flags:   mountFlags(uint64(st.Flags)&unix.MNT_RDONLY != 0),
		Source:  cString(st.Mntfromname[:]),
		Target:  cString(st.Mntonname[:]),
	}, nil
}
