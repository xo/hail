package vfs

import (
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
)

// This file and the other files whose names start with os_ hold the os
// backend. They are the only files of hail that call the file functions of
// the os package, such as os.Open, os.Stat and os.Remove (rule 12 of
// AGENTS.md, D23). Code in other places reaches files through the
// interfaces of this package.

// OSNamespace is the [Namespace] of the files of the operating system. On
// Windows it has one file system for each volume, made when a path first
// names the volume. On other platforms it has one file system, with its root
// at "/".
//
// Each file system of OSNamespace is an [fs.StatFS], [fs.ReadDirFS],
// [fs.ReadFileFS] and [fs.ReadLinkFS], and an [OpenFileFS], [MkdirFS],
// [RemoveFS], [RenameFS], [SymlinkFS], [MkfifoFS] and [AccessFS], and a
// [ChmodFS], [ChownFS], [ChtimesFS], [LinkFS], [MknodFS], [TruncateFS],
// [SyncFS], [StatfsFS], [DirFS] and [ExchangeFS]. Some of these fail with an error that
// wraps [errors.ErrUnsupported] on a platform that lacks them. OpenFile
// returns an [*os.File], but a [*TTY] for /dev/tty on Windows. An error keeps
// the error of the os package, which holds the error number of the system, but
// names the file with its name in the file system.
type OSNamespace struct {
	mu   sync.Mutex
	vols map[string]*osFS
}

// osNamespace is the namespace that OS returns.
var osNamespace = &OSNamespace{}

// IsOS reports whether fsys is a volume of the os backend, whose files are
// the files of the system, and not a file system in memory.
func IsOS(fsys fs.FS) bool {
	switch fsys.(type) {
	case *osFS, *ttyFS:
		return true
	}
	return false
}

// OS returns the namespace of the files of the operating system. Each call
// returns the same namespace.
func OS() *OSNamespace {
	return osNamespace
}

