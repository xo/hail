//go:build darwin || freebsd || netbsd || dragonfly

package vfs

import (
	"io/fs"
	"syscall"
	"time"
)

// This file reads the details of a file of the os backend from the
// *syscall.Stat_t of macOS, FreeBSD and NetBSD. It is part of the os
// backend. See os.go.

// sysStat returns the details of the file that info describes.
func sysStat(info fs.FileInfo) (*FileStat, bool) {
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return nil, false
	}
	return &FileStat{
		Dev:     uint64(st.Dev),
		Ino:     uint64(st.Ino),
		Nlink:   uint64(st.Nlink),
		UID:     int(st.Uid),
		GID:     int(st.Gid),
		Rdev:    uint64(st.Rdev),
		Blocks:  int64(st.Blocks),
		Blksize: int64(st.Blksize),
		Atime:   time.Unix(st.Atimespec.Unix()),
		Mtime:   time.Unix(st.Mtimespec.Unix()),
		Ctime:   time.Unix(st.Ctimespec.Unix()),
	}, true
}
