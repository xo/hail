package vfs

import (
	"errors"
	"io/fs"
	"os"
	"time"
)

// This file holds the interfaces that the applets need beyond reading and
// writing (D49, W84): the change of mode, owner and times, hard links,
// device files, truncation, sync, the statistics of a file system, the
// details of a file that stat(2) gives, and operations relative to an open
// directory. Each follows the style of the interfaces in vfs.go: a file
// system gives it or not, and the function of the same name fails with an
// error that wraps [errors.ErrUnsupported] when it does not.

// ChmodFS is a file system that changes the mode of a file.
type ChmodFS interface {
	fs.FS

	// Chmod sets the permission bits of the named file, and its
	// set-user-ID, set-group-ID and sticky bits, to those of mode. It
	// follows symbolic links. The type bits of mode are ignored.
	//
	// If there is an error, it is of type [*fs.PathError].
	Chmod(name string, mode fs.FileMode) error
}

// Chmod sets the mode of the named file in fsys, as [ChmodFS.Chmod] does.
func Chmod(fsys fs.FS, name string, mode fs.FileMode) error {
	if c, ok := fsys.(ChmodFS); ok {
		return c.Chmod(name, mode)
	}
	return unsupported("chmod", name)
}

// ChownFS is a file system that changes the owner and the group of a file.
type ChownFS interface {
	fs.FS

	// Chown sets the user ID and the group ID of the named file. An ID of
	// -1 stays as it is. Chown follows symbolic links.
	//
	// If there is an error, it is of type [*fs.PathError].
	Chown(name string, uid, gid int) error

	// Lchown is Chown, but it changes a symbolic link in the last element
	// of name, and not the file that the link names.
	Lchown(name string, uid, gid int) error
}

// Chown sets the owner and the group of the named file in fsys, as
// [ChownFS.Chown] does.
func Chown(fsys fs.FS, name string, uid, gid int) error {
	if c, ok := fsys.(ChownFS); ok {
		return c.Chown(name, uid, gid)
	}
	return unsupported("chown", name)
}

// Lchown sets the owner and the group of the named file in fsys, as
// [ChownFS.Lchown] does.
func Lchown(fsys fs.FS, name string, uid, gid int) error {
	if c, ok := fsys.(ChownFS); ok {
		return c.Lchown(name, uid, gid)
	}
	return unsupported("lchown", name)
}

// Now is a time for [ChtimesFS.Chtimes] that stands for the time at which
// the file system sets it, as UTIME_NOW does for utimensat(2). A user who can
// write a file and does not own it can set both of its times to Now, and to
// no other time. It is not the time of any clock.
var Now = time.Unix(1<<62, 0)

// isNow reports whether t is [Now].
func isNow(t time.Time) bool {
	return t.Equal(Now)
}

// clockTimes returns atime and mtime, with the time of the clock in place of
// [Now].
func clockTimes(atime, mtime time.Time) (time.Time, time.Time) {
	now := time.Now()
	if isNow(atime) {
		atime = now
	}
	if isNow(mtime) {
		mtime = now
	}
	return atime, mtime
}

// ChtimesFS is a file system that changes the times of a file.
type ChtimesFS interface {
	fs.FS

	// Chtimes sets the time of the last access and the time of the last
	// modification of the named file. A zero time stays as it is, and
	// [Now] is the time at which the file system sets it. When
	// follow is false, Chtimes changes a symbolic link in the last element
	// of name, and not the file that the link names.
	//
	// If there is an error, it is of type [*fs.PathError].
	Chtimes(name string, atime, mtime time.Time, follow bool) error
}

// Chtimes sets the times of the named file in fsys, as [ChtimesFS.Chtimes]
// does.
func Chtimes(fsys fs.FS, name string, atime, mtime time.Time, follow bool) error {
	if c, ok := fsys.(ChtimesFS); ok {
		return c.Chtimes(name, atime, mtime, follow)
	}
	return unsupported("chtimes", name)
}

// LinkFS is a file system that makes hard links.
type LinkFS interface {
	fs.FS

	// Link makes newname a new name of the file oldname. It does not
	// follow a symbolic link in the last element of oldname, as linkat(2)
	// does without AT_SYMLINK_FOLLOW.
	//
	// If there is an error, it is of type [*os.LinkError], which holds both
	// names.
	Link(oldname, newname string) error
}

// Link makes newname a hard link to oldname in fsys, as [LinkFS.Link] does.
func Link(fsys fs.FS, oldname, newname string) error {
	if l, ok := fsys.(LinkFS); ok {
		return l.Link(oldname, newname)
	}
	return &os.LinkError{Op: "link", Old: oldname, New: newname, Err: errors.ErrUnsupported}
}

