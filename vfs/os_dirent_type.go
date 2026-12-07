//go:build (linux || darwin || freebsd || netbsd || openbsd) && !wasip2

package vfs

import (
	"bytes"
	"encoding/binary"
	"io/fs"
	"unsafe"

	"golang.org/x/sys/unix"
)

// This file reads the kinds of the entries of a directory from the records
// of getdents(2) or getdirentries(2), on the systems whose records hold
// one. It is part of the os backend. See os.go.

// The places of the fields in a record. unsafe gives only constants here.
const (
	direntReclen = unsafe.Offsetof(unix.Dirent{}.Reclen)
	direntType   = unsafe.Offsetof(unix.Dirent{}.Type)
	direntName   = unsafe.Offsetof(unix.Dirent{}.Name)
)

// dirent is one record of readdir: a name, and its kind when the record
// holds one.
type dirent struct {
	name  string
	typ   fs.FileMode
	known bool
}

// readDirents returns the records of the open directory fd, from its
// start, without "." and "..". The bool is true: the records here hold
// the kind of each file.
func readDirents(fd int) ([]dirent, bool, error) {
	if _, err := unix.Seek(fd, 0, 0); err != nil {
		return nil, true, err
	}
	var recs []dirent
	buf := make([]byte, 32*1024)
	for {
		n, err := unix.ReadDirent(fd, buf)
		if err == unix.EINTR {
			continue
		}
		if err != nil {
			return recs, true, err
		}
		if n <= 0 {
			return recs, true, nil
		}
		for b := buf[:n]; len(b) > int(direntName); {
			reclen := int(binary.NativeEndian.Uint16(b[direntReclen:]))
			if reclen <= int(direntName) || reclen > len(b) {
				break
			}
			rec := b[:reclen]
			b = b[reclen:]
			name := rec[direntName:]
			if i := bytes.IndexByte(name, 0); i >= 0 {
				name = name[:i]
			}
			if string(name) == "." || string(name) == ".." {
				continue
			}
			typ, known := direntMode(rec[direntType])
			recs = append(recs, dirent{name: string(name), typ: typ, known: known})
		}
	}
}

// direntTypes returns the kind of each entry of the open directory fd, by
// name, as readdir gives it, without lstat. An entry whose kind readdir does
// not know is left out. It returns what it read before an error.
func direntTypes(fd int) map[string]fs.FileMode {
	types := make(map[string]fs.FileMode)
	recs, _, _ := readDirents(fd)
	for _, r := range recs {
		if r.known {
			types[r.name] = r.typ
		}
	}
	return types
}

// direntMode returns the kind of a file for the type t of a record.
func direntMode(t uint8) (fs.FileMode, bool) {
	switch t {
	case unix.DT_REG:
		return 0, true
	case unix.DT_DIR:
		return fs.ModeDir, true
	case unix.DT_LNK:
		return fs.ModeSymlink, true
	case unix.DT_FIFO:
		return fs.ModeNamedPipe, true
	case unix.DT_SOCK:
		return fs.ModeSocket, true
	case unix.DT_CHR:
		return fs.ModeDevice | fs.ModeCharDevice, true
	case unix.DT_BLK:
		return fs.ModeDevice, true
	}
	return 0, false
}
