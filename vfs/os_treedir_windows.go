//go:build windows

package vfs

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
	"time"
)

// This file makes the directory of the os backend a [TreeDir] on Windows, on
// os.Root. It is part of the os backend. See os.go.

// noLink fails with ELOOP when the entry name is a symbolic link.
func (d *osDir) noLink(op, name string) error {
	info, err := d.Lstat(name)
	if err == nil && info.Mode()&fs.ModeSymlink != 0 {
		return &fs.PathError{Op: op, Path: name, Err: syscall.ELOOP}
	}
	return nil
}

// OpenFile opens the entry name, and does not follow a symbolic link. The
// Root keeps a link that comes after the check in the directory.
func (d *osDir) OpenFile(name string, flag int, perm fs.FileMode) (File, error) {
	if err := element("open", name); err != nil {
		return nil, err
	}
	if err := d.noLink("open", name); err != nil {
		return nil, err
	}
	f, err := d.root.OpenFile(name, flag&^(droppedFlags|O_NOFOLLOW|O_DIRECTORY), perm)
	if err != nil {
		return nil, dirErr("open", name, err)
	}
	return f, nil
}

// Mkdir makes the directory name.
func (d *osDir) Mkdir(name string, perm fs.FileMode) error {
	if err := element("mkdir", name); err != nil {
		return err
	}
	if err := d.root.Mkdir(name, perm.Perm()); err != nil {
		return dirErr("mkdir", name, err)
	}
	return nil
}

// ReadLink returns the text of the symbolic link name.
func (d *osDir) ReadLink(name string) (string, error) {
	if err := element("readlink", name); err != nil {
		return "", err
	}
	text, err := d.root.Readlink(name)
	if err != nil {
		return "", dirErr("readlink", name, err)
	}
	return linkText(text), nil
}

// Symlink makes name a symbolic link to the text oldname.
func (d *osDir) Symlink(oldname, name string) error {
	if err := element("symlink", name); err != nil {
		return err
	}
	if err := d.root.Symlink(oldname, name); err != nil {
		return dirErr("symlink", name, err)
	}
	return nil
}

// Mknod fails: Windows has no special files.
func (d *osDir) Mknod(name string, _ fs.FileMode, _ uint64) error {
	if err := element("mknod", name); err != nil {
		return err
	}
	return unsupported("mknod", name)
}

// Chtimes sets the times of the entry name. os.Root follows a symbolic link,
// so Chtimes refuses one with an error that wraps [errors.ErrUnsupported].
func (d *osDir) Chtimes(name string, atime, mtime time.Time) error {
	if err := ownElement("chtimes", name); err != nil {
		return err
	}
	if d.noLink("chtimes", name) != nil {
		return unsupported("chtimes", name)
	}
	atime, mtime = clockTimes(atime, mtime)
	if err := d.root.Chtimes(name, atime, mtime); err != nil {
		return dirErr("chtimes", name, err)
	}
	return nil
}

// peer returns the path of the entry newname of to, which must be of the os
// backend too.
func peer(op, name string, to TreeDir, newname string) (*osDir, error) {
	for _, n := range []string{name, newname} {
		if err := element(op, n); err != nil {
			return nil, err
		}
	}
	t, ok := to.(*osDir)
	if !ok {
		return nil, unsupported(op, name)
	}
	return t, nil
}

// LinkTo makes the entry newname of to a hard link to the entry name. A Root
// links only inside itself, so LinkTo names another directory by the path that
// opened it. A program that moves the directory at the same time can lead the
// link to another place, which the calls of Unix exclude.
func (d *osDir) LinkTo(name string, to TreeDir, newname string) error {
	t, err := peer("link", name, to, newname)
	if err != nil {
		return err
	}
	if t.path == d.path {
		err = d.root.Link(name, newname)
	} else {
		err = os.Link(filepath.Join(d.path, name), filepath.Join(t.path, newname))
	}
	if err != nil {
		return dirErr("link", name, linkErr(err))
	}
	return nil
}

// linkErr returns the error inside an [*os.LinkError].
func linkErr(err error) error {
	if le, ok := errors.AsType[*os.LinkError](err); ok {
		return le.Err
	}
	return err
}

// RenameTo moves the entry name to the entry newname of to, by the paths of
// the directories when they differ, as LinkTo does.
func (d *osDir) RenameTo(name string, to TreeDir, newname string) error {
	t, err := peer("rename", name, to, newname)
	if err != nil {
		return err
	}
	if t.path == d.path {
		return d.Rename(name, newname)
	}
	if err := rename(filepath.Join(d.path, name), filepath.Join(t.path, newname)); err != nil {
		return dirErr("rename", name, linkErr(err))
	}
	return nil
}
