//go:build windows

package vfs

import (
	"io/fs"
	"os"
	"path/filepath"
	"sync"
	"syscall"

	"golang.org/x/sys/windows"
)

// This file gives the information of a file of Windows its key for
// [FileID]: the serial number of the volume and the index of the file,
// which GetFileInformationByHandle gives, as os.SameFile reads them. The
// os backend reads them only when FileID asks, because each read opens the
// file. It is part of the os backend. See os.go.

// idInfo is the information of the file at the path p of Windows, which
// reads the key of the file once, when it is asked. follow is false for
// the information of a link itself.
type idInfo struct {
	fs.FileInfo
	p      string
	follow bool

	once  sync.Once
	key   [2]uint64
	nlink uint64
	ok    bool
}

// withID returns info, the information of the file p, with its key.
func withID(info fs.FileInfo, p string, follow bool) fs.FileInfo {
	return &idInfo{FileInfo: info, p: p, follow: follow}
}

// fileID returns the key of the file and its number of links.
func (i *idInfo) fileID() ([2]uint64, uint64, bool) {
	i.once.Do(func() {
		ptr, err := syscall.UTF16PtrFromString(i.p)
		if err != nil {
			return
		}
		flags := uint32(windows.FILE_FLAG_BACKUP_SEMANTICS)
		if !i.follow {
			flags |= windows.FILE_FLAG_OPEN_REPARSE_POINT
		}
		h, err := windows.CreateFile(ptr, 0,
			windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, nil,
			windows.OPEN_EXISTING, flags, 0)
		if err != nil {
			return
		}
		defer windows.CloseHandle(h)
		i.read(h)
	})
	return i.key, i.nlink, i.ok
}

// read reads the key of the file with the handle h.
func (i *idInfo) read(h windows.Handle) {
	var d windows.ByHandleFileInformation
	if windows.GetFileInformationByHandle(h, &d) != nil {
		return
	}
	i.key = [2]uint64{uint64(d.VolumeSerialNumber), uint64(d.FileIndexHigh)<<32 | uint64(d.FileIndexLow)}
	i.nlink = uint64(d.NumberOfLinks)
	i.ok = true
}

// withFileID returns info, the information of the open file f, with its key.
func withFileID(info fs.FileInfo, f File) fs.FileInfo {
	file, ok := f.(*os.File)
	if !ok {
		return info
	}
	i := &idInfo{FileInfo: info}
	i.once.Do(func() { i.read(windows.Handle(file.Fd())) })
	return i
}

// plainInfo returns the information of the os package in info, for
// os.SameFile.
func plainInfo(info fs.FileInfo) fs.FileInfo {
	if i, ok := info.(*idInfo); ok {
		return i.FileInfo
	}
	return info
}

// withIDs returns the entries of the directory p, whose information has
// the key of each file.
func withIDs(entries []fs.DirEntry, p string) []fs.DirEntry {
	for i, e := range entries {
		entries[i] = idEntry{DirEntry: e, p: filepath.Join(p, e.Name())}
	}
	return entries
}

// idEntry is an entry of a directory whose information has the key of
// [FileID].
type idEntry struct {
	fs.DirEntry
	p string
}

// Info returns the information of the entry, which does not follow a
// symbolic link.
func (e idEntry) Info() (fs.FileInfo, error) {
	info, err := e.DirEntry.Info()
	if err != nil {
		return nil, err
	}
	return withID(info, e.p, false), nil
}