// MknodFS is a file system that makes special files.
type MknodFS interface {
	fs.FS

	// Mknod makes the named file. The type bits of mode give its kind:
	// [fs.ModeDevice] for a block device, [fs.ModeDevice] with
	// [fs.ModeCharDevice] for a character device, [fs.ModeNamedPipe] for a
	// named pipe, [fs.ModeSocket] for a socket that no process listens on,
	// and none for an empty regular file. dev is the number of the device,
	// as makedev(3) makes it. The permission bits are final, as for
	// [MkdirFS.Mkdir].
	//
	// If there is an error, it is of type [*fs.PathError].
	Mknod(name string, mode fs.FileMode, dev uint64) error
}

// Mknod makes the named special file in fsys, as [MknodFS.Mknod] does.
func Mknod(fsys fs.FS, name string, mode fs.FileMode, dev uint64) error {
	if m, ok := fsys.(MknodFS); ok {
		return m.Mknod(name, mode, dev)
	}
	return unsupported("mknod", name)
}

// TruncateFS is a file system that sets the size of a file.
type TruncateFS interface {
	fs.FS

	// Truncate sets the size of the named regular file to size. It cuts
	// the end, or adds zero bytes. It follows symbolic links.
	//
	// If there is an error, it is of type [*fs.PathError].
	Truncate(name string, size int64) error
}

// Truncate sets the size of the named file in fsys, as
// [TruncateFS.Truncate] does.
func Truncate(fsys fs.FS, name string, size int64) error {
	if t, ok := fsys.(TruncateFS); ok {
		return t.Truncate(name, size)
	}
	return unsupported("truncate", name)
}

// SyncFS is a file system that writes what it holds to its storage.
type SyncFS interface {
	fs.FS

	// Sync writes the data and the metadata that wait in memory to the
	// storage. The os backend writes those of every file system of the
	// system, as sync(2) does.
	Sync() error
}

// Sync writes what fsys holds to its storage, as [SyncFS.Sync] does. A file
// system that is not a [SyncFS] has nothing to write, and Sync returns nil.
func Sync(fsys fs.FS) error {
	if s, ok := fsys.(SyncFS); ok {
		return s.Sync()
	}
	return nil
}

// Statfs holds the statistics of a file system, as statfs(2) gives them.
type Statfs struct {
	// Type is the magic number of the kind of file system, such as
	// 0x01021994 for tmpfs. On macOS and the BSD systems it is the
	// number of f_type, which has no meaning past the running kernel, or
	// 0 where statfs has no such field.
	Type int64
	// TypeName is the name of the kind of file system that the system
	// gives, such as apfs or ufs, from f_fstypename of macOS and the BSD
	// systems, or ntfs on Windows. It is empty on Linux, where Type names
	// the kind.
	TypeName string
	// Bsize is the best size of a transfer, and Frsize is the size of the
	// blocks that Blocks, Bfree and Bavail count.
	Bsize, Frsize int64
	// Blocks is the size of the file system, Bfree the free blocks, and
	// Bavail the free blocks that a user who is not root can use.
	Blocks, Bfree, Bavail uint64
	// Files is the number of inodes, and Ffree the free inodes.
	Files, Ffree uint64
	// Namelen is the longest name of a file.
	Namelen int64
	// ID identifies the file system: the first word of f_fsid of statfs(2)
	// in the high 32 bits and the second in the low 32 bits, as stat -f
	// prints it.
	ID uint64
	// Flags holds the flags of the mount, as ST_RDONLY.
	Flags uint64
	// Source is the device or the server of the file system, and Target
	// the folder that it is mounted on, as f_mntfromname and f_mntonname
	// of macOS and the BSD systems give them. On Windows, Source is the
	// drive, as in C:, and Target its folder in the form of the shell, as
	// in /c. Both are empty where statfs has no such field, as on Linux.
	Source, Target string
}

// StatfsFS is a file system that gives its statistics.
type StatfsFS interface {
	fs.FS

	// Statfs returns the statistics of the file system that holds the
	// named file.
	//
	// If there is an error, it is of type [*fs.PathError].
	Statfs(name string) (Statfs, error)
}

// StatFilesystem returns the statistics of the file system that holds the
// named file in fsys, as [StatfsFS.Statfs] does.
func StatFilesystem(fsys fs.FS, name string) (Statfs, error) {
	if s, ok := fsys.(StatfsFS); ok {
		return s.Statfs(name)
	}
	return Statfs{}, unsupported("statfs", name)
}

