package vfs

import (
	"io"
	"io/fs"
	"maps"
	"os"
	"path"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"
)

// Mem is a file system in memory, and the [Namespace] of its files. Tests use
// it in place of the files of the operating system.
//
// Mem holds directories, regular files and symbolic links, each with a mode
// and a time of modification. It is an [fs.StatFS], [fs.ReadDirFS],
// [fs.ReadFileFS] and [fs.ReadLinkFS], and an [OpenFileFS], [MkdirFS],
// [RemoveFS], [RenameFS], [SymlinkFS] and [AccessFS]. It is safe for use by
// many goroutines at once.
//
// Mem keeps the mode of a file as given and checks it only in Access. Its
// files are [File], [io.Seeker], [io.ReaderAt] and [fs.ReadDirFile].
//
// The errors are of type [*fs.PathError], or [*os.LinkError] for Rename and
// Symlink. They wrap [fs.ErrNotExist], [fs.ErrExist], [fs.ErrInvalid],
// [fs.ErrClosed], or the error numbers [syscall.ENOTDIR],
// [syscall.EISDIR], [syscall.ENOTEMPTY], [syscall.ELOOP] and
// [syscall.EBADF], as the os backend does on Unix.
type Mem struct {
	mu   sync.Mutex
	root *memNode
}

// NewMem returns an empty file system in memory. Its root has the mode 0755.
func NewMem() *Mem {
	return &Mem{root: newMemDir(0o755)}
}

// Resolve returns m and the name in m of the absolute path p. See
// [Namespace]. On Windows, m holds the files of every volume, and Resolve
// ignores the volume of p.
func (m *Mem) Resolve(p string) (fs.FS, string, error) {
	_, elems, err := hostRules.splitAbs(p)
	if err != nil {
		return nil, "", err
	}
	name, err := Clean(m, elems)
	if err != nil {
		return nil, "", err
	}
	return m, name, nil
}

// memNode is a directory, a regular file or a symbolic link of a [Mem].
type memNode struct {
	mode    fs.FileMode
	modTime time.Time

	// data holds the contents of a regular file.
	data []byte
	// children holds the entries of a directory.
	children map[string]*memNode
	// target holds the text of a symbolic link.
	target string
}

// newMemDir returns an empty directory with the mode perm.
func newMemDir(perm fs.FileMode) *memNode {
	return &memNode{
		mode:     fs.ModeDir | perm&fs.ModePerm,
		modTime:  time.Now(),
		children: make(map[string]*memNode),
	}
}

// isDir reports whether n is a directory.
func (n *memNode) isDir() bool {
	return n.mode.IsDir()
}

// isLink reports whether n is a symbolic link.
func (n *memNode) isLink() bool {
	return n.mode&fs.ModeSymlink != 0
}

// info returns the information of n under the name name.
func (n *memNode) info(name string) *memInfo {
	size := int64(len(n.data))
	if n.isLink() {
		size = int64(len(n.target))
	}
	return &memInfo{name: path.Base(name), size: size, mode: n.mode, modTime: n.modTime}
}

// walk finds the named file. It follows each symbolic link before the last
// element, and the one in the last element when follow is true. It returns
// the directory that holds the file, the name of the file in that directory,
// and the file. The file is nil when it does not exist but its directory
// does. The directory is nil for the root, and for a file that a link reaches
// through "..". walk fails with an error number, and the caller wraps it.
func (m *Mem) walk(name string, follow bool) (*memNode, string, *memNode, error) {
	if !fs.ValidPath(name) {
		return nil, "", nil, fs.ErrInvalid
	}
	if name == "." {
		return nil, "", m.root, nil
	}
	stack := []*memNode{m.root}
	rest := strings.Split(name, "/")
	links := 0
	for len(rest) > 0 {
		e := rest[0]
		rest = rest[1:]
		cur := stack[len(stack)-1]
		if e == ".." {
			if len(stack) > 1 {
				stack = stack[:len(stack)-1]
			}
			continue
		}
		if !cur.isDir() {
			return nil, "", nil, syscall.ENOTDIR
		}
		last := len(rest) == 0
		child, ok := cur.children[e]
		switch {
		case !ok && last:
			return cur, e, nil, nil
		case !ok:
			return nil, "", nil, fs.ErrNotExist
		case child.isLink() && (follow || !last):
			if links++; links > MaxLinks {
				return nil, "", nil, syscall.ELOOP
			}
			rooted, telems := hostRules.splitTarget(child.target)
			if rooted {
				stack = stack[:1]
			}
			rest = append(telems, rest...)
		case last:
			return cur, e, child, nil
		default:
			stack = append(stack, child)
		}
	}
	return nil, "", stack[len(stack)-1], nil
}

