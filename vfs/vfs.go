package vfs

import (
	"errors"
	"io"
	"io/fs"
	"os"
)

// File is a file that hail opened to read or to write. It is an [fs.File]
// that also takes writes.
//
// A backend can give more methods on its files. The os backend gives an
// [*os.File], and the memory backend gives [io.Seeker], [io.ReaderAt] and
// [fs.ReadDirFile]. Find each method with a type assertion. The process layer
// asserts [*os.File], or a method Fd() uintptr, to hand a real descriptor to
// a child. A file without either goes to a child through a pipe.
type File interface {
	fs.File
	io.Writer
}

// The flags of OpenFile. Each has the value of the flag of the same name in
// the os package, so that the os backend passes a flag on as it is. Exactly
// one of O_RDONLY, O_WRONLY and O_RDWR gives the access mode. The others can
// be added with the operator |.
const (
	// O_RDONLY opens the file to read only.
	O_RDONLY = os.O_RDONLY
	// O_WRONLY opens the file to write only.
	O_WRONLY = os.O_WRONLY
	// O_RDWR opens the file to read and to write.
	O_RDWR = os.O_RDWR
	// O_APPEND makes each write go to the end of the file.
	O_APPEND = os.O_APPEND
	// O_CREATE creates the file if it does not exist.
	O_CREATE = os.O_CREATE
	// O_EXCL, with O_CREATE, fails if the file exists.
	O_EXCL = os.O_EXCL
	// O_SYNC makes each write wait for the storage.
	O_SYNC = os.O_SYNC
	// O_TRUNC sets the size of a regular file to zero when it opens.
	O_TRUNC = os.O_TRUNC
)

// accessModes is the mask of the access mode in a flag of OpenFile.
const accessModes = O_RDONLY | O_WRONLY | O_RDWR

// writeFlags are the flags that need a file system that can write.
const writeFlags = O_WRONLY | O_RDWR | O_APPEND | O_CREATE | O_EXCL | O_TRUNC

// OpenFileFS is a file system that opens a file with flags, to read, to write
// or to create it.
type OpenFileFS interface {
	fs.FS

	// OpenFile opens the named file with flag, a combination of the flags
	// O_RDONLY and the others of this package. If the call creates the file,
	// the file gets the mode perm.
	//
	// perm is the final mode. The interpreter applies the umask of the shell
	// state before it calls OpenFile (D7). The files of the os backend also
	// get the umask of the process from the kernel. W6 settles how hail sets
	// that umask at start-up.
	//
	// If there is an error, it is of type [*fs.PathError].
	OpenFile(name string, flag int, perm fs.FileMode) (File, error)
}

// OpenFile opens the named file in fsys with flag and perm, as
// [OpenFileFS.OpenFile] does.
//
// If fsys is not an [OpenFileFS] and flag only reads, OpenFile opens the file
// with fsys.Open. The returned file fails each write with
// [fs.ErrPermission]. If fsys is not an [OpenFileFS] and flag writes,
// OpenFile returns an [*fs.PathError] that wraps [errors.ErrUnsupported].
func OpenFile(fsys fs.FS, name string, flag int, perm fs.FileMode) (File, error) {
	if o, ok := fsys.(OpenFileFS); ok {
		return o.OpenFile(name, flag, perm)
	}
	if flag&writeFlags != 0 {
		return nil, unsupported("open", name)
	}
	f, err := fsys.Open(name)
	if err != nil {
		return nil, err
	}
	return &readOnlyFile{File: f, name: name}, nil
}

// MkdirFS is a file system that creates directories.
type MkdirFS interface {
	fs.FS

	// Mkdir creates the named directory with the mode perm. The parent must
	// exist. perm is the final mode, as for [OpenFileFS.OpenFile].
	//
	// If there is an error, it is of type [*fs.PathError].
	Mkdir(name string, perm fs.FileMode) error
}

// Mkdir creates the named directory in fsys, as [MkdirFS.Mkdir] does. If fsys
// is not a [MkdirFS], Mkdir returns an [*fs.PathError] that wraps
// [errors.ErrUnsupported].
func Mkdir(fsys fs.FS, name string, perm fs.FileMode) error {
	if m, ok := fsys.(MkdirFS); ok {
		return m.Mkdir(name, perm)
	}
	return unsupported("mkdir", name)
}

// RemoveFS is a file system that removes files and empty directories.
type RemoveFS interface {
	fs.FS

	// Remove removes the named file or empty directory. It does not follow
	// a symbolic link in the last element of name, and so removes the link.
	//
	// If there is an error, it is of type [*fs.PathError].
	Remove(name string) error
}

// Remove removes the named file or empty directory in fsys, as
// [RemoveFS.Remove] does. If fsys is not a [RemoveFS], Remove returns an
// [*fs.PathError] that wraps [errors.ErrUnsupported].
func Remove(fsys fs.FS, name string) error {
	if r, ok := fsys.(RemoveFS); ok {
		return r.Remove(name)
	}
	return unsupported("remove", name)
}

// RenameFS is a file system that renames files.
type RenameFS interface {
	fs.FS

	// Rename moves the file oldname to newname. If newname exists and is not
	// a directory, Rename replaces it. Both names are in the same file
	// system.
	//
	// If there is an error, it is of type [*os.LinkError], which holds both
	// names.
	Rename(oldname, newname string) error
}

