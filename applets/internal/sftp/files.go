package sftp

import (
	"errors"
	"io"
	"io/fs"
	"runtime"
	"strings"
	"syscall"
	"time"

	"github.com/xo/hail/applets/internal/mode"
	"github.com/xo/hail/vfs"
)

// Files is the part of the file system that a [Server] serves, or that a
// [Client] copies from and to.
type Files struct {
	// FS holds the files.
	FS vfs.Namespace
	// Dir is the working directory, which a relative path starts from.
	Dir string
	// Umask is the umask.
	Umask fs.FileMode
	// ForceUmask is true when Umask can allow more than the umask of the
	// process, as after -u of sftp-server. A new file then gets its mode
	// a second time, through chmod.
	ForceUmask bool
}

// cause returns the error inside a *fs.PathError.
func cause(err error) error {
	var pe *fs.PathError
	if errors.As(err, &pe) {
		return pe.Err
	}
	return err
}

// Resolve returns the file system that holds the path p, and the name of p
// in it.
func (f *Files) Resolve(p string) (fs.FS, string, error) {
	if p == "" {
		return nil, "", syscall.ENOENT
	}
	return f.FS.Resolve(vfs.Abs(f.Dir, p))
}

// OpenFile opens the file p, and creates it with the mode perm less the
// umask.
func (f *Files) OpenFile(p string, flag int, perm fs.FileMode) (vfs.File, error) {
	fsys, name, err := f.Resolve(p)
	if err != nil {
		return nil, err
	}
	if strings.HasSuffix(p, "/") {
		// The name of a file with a "/" at its end is an error, which the
		// file system does not see, because Resolve drops the "/".
		fi, err := fs.Stat(fsys, name)
		switch {
		case err != nil && flag&vfs.O_CREATE != 0:
			return nil, syscall.EISDIR
		case err == nil && !fi.IsDir():
			return nil, syscall.ENOTDIR
		}
	}
	perm &^= f.Umask
	created := false
	if f.ForceUmask && flag&vfs.O_CREATE != 0 {
		_, err := fs.Stat(fsys, name)
		created = errors.Is(err, fs.ErrNotExist)
	}
	file, err := vfs.OpenFile(fsys, name, flag, perm)
	if err == nil && created {
		_ = vfs.Chmod(fsys, name, perm)
	}
	return file, err
}

// Open opens the file p to read.
func (f *Files) Open(p string) (vfs.File, error) {
	return f.OpenFile(p, vfs.O_RDONLY, 0)
}

// Stat returns the information of the file p, and follows a link.
func (f *Files) Stat(p string) (fs.FileInfo, error) {
	fsys, name, err := f.Resolve(p)
	if err != nil {
		return nil, err
	}
	fi, err := fs.Stat(fsys, name)
	if err == nil && strings.HasSuffix(p, "/") && !fi.IsDir() {
		return nil, syscall.ENOTDIR
	}
	return fi, err
}

// Lstat returns the information of the file p, and does not follow a link.
func (f *Files) Lstat(p string) (fs.FileInfo, error) {
	if strings.HasSuffix(p, "/") {
		// as lstat(2) does for the name of a directory
		return f.Stat(p)
	}
	fsys, name, err := f.Resolve(p)
	if err != nil {
		return nil, err
	}
	return fs.Lstat(fsys, name)
}

// IsDir reports whether p names a directory, or a link to one.
func (f *Files) IsDir(p string) bool {
	fi, err := f.Stat(p)
	return err == nil && fi.IsDir()
}

// Mkdir creates the directory p with the mode perm less the umask.
func (f *Files) Mkdir(p string, perm fs.FileMode) error {
	fsys, name, err := f.Resolve(p)
	if err != nil {
		return err
	}
	perm &^= f.Umask
	if err := vfs.Mkdir(fsys, name, perm); err != nil {
		return err
	}
	if f.ForceUmask {
		_ = vfs.Chmod(fsys, name, perm)
	}
	return nil
}

// remove removes the file p, or the empty directory p when dir is true, as
// unlink(2) and rmdir(2) do.
func (f *Files) remove(p string, dir bool) error {
	fsys, name, err := f.Resolve(p)
	if err != nil {
		return err
	}
	fi, err := fs.Lstat(fsys, name)
	switch {
	case err != nil:
		return err
	case dir && !fi.IsDir():
		return syscall.ENOTDIR
	case !dir && fi.IsDir():
		return syscall.EISDIR
	}
	return vfs.Remove(fsys, name)
}

// two calls do with the names of the paths oldp and newp in their file
// system, which must be the same one.
func (f *Files) two(oldp, newp string, do func(fsys fs.FS, oldname, newname string) error) error {
	fsys, oldname, err := f.Resolve(oldp)
	if err != nil {
		return err
	}
	fsys2, newname, err := f.Resolve(newp)
	if err != nil {
		return err
	}
	if fsys != fsys2 {
		return syscall.EXDEV
	}
	return do(fsys, oldname, newname)
}

// on calls do with the name of the path p in its file system.
func (f *Files) on(p string, do func(fsys fs.FS, name string) error) error {
	fsys, name, err := f.Resolve(p)
	if err != nil {
		return err
	}
	return do(fsys, name)
}