// Open opens the named file to read. It follows symbolic links.
func (m *Mem) Open(name string) (fs.File, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	f, err := m.open(name, O_RDONLY, 0)
	if err != nil {
		return nil, err
	}
	return f, nil
}

// OpenFile opens the named file with flag and perm. See
// [OpenFileFS.OpenFile]. It follows symbolic links, except in the last
// element when flag holds both O_CREATE and O_EXCL.
func (m *Mem) OpenFile(name string, flag int, perm fs.FileMode) (File, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	f, err := m.open(name, flag, perm)
	if err != nil {
		return nil, err
	}
	return f, nil
}

// open opens the named file with flag and perm. The caller holds m.mu.
func (m *Mem) open(name string, flag int, perm fs.FileMode) (*memFile, error) {
	excl := flag&O_CREATE != 0 && flag&O_EXCL != 0
	dir, base, n, err := m.walk(name, !excl)
	if err != nil {
		return nil, &fs.PathError{Op: "open", Path: name, Err: err}
	}
	acc := flag & accessModes
	write := acc == O_WRONLY || acc == O_RDWR
	now := time.Now()
	switch {
	case n == nil && flag&O_CREATE == 0:
		return nil, &fs.PathError{Op: "open", Path: name, Err: fs.ErrNotExist}
	case n == nil:
		n = &memNode{mode: perm & (fs.ModePerm | fs.ModeSetuid | fs.ModeSetgid | fs.ModeSticky), modTime: now}
		dir.children[base] = n
		dir.modTime = now
	case excl:
		return nil, &fs.PathError{Op: "open", Path: name, Err: fs.ErrExist}
	case n.isDir() && (write || flag&O_TRUNC != 0):
		return nil, &fs.PathError{Op: "open", Path: name, Err: syscall.EISDIR}
	case flag&O_TRUNC != 0 && write:
		n.data = nil
		n.modTime = now
	}
	return &memFile{m: m, n: n, name: name, flag: flag}, nil
}

// Stat returns the information of the named file. It follows symbolic links.
func (m *Mem) Stat(name string) (fs.FileInfo, error) {
	return m.stat("stat", name, true)
}

// Lstat returns the information of the named file. It does not follow a
// symbolic link in the last element.
func (m *Mem) Lstat(name string) (fs.FileInfo, error) {
	return m.stat("lstat", name, false)
}

// stat returns the information of the named file for the operation op.
func (m *Mem) stat(op, name string, follow bool) (fs.FileInfo, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	_, _, n, err := m.walk(name, follow)
	if err == nil && n == nil {
		err = fs.ErrNotExist
	}
	if err != nil {
		return nil, &fs.PathError{Op: op, Path: name, Err: err}
	}
	return n.info(name), nil
}

// ReadLink returns the text of the named symbolic link.
func (m *Mem) ReadLink(name string) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	_, _, n, err := m.walk(name, false)
	switch {
	case err != nil:
	case n == nil:
		err = fs.ErrNotExist
	case !n.isLink():
		err = fs.ErrInvalid
	default:
		return n.target, nil
	}
	return "", &fs.PathError{Op: "readlink", Path: name, Err: err}
}

// ReadDir returns the entries of the named directory, sorted by name.
func (m *Mem) ReadDir(name string) ([]fs.DirEntry, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	_, _, n, err := m.walk(name, true)
	switch {
	case err != nil:
	case n == nil:
		err = fs.ErrNotExist
	case !n.isDir():
		err = syscall.ENOTDIR
	default:
		return n.entries(), nil
	}
	return nil, &fs.PathError{Op: "readdir", Path: name, Err: err}
}

// entries returns the entries of the directory n, sorted by name.
func (n *memNode) entries() []fs.DirEntry {
	names := slices.Sorted(maps.Keys(n.children))
	entries := make([]fs.DirEntry, len(names))
	for i, name := range names {
		entries[i] = fs.FileInfoToDirEntry(n.children[name].info(name))
	}
	return entries
}

// ReadFile returns the contents of the named file.
func (m *Mem) ReadFile(name string) ([]byte, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	_, _, n, err := m.walk(name, true)
	switch {
	case err != nil:
	case n == nil:
		err = fs.ErrNotExist
	case n.isDir():
		err = syscall.EISDIR
	default:
		return slices.Clone(n.data), nil
	}
	return nil, &fs.PathError{Op: "readfile", Path: name, Err: err}
}

// Mkdir creates the named directory with the mode perm.
func (m *Mem) Mkdir(name string, perm fs.FileMode) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	dir, base, n, err := m.walk(name, false)
	switch {
	case err != nil:
	case n != nil:
		err = fs.ErrExist
	default:
		d := newMemDir(perm)
		dir.children[base] = d
		dir.modTime = d.modTime
		return nil
	}
	return &fs.PathError{Op: "mkdir", Path: name, Err: err}
}