// FileStat holds what stat(2) gives about a file beyond [fs.FileInfo].
type FileStat struct {
	// Dev is the device of the file system, and Ino the number of the
	// file in it. Two names with the same Dev and Ino name one file.
	Dev, Ino uint64
	// Nlink is the number of hard links to the file.
	Nlink uint64
	// UID and GID are the owner and the group.
	UID, GID int
	// Rdev is the device that a device file names.
	Rdev uint64
	// Blocks is the number of blocks of 512 bytes that the file takes.
	Blocks int64
	// Blksize is the best size of a transfer.
	Blksize int64
	// Atime, Mtime and Ctime are the times of the last access, of the
	// last change of the data, and of the last change of the inode.
	Atime, Mtime, Ctime time.Time
}

// StatOf returns the details of the file that info describes, from its
// method Sys. It returns false when the backend does not give them, and
// when info is nil.
func StatOf(info fs.FileInfo) (*FileStat, bool) {
	if info == nil {
		return nil, false
	}
	switch s := info.Sys().(type) {
	case *FileStat:
		return s, true
	case nil:
		return nil, false
	}
	return sysStat(info)
}

// SameFile reports whether a and b describe one file. It compares the
// keys of [FileID] when it gives them for both, and asks os.SameFile
// otherwise.
func SameFile(a, b fs.FileInfo) bool {
	if a == nil || b == nil {
		return false
	}
	ka, _, ok1 := FileID(a)
	kb, _, ok2 := FileID(b)
	if ok1 && ok2 {
		return ka == kb
	}
	return osSameFile(plainInfo(a), plainInfo(b))
}

// FileID returns the key of the file that info describes, its device and
// its inode, and its number of links. It reads them from [StatOf], and on
// Windows, where StatOf gives nothing, from the serial number of the volume
// and the index of the file, which the os backend reads when FileID asks
// for them. ok is false when the system gives neither, as for a file that
// went away.
func FileID(info fs.FileInfo) (key [2]uint64, nlink uint64, ok bool) {
	if info == nil {
		return key, 0, false
	}
	if st, ok := StatOf(info); ok {
		return [2]uint64{st.Dev, st.Ino}, st.Nlink, true
	}
	if f, ok := info.(fileIDer); ok {
		return f.fileID()
	}
	return key, 0, false
}

// StatFile returns the information of the open file f, as its method Stat, in a
// form that [FileID] can read on every system. On Windows, Stat of an open file
// gives no key.
func StatFile(f File) (fs.FileInfo, error) {
	info, err := f.Stat()
	if err != nil {
		return nil, err //nolint:wrapcheck // the error of Stat
	}
	return withFileID(info, f), nil
}

// fileIDer is the information of a file that reads its key when it is
// asked, as on Windows.
type fileIDer interface {
	fileID() (key [2]uint64, nlink uint64, ok bool)
}

// DirFS is a file system that opens directories for operations relative to
// them, as openat(2) and the calls that end in "at" do. A walk that changes a
// tree, such as rm -r, uses them so that a symbolic link that replaces a
// directory during the walk does not take it out of the tree (D56).
type DirFS interface {
	fs.FS

	// OpenDir opens the named directory. It fails with an error that wraps
	// [syscall.ELOOP] when the last element of name is a symbolic link,
	// and with [syscall.ENOTDIR] when it is not a directory.
	//
	// If there is an error, it is of type [*fs.PathError].
	OpenDir(name string) (Dir, error)
}

// OpenDir opens the named directory of fsys, as [DirFS.OpenDir] does. It
// never falls back to operations on paths (D56).
func OpenDir(fsys fs.FS, name string) (Dir, error) {
	if d, ok := fsys.(DirFS); ok {
		return d.OpenDir(name)
	}
	return nil, unsupported("opendir", name)
}