// Chmod sets the permission bits of the file p to the bits perm of
// chmod(2).
func (f *Files) Chmod(p string, perm uint32) error {
	return f.on(p, func(fsys fs.FS, name string) error {
		return vfs.Chmod(fsys, name, mode.ToFileMode(perm))
	})
}

// Chtimes sets the times of the file p.
func (f *Files) Chtimes(p string, atime, mtime time.Time, follow bool) error {
	return f.on(p, func(fsys fs.FS, name string) error {
		return vfs.Chtimes(fsys, name, atime, mtime, follow)
	})
}

// chown sets the owner and the group of the file p.
func (f *Files) chown(p string, a *Attr, follow bool) error {
	id := func(v uint32) int {
		if v == ^uint32(0) {
			return -1
		}
		return int(v)
	}
	return f.on(p, func(fsys fs.FS, name string) error {
		if follow {
			return vfs.Chown(fsys, name, id(a.UID), id(a.GID))
		}
		return vfs.Lchown(fsys, name, id(a.UID), id(a.GID))
	})
}

// readlink returns the target of the link p.
func (f *Files) readlink(p string) (string, error) {
	fsys, name, err := f.Resolve(p)
	if err != nil {
		return "", err
	}
	return fs.ReadLink(fsys, name)
}

// maxPath is the longest path that realpath gives, and maxLinks the most
// links that it follows.
const (
	maxPath  = 4096
	maxLinks = 33
)

// Realpath returns the path p without links and without the elements "."
// and "..", as sftp_realpath of OpenSSH gives it: the last element does not
// need to exist.
func (f *Files) Realpath(p string) (string, error) {
	if p == "" {
		return "", syscall.ENOENT
	}
	root, left := splitRoot(vfs.Abs(f.Dir, p))
	var done []string
	links := 0
	for left != "" {
		elem, rest, more := strings.Cut(left, "/")
		left = rest
		switch elem {
		case "", ".":
			continue
		case "..":
			if len(done) > 0 {
				done = done[:len(done)-1]
			}
			continue
		}
		cur := root + strings.Join(append(done, elem), "/")
		if len(cur) >= maxPath || len(left) >= maxPath {
			return "", syscall.ENAMETOOLONG
		}
		fi, err := f.Lstat(cur)
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) && !more {
				return cur, nil
			}
			return "", err
		}
		if fi.Mode()&fs.ModeSymlink == 0 {
			done = append(done, elem)
			continue
		}
		if links++; links > maxLinks {
			return "", syscall.ELOOP
		}
		target, err := f.readlink(cur)
		if err != nil {
			return "", err
		}
		if vfs.IsAbs(target) {
			root, target = splitRoot(target)
			done = nil
		}
		if more {
			target += "/" + left
		}
		left = target
	}
	return root + strings.Join(done, "/"), nil
}

// splitRoot splits the absolute path p into its root, such as "/" or "C:/",
// and the rest.
func splitRoot(p string) (root, rest string) {
	i := strings.IndexByte(p, '/')
	if i < 0 {
		return p + "/", ""
	}
	return p[:i+1], p[i+1:]
}

// seek moves the offset of the file file to off.
func seek(file vfs.File, off uint64) error {
	s, ok := file.(io.Seeker)
	if !ok {
		return syscall.ESPIPE
	}
	if off > 1<<63-1 {
		return syscall.EINVAL
	}
	_, err := s.Seek(int64(off), io.SeekStart)
	return err
}

// ChmodFile sets the permission bits of the open file file with the path p
// to the bits perm of chmod(2).
func (f *Files) ChmodFile(file vfs.File, p string, perm uint32) error {
	if o, ok := file.(interface{ Chmod(mode fs.FileMode) error }); ok && runtime.GOOS != "windows" {
		return o.Chmod(mode.ToFileMode(perm))
	}
	return f.Chmod(p, perm)
}

// Truncate sets the size of the open file file.
func Truncate(file vfs.File, size uint64) error {
	t, ok := file.(interface{ Truncate(size int64) error })
	if !ok {
		return errors.ErrUnsupported
	}
	if size > 1<<63-1 {
		return syscall.EINVAL
	}
	return t.Truncate(int64(size))
}

// syncFile writes the open file file to the storage.
func syncFile(file vfs.File) error {
	if s, ok := file.(interface{ Sync() error }); ok {
		return s.Sync()
	}
	return errors.ErrUnsupported
}

// PlainName reports whether name is the plain name of a file in a
// directory: it is not empty, not "." and not "..", and holds no separator
// of a path. On Windows a name also cannot hold a colon or another
// character that Windows gives a meaning, and cannot end with a point or a
// space, which Windows drops.
func PlainName(name string) bool {
	if name == "" || name == "." || name == ".." || strings.ContainsAny(name, "/\x00") {
		return false
	}
	if runtime.GOOS != "windows" {
		return true
	}
	return !strings.ContainsAny(name, `\:*?"<>|`) && !strings.HasSuffix(name, ".") && !strings.HasSuffix(name, " ")
}

// Join returns the path of the file name in the directory dir, as
// sftp_path_append of OpenSSH joins them.
func Join(dir, name string) string {
	if dir == "" || strings.HasSuffix(dir, "/") {
		return dir + name
	}
	return dir + "/" + name
}