// Rename moves the file oldname to newname in fsys, as [RenameFS.Rename]
// does. If fsys is not a [RenameFS], Rename returns an [*fs.PathError] that
// wraps [errors.ErrUnsupported].
func Rename(fsys fs.FS, oldname, newname string) error {
	if r, ok := fsys.(RenameFS); ok {
		return r.Rename(oldname, newname)
	}
	return unsupported("rename", oldname)
}

// SymlinkFS is a file system that creates symbolic links.
type SymlinkFS interface {
	fs.FS

	// Symlink creates newname as a symbolic link to oldname. oldname is the
	// text of the link, as the user wrote it, and not a name of the file
	// system. newname is a name of the file system.
	//
	// If there is an error, it is of type [*os.LinkError], which holds both
	// names.
	Symlink(oldname, newname string) error
}

// Symlink creates newname in fsys as a symbolic link to the text oldname, as
// [SymlinkFS.Symlink] does. If fsys is not a [SymlinkFS], Symlink returns an
// [*fs.PathError] that wraps [errors.ErrUnsupported].
func Symlink(fsys fs.FS, oldname, newname string) error {
	if s, ok := fsys.(SymlinkFS); ok {
		return s.Symlink(oldname, newname)
	}
	return unsupported("symlink", newname)
}

// MkfifoFS is a file system that creates named pipes.
type MkfifoFS interface {
	fs.FS

	// Mkfifo creates the named pipe name with the mode perm, before the
	// umask of the process.
	//
	// If there is an error, it is of type [*fs.PathError].
	Mkfifo(name string, perm fs.FileMode) error
}

// Mkfifo creates the named pipe name in fsys, as [MkfifoFS.Mkfifo] does. If
// fsys is not a [MkfifoFS], Mkfifo returns an [*fs.PathError] that wraps
// [errors.ErrUnsupported].
func Mkfifo(fsys fs.FS, name string, perm fs.FileMode) error {
	if m, ok := fsys.(MkfifoFS); ok {
		return m.Mkfifo(name, perm)
	}
	return unsupported("mkfifo", name)
}

// AccessMode is a set of the permissions that [Access] checks. The value 0
// checks only that the file exists.
type AccessMode uint32

// The bits of an AccessMode. Each has the value of the bit of the same use in
// the system call access of Unix, so that the os backend passes it on as it
// is.
const (
	// AccessExec checks that the user can run the file, or search the
	// directory. test -x checks it.
	AccessExec AccessMode = 1
	// AccessWrite checks that the user can write the file. test -w checks
	// it.
	AccessWrite AccessMode = 2
	// AccessRead checks that the user can read the file. test -r checks it.
	AccessRead AccessMode = 4
)

// AccessFS is a file system that knows the permission rules of its storage.
type AccessFS interface {
	fs.FS

	// Access checks that the user of hail has each permission in mode on the
	// named file. It follows symbolic links. If a permission is missing,
	// Access returns an error that wraps [fs.ErrPermission].
	//
	// If there is an error, it is of type [*fs.PathError].
	Access(name string, mode AccessMode) error
}

// Access checks that the user of hail has each permission in mode on the
// named file in fsys, as [AccessFS.Access] does.
//
// If fsys is not an [AccessFS], Access reads the mode of the file with
// [fs.Stat] and checks the permission bits of the owner. It does not know who
// the owner is.
func Access(fsys fs.FS, name string, mode AccessMode) error {
	if a, ok := fsys.(AccessFS); ok {
		return a.Access(name, mode)
	}
	info, err := fs.Stat(fsys, name)
	if err != nil {
		return err
	}
	return checkMode(info.Mode(), name, mode)
}

// checkMode checks the permission bits of the owner in perm against mode.
func checkMode(perm fs.FileMode, name string, mode AccessMode) error {
	var need fs.FileMode
	if mode&AccessRead != 0 {
		need |= 0o400
	}
	if mode&AccessWrite != 0 {
		need |= 0o200
	}
	if mode&AccessExec != 0 {
		need |= 0o100
	}
	if perm&need != need {
		return &fs.PathError{Op: "access", Path: name, Err: fs.ErrPermission}
	}
	return nil
}

// unsupported returns the error of an operation that the file system does not
// give.
func unsupported(op, name string) error {
	return &fs.PathError{Op: op, Path: name, Err: errors.ErrUnsupported}
}

// readOnlyFile is a file of a file system that cannot write. OpenFile returns
// it for a flag that only reads.
//
// It has the methods Seek, ReadAt and ReadDir whether the file under it has
// them or not. A missing method fails with [errors.ErrUnsupported].
type readOnlyFile struct {
	fs.File
	name string
}

// Write fails, because the file is open to read only.
func (f *readOnlyFile) Write([]byte) (int, error) {
	return 0, &fs.PathError{Op: "write", Path: f.name, Err: fs.ErrPermission}
}

// Seek calls the method Seek of the file under f.
func (f *readOnlyFile) Seek(offset int64, whence int) (int64, error) {
	if s, ok := f.File.(io.Seeker); ok {
		return s.Seek(offset, whence)
	}
	return 0, unsupported("seek", f.name)
}

// ReadAt calls the method ReadAt of the file under f.
func (f *readOnlyFile) ReadAt(p []byte, off int64) (int, error) {
	if r, ok := f.File.(io.ReaderAt); ok {
		return r.ReadAt(p, off)
	}
	return 0, unsupported("read", f.name)
}

// ReadDir calls the method ReadDir of the file under f.
func (f *readOnlyFile) ReadDir(n int) ([]fs.DirEntry, error) {
	if d, ok := f.File.(fs.ReadDirFile); ok {
		return d.ReadDir(n)
	}
	return nil, unsupported("readdir", f.name)
}
