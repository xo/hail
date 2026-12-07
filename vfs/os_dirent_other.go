//go:build unix && !wasip2 && !(linux || darwin || freebsd || netbsd || openbsd)

package vfs

import "io/fs"

// This file holds direntTypes of the os backend on the systems whose
// records of readdir hold no kind of file. It is part of the os backend.
// See os.go.

// dirent is one record of readdir: a name, and its kind when the record
// holds one.
type dirent struct {
	name  string
	typ   fs.FileMode
	known bool
}

// readDirents returns false: the records of readdir here hold no kind, and
// the caller reads the names another way.
func readDirents(int) ([]dirent, bool, error) { return nil, false, nil }

// direntTypes returns no kinds: the records of readdir here do not hold
// them.
func direntTypes(int) map[string]fs.FileMode { return nil }
