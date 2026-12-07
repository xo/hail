package vfs

import (
	"io/fs"
	"os"
)

// This file holds the parts of the os backend for the interfaces of
// meta.go that the os package gives on every platform. It is part of the os
// backend. See os.go.

// Chmod sets the mode of the named file. It follows symbolic links.
func (f *osFS) Chmod(name string, mode fs.FileMode) error {
	p, err := f.path("chmod", name)
	if err != nil {
		return err
	}
	return fixErr(os.Chmod(p, mode), name)
}

// Chown sets the owner and the group of the named file. It follows
// symbolic links.
func (f *osFS) Chown(name string, uid, gid int) error {
	p, err := f.path("chown", name)
	if err != nil {
		return err
	}
	return fixErr(os.Chown(p, uid, gid), name)
}

// Lchown sets the owner and the group of the named file, and does not
// follow a symbolic link in the last element.
func (f *osFS) Lchown(name string, uid, gid int) error {
	p, err := f.path("lchown", name)
	if err != nil {
		return err
	}
	return fixErr(os.Lchown(p, uid, gid), name)
}

// Link makes newname a hard link to oldname.
func (f *osFS) Link(oldname, newname string) error {
	oldp, err := f.path("link", oldname)
	if err != nil {
		return err
	}
	newp, err := f.path("link", newname)
	if err != nil {
		return err
	}
	return fixLinkErr(os.Link(oldp, newp), oldname, newname)
}

// Truncate sets the size of the named file.
func (f *osFS) Truncate(name string, size int64) error {
	p, err := f.path("truncate", name)
	if err != nil {
		return err
	}
	return fixErr(os.Truncate(p, size), name)
}
