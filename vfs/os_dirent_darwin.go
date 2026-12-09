package vfs

import (
	"errors"
	"io/fs"
	"os"

	"golang.org/x/sys/unix"
)

// This file reads the kinds of the entries of a directory on macOS. It is
// part of the os backend. See os.go.
//
// ReadDirent of golang.org/x/sys opens "." in the directory with openat(2)
// on macOS, which needs the right to search the directory. ReadDir of the
// os package reads a copy of the descriptor with fdopendir(3), which needs
// only the right to read it, as on Linux.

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
	dup, err := unix.Dup(fd)
	if err != nil {
		return nil, true, err
	}
	f := os.NewFile(uintptr(dup), "")
	defer f.Close()
	entries, err := f.ReadDir(-1)
	recs := make([]dirent, 0, len(entries))
	for _, e := range entries {
		recs = append(recs, dirent{name: e.Name(), typ: e.Type(), known: true})
	}
	var pe *fs.PathError
	if errors.As(err, &pe) {
		err = pe.Err
	}
	return recs, true, err
}

// direntTypes returns the kind of each entry of the open directory fd, by
// name, as readdir gives it. It returns what it read before an error.
func direntTypes(fd int) map[string]fs.FileMode {
	types := make(map[string]fs.FileMode)
	recs, _, _ := readDirents(fd)
	for _, r := range recs {
		types[r.name] = r.typ
	}
	return types
}