// Remove removes the named file or empty directory. It removes a symbolic
// link and not the file that the link names.
func (m *Mem) Remove(name string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	dir, base, n, err := m.walk(name, false)
	switch {
	case err != nil:
	case n == nil:
		err = fs.ErrNotExist
	case dir == nil:
		err = fs.ErrInvalid
	case n.isDir() && len(n.children) > 0:
		err = syscall.ENOTEMPTY
	default:
		delete(dir.children, base)
		dir.modTime = time.Now()
		return nil
	}
	return &fs.PathError{Op: "remove", Path: name, Err: err}
}

// Rename moves the file oldname to newname. If newname exists, Rename
// replaces it. It replaces a directory only with a directory, and only an
// empty one.
func (m *Mem) Rename(oldname, newname string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.rename(oldname, newname); err != nil {
		return &os.LinkError{Op: "rename", Old: oldname, New: newname, Err: err}
	}
	return nil
}

// rename moves the file oldname to newname. The caller holds m.mu.
func (m *Mem) rename(oldname, newname string) error {
	odir, obase, on, err := m.walk(oldname, false)
	switch {
	case err != nil:
		return err
	case on == nil:
		return fs.ErrNotExist
	}
	ndir, nbase, nn, err := m.walk(newname, false)
	switch {
	case err != nil:
		return err
	case odir == nil || ndir == nil:
		return fs.ErrInvalid
	case on == nn:
		return nil
	case on.isDir() && on.holds(ndir):
		return fs.ErrInvalid
	case nn == nil:
	case on.isDir() && !nn.isDir():
		return syscall.ENOTDIR
	case !on.isDir() && nn.isDir():
		return syscall.EISDIR
	case nn.isDir() && len(nn.children) > 0:
		return syscall.ENOTEMPTY
	}
	delete(odir.children, obase)
	ndir.children[nbase] = on
	now := time.Now()
	odir.modTime, ndir.modTime = now, now
	return nil
}

// holds reports whether d is n or is a directory inside n.
func (n *memNode) holds(d *memNode) bool {
	if n == d {
		return true
	}
	for _, c := range n.children {
		if c.isDir() && c.holds(d) {
			return true
		}
	}
	return false
}

// Symlink creates newname as a symbolic link to the text oldname.
func (m *Mem) Symlink(oldname, newname string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	dir, base, n, err := m.walk(newname, false)
	switch {
	case err != nil:
	case n != nil:
		err = fs.ErrExist
	default:
		now := time.Now()
		dir.children[base] = &memNode{mode: fs.ModeSymlink | fs.ModePerm, modTime: now, target: oldname}
		dir.modTime = now
		return nil
	}
	return &os.LinkError{Op: "symlink", Old: oldname, New: newname, Err: err}
}

// Access checks the permission bits of the owner of the named file against
// mode. It follows symbolic links.
func (m *Mem) Access(name string, mode AccessMode) error {
	info, err := m.stat("access", name, true)
	if err != nil {
		return err
	}
	return checkMode(info.Mode(), name, mode)
}

// memFile is a file of a [Mem] that is open.
type memFile struct {
	m    *Mem
	n    *memNode
	name string
	flag int

	// off is the offset of the next read or write.
	off int64
	// closed is true after Close.
	closed bool
	// dir holds the entries of a directory that ReadDir did not return yet.
	// It is nil until the first call of ReadDir.
	dir []fs.DirEntry
}

// check returns the error of the operation op on f, or nil. need is the
// access mode that op needs.
func (f *memFile) check(op string, need int) error {
	if f.closed {
		return &fs.PathError{Op: op, Path: f.name, Err: fs.ErrClosed}
	}
	if acc := f.flag & accessModes; acc != need && acc != O_RDWR {
		return &fs.PathError{Op: op, Path: f.name, Err: syscall.EBADF}
	}
	return nil
}

// Read reads from the offset of f, and moves the offset.
func (f *memFile) Read(p []byte) (int, error) {
	f.m.mu.Lock()
	defer f.m.mu.Unlock()
	if err := f.check("read", O_RDONLY); err != nil {
		return 0, err
	}
	if f.n.isDir() {
		return 0, &fs.PathError{Op: "read", Path: f.name, Err: syscall.EISDIR}
	}
	n, err := f.readAt(p, f.off)
	f.off += int64(n)
	if err == io.EOF && n > 0 {
		err = nil
	}
	return n, err
}

