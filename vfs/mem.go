package vfs

import (
	"errors"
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
// it in place of the files of the operating system, and the browser build
// keeps its files in it.
//
// Mem holds directories, regular files, symbolic links, named pipes and
// device files. Each has a mode, an owner, a group, an inode number, a count
// of links and three times. It is an [fs.StatFS], [fs.ReadDirFS],
// [fs.ReadFileFS] and [fs.ReadLinkFS], and an [OpenFileFS], [MkdirFS],
// [RemoveFS], [RenameFS], [SymlinkFS], [MkfifoFS], [AccessFS], [ChmodFS],
// [ChownFS], [ChtimesFS], [LinkFS], [MknodFS], [TruncateFS], [SyncFS],
// [StatfsFS], [DirFS], [ExchangeFS] and [XattrFS]. It has the [ACLs] of Linux,
// also in its extended attributes. It is safe for use by many goroutines at
// once.
//
// A name is a name of [io/fs]: it has no leading slash, and "." is the root.
// So "/home" fails with [fs.ErrInvalid], and "home" names the folder /home
// of the shell.
//
// Mem has one user: the user, the group and the other groups of the
// process when NewMem makes it. Each file that Mem makes belongs to that
// user. Mem checks the permission bits and the ACL as Linux does for that user, and
// checks none for the user 0. [Mem.As] gives the same files to another
// user. A named pipe or a device file reads as an empty file, and takes and
// drops each write. The memory devices of Linux with the major number 1 are
// the exception: /dev/zero (1, 5) and /dev/full (1, 7) read as zero bytes,
// /dev/full refuses each write with ENOSPC, and /dev/random (1, 8) and
// /dev/urandom (1, 9) read as random bytes. The size of a directory and the blocks of a file are
// those that tmpfs of Linux gives, so that du and ls give what they give in
// /tmp. A file holds at most 1 GiB.
//
// Its files are [File], [io.Seeker], [io.ReaderAt] and [fs.ReadDirFile],
// and have the methods Truncate and Sync. [StatOf] gives the details of each
// file. The errors are of type [*fs.PathError], or [*os.LinkError] for
// Rename, Exchange, Symlink and Link. They wrap [fs.ErrNotExist], [fs.ErrExist],
// [fs.ErrInvalid], [fs.ErrClosed], or the error numbers [syscall.ENOTDIR],
// [syscall.EISDIR], [syscall.ENOTEMPTY], [syscall.ELOOP], [syscall.EBADF],
// [syscall.EACCES] and [syscall.EPERM], as the os backend does on Unix.
type Mem struct {
	// memTree holds the files, which each view of [Mem.As] shares.
	*memTree

	// uid and gid are the user and the group of the file system, and
	// groups the other groups of the user.
	uid, gid int
	groups   []int
}

// memTree is the files of a [Mem].
type memTree struct {
	mu   sync.Mutex
	root *memNode
	// ino is the last inode number that a file took, and seq the last
	// number of an entry of a directory.
	ino, seq uint64
}

// memDev is the device number of every [Mem].
const memDev = 0x2f

// The sizes of tmpfs: a directory takes memDirent bytes for each entry,
// and for "." and "..", and a file takes whole pages.
const (
	memDirent = 20
	memPage   = 4096
)

// memMaxSize is the largest size of a file of a [Mem]. A Mem holds each
// byte of a file, so it refuses a larger size with EFBIG, rather than take
// the memory that a size such as truncate -s 1E asks for.
const memMaxSize = 1 << 30

// NewMem returns an empty file system in memory, whose user is the user of
// the process. Its root has the mode 0755.
func NewMem() *Mem {
	return NewMemAs(os.Getuid(), os.Getgid(), processGroups())
}

// NewMemAs returns an empty file system in memory, whose user is uid, with
// the group gid and the supplementary groups groups. A new file takes uid
// and gid as its owner and its group. The user 0 passes every check of the
// permission bits. A test uses it to change owners without root.
func NewMemAs(uid, gid int, groups []int) *Mem {
	m := &Mem{memTree: new(memTree), uid: uid, gid: gid, groups: groups}
	m.root = m.newNode(fs.ModeDir | 0o755)
	return m
}

// As returns the files of m for the user uid, with the group gid and the
// other groups groups, as NewMemAs makes the user of a new Mem. A change
// through m or through the result shows in both. A host page writes the
// files of the system as the user 0, and gives the shell its own user
// (W136).
func (m *Mem) As(uid, gid int, groups []int) *Mem {
	return &Mem{memTree: m.memTree, uid: uid, gid: gid, groups: slices.Clone(groups)}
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

// memNode is a file of a [Mem].
type memNode struct {
	mode fs.FileMode
	ino  uint64
	// nlink counts the names of a file that is not a directory. A
	// directory counts its links from its children.
	nlink    int
	uid, gid int
	rdev     uint64
	// attrs holds the attribute flags of chattr.
	attrs uint32
	// xattrs holds the extended attributes, by their names.
	xattrs map[string][]byte
	// acl holds the access ACL and the default ACL, by their [ACLKind].
	acl [2]ACL

	atime, mtime, ctime time.Time

	// data holds the contents of a regular file.
	data []byte
	// children holds the entries of a directory, and order the number of
	// each entry, which grows as entries are added.
	children map[string]*memNode
	order    map[string]uint64
	// target holds the text of a symbolic link.
	target string
}

// newNode returns a new file of the mode mode, owned by the user of m. The
// caller holds m.mu, or is NewMem.
func (m *Mem) newNode(mode fs.FileMode) *memNode {
	m.ino++
	now := time.Now()
	n := &memNode{
		mode:  mode,
		ino:   m.ino,
		nlink: 1,
		uid:   m.uid,
		gid:   m.gid,
		atime: now,
		mtime: now,
		ctime: now,
	}
	if mode.IsDir() {
		n.children = make(map[string]*memNode)
		n.order = make(map[string]uint64)
	}
	return n
}

// add adds the entry name for the file n to the directory dir. The caller
// holds m.mu.
func (m *Mem) add(dir *memNode, name string, n *memNode) {
	m.seq++
	dir.children[name] = n
	dir.order[name] = m.seq
}

// unordered returns the entries of the directory n in the order that
// readdir(3) gives on tmpfs: the newest first.
func (n *memNode) unordered() []fs.DirEntry {
	names := slices.SortedFunc(maps.Keys(n.children), func(a, b string) int {
		return cmpDesc(n.order[a], n.order[b])
	})
	entries := make([]fs.DirEntry, len(names))
	for i, name := range names {
		entries[i] = fs.FileInfoToDirEntry(n.children[name].info(name))
	}
	return entries
}

// cmpDesc compares a and b for a sort from the largest to the smallest.
func cmpDesc(a, b uint64) int {
	switch {
	case a > b:
		return -1
	case a < b:
		return 1
	}
	return 0
}

// modeBits are the bits of a mode that chmod sets.
const modeBits = fs.ModePerm | fs.ModeSetuid | fs.ModeSetgid | fs.ModeSticky

// isDir reports whether n is a directory.
func (n *memNode) isDir() bool {
	return n.mode.IsDir()
}

// isLink reports whether n is a symbolic link.
func (n *memNode) isLink() bool {
	return n.mode&fs.ModeSymlink != 0
}

// touch sets the time of the last modification and of the last change of
// n to now.
func (n *memNode) touch() {
	now := time.Now()
	n.mtime, n.ctime = now, now
}

// links returns the count of links to n.
func (n *memNode) links() int {
	if !n.isDir() {
		return n.nlink
	}
	c := 2
	for _, child := range n.children {
		if child.isDir() {
			c++
		}
	}
	return c
}

// info returns the information of n under the name name.
func (n *memNode) info(name string) *memInfo {
	var size, blocks int64
	switch {
	case n.isLink():
		size = int64(len(n.target))
	case n.isDir():
		size = int64(memDirent * (2 + len(n.children)))
	case n.mode.IsRegular():
		size = int64(len(n.data))
		blocks = (size + memPage - 1) / memPage * (memPage / 512)
	}
	return &memInfo{
		name: path.Base(name),
		size: size,
		mode: n.mode,
		stat: FileStat{
			Dev:     memDev,
			Ino:     n.ino,
			Nlink:   uint64(n.links()),
			UID:     n.uid,
			GID:     n.gid,
			Rdev:    n.rdev,
			Blocks:  blocks,
			Blksize: memPage,
			Atime:   n.atime,
			Mtime:   n.mtime,
			Ctime:   n.ctime,
		},
	}
}

// The bits of a permission that can checks.
const (
	permRead  = 4
	permWrite = 2
	permExec  = 1
)

// can reports whether the user of m has the permissions want, a sum of
// permRead, permWrite and permExec, on n. The user 0 has every permission,
// but runs a file only when one of its execute bits is set.
func (m *Mem) can(n *memNode, want fs.FileMode) bool {
	if m.uid == 0 {
		return want&permExec == 0 || n.isDir() || n.mode&0o111 != 0
	}
	if len(n.acl[AccessACL]) > 0 {
		return m.permitted(n, want)
	}
	perm := n.mode.Perm()
	switch {
	case n.uid == m.uid:
		perm >>= 6
	case m.inGroup(n.gid):
		perm >>= 3
	}
	return perm&want == want
}

// inGroup reports whether the user of m is in the group gid.
func (m *Mem) inGroup(gid int) bool {
	return gid == m.gid || slices.Contains(m.groups, gid)
}

// walk finds the named file. It follows each symbolic link before the last
// element, and the one in the last element when follow is true. It returns
// the directory that holds the file, the name of the file in that directory,
// and the file. The file is nil when it does not exist but its directory
// does. The directory is nil for the root, and for a file that a link reaches
// through "..". walk fails with an error number, and the caller wraps it.
// The caller holds m.mu.
func (m *Mem) walk(name string, follow bool) (*memNode, string, *memNode, error) {
	if !ValidPath(name) {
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
		if !cur.isDir() {
			return nil, "", nil, syscall.ENOTDIR
		}
		if !m.can(cur, permExec) {
			return nil, "", nil, syscall.EACCES
		}
		if e == "." {
			// Only the target of a link holds this element.
			continue
		}
		if e == ".." {
			if len(stack) > 1 {
				stack = stack[:len(stack)-1]
			}
			continue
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
// element when flag holds O_NOFOLLOW, or both O_CREATE and O_EXCL.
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
	dir, base, n, err := m.walk(name, !excl && flag&O_NOFOLLOW == 0)
	if err != nil {
		return nil, &fs.PathError{Op: "open", Path: name, Err: err}
	}
	return m.openNode(dir, base, n, name, flag, perm)
}

// openNode opens the file n, which is the entry base of the directory dir,
// or makes it when n is nil. name is its name in errors. The caller holds
// m.mu.
func (m *Mem) openNode(dir *memNode, base string, n *memNode, name string, flag int, perm fs.FileMode) (*memFile, error) {
	excl := flag&O_CREATE != 0 && flag&O_EXCL != 0
	acc := flag & accessModes
	write := acc == O_WRONLY || acc == O_RDWR
	read := acc == O_RDONLY || acc == O_RDWR
	fail := func(err error) (*memFile, error) {
		return nil, &fs.PathError{Op: "open", Path: name, Err: err}
	}
	switch {
	case n == nil && flag&O_CREATE == 0:
		return fail(fs.ErrNotExist)
	case n == nil && flag&O_DIRECTORY != 0:
		return fail(fs.ErrInvalid)
	case n == nil && dir == nil:
		return fail(fs.ErrInvalid)
	case n == nil && !m.can(dir, permWrite):
		return fail(syscall.EACCES)
	case n == nil:
		n = m.newNode(perm & modeBits)
		n.inherit(dir)
		m.add(dir, base, n)
		dir.touch()
		return &memFile{m: m, n: n, name: name, flag: flag}, nil
	case excl:
		return fail(fs.ErrExist)
	case n.isLink():
		return fail(syscall.ELOOP)
	case flag&O_DIRECTORY != 0 && !n.isDir():
		return fail(syscall.ENOTDIR)
	case n.isDir() && (write || flag&O_TRUNC != 0):
		return fail(syscall.EISDIR)
	case read && !m.can(n, permRead), write && !m.can(n, permWrite):
		return fail(syscall.EACCES)
	case flag&O_TRUNC != 0 && write && n.mode.IsRegular():
		n.data = nil
		n.touch()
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
	n, err := m.find(name, follow)
	if err != nil {
		return nil, &fs.PathError{Op: op, Path: name, Err: err}
	}
	return n.info(name), nil
}

// find returns the named file, or the error number of the walk to it. The
// caller holds m.mu.
func (m *Mem) find(name string, follow bool) (*memNode, error) {
	_, _, n, err := m.walk(name, follow)
	if err == nil && n == nil {
		err = fs.ErrNotExist
	}
	return n, err
}

// ReadLink returns the text of the named symbolic link.
func (m *Mem) ReadLink(name string) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	n, err := m.find(name, false)
	switch {
	case err != nil:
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
	n, err := m.find(name, true)
	switch {
	case err != nil:
	case !n.isDir():
		err = syscall.ENOTDIR
	case !m.can(n, permRead):
		err = syscall.EACCES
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
	n, err := m.find(name, true)
	switch {
	case err != nil:
	case n.isDir():
		err = syscall.EISDIR
	case !m.can(n, permRead):
		err = syscall.EACCES
	default:
		return slices.Clone(n.data), nil
	}
	return nil, &fs.PathError{Op: "readfile", Path: name, Err: err}
}

// create adds the new file n under the name name, for the operation op. The
// last element of name must not exist, and its directory must be writable.
// The caller holds m.mu.
func (m *Mem) create(name string, n *memNode) error {
	dir, base, old, err := m.walk(name, false)
	switch {
	case err != nil:
		return err
	case old != nil:
		return fs.ErrExist
	case dir == nil:
		return fs.ErrInvalid
	}
	return m.createIn(dir, base, n)
}

// createIn adds the new file n to the directory dir under the name base,
// which must not exist. The caller holds m.mu.
func (m *Mem) createIn(dir *memNode, base string, n *memNode) error {
	if !m.can(dir, permWrite) {
		return syscall.EACCES
	}
	n.inherit(dir)
	m.add(dir, base, n)
	dir.touch()
	return nil
}

// Mkdir creates the named directory with the mode perm.
func (m *Mem) Mkdir(name string, perm fs.FileMode) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.create(name, m.newNode(fs.ModeDir|perm&modeBits)); err != nil {
		return &fs.PathError{Op: "mkdir", Path: name, Err: err}
	}
	return nil
}

// Mkfifo creates the named pipe name with the mode perm.
func (m *Mem) Mkfifo(name string, perm fs.FileMode) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.create(name, m.newNode(fs.ModeNamedPipe|perm&modeBits)); err != nil {
		return &fs.PathError{Op: "mkfifo", Path: name, Err: err}
	}
	return nil
}

// Mknod makes the named special file. See [MknodFS.Mknod].
func (m *Mem) Mknod(name string, mode fs.FileMode, dev uint64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	n, err := m.special(mode, dev)
	if err == nil {
		err = m.create(name, n)
	}
	if err != nil {
		return &fs.PathError{Op: "mknod", Path: name, Err: err}
	}
	return nil
}

// special returns a new special file for [Mem.Mknod]. The caller holds
// m.mu.
func (m *Mem) special(mode fs.FileMode, dev uint64) (*memNode, error) {
	var typ fs.FileMode
	switch {
	case mode&fs.ModeCharDevice != 0:
		typ = fs.ModeDevice | fs.ModeCharDevice
	case mode&fs.ModeDevice != 0:
		typ = fs.ModeDevice
	case mode&fs.ModeNamedPipe != 0:
		typ = fs.ModeNamedPipe
	case mode&fs.ModeSocket != 0:
		typ = fs.ModeSocket
	}
	if typ&fs.ModeDevice != 0 && m.uid != 0 {
		return nil, syscall.EPERM
	}
	n := m.newNode(typ | mode&modeBits)
	if typ&fs.ModeDevice != 0 {
		n.rdev = dev
	}
	return n, nil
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
	default:
		err = m.unlink(dir, base, n.isDir())
	}
	if err != nil {
		return &fs.PathError{Op: "remove", Path: name, Err: err}
	}
	return nil
}

// unlink removes the entry base of the directory dir: an empty directory
// when isDir is true, and a file of another kind otherwise. The caller holds
// m.mu.
func (m *Mem) unlink(dir *memNode, base string, isDir bool) error {
	n, ok := dir.children[base]
	switch {
	case !ok:
		return fs.ErrNotExist
	case !m.can(dir, permWrite|permExec):
		return syscall.EACCES
	case isDir && !n.isDir():
		return syscall.ENOTDIR
	case !isDir && n.isDir():
		return syscall.EISDIR
	case isDir && len(n.children) > 0:
		return syscall.ENOTEMPTY
	}
	delete(dir.children, base)
	delete(dir.order, base)
	dir.touch()
	if !n.isDir() {
		n.nlink--
		n.ctime = time.Now()
	}
	return nil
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
	case !m.can(odir, permWrite) || !m.can(ndir, permWrite):
		return syscall.EACCES
	case on.isDir() && odir != ndir && !m.can(on, permWrite):
		return syscall.EACCES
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
	if nn != nil && !nn.isDir() {
		nn.nlink--
	}
	delete(odir.children, obase)
	delete(odir.order, obase)
	m.add(ndir, nbase, on)
	odir.touch()
	ndir.touch()
	on.ctime = time.Now()
	return nil
}

// Exchange swaps the files name1 and name2, as renameat2(2) does with
// RENAME_EXCHANGE.
func (m *Mem) Exchange(name1, name2 string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.exchange(name1, name2); err != nil {
		return &os.LinkError{Op: "exchange", Old: name1, New: name2, Err: err}
	}
	return nil
}

// exchange swaps the files name1 and name2. The caller holds m.mu.
func (m *Mem) exchange(name1, name2 string) error {
	dir1, base1, n1, err := m.walk(name1, false)
	if err != nil {
		return err
	}
	dir2, base2, n2, err := m.walk(name2, false)
	switch {
	case err != nil:
		return err
	case n1 == nil || n2 == nil:
		return fs.ErrNotExist
	case dir1 == nil || dir2 == nil:
		return fs.ErrInvalid
	case n1 == n2:
		return nil
	case !m.can(dir1, permWrite) || !m.can(dir2, permWrite):
		return syscall.EACCES
	case dir1 != dir2 && (n1.isDir() && !m.can(n1, permWrite) || n2.isDir() && !m.can(n2, permWrite)):
		return syscall.EACCES
	case n1.isDir() && n1.holds(dir2), n2.isDir() && n2.holds(dir1):
		return fs.ErrInvalid
	}
	dir1.children[base1], dir2.children[base2] = n2, n1
	dir1.touch()
	dir2.touch()
	now := time.Now()
	n1.ctime, n2.ctime = now, now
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
	n := m.newNode(fs.ModeSymlink | fs.ModePerm)
	n.target = oldname
	if err := m.create(newname, n); err != nil {
		return &os.LinkError{Op: "symlink", Old: oldname, New: newname, Err: err}
	}
	return nil
}

// Link makes newname a hard link to oldname. It does not follow a symbolic
// link in the last element of oldname.
func (m *Mem) Link(oldname, newname string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	n, err := m.find(oldname, false)
	switch {
	case err != nil:
	case n.isDir():
		err = syscall.EPERM
	default:
		err = m.create(newname, n)
	}
	if err != nil {
		return &os.LinkError{Op: "link", Old: oldname, New: newname, Err: err}
	}
	n.nlink++
	n.ctime = time.Now()
	return nil
}

// Access checks the permission bits of the named file against mode, for
// the user of m. It follows symbolic links.
func (m *Mem) Access(name string, mode AccessMode) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	n, err := m.find(name, true)
	if err != nil {
		return &fs.PathError{Op: "access", Path: name, Err: err}
	}
	if !m.can(n, fs.FileMode(mode)) {
		return &fs.PathError{Op: "access", Path: name, Err: fs.ErrPermission}
	}
	return nil
}

// change finds the named file for a change of its inode by the operation
// op, which only the owner and the user 0 can make, and calls f on it.
func (m *Mem) change(op, name string, follow bool, f func(n *memNode) error) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	n, err := m.find(name, follow)
	if err == nil {
		err = f(n)
	}
	if err != nil {
		return &fs.PathError{Op: op, Path: name, Err: err}
	}
	n.ctime = time.Now()
	return nil
}

// Chmod sets the mode of the named file. It follows symbolic links.
func (m *Mem) Chmod(name string, mode fs.FileMode) error {
	return m.change("chmod", name, true, func(n *memNode) error {
		return m.chmod(n, mode)
	})
}

// chmod sets the mode of n. The caller holds m.mu.
func (m *Mem) chmod(n *memNode, mode fs.FileMode) error {
	if m.uid != 0 && n.uid != m.uid {
		return syscall.EPERM
	}
	n.mode = n.mode&^modeBits | mode&modeBits
	n.setMode()
	return nil
}

// Chown sets the owner and the group of the named file. It follows
// symbolic links.
func (m *Mem) Chown(name string, uid, gid int) error {
	return m.change("chown", name, true, func(n *memNode) error {
		return m.chown(n, uid, gid)
	})
}

// Lchown sets the owner and the group of the named file, and does not
// follow a symbolic link in the last element.
func (m *Mem) Lchown(name string, uid, gid int) error {
	return m.change("lchown", name, false, func(n *memNode) error {
		return m.chown(n, uid, gid)
	})
}

// chown sets the owner and the group of n, as Linux does: a user who is
// not 0 can only give a file that is theirs to one of their groups. The change
// clears the set-user-ID bit of a file that is not a directory, and its
// set-group-ID bit when the group can run it. The caller holds m.mu.
func (m *Mem) chown(n *memNode, uid, gid int) error {
	if m.uid != 0 && (n.uid != m.uid || uid != -1 && uid != n.uid || gid != -1 && gid != n.gid && !m.inGroup(gid)) {
		return syscall.EPERM
	}
	if uid == -1 && gid == -1 {
		return nil
	}
	if uid != -1 {
		n.uid = uid
	}
	if gid != -1 {
		n.gid = gid
	}
	if !n.isDir() && !n.isLink() {
		n.mode &^= fs.ModeSetuid
		if n.mode&0o010 != 0 {
			n.mode &^= fs.ModeSetgid
		}
	}
	return nil
}

// Chtimes sets the times of the named file. A zero time stays as it is.
// Only the owner and the user 0 can set them, but each user who can write the
// file can set both to [Now].
func (m *Mem) Chtimes(name string, atime, mtime time.Time, follow bool) error {
	return m.change("chtimes", name, follow, func(n *memNode) error {
		return m.chtimes(n, atime, mtime)
	})
}

// chtimes sets the times of n. The caller holds m.mu.
func (m *Mem) chtimes(n *memNode, atime, mtime time.Time) error {
	if m.uid != 0 && n.uid != m.uid {
		if !isNow(atime) || !isNow(mtime) {
			return syscall.EPERM
		}
		if !m.can(n, permWrite) {
			return syscall.EACCES
		}
	}
	atime, mtime = clockTimes(atime, mtime)
	if !atime.IsZero() {
		n.atime = atime
	}
	if !mtime.IsZero() {
		n.mtime = mtime
	}
	return nil
}

// Truncate sets the size of the named regular file. It follows symbolic
// links.
func (m *Mem) Truncate(name string, size int64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	n, err := m.find(name, true)
	switch {
	case err != nil:
	case n.isDir():
		err = syscall.EISDIR
	case !m.can(n, permWrite):
		err = syscall.EACCES
	default:
		err = n.truncate(size)
	}
	if err != nil {
		return &fs.PathError{Op: "truncate", Path: name, Err: err}
	}
	return nil
}

// truncate sets the size of n. A file that is not regular stays as it is.
func (n *memNode) truncate(size int64) error {
	switch {
	case size < 0:
		return syscall.EINVAL
	case size > memMaxSize:
		return syscall.EFBIG
	case !n.mode.IsRegular():
		return nil
	case size <= int64(len(n.data)):
		n.data = n.data[:size:size]
	default:
		n.data = append(n.data, make([]byte, size-int64(len(n.data)))...)
	}
	n.touch()
	return nil
}

// Sync does nothing: m has no storage beyond its memory.
func (m *Mem) Sync() error {
	return nil
}

// Statfs returns the statistics of m, in the form that tmpfs gives, with
// 1 GiB of space and 1 << 20 inodes.
func (m *Mem) Statfs(name string) (Statfs, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, err := m.find(name, true); err != nil {
		return Statfs{}, &fs.PathError{Op: "statfs", Path: name, Err: err}
	}
	var used, files uint64
	var count func(n *memNode)
	count = func(n *memNode) {
		files++
		used += uint64(n.info("").stat.Blocks) / (memPage / 512)
		for _, c := range n.children {
			count(c)
		}
	}
	count(m.root)
	const blocks, inodes = 1 << 18, 1 << 20
	return Statfs{
		Type:    0x01021994,
		Bsize:   memPage,
		Frsize:  memPage,
		Blocks:  blocks,
		Bfree:   blocks - min(used, blocks),
		Bavail:  blocks - min(used, blocks),
		Files:   inodes,
		Ffree:   inodes - min(files, inodes),
		Namelen: 255,
		ID:      memDev,
	}, nil
}

// OpenDir opens the named directory. It fails on a symbolic link in the last
// element.
func (m *Mem) OpenDir(name string) (Dir, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	n, err := m.find(name, false)
	if err == nil {
		err = m.checkDir(n)
	}
	if err != nil {
		return nil, &fs.PathError{Op: "opendir", Path: name, Err: err}
	}
	return &memDir{m: m, n: n, name: name}, nil
}

// checkDir returns the error of opendir on n, or nil. The caller holds m.mu.
func (m *Mem) checkDir(n *memNode) error {
	switch {
	case n.isLink():
		return syscall.ELOOP
	case !n.isDir():
		return syscall.ENOTDIR
	case !m.can(n, permRead):
		return syscall.EACCES
	}
	return nil
}

// memDir is a directory of a [Mem] that is open. It holds the directory
// itself, so a rename of the directory or of its parents does not change
// what it names.
type memDir struct {
	m    *Mem
	n    *memNode
	name string
}

// child returns the entry name of d for the operation op. The caller holds
// d.m.mu.
func (d *memDir) child(op, name string) (*memNode, error) {
	if name == "" || name == "." || name == ".." || strings.ContainsAny(name, "/\x00") {
		return nil, &fs.PathError{Op: op, Path: name, Err: fs.ErrInvalid}
	}
	if !d.m.can(d.n, permExec) {
		return nil, &fs.PathError{Op: op, Path: name, Err: syscall.EACCES}
	}
	c, ok := d.n.children[name]
	if !ok {
		return nil, &fs.PathError{Op: op, Path: name, Err: fs.ErrNotExist}
	}
	return c, nil
}

// own does what child does for a method that also takes ".", the directory
// itself.
func (d *memDir) own(op, name string) (*memNode, error) {
	if name == "." {
		return d.n, nil
	}
	return d.child(op, name)
}

// Stat returns the information of the directory.
func (d *memDir) Stat() (fs.FileInfo, error) {
	d.m.mu.Lock()
	defer d.m.mu.Unlock()
	return d.n.info(d.name), nil
}

// ReadDir returns the entries of the directory, the newest first, as
// readdir(3) gives them on tmpfs.
func (d *memDir) ReadDir() ([]fs.DirEntry, error) {
	d.m.mu.Lock()
	defer d.m.mu.Unlock()
	return d.n.unordered(), nil
}

// Lstat returns the information of the entry name.
func (d *memDir) Lstat(name string) (fs.FileInfo, error) {
	d.m.mu.Lock()
	defer d.m.mu.Unlock()
	c, err := d.own("lstat", name)
	if err != nil {
		return nil, err
	}
	return c.info(name), nil
}

// OpenDir opens the directory name in d.
func (d *memDir) OpenDir(name string) (Dir, error) {
	d.m.mu.Lock()
	defer d.m.mu.Unlock()
	c, err := d.child("opendir", name)
	if err != nil {
		return nil, err
	}
	if err := d.m.checkDir(c); err != nil {
		return nil, &fs.PathError{Op: "opendir", Path: name, Err: err}
	}
	return &memDir{m: d.m, n: c, name: name}, nil
}

// Remove removes the entry name.
func (d *memDir) Remove(name string, dir bool) error {
	d.m.mu.Lock()
	defer d.m.mu.Unlock()
	if _, err := d.child("remove", name); err != nil {
		return err
	}
	if err := d.m.unlink(d.n, name, dir); err != nil {
		return &fs.PathError{Op: "remove", Path: name, Err: err}
	}
	return nil
}

// Chmod sets the mode of the entry name. It fails on a symbolic link.
func (d *memDir) Chmod(name string, mode fs.FileMode) error {
	d.m.mu.Lock()
	defer d.m.mu.Unlock()
	c, err := d.own("chmod", name)
	if err != nil {
		return err
	}
	if c.isLink() {
		err = syscall.ELOOP
	} else {
		err = d.m.chmod(c, mode)
	}
	if err != nil {
		return &fs.PathError{Op: "chmod", Path: name, Err: err}
	}
	c.ctime = time.Now()
	return nil
}

// Rename gives the entry oldname the name newname.
func (d *memDir) Rename(oldname, newname string) error {
	d.m.mu.Lock()
	defer d.m.mu.Unlock()
	c, err := d.child("rename", oldname)
	if err != nil {
		return err
	}
	old, err := d.child("rename", newname)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if old == c {
		return nil
	}
	if old != nil {
		if err = d.m.unlink(d.n, newname, c.isDir()); err != nil {
			return &fs.PathError{Op: "rename", Path: oldname, Err: err}
		}
	}
	if !d.m.can(d.n, permWrite) {
		return &fs.PathError{Op: "rename", Path: oldname, Err: syscall.EACCES}
	}
	delete(d.n.children, oldname)
	delete(d.n.order, oldname)
	d.m.add(d.n, newname, c)
	d.n.touch()
	c.ctime = time.Now()
	return nil
}

// Lchown sets the owner and the group of the entry name.
func (d *memDir) Lchown(name string, uid, gid int) error {
	d.m.mu.Lock()
	defer d.m.mu.Unlock()
	c, err := d.own("lchown", name)
	if err != nil {
		return err
	}
	if err := d.m.chown(c, uid, gid); err != nil {
		return &fs.PathError{Op: "lchown", Path: name, Err: err}
	}
	c.ctime = time.Now()
	return nil
}

// Close closes the directory.
func (d *memDir) Close() error {
	return nil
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
	if readDevice(f.n, p) {
		return len(p), nil
	}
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
// the offset. A file that is not regular drops what it gets, except
// /dev/full, which refuses it.
func (f *memFile) Write(p []byte) (int, error) {
	f.m.mu.Lock()
	defer f.m.mu.Unlock()
	if err := f.check("write", O_WRONLY); err != nil {
		return 0, err
	}
	if fullDevice(f.n) {
		return 0, &fs.PathError{Op: "write", Path: f.name, Err: syscall.ENOSPC}
	}
	if !f.n.mode.IsRegular() {
		return len(p), nil
	}
	if f.flag&O_APPEND != 0 {
		f.off = int64(len(f.n.data))
	}
	end := f.off + int64(len(p))
	if end > memMaxSize {
		return 0, &fs.PathError{Op: "write", Path: f.name, Err: syscall.EFBIG}
	}
	if end > int64(len(f.n.data)) {
		f.n.data = append(f.n.data, make([]byte, end-int64(len(f.n.data)))...)
	}
	copy(f.n.data[f.off:], p)
	f.off = end
	f.n.touch()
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

// Truncate sets the size of f, which must be open to write.
func (f *memFile) Truncate(size int64) error {
	f.m.mu.Lock()
	defer f.m.mu.Unlock()
	if err := f.check("truncate", O_WRONLY); err != nil {
		return err
	}
	if f.n.isDir() {
		return &fs.PathError{Op: "truncate", Path: f.name, Err: syscall.EISDIR}
	}
	if err := f.n.truncate(size); err != nil {
		return &fs.PathError{Op: "truncate", Path: f.name, Err: err}
	}
	return nil
}

// Fallocate changes a range of f as tmpfs does: it allocates a range and
// makes f larger, punches a hole, which reads as zeros, and refuses to
// collapse, to insert or to zero a range, with EOPNOTSUPP. A Mem keeps no
// holes, so a hole keeps its blocks.
func (f *memFile) Fallocate(mode uint32, off, length int64) error {
	f.m.mu.Lock()
	defer f.m.mu.Unlock()
	fail := func(err error) error {
		return &fs.PathError{Op: "fallocate", Path: f.name, Err: err}
	}
	if err := f.check("fallocate", O_WRONLY); err != nil {
		return err
	}
	switch {
	case off < 0 || length <= 0:
		return fail(syscall.EINVAL)
	case f.n.isDir():
		return fail(syscall.EISDIR)
	case !f.n.mode.IsRegular():
		return fail(syscall.ENODEV)
	case mode&^(FallocKeepSize|FallocPunchHole) != 0:
		return fail(syscall.EOPNOTSUPP)
	case mode&FallocPunchHole != 0 && mode&FallocKeepSize == 0:
		return fail(syscall.EOPNOTSUPP)
	case off > memMaxSize-length:
		return fail(syscall.EFBIG)
	}
	end := off + length
	size := int64(len(f.n.data))
	if mode&FallocPunchHole != 0 {
		clear(f.n.data[min(off, size):min(end, size)])
	} else if end > size && mode&FallocKeepSize == 0 {
		if err := f.n.truncate(end); err != nil {
			return fail(err)
		}
	}
	f.n.touch()
	return nil
}

// Attrs returns the attribute flags of f.
func (f *memFile) Attrs() (uint32, error) {
	f.m.mu.Lock()
	defer f.m.mu.Unlock()
	if f.closed {
		return 0, &fs.PathError{Op: "getflags", Path: f.name, Err: fs.ErrClosed}
	}
	return f.n.attrs, nil
}

// SetAttrs sets the attribute flags of f, as tmpfs does: it keeps only
// AttrImmutable, AttrAppend, AttrNoDump and AttrNoAtime, and refuses others
// with EOPNOTSUPP. Only the owner and the user 0 can set them, and only the
// user 0 can change AttrImmutable and AttrAppend. A Mem does not enforce
// the flags.
func (f *memFile) SetAttrs(flags uint32) error {
	f.m.mu.Lock()
	defer f.m.mu.Unlock()
	fail := func(err error) error {
		return &fs.PathError{Op: "setflags", Path: f.name, Err: err}
	}
	const kept = AttrImmutable | AttrAppend | AttrNoDump | AttrNoAtime
	const root = AttrImmutable | AttrAppend
	switch {
	case f.closed:
		return fail(fs.ErrClosed)
	case flags&^kept != 0:
		return fail(syscall.EOPNOTSUPP)
	case f.m.uid != 0 && f.n.uid != f.m.uid:
		return fail(syscall.EPERM)
	case f.m.uid != 0 && (flags^f.n.attrs)&root != 0:
		return fail(syscall.EPERM)
	}
	f.n.attrs = flags
	f.n.ctime = time.Now()
	return nil
}

// Sync does nothing but check that f is open.
func (f *memFile) Sync() error {
	f.m.mu.Lock()
	defer f.m.mu.Unlock()
	if f.closed {
		return &fs.PathError{Op: "sync", Path: f.name, Err: fs.ErrClosed}
	}
	return nil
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
	name string
	size int64
	mode fs.FileMode
	stat FileStat
}

// Name returns the last element of the name of the file.
func (i *memInfo) Name() string { return i.name }

// Size returns the length of a regular file, or of the text of a link, or
// the size that tmpfs gives a directory.
func (i *memInfo) Size() int64 { return i.size }

// Mode returns the mode of the file.
func (i *memInfo) Mode() fs.FileMode { return i.mode }

// ModTime returns the time of the last modification.
func (i *memInfo) ModTime() time.Time { return i.stat.Mtime }

// IsDir reports whether the file is a directory.
func (i *memInfo) IsDir() bool { return i.mode.IsDir() }

// Sys returns the details of the file, a *[FileStat].
func (i *memInfo) Sys() any { return &i.stat }
