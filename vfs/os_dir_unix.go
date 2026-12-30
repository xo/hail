//go:build unix && !wasip2

package vfs

import (
	"errors"
	"io/fs"
	"os"
	"strings"
	"time"

	"golang.org/x/sys/unix"
)

// This file holds OpenDir of the os backend on Unix, with the system calls
// that end in "at". TinyGo 0.45 has no os.Root, so the backend calls them
// itself. It is part of the os backend. See os.go.

// openDirFlags are the flags of each directory that OpenDir opens.
const openDirFlags = unix.O_RDONLY | unix.O_DIRECTORY | unix.O_NOFOLLOW | unix.O_CLOEXEC

// OpenDir opens the named directory, and refuses a symbolic link in the last
// element.
func (f *osFS) OpenDir(name string) (Dir, error) {
	p, err := f.path("opendir", name)
	if err != nil {
		return nil, err
	}
	return openDirAt(unix.AT_FDCWD, p, name, p)
}

// openDirAt opens the directory p relative to the directory dirfd, and
// names it name in errors. abs is its path at that time.
func openDirAt(dirfd int, p, name, abs string) (Dir, error) {
	var fd int
	var err error
	for {
		fd, err = unix.Openat(dirfd, p, openDirFlags, 0)
		if err != unix.EINTR {
			break
		}
	}
	if err != nil {
		if err == unix.ENOTDIR || err == unix.ELOOP || err == unix.EMLINK || err == errNoFollow {
			// For a link with O_DIRECTORY and O_NOFOLLOW, Linux gives
			// ENOTDIR, FreeBSD and DragonFly BSD give EMLINK, and NetBSD
			// gives EFTYPE. The caller wants to know it was a link.
			var st unix.Stat_t
			if unix.Fstatat(dirfd, p, &st, unix.AT_SYMLINK_NOFOLLOW) == nil && st.Mode&unix.S_IFMT == unix.S_IFLNK {
				err = unix.ELOOP
			}
		}
		return nil, &fs.PathError{Op: "opendir", Path: name, Err: err}
	}
	return &osDir{fd: fd, file: os.NewFile(uintptr(fd), name), name: name, path: abs}, nil
}

// osDir is a directory of the os backend that is open.
type osDir struct {
	fd   int
	file *os.File
	name string
	// path is the path that opened the directory. Another directory can
	// have it by now.
	path string
	// closed is set by Close, so that an entry does not call lstat on a
	// descriptor that the system can give to another file.
	closed bool
}

