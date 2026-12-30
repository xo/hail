package vfs

import (
	"io/fs"
	"time"
)

// TreeDir is a [Dir] that also makes and moves entries, so that a program
// that writes a tree never leaves it. Each name is one element, and no
// method follows a symbolic link in it. rsync writes its target with it,
// because the names and the links of the tree come from another host.
//
// The errors are of type [*fs.PathError], with the name as it was given. A
// method that the system lacks fails with an error that wraps
// [errors.ErrUnsupported].
type TreeDir interface {
	Dir
	// OpenFile opens the entry name, as [OpenFileFS.OpenFile] does. It fails
	// with an error that wraps [syscall.ELOOP] on a symbolic link.
	OpenFile(name string, flag int, perm fs.FileMode) (File, error)
	// Mkdir makes the directory name with the mode perm.
	Mkdir(name string, perm fs.FileMode) error
	// ReadLink returns the text of the symbolic link name.
	ReadLink(name string) (string, error)
	// Symlink makes name a symbolic link to the text oldname.
	Symlink(oldname, name string) error
	// Mknod makes the special file name, as [MknodFS.Mknod] does.
	Mknod(name string, mode fs.FileMode, dev uint64) error
	// Chtimes sets the times of the entry name itself, as
	// [ChtimesFS.Chtimes] does without follow. The name "." stands for the
	// directory itself.
	Chtimes(name string, atime, mtime time.Time) error
	// LinkTo makes the entry newname of to a hard link to the entry name.
	// The two directories are of one backend.
	LinkTo(name string, to TreeDir, newname string) error
	// RenameTo moves the entry name to the entry newname of to, and
	// replaces it, as [RenameFS.Rename] does.
	RenameTo(name string, to TreeDir, newname string) error
}

// TreeDirOf returns d as a [TreeDir]. ok is false when the backend of d
// cannot make entries in an open directory.
func TreeDirOf(d Dir) (t TreeDir, ok bool) {
	t, ok = d.(TreeDir)
	return t, ok
}