// Resolve returns the file system that holds the absolute path p, and the
// name of p in that file system. See [Namespace].
func (n *OSNamespace) Resolve(p string) (fs.FS, string, error) {
	if hostRules.windows {
		switch p {
		case devNull:
			// Windows names the null device in another way.
			p = winNull
		case devTTY:
			return newTTYFS(), ".", nil
		}
		// A path of the shell, as in /c/x, names the path of Windows
		// C:/x (D36, msys.go).
		p = HostMSYS().Native(p)
	}
	vol, elems, err := hostRules.splitAbs(p)
	if err != nil {
		return nil, "", err
	}
	if len(elems) == 0 && hostRules.windows && (strings.HasPrefix(vol, `\\.\`) || strings.HasPrefix(vol, "//./")) {
		// A device of Windows, such as \\.\NUL, is a file system whose root
		// is the device, with no separator after it.
		return &osFS{root: vol, device: true}, ".", nil
	}
	fsys := n.volume(vol)
	name, err := Clean(fsys, elems)
	if err != nil {
		return nil, "", err
	}
	return fsys, name, nil
}

// volume returns the file system of the volume vol, and makes it on first
// use.
func (n *OSNamespace) volume(vol string) *osFS {
	// C: and c: name one volume, and so do //server/share and
	// \\SERVER\share.
	key := strings.ToUpper(strings.ReplaceAll(vol, "/", `\`))
	n.mu.Lock()
	defer n.mu.Unlock()
	if f, ok := n.vols[key]; ok {
		return f
	}
	if n.vols == nil {
		n.vols = make(map[string]*osFS)
	}
	f := &osFS{root: key + string(filepath.Separator)}
	n.vols[key] = f
	return f
}

// osFS is one file system of [OSNamespace].
type osFS struct {
	// root is the path of the root in the operating system. It ends with a
	// separator, except for a device.
	root string
	// device is true when the root is a device of Windows, such as
	// \\.\NUL, and not a directory.
	device bool
}

// winNull is the path of the null device of Windows, which hail opens for
// /dev/null there.
const winNull = `\\.\NUL`

// refuse returns the error errno for the operation op on the name of a
// device. It returns nil for any other file system. A device gives the errors
// that a user without rights gets on Linux, because those of Windows say only
// "Incorrect function".
func (f *osFS) refuse(op, name string, errno syscall.Errno) error {
	if !f.device {
		return nil
	}
	return &fs.PathError{Op: op, Path: name, Err: errno}
}

// path returns the path in the operating system of the name of the file
// system. It fails for a name that is not valid.
func (f *osFS) path(op, name string) (string, error) {
	if !ValidPath(name) {
		return "", &fs.PathError{Op: op, Path: name, Err: fs.ErrInvalid}
	}
	if name == "." {
		return f.root, nil
	}
	if !hostRules.windows {
		// filepath.Localize rejects a name that is not UTF-8. Elsewhere
		// than on Windows, only a NUL byte makes a name bad.
		if strings.IndexByte(name, 0) >= 0 {
			return "", &fs.PathError{Op: op, Path: name, Err: fs.ErrInvalid}
		}
		if p, ok := fromHeldDir(name); ok {
			return p, nil
		}
		return f.root + name, nil
	}
	// Localize rejects a name that Windows reads in another way, such as
	// one with ":" or "\".
	local, err := filepath.Localize(name)
	if err != nil {
		return "", &fs.PathError{Op: op, Path: name, Err: fs.ErrInvalid}
	}
	return f.root + local, nil
}

// fixErr sets the path of an [*fs.PathError] to the name in the file system.
func fixErr(err error, name string) error {
	if pe, ok := errors.AsType[*fs.PathError](err); ok {
		pe.Path = name
		pe.Err = unixErrno(pe.Err)
	}
	return err
}

// fixLinkErr sets the names of an [*os.LinkError] to the names in the file
// system.
func fixLinkErr(err error, oldname, newname string) error {
	if le, ok := errors.AsType[*os.LinkError](err); ok {
		le.Old, le.New = oldname, newname
		le.Err = unixErrno(le.Err)
	}
	return err
}

// Open opens the named file to read.
func (f *osFS) Open(name string) (fs.File, error) {
	p, err := f.path("open", name)
	if err != nil {
		return nil, err
	}
	file, err := os.OpenFile(p, os.O_RDONLY|openCloexec, 0)
	if err != nil {
		return nil, fixErr(err, name)
	}
	return file, nil
}

// OpenFile opens the named file with flag and perm. The file is an
// [*os.File]. It is open with close-on-exec where the system has it, so that
// a child gets it only when proc puts it among the files of the child.
func (f *osFS) OpenFile(name string, flag int, perm fs.FileMode) (File, error) {
	p, err := f.path("open", name)
	if err != nil {
		return nil, err
	}
	if f.device {
		if flag&(O_CREATE|O_EXCL) == O_CREATE|O_EXCL {
			return nil, f.refuse("open", name, syscall.EEXIST)
		}
		// A device has no length, and Windows refuses to cut it.
		flag &^= O_TRUNC
	}
	// On Windows, O_APPEND opens a file that can only be appended to, and
	// the programs of Git for Windows and MSYS2 then fail to write it with
	// EBADF. So the file opens to write, and the offset moves to its end,
	// as cmd.exe does for >>. The children that get the file share that
	// offset, and two processes that open one file on their own can
	// overwrite what the other wrote.
	seekEnd := hostRules.windows && flag&os.O_APPEND != 0
	if seekEnd {
		flag &^= os.O_APPEND
	}
	// Where the system has no O_NOFOLLOW and O_DIRECTORY, the backend
	// checks them itself, before and after the open.
	emulated := flag & (O_NOFOLLOW | O_DIRECTORY) &^ nativeFlags
	shared := flag&O_SHARE_DELETE != 0
	flag &^= emulated | droppedFlags
	if emulated&O_NOFOLLOW != 0 {
		if info, err := os.Lstat(p); err == nil && info.Mode()&fs.ModeSymlink != 0 {
			return nil, &fs.PathError{Op: "open", Path: name, Err: syscall.ELOOP}
		}
	}
	var file *os.File
	if shared && !f.device {
		file, err = openShared(p, flag|openCloexec, perm)
	} else {
		file, err = os.OpenFile(p, flag|openCloexec, perm)
	}
	if err != nil {
		if flag&O_NOFOLLOW != 0 {
			err = noFollowErr(err, p)
		}
		err = exclErr(err, flag)
		return nil, fixErr(err, name)
	}
	if emulated&O_DIRECTORY != 0 {
		if info, err := file.Stat(); err != nil || !info.IsDir() {
			file.Close()
			return nil, &fs.PathError{Op: "open", Path: name, Err: syscall.ENOTDIR}
		}
	}
	if seekEnd {
		// A device such as NUL has no offset to move.
		_, _ = file.Seek(0, io.SeekEnd)
	}
	return file, nil
}

// Stat returns the information of the named file, and follows a symbolic
// link.
func (f *osFS) Stat(name string) (fs.FileInfo, error) {
	p, err := f.path("stat", name)
	if err != nil {
		return nil, err
	}
	info, err := os.Stat(p)
	if err != nil {
		return nil, fixErr(err, name)
	}
	return withID(info, p, true), nil
}

// Lstat returns the information of the named file, and does not follow a
// symbolic link in the last element.
func (f *osFS) Lstat(name string) (fs.FileInfo, error) {
	p, err := f.path("lstat", name)
	if err != nil {
		return nil, err
	}
	info, err := os.Lstat(p)
	if err != nil {
		return nil, fixErr(err, name)
	}
	return withID(info, p, false), nil
}

// ReadLink returns the text of the named symbolic link, as the operating
// system holds it.
func (f *osFS) ReadLink(name string) (string, error) {
	p, err := f.path("readlink", name)
	if err != nil {
		return "", err
	}
	target, err := os.Readlink(p)
	if err != nil {
		return "", fixErr(err, name)
	}
	return linkText(target), nil
}

// ReadDir returns the entries of the named directory, sorted by name.
func (f *osFS) ReadDir(name string) ([]fs.DirEntry, error) {
	p, err := f.path("readdir", name)
	if err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(p)
	if err != nil {
		return entries, fixErr(err, name)
	}
	return withIDs(entries, p), nil
}

// ReadFile returns the contents of the named file.
func (f *osFS) ReadFile(name string) ([]byte, error) {
	p, err := f.path("readfile", name)
	if err != nil {
		return nil, err
	}
	data, err := os.ReadFile(p)
	if err != nil {
		return nil, fixErr(err, name)
	}
	return data, nil
}

// Mkdir creates the named directory with the mode perm.
func (f *osFS) Mkdir(name string, perm fs.FileMode) error {
	p, err := f.path("mkdir", name)
	if err != nil {
		return err
	}
	err = os.Mkdir(p, perm)
	if runtime.GOOS == "windows" && errors.Is(err, fs.ErrPermission) {
		// Windows gives this error for the root of a drive, which exists.
		// mkdir -p /c/x must go on after it.
		if _, serr := os.Stat(p); serr == nil {
			err = &fs.PathError{Op: "mkdir", Path: name, Err: syscall.EEXIST}
		}
	}
	return fixErr(err, name)
}

// Remove removes the named file or empty directory.
func (f *osFS) Remove(name string) error {
	p, err := f.path("remove", name)
	if err != nil {
		return err
	}
	if err := f.refuse("remove", name, syscall.EACCES); err != nil {
		return err
	}
	return fixErr(remove(p), name)
}

// Rename moves the file oldname to newname.
func (f *osFS) Rename(oldname, newname string) error {
	oldp, err := f.path("rename", oldname)
	if err != nil {
		return err
	}
	newp, err := f.path("rename", newname)
	if err != nil {
		return err
	}
	if f.device {
		return &os.LinkError{Op: "rename", Old: oldname, New: newname, Err: syscall.EACCES}
	}
	return fixLinkErr(rename(oldp, newp), oldname, newname)
}

// Symlink creates newname as a symbolic link to the text oldname.
func (f *osFS) Symlink(oldname, newname string) error {
	p, err := f.path("symlink", newname)
	if err != nil {
		return err
	}
	return fixLinkErr(symlink(oldname, p), oldname, newname)
}
