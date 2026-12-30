package vfs

import (
	"errors"
	"io/fs"
	"syscall"
	"time"
)

// This file makes the directory of a [Mem] a [TreeDir].

// at finds the entry name for the operation op, and calls f with it. The
// entry is nil when it does not exist. An error of f becomes an error of the
// entry.
func (d *memDir) at(op, name string, f func(n *memNode) error) error {
	d.m.mu.Lock()
	defer d.m.mu.Unlock()
	n, err := d.child(op, name)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if err = f(n); err == nil {
		return nil
	}
	if _, ok := errors.AsType[*fs.PathError](err); ok {
		return err
	}
	return &fs.PathError{Op: op, Path: name, Err: err}
}

// create makes the entry name of the node that f returns.
func (d *memDir) create(op, name string, f func() (*memNode, error)) error {
	return d.at(op, name, func(old *memNode) error {
		if old != nil {
			return fs.ErrExist
		}
		n, err := f()
		if err != nil {
			return err
		}
		return d.m.createIn(d.n, name, n)
	})
}

// OpenFile opens the entry name, and does not follow a symbolic link.
func (d *memDir) OpenFile(name string, flag int, perm fs.FileMode) (File, error) {
	var file *memFile
	err := d.at("open", name, func(n *memNode) (err error) {
		file, err = d.m.openNode(d.n, name, n, name, flag, perm)
		return err
	})
	if err != nil {
		return nil, err
	}
	return file, nil
}

// Mkdir makes the directory name.
func (d *memDir) Mkdir(name string, perm fs.FileMode) error {
	return d.create("mkdir", name, func() (*memNode, error) {
		return d.m.newNode(fs.ModeDir | perm&modeBits), nil
	})
}

// ReadLink returns the text of the symbolic link name.
func (d *memDir) ReadLink(name string) (string, error) {
	var text string
	err := d.at("readlink", name, func(n *memNode) error {
		switch {
		case n == nil:
			return fs.ErrNotExist
		case !n.isLink():
			return syscall.EINVAL
		}
		text = n.target
		return nil
	})
	return text, err
}

// Symlink makes name a symbolic link to the text oldname.
func (d *memDir) Symlink(oldname, name string) error {
	return d.create("symlink", name, func() (*memNode, error) {
		n := d.m.newNode(fs.ModeSymlink | fs.ModePerm)
		n.target = oldname
		return n, nil
	})
}

// Mknod makes the special file name.
func (d *memDir) Mknod(name string, mode fs.FileMode, dev uint64) error {
	return d.create("mknod", name, func() (*memNode, error) { return d.m.special(mode, dev) })
}

// Chtimes sets the times of the entry name.
func (d *memDir) Chtimes(name string, atime, mtime time.Time) error {
	d.m.mu.Lock()
	defer d.m.mu.Unlock()
	n, err := d.own("chtimes", name)
	if err != nil {
		return err
	}
	if err := d.m.chtimes(n, atime, mtime); err != nil {
		return &fs.PathError{Op: "chtimes", Path: name, Err: err}
	}
	n.ctime = time.Now()
	return nil
}

// LinkTo makes the entry newname of to a hard link to the entry name.
func (d *memDir) LinkTo(name string, to TreeDir, newname string) error {
	return d.at("link", name, func(n *memNode) error {
		t, ok := to.(*memDir)
		switch {
		case !ok || t.m.memTree != d.m.memTree:
			return syscall.EXDEV
		case n == nil:
			return fs.ErrNotExist
		case n.isDir():
			return syscall.EPERM
		}
		if _, err := t.child("link", newname); err == nil {
			return fs.ErrExist
		} else if !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		if err := d.m.createIn(t.n, newname, n); err != nil {
			return err
		}
		n.nlink++
		n.ctime = time.Now()
		return nil
	})
}

// RenameTo moves the entry name to the entry newname of to.
func (d *memDir) RenameTo(name string, to TreeDir, newname string) error {
	return d.at("rename", name, func(n *memNode) error {
		t, ok := to.(*memDir)
		switch {
		case !ok || t.m.memTree != d.m.memTree:
			return syscall.EXDEV
		case n == nil:
			return fs.ErrNotExist
		}
		old, err := t.child("rename", newname)
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		switch {
		case old == n:
			return nil
		case !d.m.can(d.n, permWrite) || !d.m.can(t.n, permWrite):
			return syscall.EACCES
		case n.isDir() && n.holds(t.n):
			return fs.ErrInvalid
		case old != nil:
			if err := d.m.unlink(t.n, newname, n.isDir()); err != nil {
				return err
			}
		}
		delete(d.n.children, name)
		delete(d.n.order, name)
		d.m.add(t.n, newname, n)
		d.n.touch()
		t.n.touch()
		n.ctime = time.Now()
		return nil
	})
}
