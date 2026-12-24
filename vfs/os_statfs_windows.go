//go:build windows

package vfs

import (
	"errors"
	"io/fs"
	"os"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

// This file holds Statfs of the os backend on Windows, from the volume that
// holds the file. It is part of the os backend. See os.go.

// getDiskFreeSpace is GetDiskFreeSpaceW, which gives the size of a cluster.
// golang.org/x/sys/windows does not wrap it.
var getDiskFreeSpace = windows.NewLazySystemDLL("kernel32.dll").NewProc("GetDiskFreeSpaceW")

// Statfs returns the statistics of the volume that holds the named file.
// A block is a cluster of the volume. Type is 0, and TypeName is the name
// of the file system in lower case, such as ntfs, as Cygwin gives it. The
// volume gives no count of inodes.
func (f *osFS) Statfs(name string) (Statfs, error) {
	p, err := f.path("statfs", name)
	if err != nil {
		return Statfs{}, err
	}
	fail := func(err error) (Statfs, error) {
		return Statfs{}, &fs.PathError{Op: "statfs", Path: name, Err: unixErrno(err)}
	}
	if _, err := os.Stat(p); err != nil {
		return fail(underlying(err))
	}
	ptr, err := syscall.UTF16PtrFromString(p)
	if err != nil {
		return fail(err)
	}
	buf := make([]uint16, windows.MAX_PATH+1)
	if err := windows.GetVolumePathName(ptr, &buf[0], uint32(len(buf))); err != nil {
		return fail(err)
	}
	root := &buf[0]
	var sectors, bytes, freeClusters, clusters uint32
	r, _, e := getDiskFreeSpace.Call(uintptr(unsafe.Pointer(root)),
		uintptr(unsafe.Pointer(&sectors)), uintptr(unsafe.Pointer(&bytes)),
		uintptr(unsafe.Pointer(&freeClusters)), uintptr(unsafe.Pointer(&clusters)))
	if r == 0 {
		return fail(e)
	}
	var avail, total, free uint64
	if err := windows.GetDiskFreeSpaceEx(root, &avail, &total, &free); err != nil {
		return fail(err)
	}
	var serial, maxLen, flags uint32
	fsName := make([]uint16, windows.MAX_PATH+1)
	if err := windows.GetVolumeInformation(root, nil, 0, &serial, &maxLen, &flags, &fsName[0], uint32(len(fsName))); err != nil {
		return fail(err)
	}
	cluster := uint64(sectors) * uint64(bytes)
	if cluster == 0 {
		cluster = 4096
	}
	st := Statfs{
		TypeName: strings.ToLower(windows.UTF16ToString(fsName)),
		Bsize:    int64(cluster),
		Frsize:   int64(cluster),
		Blocks:   total / cluster,
		Bfree:    free / cluster,
		Bavail:   avail / cluster,
		Namelen:  int64(maxLen),
		ID:       uint64(serial),
	}
	st.Source, st.Target = volumeNames(HostMSYS(), windows.UTF16ToString(buf))
	if flags&windows.FILE_READ_ONLY_VOLUME != 0 {
		// ST_RDONLY of statvfs(3).
		st.Flags = 1
	}
	return st, nil
}

// underlying returns the error that an *fs.PathError holds, or err.
func underlying(err error) error {
	if pe, ok := errors.AsType[*fs.PathError](err); ok {
		return pe.Err
	}
	return err
}