// element checks that name is one element of a name.
func element(op, name string) error {
	if name == "" || name == "." || name == ".." || strings.IndexByte(name, '/') >= 0 || strings.IndexByte(name, 0) >= 0 {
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
	var st unix.Stat_t
	if err := unix.Fstat(d.fd, &st); err != nil {
		return nil, &fs.PathError{Op: "stat", Path: d.name, Err: err}
	}
	return newStatInfo(d.name, &st), nil
}

// ReadDir returns the entries of the directory, in the order of readdir(3).
// Each entry has the kind that readdir gives, and calls lstat only for an
// entry whose kind readdir does not know, or when its Info is called.
func (d *osDir) ReadDir() ([]fs.DirEntry, error) {
	recs, ok, err := readDirents(d.fd)
	if !ok {
		return d.readDirStat()
	}
	if err != nil {
		return nil, &fs.PathError{Op: "readdir", Path: d.name, Err: err}
	}
	entries := make([]fs.DirEntry, 0, len(recs))
	for _, r := range recs {
		if r.known {
			entries = append(entries, &osDirEntry{dir: d, name: r.name, typ: r.typ})
			continue
		}
		info, err := d.Lstat(r.name)
		switch {
		case err == nil:
			entries = append(entries, fs.FileInfoToDirEntry(info))
		case errors.Is(err, unix.ENOENT):
			// The entry went away after the read.
		default:
			entries = append(entries, &direntOnly{name: r.name, err: err})
		}
	}
	return entries, nil
}

// readDirStat returns the entries of the directory, with the information
// of each from lstat, on a system whose records of readdir hold no kind.
func (d *osDir) readDirStat() ([]fs.DirEntry, error) {
	if _, err := d.file.Seek(0, 0); err != nil {
		return nil, &fs.PathError{Op: "readdir", Path: d.name, Err: err}
	}
	names, err := d.file.Readdirnames(-1)
	if err != nil {
		return nil, fixErr(err, d.name)
	}
	entries := make([]fs.DirEntry, 0, len(names))
	var types map[string]fs.FileMode
	for _, n := range names {
		info, err := d.Lstat(n)
		switch {
		case err == nil:
			entries = append(entries, fs.FileInfoToDirEntry(info))
		case errors.Is(err, unix.ENOENT):
			// The entry went away after the read.
		default:
			// lstat fails in a directory that can be read but not
			// searched. The entry keeps the kind that readdir gives.
			if types == nil {
				types = direntTypes(d.fd)
			}
			entries = append(entries, &direntOnly{name: n, typ: types[n], err: err})
		}
	}
	return entries, nil
}

// osDirEntry is an entry of a directory of the os backend, with the kind
// that readdir gave. Its Info calls lstat in the directory, which must
// still be open.
type osDirEntry struct {
	dir  *osDir
	name string
	typ  fs.FileMode
}

// Name returns the name of the entry.
func (e *osDirEntry) Name() string { return e.name }

// IsDir reports whether readdir gave the entry as a directory.
func (e *osDirEntry) IsDir() bool { return e.typ.IsDir() }

// Type returns the kind of the entry that readdir gave.
func (e *osDirEntry) Type() fs.FileMode { return e.typ }

// Info returns the information of the entry from lstat. It fails with an
// error that wraps [fs.ErrClosed] after the directory is closed.
func (e *osDirEntry) Info() (fs.FileInfo, error) {
	if e.dir.closed {
		return nil, &fs.PathError{Op: "lstat", Path: e.name, Err: fs.ErrClosed}
	}
	return e.dir.Lstat(e.name)
}

// direntOnly is an entry of a directory whose information lstat did not
// give. It has the name and the kind that readdir gives.
type direntOnly struct {
	name string
	typ  fs.FileMode
	err  error
}

// Name returns the name of the entry.
func (e *direntOnly) Name() string { return e.name }

// IsDir reports whether readdir gave the entry as a directory.
func (e *direntOnly) IsDir() bool { return e.typ.IsDir() }

// Type returns the kind of the entry that readdir gave. It is 0, a regular
// file, when readdir did not give one.
func (e *direntOnly) Type() fs.FileMode { return e.typ }

// Info returns the error of lstat.
func (e *direntOnly) Info() (fs.FileInfo, error) { return nil, e.err }

// Lstat returns the information of the entry name.
func (d *osDir) Lstat(name string) (fs.FileInfo, error) {
	if err := ownElement("lstat", name); err != nil {
		return nil, err
	}
	var st unix.Stat_t
	if err := unix.Fstatat(d.fd, name, &st, unix.AT_SYMLINK_NOFOLLOW); err != nil {
		return nil, &fs.PathError{Op: "lstat", Path: name, Err: err}
	}
	return newStatInfo(name, &st), nil
}

// OpenDir opens the directory name in d.
func (d *osDir) OpenDir(name string) (Dir, error) {
	if err := element("opendir", name); err != nil {
		return nil, err
	}
	return openDirAt(d.fd, name, name, d.path+"/"+name)
}

// Remove removes the entry name.
func (d *osDir) Remove(name string, dir bool) error {
	if err := element("remove", name); err != nil {
		return err
	}
	flags := 0
	if dir {
		flags = unix.AT_REMOVEDIR
	}
	if err := unix.Unlinkat(d.fd, name, flags); err != nil {
		return &fs.PathError{Op: "remove", Path: name, Err: err}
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
	if err := unix.Renameat(d.fd, oldname, d.fd, newname); err != nil {
		return &fs.PathError{Op: "rename", Path: oldname, Err: err}
	}
	return nil
}

// Chmod sets the mode of the entry name. It fails on a symbolic link.
func (d *osDir) Chmod(name string, mode fs.FileMode) error {
	if name == "." {
		if err := unix.Fchmod(d.fd, unixMode(mode)); err != nil {
			return &fs.PathError{Op: "chmod", Path: name, Err: err}
		}
		return nil
	}
	if err := element("chmod", name); err != nil {
		return err
	}
	info, err := d.Lstat(name)
	if err != nil {
		return err
	}
	if info.Mode()&fs.ModeSymlink != 0 {
		return &fs.PathError{Op: "chmod", Path: name, Err: unix.ELOOP}
	}
	// The flag keeps the change off the target of a link that another user
	// puts here after the call of Lstat. Linux has it since release 6.6.
	err = unix.Fchmodat(d.fd, name, unixMode(mode), unix.AT_SYMLINK_NOFOLLOW)
	if err == unix.EOPNOTSUPP || err == unix.ENOSYS || err == unix.EINVAL {
		err = unix.Fchmodat(d.fd, name, unixMode(mode), 0)
	}
	if err != nil {
		return &fs.PathError{Op: "chmod", Path: name, Err: err}
	}
	return nil
}

// Lchown sets the owner and the group of the entry name.
func (d *osDir) Lchown(name string, uid, gid int) error {
	if name == "." {
		if err := unix.Fchown(d.fd, uid, gid); err != nil {
			return &fs.PathError{Op: "lchown", Path: name, Err: err}
		}
		return nil
	}
	if err := element("lchown", name); err != nil {
		return err
	}
	if err := unix.Fchownat(d.fd, name, uid, gid, unix.AT_SYMLINK_NOFOLLOW); err != nil {
		return &fs.PathError{Op: "lchown", Path: name, Err: err}
	}
	return nil
}

// Close closes the directory.
func (d *osDir) Close() error {
	d.closed = true
	return d.file.Close()
}

// unixMode returns the permission and special bits of mode, as chmod(2)
// takes them.
func unixMode(mode fs.FileMode) uint32 {
	m := uint32(mode.Perm())
	if mode&fs.ModeSetuid != 0 {
		m |= unix.S_ISUID
	}
	if mode&fs.ModeSetgid != 0 {
		m |= unix.S_ISGID
	}
	if mode&fs.ModeSticky != 0 {
		m |= unix.S_ISVTX
	}
	return m
}

// statInfo is the information of a file from a unix.Stat_t.
type statInfo struct {
	name string
	size int64
	mode fs.FileMode
	stat FileStat
}

// newStatInfo returns the information of the file name from st.
func newStatInfo(name string, st *unix.Stat_t) *statInfo {
	m := fs.FileMode(st.Mode & 0o777)
	switch st.Mode & unix.S_IFMT {
	case unix.S_IFDIR:
		m |= fs.ModeDir
	case unix.S_IFLNK:
		m |= fs.ModeSymlink
	case unix.S_IFIFO:
		m |= fs.ModeNamedPipe
	case unix.S_IFSOCK:
		m |= fs.ModeSocket
	case unix.S_IFCHR:
		m |= fs.ModeDevice | fs.ModeCharDevice
	case unix.S_IFBLK:
		m |= fs.ModeDevice
	}
	if st.Mode&unix.S_ISUID != 0 {
		m |= fs.ModeSetuid
	}
	if st.Mode&unix.S_ISGID != 0 {
		m |= fs.ModeSetgid
	}
	if st.Mode&unix.S_ISVTX != 0 {
		m |= fs.ModeSticky
	}
	return &statInfo{
		name: name,
		size: st.Size,
		mode: m,
		stat: FileStat{
			Dev:     uint64(st.Dev),
			Ino:     uint64(st.Ino),
			Nlink:   uint64(st.Nlink),
			UID:     int(st.Uid),
			GID:     int(st.Gid),
			Rdev:    uint64(st.Rdev),
			Blocks:  int64(st.Blocks),
			Blksize: int64(st.Blksize),
			Atime:   time.Unix(st.Atim.Unix()),
			Mtime:   time.Unix(st.Mtim.Unix()),
			Ctime:   time.Unix(st.Ctim.Unix()),
		},
	}
}

// Name returns the last element of the name of the file.
func (i *statInfo) Name() string { return i.name }

// Size returns the length of the file.
func (i *statInfo) Size() int64 { return i.size }

// Mode returns the mode of the file.
func (i *statInfo) Mode() fs.FileMode { return i.mode }

// ModTime returns the time of the last modification.
func (i *statInfo) ModTime() time.Time { return i.stat.Mtime }

// IsDir reports whether the file is a directory.
func (i *statInfo) IsDir() bool { return i.mode.IsDir() }

// Sys returns the details of the file, a *[FileStat].
func (i *statInfo) Sys() any { return &i.stat }
