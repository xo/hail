//go:build !tinygo && !js && !wasip1

// Package host holds what the guests of hail share (D52): the end of a guest
// that is not a process of its own, and the path that runs a guest again. It also
// gives python and perl (D65) the files and the time zone of a system that their
// modules do not know.
//
// The interpreters name a path as Unix does. On Windows, the modules open
// such a path on the current drive, so /c/x is C:\c\x there. The shell gives
// a guest the paths of D36, in which /c/x is C:\x. FS opens those.
package host

import (
	"errors"
	"io/fs"
	"os"
	"runtime"
	"strings"
	"syscall"
	"time"

	"github.com/xo/hail/vfs"
)

// hostWindows is true when hail runs on Windows.
const hostWindows = runtime.GOOS == "windows"

// FS holds the files of a namespace under names with no leading slash, as
// the runtimes of the guests name them. The empty name and "." are the root.
type FS struct {
	NS vfs.Namespace
}

// resolve returns the file system and the name of name.
func (f FS) resolve(name string) (fs.FS, string, error) {
	if name == "." {
		name = ""
	}
	if hostWindows {
		if p := drivePath(name); p != "" {
			return f.NS.Resolve(p)
		}
	}
	return f.NS.Resolve("/" + name)
}

// drivePath returns the path of Windows at the end of name, as in C:/x of
// c/dir/C:/x, or "". The interpreters take a path of Windows for a relative
// one, and put their directory before it. No name of a file on Windows holds
// a ":", so the path is never the name of a file.
func drivePath(name string) string {
	for i := strings.LastIndexByte(name, ':'); i > 0; i = strings.LastIndexByte(name[:i], ':') {
		p := name[i-1:]
		if (i == 1 || name[i-2] == '/') && vfs.HasDrive(p) {
			return strings.ReplaceAll(p, `\`, "/")
		}
	}
	return ""
}

// OpenFile opens the file name. The file is an [*os.File], which both
// runtimes read as a file of the system.
func (f FS) OpenFile(name string, flag int, perm os.FileMode) (*os.File, error) {
	fsys, n, err := f.resolve(name)
	if err != nil {
		return nil, err
	}
	// perl -i replaces a file that it still reads.
	file, err := vfs.OpenFile(fsys, n, flag|vfs.O_SHARE_DELETE, perm)
	if err != nil {
		return nil, err
	}
	if t, ok := file.(*vfs.TTY); ok && flag&(os.O_WRONLY|os.O_RDWR) != os.O_RDWR {
		// The terminal of Windows is one file in each direction. The runtimes
		// take no file with two handles.
		of, _ := t.ProgramFile()
		return of, nil
	}
	of, ok := file.(*os.File)
	if !ok {
		return nil, errors.Join(&fs.PathError{Op: "open", Path: name, Err: errors.ErrUnsupported}, file.Close())
	}
	return of, nil
}

// Mkdir creates the directory name.
func (f FS) Mkdir(name string, perm os.FileMode) error {
	fsys, n, err := f.resolve(name)
	if err != nil {
		return err
	}
	return vfs.Mkdir(fsys, n, perm)
}

// Chmod sets the mode of the file name.
func (f FS) Chmod(name string, mode os.FileMode) error {
	fsys, n, err := f.resolve(name)
	if err != nil {
		return err
	}
	return vfs.Chmod(fsys, n, mode)
}

// Chown sets the owner of the file name, and follows a symbolic link.
func (f FS) Chown(name string, uid, gid int) error {
	fsys, n, err := f.resolve(name)
	if err != nil {
		return err
	}
	return vfs.Chown(fsys, n, uid, gid)
}

// Lchown sets the owner of the file name, and not that of the file that a
// symbolic link names.
func (f FS) Lchown(name string, uid, gid int) error {
	fsys, n, err := f.resolve(name)
	if err != nil {
		return err
	}
	return vfs.Lchown(fsys, n, uid, gid)
}

// Chtimes sets the times of the file name, and follows a symbolic link.
func (f FS) Chtimes(name string, atime, mtime time.Time) error {
	return f.chtimes(name, atime, mtime, true)
}

// Lchtimes sets the times of the file name, and not those of the file that a
// symbolic link names.
func (f FS) Lchtimes(name string, atime, mtime time.Time) error {
	return f.chtimes(name, atime, mtime, false)
}

func (f FS) chtimes(name string, atime, mtime time.Time, follow bool) error {
	fsys, n, err := f.resolve(name)
	if err != nil {
		return err
	}
	return vfs.Chtimes(fsys, n, atime, mtime, follow)
}

// Remove removes the file or the empty directory name.
func (f FS) Remove(name string) error {
	fsys, n, err := f.resolve(name)
	if err != nil {
		return err
	}
	return vfs.Remove(fsys, n)
}

// Unlink removes the file name, and fails with EISDIR for a directory.
func (f FS) Unlink(name string) error {
	fi, err := f.Lstat(name)
	if err != nil {
		return err
	}
	if fi.IsDir() {
		return &fs.PathError{Op: "unlink", Path: name, Err: syscall.EISDIR}
	}
	return f.Remove(name)
}

// Rmdir removes the empty directory name, and fails with ENOTDIR for any
// other file.
func (f FS) Rmdir(name string) error {
	fi, err := f.Lstat(name)
	if err != nil {
		return err
	}
	if !fi.IsDir() {
		return &fs.PathError{Op: "rmdir", Path: name, Err: syscall.ENOTDIR}
	}
	return f.Remove(name)
}

// pair returns the file system that holds both names, and their names in it.
// It fails with EXDEV when they are on two volumes.
func (f FS) pair(op, oldName, newName string) (fs.FS, string, string, error) {
	a, oldN, err := f.resolve(oldName)
	if err != nil {
		return nil, "", "", err
	}
	b, newN, err := f.resolve(newName)
	if err != nil {
		return nil, "", "", err
	}
	if a != b {
		return nil, "", "", &os.LinkError{Op: op, Old: oldName, New: newName, Err: syscall.EXDEV}
	}
	return a, oldN, newN, nil
}

// Rename moves the file oldName to newName.
func (f FS) Rename(oldName, newName string) error {
	fsys, a, b, err := f.pair("rename", oldName, newName)
	if err != nil {
		return err
	}
	return vfs.Rename(fsys, a, b)
}

// Link makes newName a hard link to oldName.
func (f FS) Link(oldName, newName string) error {
	fsys, a, b, err := f.pair("link", oldName, newName)
	if err != nil {
		return err
	}
	return vfs.Link(fsys, a, b)
}

// Symlink makes newName a symbolic link with the text target.
func (f FS) Symlink(target, newName string) error {
	fsys, n, err := f.resolve(newName)
	if err != nil {
		return err
	}
	return vfs.Symlink(fsys, target, n)
}

// Readlink returns the text of the symbolic link name.
func (f FS) Readlink(name string) (string, error) {
	fsys, n, err := f.resolve(name)
	if err != nil {
		return "", err
	}
	return fs.ReadLink(fsys, n)
}

// Stat returns the information of the file name, and follows a symbolic link.
func (f FS) Stat(name string) (os.FileInfo, error) {
	fsys, n, err := f.resolve(name)
	if err != nil {
		return nil, err
	}
	return fs.Stat(fsys, n)
}

// Lstat returns the information of the file name, and does not follow a
// symbolic link.
func (f FS) Lstat(name string) (os.FileInfo, error) {
	fsys, n, err := f.resolve(name)
	if err != nil {
		return nil, err
	}
	return fs.Lstat(fsys, n)
}

// Close does nothing, because FS holds nothing open.
func (f FS) Close() error { return nil }