// ReadAt reads from the offset off. It does not move the offset of f.
func (f *memFile) ReadAt(p []byte, off int64) (int, error) {
	f.m.mu.Lock()
	defer f.m.mu.Unlock()
	if err := f.check("read", O_RDONLY); err != nil {
		return 0, err
	}
	if f.n.isDir() {
		return 0, &fs.PathError{Op: "read", Path: f.name, Err: syscall.EISDIR}
	}
	if off < 0 {
		return 0, &fs.PathError{Op: "read", Path: f.name, Err: fs.ErrInvalid}
	}
	return f.readAt(p, off)
}

// readAt reads from the offset off. The caller holds f.m.mu.
func (f *memFile) readAt(p []byte, off int64) (int, error) {
	if off >= int64(len(f.n.data)) {
		return 0, io.EOF
	}
	n := copy(p, f.n.data[off:])
	if n < len(p) {
		return n, io.EOF
	}
	return n, nil
}

// Write writes at the offset of f, or at the end with O_APPEND, and moves
// the offset.
func (f *memFile) Write(p []byte) (int, error) {
	f.m.mu.Lock()
	defer f.m.mu.Unlock()
	if err := f.check("write", O_WRONLY); err != nil {
		return 0, err
	}
	if f.flag&O_APPEND != 0 {
		f.off = int64(len(f.n.data))
	}
	end := f.off + int64(len(p))
	if end > int64(len(f.n.data)) {
		f.n.data = append(f.n.data, make([]byte, end-int64(len(f.n.data)))...)
	}
	copy(f.n.data[f.off:], p)
	f.off = end
	f.n.modTime = time.Now()
	return len(p), nil
}

// Seek sets the offset of f, as [io.Seeker] says.
func (f *memFile) Seek(offset int64, whence int) (int64, error) {
	f.m.mu.Lock()
	defer f.m.mu.Unlock()
	if f.closed {
		return 0, &fs.PathError{Op: "seek", Path: f.name, Err: fs.ErrClosed}
	}
	switch whence {
	case io.SeekStart:
	case io.SeekCurrent:
		offset += f.off
	case io.SeekEnd:
		offset += int64(len(f.n.data))
	default:
		return 0, &fs.PathError{Op: "seek", Path: f.name, Err: fs.ErrInvalid}
	}
	if offset < 0 {
		return 0, &fs.PathError{Op: "seek", Path: f.name, Err: fs.ErrInvalid}
	}
	f.off = offset
	return offset, nil
}

// Stat returns the information of f.
func (f *memFile) Stat() (fs.FileInfo, error) {
	f.m.mu.Lock()
	defer f.m.mu.Unlock()
	if f.closed {
		return nil, &fs.PathError{Op: "stat", Path: f.name, Err: fs.ErrClosed}
	}
	return f.n.info(f.name), nil
}

// ReadDir returns the entries of the directory f, sorted by name, as
// [fs.ReadDirFile] says.
func (f *memFile) ReadDir(count int) ([]fs.DirEntry, error) {
	f.m.mu.Lock()
	defer f.m.mu.Unlock()
	if err := f.check("readdir", O_RDONLY); err != nil {
		return nil, err
	}
	if !f.n.isDir() {
		return nil, &fs.PathError{Op: "readdir", Path: f.name, Err: syscall.ENOTDIR}
	}
	if f.dir == nil {
		f.dir = f.n.entries()
	}
	if count <= 0 {
		entries := f.dir
		f.dir = []fs.DirEntry{}
		return entries, nil
	}
	if len(f.dir) == 0 {
		return nil, io.EOF
	}
	count = min(count, len(f.dir))
	entries := f.dir[:count:count]
	f.dir = f.dir[count:]
	return entries, nil
}

// Close closes f. A second call fails with [fs.ErrClosed].
func (f *memFile) Close() error {
	f.m.mu.Lock()
	defer f.m.mu.Unlock()
	if f.closed {
		return &fs.PathError{Op: "close", Path: f.name, Err: fs.ErrClosed}
	}
	f.closed = true
	return nil
}

// memInfo is the information of a file of a [Mem]. It does not change after
// it is made.
type memInfo struct {
	name    string
	size    int64
	mode    fs.FileMode
	modTime time.Time
}

// Name returns the last element of the name of the file.
func (i *memInfo) Name() string { return i.name }

// Size returns the length of a regular file, or of the text of a link.
func (i *memInfo) Size() int64 { return i.size }

// Mode returns the mode of the file.
func (i *memInfo) Mode() fs.FileMode { return i.mode }

// ModTime returns the time of the last modification.
func (i *memInfo) ModTime() time.Time { return i.modTime }

// IsDir reports whether the file is a directory.
func (i *memInfo) IsDir() bool { return i.mode.IsDir() }

// Sys returns nil.
func (i *memInfo) Sys() any { return nil }
