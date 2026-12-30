//go:build windows

package vfs

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

// This file holds OpenDir of the os backend on Windows, on os.Root (W84). A
// Root holds a handle of its directory and finds each name relative to it,
// as the system calls that end in "at" do on Unix (D56). A Root follows a
// symbolic link inside its directory, so each method reads the kind of the
// entry with Lstat before it acts on it. A link that takes the place of a
// directory between the two steps is not found. It is part of the os
// backend. See os.go.

// OpenDir opens the named directory, and refuses a symbolic link in the last
// element.
func (f *osFS) OpenDir(name string) (Dir, error) {
	if f.device {
		// No directory holds the device, so a caller names it itself.
		return nil, unsupported("opendir", name)
	}
	p, err := f.path("opendir", name)
	if err != nil {
		return nil, err
	}
	info, err := os.Lstat(p)
	if err != nil {
		return nil, dirErr("opendir", name, err)
	}
	if err := dirKind("opendir", name, info); err != nil {
		return nil, err
	}
	r, err := openRoot(p)
	if err != nil {
		return nil, dirErr("opendir", name, err)
	}
	return &osDir{root: r, name: name, path: p}, nil
}

// openRoot opens the directory p as a Root through a Root of its parent.
// os.OpenRoot opens p without the share mode FILE_SHARE_DELETE, so that
// no one can remove p while the Root is open, as a recursive removal does
// when it has removed what p holds. Root.OpenRoot shares the delete. A
// root of a drive has no parent, and opens with os.OpenRoot.
func openRoot(p string) (*os.Root, error) {
	dir, base := filepath.Split(filepath.Clean(p))
	if base == "" || base == "." || base == ".." || dir == "" {
		return os.OpenRoot(p)
	}
	parent, err := os.OpenRoot(dir)
	if err != nil {
		return os.OpenRoot(p)
	}
	defer parent.Close()
	return parent.OpenRoot(base)
}

// dirKind fails with ELOOP when info is a symbolic link, and with ENOTDIR
// when it is not a directory.
func dirKind(op, name string, info fs.FileInfo) error {
	switch {
	case info.Mode()&fs.ModeSymlink != 0:
		return &fs.PathError{Op: op, Path: name, Err: syscall.ELOOP}
	case !info.IsDir():
		return &fs.PathError{Op: op, Path: name, Err: syscall.ENOTDIR}
	}
	return nil
}

// dirErr returns the error err of the operation op on the entry name, as an
// [*fs.PathError] with the error number of Unix where Windows has another.
func dirErr(op, name string, err error) error {
	var pe *fs.PathError
	if errors.As(err, &pe) {
		err = pe.Err
	}
	return &fs.PathError{Op: op, Path: name, Err: unixErrno(err)}
}

// osDir is a directory of the os backend that is open.
type osDir struct {
	root *os.Root
	name string
	// path is the path of Windows of the directory, for the key of
	// [FileID].
	path string
}

// element checks that name is one element of a name.
func element(op, name string) error {
	if name == "" || name == "." || name == ".." || strings.ContainsAny(name, "/\\\x00") {
		return &fs.PathError{Op: op, Path: name, Err: fs.ErrInvalid}
	}
	return nil
}

// ownElement does the same for a method that also takes ".", the directory
// itself.
func ownElement(op, name string) error {
	if name == "." {
		return nil
	}
	return element(op, name)
}

// Stat returns the information of the directory.
func (d *osDir) Stat() (fs.FileInfo, error) {
	info, err := d.root.Stat(".")
	if err != nil {
		return nil, dirErr("stat", d.name, err)
	}
	return withID(info, d.path, true), nil
}

// ReadDir returns the entries of the directory, in the order that Windows
// gives them.
func (d *osDir) ReadDir() ([]fs.DirEntry, error) {
	f, err := d.root.Open(".")
	if err != nil {
		return nil, dirErr("readdir", d.name, err)
	}
	defer f.Close()
	entries, err := f.ReadDir(-1)
	if err != nil {
		return nil, dirErr("readdir", d.name, err)
	}
	return withIDs(entries, d.path), nil
}

// Lstat returns the information of the entry name, and does not follow a
// symbolic link.
func (d *osDir) Lstat(name string) (fs.FileInfo, error) {
	if err := ownElement("lstat", name); err != nil {
		return nil, err
	}
	info, err := d.root.Lstat(name)
	if err != nil {
		return nil, dirErr("lstat", name, err)
	}
	return withID(info, filepath.Join(d.path, name), false), nil
}

// OpenDir opens the directory name in d.
func (d *osDir) OpenDir(name string) (Dir, error) {
	info, err := d.Lstat(name)
	if err != nil {
		return nil, dirErr("opendir", name, err)
	}
	if err := dirKind("opendir", name, info); err != nil {
		return nil, err
	}
	r, err := d.root.OpenRoot(name)
	if err != nil {
		return nil, dirErr("opendir", name, err)
	}
	return &osDir{root: r, name: name, path: filepath.Join(d.path, name)}, nil
}

// Remove removes the entry name: a directory when dir is true, which
// fails with ENOTDIR on another kind, and another kind of file when dir is
// false, which fails with EISDIR on a directory, as unlinkat(2) does.
// Windows refuses to remove a file with the attribute read-only, which
// unlinkat removes, so Remove clears it first.
func (d *osDir) Remove(name string, dir bool) error {
	info, err := d.Lstat(name)
	if err != nil {
		return dirErr("remove", name, err)
	}
	switch {
	case dir && !info.IsDir():
		return &fs.PathError{Op: "remove", Path: name, Err: syscall.ENOTDIR}
	case !dir && info.IsDir():
		return &fs.PathError{Op: "remove", Path: name, Err: syscall.EISDIR}
	}
	err = d.root.Remove(name)
	if errors.Is(err, fs.ErrPermission) && info.Mode().IsRegular() && info.Mode().Perm()&0o200 == 0 {
		if d.root.Chmod(name, info.Mode().Perm()|0o200) == nil {
			if err = d.root.Remove(name); err != nil {
				_ = d.root.Chmod(name, info.Mode().Perm())
			}
		}
	}
	if err != nil {
		return dirErr("remove", name, err)
	}
	return nil
}

// Rename gives the entry oldname the name newname.
func (d *osDir) Rename(oldname, newname string) error {
	for _, name := range []string{oldname, newname} {
		if err := element("rename", name); err != nil {
			return err
		}
	}
	if err := d.root.Rename(oldname, newname); err != nil {
		return dirErr("rename", oldname, err)
	}
	return nil
}

// Chmod sets the mode of the entry name. It fails on a symbolic link.
// Windows keeps only the bit that allows the owner to write, as the
// attribute read-only.
func (d *osDir) Chmod(name string, mode fs.FileMode) error {
	info, err := d.Lstat(name)
	if err != nil {
		return dirErr("chmod", name, err)
	}
	if info.Mode()&fs.ModeSymlink != 0 {
		return &fs.PathError{Op: "chmod", Path: name, Err: syscall.ELOOP}
	}
	if err := d.root.Chmod(name, mode); err != nil {
		return dirErr("chmod", name, err)
	}
	return nil
}

// Lchown fails: Windows has no owners of Unix.
func (d *osDir) Lchown(name string, _, _ int) error {
	if err := ownElement("lchown", name); err != nil {
		return err
	}
	return unsupported("lchown", name)
}

// Close closes the directory.
func (d *osDir) Close() error {
	return d.root.Close()
}
