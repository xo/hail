//go:build windows

package vfs

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
	"time"

	"golang.org/x/sys/windows"
)

// This file holds what the backend on os does about the rules of Windows
// that differ from those of Unix.

// linkText returns the text of a symbolic link as os.Readlink gives it,
// with "/" in place of each "\". os.Symlink on Windows stores the text
// with "\", and the shell and the applets write paths with "/".
func linkText(target string) string {
	return filepath.ToSlash(target)
}

// rename moves the file oldp to newp. Windows refuses to replace a file
// that has the attribute read-only, where Unix replaces it. rename then
// clears the attribute and tries once more. When that fails too, the
// attribute comes back.
func rename(oldp, newp string) error {
	err := os.Rename(oldp, newp)
	if !errors.Is(err, fs.ErrPermission) {
		return err
	}
	fi, serr := os.Lstat(newp)
	if serr != nil || !fi.Mode().IsRegular() || fi.Mode().Perm()&0o200 != 0 {
		return err
	}
	if os.Chmod(newp, fi.Mode().Perm()|0o200) != nil {
		return err
	}
	if rerr := os.Rename(oldp, newp); rerr != nil {
		_ = os.Chmod(newp, fi.Mode().Perm())
		return rerr
	}
	return nil
}

// remove removes the file p. Windows refuses to remove a file that has the
// attribute read-only, which unlink(2) removes. remove then clears the
// attribute and tries once more.
func remove(p string) error {
	err := os.Remove(p)
	if !errors.Is(err, fs.ErrPermission) {
		return err
	}
	fi, serr := os.Lstat(p)
	if serr != nil || !fi.Mode().IsRegular() || fi.Mode().Perm()&0o200 != 0 {
		return err
	}
	if os.Chmod(p, fi.Mode().Perm()|0o200) != nil {
		return err
	}
	if rerr := os.Remove(p); rerr != nil {
		_ = os.Chmod(p, fi.Mode().Perm())
		return rerr
	}
	return nil
}

// symlink makes p a symbolic link to the text oldname. Windows refuses a
// link over a directory with ERROR_ACCESS_DENIED, where symlink(2) gives
// EEXIST for any name that exists.
func symlink(oldname, p string) error {
	err := os.Symlink(oldname, p)
	if errors.Is(err, fs.ErrPermission) {
		if _, serr := os.Lstat(p); serr == nil {
			if le, ok := errors.AsType[*os.LinkError](err); ok {
				le.Err = syscall.EEXIST
			}
		}
	}
	return err
}

// exclErr returns the error err of an open with the flags flag. With
// O_CREATE and O_EXCL, Go on Windows gives EISDIR when a directory has the
// name, where Unix gives EEXIST.
func exclErr(err error, flag int) error {
	if flag&(O_CREATE|O_EXCL) != O_CREATE|O_EXCL || !errors.Is(err, syscall.EISDIR) {
		return err
	}
	var pe *fs.PathError
	if errors.As(err, &pe) {
		return &fs.PathError{Op: pe.Op, Path: pe.Path, Err: syscall.EEXIST}
	}
	return syscall.EEXIST
}

// unixErrnos are the errors of Windows that an applet tests for under the
// number of Unix that Go gives to the same error, as in rmdir, which tells
// ENOTEMPTY from other errors. Cygwin maps them in the same way.
var unixErrnos = map[syscall.Errno]syscall.Errno{
	windows.ERROR_PATH_NOT_FOUND:      syscall.ENOENT,
	windows.ERROR_FILE_EXISTS:         syscall.EEXIST,
	windows.ERROR_ALREADY_EXISTS:      syscall.EEXIST,
	windows.ERROR_DIR_NOT_EMPTY:       syscall.ENOTEMPTY,
	windows.ERROR_DIRECTORY:           syscall.ENOTDIR,
	windows.ERROR_NOT_A_REPARSE_POINT: syscall.EINVAL,
}

// unixErrno returns err as the number of Unix of [unixErrnos], or err.
func unixErrno(err error) error {
	if e, ok := err.(syscall.Errno); ok {
		if u, ok := unixErrnos[e]; ok {
			return u
		}
	}
	return err
}

// lchtimes sets the times of the file p, named name, and does not follow a
// symbolic link. A zero time stays as it is.
func lchtimes(p, name string, atime, mtime time.Time) error {
	ptr, err := syscall.UTF16PtrFromString(p)
	if err != nil {
		return &fs.PathError{Op: "chtimes", Path: name, Err: err}
	}
	h, err := windows.CreateFile(ptr, windows.FILE_WRITE_ATTRIBUTES,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, nil,
		windows.OPEN_EXISTING, windows.FILE_FLAG_OPEN_REPARSE_POINT|windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err != nil {
		return &fs.PathError{Op: "chtimes", Path: name, Err: unixErrno(err)}
	}
	defer windows.CloseHandle(h)
	var a, m *windows.Filetime
	if !atime.IsZero() {
		ft := windows.NsecToFiletime(atime.UnixNano())
		a = &ft
	}
	if !mtime.IsZero() {
		ft := windows.NsecToFiletime(mtime.UnixNano())
		m = &ft
	}
	if err := windows.SetFileTime(h, nil, a, m); err != nil {
		return &fs.PathError{Op: "chtimes", Path: name, Err: unixErrno(err)}
	}
	return nil
}