// Dir is a directory that is open. The name that each method takes is one
// element, a name in the directory, with no "/". Errors are of type
// [*fs.PathError], with the name as it was given.
type Dir interface {
	// Stat returns the information of the directory itself.
	Stat() (fs.FileInfo, error)
	// ReadDir returns the entries of the directory in the order that
	// readdir(3) gives, as the GNU programs that walk a tree see them. A
	// [Mem] gives the newest entry first, as tmpfs of Linux does. Each
	// entry has the kind of file that readdir gives, where the system
	// gives one, so that a walk calls lstat only where it needs more.
	// The method Info of an entry calls Lstat, and can fail after Close.
	ReadDir() ([]fs.DirEntry, error)
	// Lstat returns the information of the entry name, and does not follow
	// a symbolic link. Lstat, Chmod and Lchown also take ".", which names
	// the directory itself.
	Lstat(name string) (fs.FileInfo, error)
	// OpenDir opens the directory name in d, and fails as
	// [DirFS.OpenDir] fails on a link or a file that is not a directory.
	OpenDir(name string) (Dir, error)
	// Remove removes the entry name: an empty directory when dir is true,
	// and a file of another kind otherwise, as unlinkat(2) does.
	Remove(name string, dir bool) error
	// Rename gives the entry oldname the name newname in the same
	// directory, as [RenameFS.Rename] does.
	Rename(oldname, newname string) error
	// Chmod sets the mode of the entry name, as [ChmodFS.Chmod] does, and
	// fails on a symbolic link. On Unix, and in a [Mem], the name "." is the
	// directory itself, for Chmod and for Lchown.
	Chmod(name string, mode fs.FileMode) error
	// Lchown sets the owner and the group of the entry name, as
	// [ChownFS.Lchown] does.
	Lchown(name string, uid, gid int) error
	// Close closes the directory.
	Close() error
}

// The flags of [Fallocate]. Each has the value of the flag of the same name
// of fallocate(2) on Linux.
const (
	// FallocKeepSize keeps the size of the file.
	FallocKeepSize = 0x01
	// FallocPunchHole frees the range. It needs FallocKeepSize.
	FallocPunchHole = 0x02
	// FallocCollapseRange takes the range out of the file.
	FallocCollapseRange = 0x08
	// FallocZeroRange fills the range with zeros.
	FallocZeroRange = 0x10
	// FallocInsertRange puts a hole of the length of the range at its
	// offset.
	FallocInsertRange = 0x20
)

// Fallocater is a file that can allocate, free and zero ranges of its
// data, as fallocate(2) does.
type Fallocater interface {
	// Fallocate changes the range of length bytes at off of the file as
	// mode says: a set of the flags Falloc. A mode of 0 allocates the
	// range, and makes the file larger when the range ends after it.
	Fallocate(mode uint32, off, length int64) error
}

// Fallocate changes the range of length bytes at off of the open file f, as
// [Fallocater.Fallocate] does. It fails with an error that wraps
// errors.ErrUnsupported when f cannot.
func Fallocate(f File, mode uint32, off, length int64) error {
	if fa, ok := f.(Fallocater); ok {
		return fa.Fallocate(mode, off, length)
	}
	return fallocate(f, mode, off, length)
}

// The attribute flags of [Attrs] that a [Mem] keeps, as tmpfs keeps them.
// Each has the value of the flag of the same name of Linux.
const (
	AttrImmutable = 0x10
	AttrAppend    = 0x20
	AttrNoDump    = 0x40
	AttrNoAtime   = 0x80
)

// AttrFile is a file whose attribute flags can be read and set, as the
// ioctls FS_IOC_GETFLAGS and FS_IOC_SETFLAGS of Linux do.
type AttrFile interface {
	// Attrs returns the attribute flags of the file.
	Attrs() (uint32, error)
	// SetAttrs sets the attribute flags of the file.
	SetAttrs(flags uint32) error
}

// Attrs returns the attribute flags of the open file f, as lsattr shows
// them. It fails with an error that wraps errors.ErrUnsupported when f has
// none.
func Attrs(f File) (uint32, error) {
	if a, ok := f.(AttrFile); ok {
		return a.Attrs()
	}
	return attrs(f)
}

// SetAttrs sets the attribute flags of the open file f, as chattr does.
func SetAttrs(f File, flags uint32) error {
	if a, ok := f.(AttrFile); ok {
		return a.SetAttrs(flags)
	}
	return setAttrs(f, flags)
}

// ExchangeFS is a file system that swaps two files in one step, as
// renameat2(2) does with RENAME_EXCHANGE. mv --exchange uses it.
type ExchangeFS interface {
	fs.FS

	// Exchange swaps the files name1 and name2. Both must exist. A
	// directory can take the place of a file, and a file the place of a
	// directory.
	//
	// If there is an error, it is of type [*os.LinkError], which holds both
	// names.
	Exchange(name1, name2 string) error
}

// Exchange swaps the files name1 and name2 of fsys, as
// [ExchangeFS.Exchange] does. If fsys is not an [ExchangeFS], Exchange
// returns an [*os.LinkError] that wraps [errors.ErrUnsupported].
func Exchange(fsys fs.FS, name1, name2 string) error {
	if e, ok := fsys.(ExchangeFS); ok {
		return e.Exchange(name1, name2)
	}
	return &os.LinkError{Op: "exchange", Old: name1, New: name2, Err: errors.ErrUnsupported}
}
