//go:build !windows

package vfs

import (
	"io/fs"
	"os"
	"time"
)

// linkText returns the text of a symbolic link as os.Readlink gives it.
func linkText(target string) string {
	return target
}

// openShared opens the file p, which others can remove while it is open.
func openShared(p string, flag int, perm fs.FileMode) (*os.File, error) {
	return os.OpenFile(p, flag, perm)
}

// remove removes the file p.
func remove(p string) error {
	return os.Remove(p)
}

// symlink makes p a symbolic link to the text oldname.
func symlink(oldname, p string) error {
	return os.Symlink(oldname, p)
}

// exclErr returns the error err of an open.
func exclErr(err error, _ int) error {
	return err
}

// unixErrno returns err.
func unixErrno(err error) error {
	return err
}

// lchtimes fails with an error that wraps [errors.ErrUnsupported]: these
// systems give the backend no way to set the times of a link itself.
func lchtimes(_, name string, _, _ time.Time) error {
	return unsupported("chtimes", name)
}
