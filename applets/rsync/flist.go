package rsync

import (
	"cmp"
	"encoding/binary"
	"math"
	"runtime"
	"slices"
	"strings"
	"sync"
)

// This file holds the list of files: its entries, their order, and their
// form on the wire. The two sides sort each list in the same way, and then
// name a file by its index.

// The flags before an entry.
const (
	flagTop         = 1 << 0
	flagSameMode    = 1 << 1
	flagExtended    = 1 << 2
	flagSameUID     = 1 << 3
	flagSameGID     = 1 << 4
	flagSameName    = 1 << 5
	flagLongName    = 1 << 6
	flagSameTime    = 1 << 7
	flagSameMajor   = 1 << 8 // devices
	flagNoContent   = 1 << 8 // directories
	flagHardLink    = 1 << 9
	flagUserName    = 1 << 10
	flagGroupName   = 1 << 11
	flagFirstLink   = 1 << 12 // files with flagHardLink
	flagErrorAtEnd  = 1 << 12 // with flagExtended alone, the end of a list
	flagNsec        = 1 << 13
	flagSameAtime   = 1 << 14
	flagBirthIsTime = 1 << 17
	flagOldDev      = 1 << 10 // files with flagHardLink, before version 30
	flagOldMinor    = 1 << 11 // devices, before version 30
	flagOldDevice   = 1 << 2  // the same device, before version 28
)

// The limits of what the wire can hold.
const (
	maxPath = 4096
	maxLink = 4096
)

// entry is one file of the list.
type entry struct {
	// dir and name are the path in the transfer. dir is "" at the top, and
	// the entry of the top itself has the name ".".
	dir, name    string
	link         string
	sum          string
	size         int64
	mtime, atime stamp
	mode         uint32
	uid, gid     int32
	major, minor uint32
	// group is the index of the first file of a set of hard links, or -1.
	group int32
	// acl, defaultACL and xattr are indexes into the lists of the session,
	// or -1.
	acl, defaultACL, xattr int32
	// src is the source on the sender: the tree that the file is in.
	src *source
	// root is true for the top directory of a source, dup for an entry that
	// another one with the same name replaces, bare for a directory whose
	// files do not take part, and sent for a file that went out once.
	root, dup, bare, sent bool
	// listed is true for a directory whose list came.
	listed bool
	// done is true for a directory that came before what is in it.
	done bool
	// pruned is true for a directory that --prune-empty-dirs drops.
	pruned bool
	// first is true for the first file of a set of hard links.
	first bool
	// followed is true for a link that the sender takes for its target.
	followed bool
	// dev is the file system of a directory of the sender, and hops the
	// number of links to directories in its path.
	dev  uint64
	hops int
	// twins holds the directories of other sources with the same name.
	twins []*entry
}

func (e *entry) path() string {
	if e.dir == "" {
		return e.name
	}
	return e.dir + "/" + e.name
}

func (e *entry) kind() uint32    { return e.mode & typeMask }
func (e *entry) isDir() bool     { return e.kind() == typeDir }
func (e *entry) isFile() bool    { return e.kind() == typeFile }
func (e *entry) isLink() bool    { return e.kind() == typeLink }
func (e *entry) isDevice() bool  { return e.kind() == typeChar || e.kind() == typeBlock }
func (e *entry) isSpecial() bool { return e.kind() == typeFifo || e.kind() == typeSocket }

// compareEntries orders two entries. In each directory, the files come first
// and the directories after them, each with what is in it. The name of a
// directory compares with a "/" at its end.
func compareEntries(a, b *entry) int {
	if a.dir == b.dir {
		return compareNames(a.name, a.isDir(), true, b.name, b.isDir(), true)
	}
	pa, pb := a.path(), b.path()
	i := 0
	for k := 0; k < len(pa) && k < len(pb) && pa[k] == pb[k]; k++ {
		if pa[k] == '/' {
			i = k + 1
		}
	}
	na, _, onA := strings.Cut(pa[i:], "/")
	nb, _, onB := strings.Cut(pb[i:], "/")
	return compareNames(na, onA || a.isDir(), !onA, nb, onB || b.isDir(), !onB)
}

// comparePlain orders two entries as the versions before 29 do: by the bytes of
// the whole path.
func comparePlain(a, b *entry) int {
	if a.dir == b.dir {
		return strings.Compare(a.name, b.name)
	}
	return strings.Compare(a.path(), b.path())
}

// compareNames compares two elements of one directory. end is false when the
// path goes on after the element.
func compareNames(a string, dirA, endA bool, b string, dirB, endB bool) int {
	if a == "." && dirA || b == "." && dirB {
		if a == b {
			return 0
		}
		if a == "." && dirA {
			return -1
		}
		return 1
	}
	if dirA != dirB {
		if dirA {
			return 1
		}
		return -1
	}
	if !dirA {
		return strings.Compare(a, b)
	}
	if a == b {
		switch {
		case endA == endB:
			return 0
		case endA:
			return -1
		}
		return 1
	}
	n := min(len(a), len(b))
	if c := strings.Compare(a[:n], b[:n]); c != 0 {
		return c
	}
	if len(a) == n {
		return cmp.Compare('/', b[n])
	}
	return cmp.Compare(a[n], '/')
}

// flist is one list of the transfer. Without the recursion in steps, there is
// only one.
type flist struct {
	// start is the index of the first entry.
	start int32
	// before counts the files of the lists before this one.
	before int
	// files holds the entries in order. Those with dup set count too.
	files []*entry
	// parent is the directory of the files, and nil in the first list
	// without ".". lists.add finds the one of the first list.
	parent *entry
	// pending counts the files whose data did not arrive yet. The mutex of
	// lists guards it.
	pending int
	// plain is true for the order before version 29.
	plain bool
}

func (l *flist) compare(a, b *entry) int {
	if l.plain {
		return comparePlain(a, b)
	}
	return compareEntries(a, b)
}

func (l *flist) end() int32 { return l.start + int32(len(l.files)) }

// arrange sorts the list and marks the entries that are there twice.
func (l *flist) arrange() {
	slices.SortStableFunc(l.files, l.compare)
	var a *entry
	for _, b := range l.files {
		if a == nil || a.dir != b.dir || a.name != b.name || a.isDir() != b.isDir() && !l.plain {
			a = b
			continue
		}
		if a.isDir() != b.isDir() {
			// Only the plain order puts a file next to a directory of the same
			// name. The directory stays.
			if b.isDir() {
				a.dup, a = true, b
			} else {
				b.dup = true
			}
			continue
		}
		b.dup = true
		if a.isDir() && !b.bare {
			if a.twins = append(a.twins, b); a.bare {
				a.bare, a.root = false, b.root
			}
		}
	}
}

// lists holds the lists of a side, which its goroutines share.
type lists struct {
	mu   sync.Mutex
	cond *sync.Cond
	all  []*flist
	// dirs holds the directories of all lists, by the number that a later
	// list names its parent with.
	dirs []*entry
	// eof is true when no more lists come.
	eof bool
	// phase counts the turns that the reader finished, and err is the error
	// that ended a goroutine.
	phase int
	err   error
	// wake is true when messages wait for a flush.
	wake bool
	// next is the first index of the next list.
	next int32
	// total counts the files, and gone the lists that left all.
	total, gone int
}

func newLists(steps bool) *lists {
	l := &lists{}
	l.cond = sync.NewCond(&l.mu)
	if steps {
		l.next = 1
	}
	return l
}

// add puts the list f, which is in order, after the others.
func (l *lists) add(f *flist) {
	l.mu.Lock()
	defer l.mu.Unlock()
	f.start = l.next
	if len(l.all)+l.gone == 0 && f.start > 0 {
		// The top is the parent of the files of the first list.
		for _, e := range f.files {
			if !e.dup && e.isDir() && e.path() == "." {
				f.parent = e
				break
			}
		}
	}
	// One index before each list stands for its directory.
	l.next = f.end() + 1
	l.all = append(l.all, f)
	f.before = l.total
	l.total += len(f.files)
	for _, e := range f.files {
		if e.isDir() {
			l.dirs = append(l.dirs, e)
		}
	}
	l.cond.Broadcast()
}

// drop removes the first list, which nothing needs any more.
func (l *lists) drop() *flist {
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.all) == 0 {
		return nil
	}
	f := l.all[0]
	l.all[0] = nil
	l.all = l.all[1:]
	l.gone++
	return f
}

// place returns how many files come up to the one with the index n.
func (l *lists) place(n int32) int32 {
	f, _ := l.find(n)
	if f == nil {
		return 0
	}
	return int32(f.before) + n - f.start + 1
}

// find returns the list and the entry of the index n. The index before a list
// gives its directory.
func (l *lists) find(n int32) (*flist, *entry) {
	l.mu.Lock()
	defer l.mu.Unlock()
	i, _ := slices.BinarySearchFunc(l.all, n, func(f *flist, n int32) int {
		if f.end() <= n {
			return -1
		}
		return 1
	})
	if i == len(l.all) {
		return nil, nil
	}
	f := l.all[i]
	switch {
	case n >= f.start:
		return f, f.files[n-f.start]
	case n == f.start-1 && f.parent != nil:
		return f, f.parent
	}
	return nil, nil
}

// fail ends the wait of every goroutine with err.
func (l *lists) fail(err error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.err == nil {
		l.err = err
	}
	l.cond.Broadcast()
}

// The codec of the entries.

// listCodec holds what the next entry of a list compares with.
type listCodec struct {
	s            *session
	last         string
	mode         uint32
	mtime, atime int64
	uid, gid     int32
	major        uint32
	// device is the number of the last device, before version 28.
	device uint32
	// nameless counts the files without a number of the system.
	nameless uint64
	// known is true when uid and gid went out. The IDs of the first entry
	// go out even when they are 0, because their names go with them.
	known bool
	// inList holds the entries of the list in the order of the wire.
	inList []*entry
	start  int32
	// users and groups hold the IDs whose names went out.
	users, groups map[int32]bool
	// links maps a file of the sender to the first index of its set.
	links map[[2]uint64]int32
	// dev is the file system of the last entry with a hard link, before
	// version 30.
	dev int64
	buf []byte
}

func newListCodec(s *session) *listCodec {
	return &listCodec{s: s, users: map[int32]bool{}, groups: map[int32]bool{}, links: map[[2]uint64]int32{}}
}

// begin starts a list whose first index is start.
func (c *listCodec) begin(start int32) {
	c.start, c.inList = start, nil
}

// readList reads a list to its end, and returns the error number of the
// sender.
func (c *listCodec) readList(parent string, first bool) ([]*entry, int32) {
	in := c.s.conn
	var out []*entry
	for {
		flags := c.readFlags()
		if flags == 0 || flags == flagExtended|flagErrorAtEnd && !c.s.has(canVarintFlags) {
			code := int32(0)
			if flags != 0 || c.s.has(canVarintFlags) {
				code = in.readVarint()
			}
			c.inList = nil
			return out, code
		}
		e := c.read(flags)
		if !first {
			// A later list holds only what is right in its directory. A
			// name that leads elsewhere is an attack.
			if e.dir != parent || e.name == "." {
				failf(exitUnsupported, "ABORTING due to invalid path from sender: %s is not in %s", c.s.show(e.path()), c.s.show(pick(parent == "", ".", parent)))
			}
		}
		out = append(out, e)
		if len(out) > maxList {
			failf(exitStream, "the list has more than %d files", maxList)
		}
	}
}

// maxList is the number of files that one list can have.
const maxList = 1 << 28

// readFlags reads the flags of the next entry, which are 0 at the end of the
// list.
func (c *listCodec) readFlags() int {
	in := c.s.conn
	if c.s.has(canVarintFlags) {
		return int(in.readVarint())
	}
	flags := int(in.readByte())
	if flags&flagExtended != 0 && c.s.version >= versionFlags {
		flags |= int(in.readByte()) << 8
	}
	return flags
}

// read reads the entry with the flags flags.
func (c *listCodec) read(flags int) *entry {
	s, in := c.s, c.s.conn
	e := &entry{group: -1, acl: -1, defaultACL: -1, xattr: -1}
	same := 0
	if flags&flagSameName != 0 {
		same = int(in.readByte())
	}
	more := 0
	if flags&flagLongName != 0 {
		more = in.readCount("length of a name", maxPath)
	} else {
		more = int(in.readByte())
	}
	if same > len(c.last) || same+more > maxPath {
		failf(exitStream, "overflow of a name: %d and %d bytes", same, more)
	}
	name := c.last[:same] + in.readString(more)
	c.last = name
	e.dir, e.name = s.cleanName(name)
	if n := len(c.inList); n > 0 && c.inList[n-1].dir == e.dir {
		// The entries of one directory share its name.
		e.dir = c.inList[n-1].dir
	}
	ndx := c.start + int32(len(c.inList))
	c.inList = append(c.inList, e)

	old := in.old
	if s.o.hardLinks && flags&flagHardLink != 0 && !old {
		e.group, e.first = ndx, true
		if flags&flagFirstLink == 0 {
			first := in.readVarint()
			if first < 0 || first >= ndx {
				failf(exitStream, "a hard link to the file %d, which is not there", first)
			}
			e.group, e.first = first, false
			if first >= c.start {
				o := c.inList[first-c.start]
				if !o.first {
					failf(exitStream, "a hard link to the file %d, which is not the first", first)
				}
				e.size, e.mtime, e.atime, e.mode = o.size, o.mtime, o.atime, o.mode
				e.uid, e.gid, e.major, e.minor, e.link, e.sum = o.uid, o.gid, o.major, o.minor, o.link, o.sum
				c.keep(e, s.sendsDevice(e))
				c.readExtras(e)
				return e
			}
		}
	}
	e.size = in.readVarlong(3)
	if e.size < 0 {
		failf(exitStream, "the file %s has the size %d", s.show(name), e.size)
	}
	if flags&flagSameTime == 0 && old {
		if c.mtime = int64(in.readInt()); s.version < versionItems {
			// The number has no sign, as in rsync and openrsync.
			c.mtime = int64(uint32(c.mtime))
		}
	} else if flags&flagSameTime == 0 {
		c.mtime = in.readVarlong(4)
	}
	e.mtime.sec = c.mtime
	if flags&flagNsec != 0 && !old {
		n := in.readVarint()
		if n < 0 || n > 999_999_999 {
			failf(exitStream, "the file %s has %d nanoseconds", s.show(name), n)
		}
		e.mtime.nsec = n
	}
	if flags&flagSameMode == 0 {
		c.mode = uint32(in.readInt())
	}
	e.mode = c.mode & (typeMask | modeBits)
	switch e.kind() {
	case typeFile, typeDir, typeLink, typeChar, typeBlock, typeFifo, typeSocket, 0:
	default:
		failf(exitStream, "the file %s has the mode %o", s.show(name), c.mode)
	}
	if s.o.atimes && !e.isDir() {
		if flags&flagSameAtime == 0 {
			// This number always has the new form.
			c.atime = in.readPacked(4)
		}
		e.atime.sec = c.atime
	}
	if s.o.owner {
		if flags&flagSameUID == 0 {
			c.uid = in.readVarint()
			if flags&flagUserName != 0 && !old {
				s.users.learn(c.uid, in.readString(int(in.readByte())))
			}
		}
		e.uid = c.uid
	}
	if s.o.group {
		if flags&flagSameGID == 0 {
			c.gid = in.readVarint()
			if flags&flagGroupName != 0 && !old {
				s.groups.learn(c.gid, in.readString(int(in.readByte())))
			}
		}
		e.gid = c.gid
	}
	if s.sendsDevice(e) && s.version < versionFlags {
		if flags&flagOldDevice == 0 {
			c.device = uint32(in.readInt())
		}
		if e.isDevice() {
			e.major, e.minor = splitDevice(uint64(c.device))
		}
	} else if s.sendsDevice(e) {
		if flags&flagSameMajor == 0 {
			c.major = uint32(in.readVarint())
		}
		if e.major = c.major; old && flags&flagOldMinor != 0 {
			e.minor = uint32(in.readByte())
		} else {
			e.minor = uint32(in.readVarint())
		}
	}
	if e.isDir() {
		e.root = flags&flagTop != 0
		e.bare = flags&flagNoContent != 0 || old && s.o.recursive == 0 && !e.root
	}
	if s.o.links && e.isLink() {
		e.link = in.readString(in.readCount("length of a link", maxLink))
		if e.link == "" || strings.IndexByte(e.link, 0) >= 0 {
			failf(exitStream, "the symbolic link %s has a wrong text", s.show(name))
		}
	}
	if old && s.o.hardLinks && (flags&flagHardLink != 0 || s.version < versionFlags && e.isFile()) {
		if flags&flagOldDev == 0 {
			c.dev = in.readVarlong(0)
		}
		id := [2]uint64{uint64(c.dev), uint64(in.readVarlong(0))}
		first, ok := c.links[id]
		if !ok {
			first = ndx
			c.links[id] = ndx
		}
		e.group, e.first = first, !ok
	}
	if s.o.checksum && e.isFile() {
		e.sum = in.readString(s.fileSum.size)
	} else if s.o.checksum && s.version < versionFlags {
		// Every entry has the place of a checksum.
		_ = in.readString(s.fileSum.size)
	}
	c.readExtras(e)
	return e
}

// keep makes e what the next entry compares with. An entry that repeats
// another one counts too.
func (c *listCodec) keep(e *entry, device bool) {
	o := c.s.o
	c.mode, c.mtime = e.mode, e.mtime.sec
	if o.atimes && !e.isDir() {
		c.atime = e.atime.sec
	}
	if o.owner {
		c.uid = e.uid
	}
	if o.group {
		c.gid = e.gid
	}
	if device {
		c.major = e.major
	}
}

// readExtras reads the access control lists and the attributes of e.
func (c *listCodec) readExtras(e *entry) {
	if c.s.o.acls && !e.isLink() {
		c.s.readACL(e)
	}
	if c.s.o.xattrs {
		e.xattr = c.s.readXattrs()
	}
}

// sendsDevice reports whether the numbers of a device follow for e.
func (s *session) sendsDevice(e *entry) bool {
	return s.o.devices && e.isDevice() || s.o.specials && e.isSpecial() && s.version < 31
}

// cleanName checks the name of an entry, and takes it apart. A name that
// could lead out of the target ends the run.
func (s *session) cleanName(name string) (dir, base string) {
	abs := ""
	if s.o.relative > 0 && len(name) > 1 && name[0] == '/' {
		// The path of an absolute source counts from the target.
		abs, name = "/", strings.TrimLeft(name, "/")
	}
	bad := name == "" || name[0] == '/' || strings.IndexByte(name, 0) >= 0
	if runtime.GOOS == "windows" && strings.ContainsAny(name, `\:`) {
		bad = true
	}
	name = strings.TrimSuffix(name, "/")
	if name != "." {
		for elem := range strings.SplitSeq(name, "/") {
			bad = bad || elem == "" || elem == "." || elem == ".."
		}
	}
	if bad {
		failf(exitUnsupported, "ABORTING due to unsafe pathname from sender: %s", s.show(name))
	}
	return splitEntry(abs + name)
}

// write adds the entry e to the list that is open.
func (c *listCodec) write(e *entry, id [2]uint64, nlink uint64) {
	s, b := c.s, c.buf[:0]
	name := e.path()
	defer func() { c.known = true }()
	if id[1] == 0 {
		// The system does not tell the number of a file, as on Windows. Before
		// version 28, the numbers go out for each file, and files with the same
		// numbers are one file. So each gets another one.
		c.nameless++
		id = [2]uint64{0, c.nameless}
	}
	flags := 0
	if e.root {
		flags |= flagTop
	}
	if e.isDir() && e.bare {
		flags |= flagNoContent
	}
	if e.mode == c.mode {
		flags |= flagSameMode
	}
	var user, group string
	if !s.o.owner || c.known && e.uid == c.uid {
		flags |= flagSameUID
	} else if s.steps && !s.o.numeric && !c.users[e.uid] {
		c.users[e.uid] = true
		if user = s.users.name(e.uid); user != "" {
			flags |= flagUserName
		}
	}
	if !s.o.group || c.known && e.gid == c.gid {
		flags |= flagSameGID
	} else if s.steps && !s.o.numeric && !c.groups[e.gid] {
		c.groups[e.gid] = true
		if group = s.groups.name(e.gid); group != "" {
			flags |= flagGroupName
		}
	}
	if e.mtime.sec == c.mtime {
		flags |= flagSameTime
	}
	if e.mtime.nsec != 0 && s.version >= 31 {
		flags |= flagNsec
	}
	if s.o.atimes && !e.isDir() && e.atime.sec == c.atime {
		flags |= flagSameAtime
	}
	device, old := s.sendsDevice(e), s.conn.old
	if device && e.major == c.major {
		flags |= flagSameMajor
	}
	var short bool
	if s.o.hardLinks && nlink > 1 && !e.isDir() && e.kind() != 0 {
		flags |= flagHardLink
		ndx := c.start + int32(len(c.inList))
		if first, ok := c.links[id]; ok {
			e.group, short = first, first >= c.start && !old
		} else {
			c.links[id] = ndx
			e.group, e.first = ndx, true
			if !old {
				flags |= flagFirstLink
			}
		}
		if old && int64(id[0]) == c.dev {
			flags |= flagOldDev
		}
	}
	if device && old && e.minor <= 0xff {
		flags |= flagOldMinor
	}
	oldest := s.version < versionFlags
	if oldest {
		// One byte holds the flags. The number of a device always goes out,
		// because openrsync compares it with another one than rsync.
		flags &= 0xff
	}
	same := 0
	for same < len(name) && same < len(c.last) && same < 255 && name[same] == c.last[same] {
		same++
	}
	if same > 0 {
		flags |= flagSameName
	}
	if len(name)-same > 255 {
		flags |= flagLongName
	}

	if s.has(canVarintFlags) {
		if flags == 0 {
			flags = flagExtended
		}
		b = s.conn.appendNumber(b, int32(flags))
	} else {
		if flags == 0 && !e.isDir() {
			// The bit means nothing on a file. It only avoids a zero.
			flags = flagTop
		} else if flags == 0 && oldest {
			// The length of the name then has four bytes.
			flags = flagLongName
		} else if flags == 0 || flags > 0xff {
			flags |= flagExtended
		}
		b = append(b, byte(flags))
		if flags&flagExtended != 0 {
			b = append(b, byte(flags>>8))
		}
	}
	if same > 0 {
		b = append(b, byte(same))
	}
	if flags&flagLongName != 0 {
		b = s.conn.appendNumber(b, int32(len(name)-same))
	} else {
		b = append(b, byte(len(name)-same))
	}
	b = append(b, name[same:]...)
	c.last = name
	c.inList = append(c.inList, e)
	if flags&flagHardLink != 0 && !e.first && !old {
		b = s.conn.appendNumber(b, e.group)
	}
	if !short {
		b = s.conn.appendLong(b, e.size, 3)
		if flags&flagSameTime == 0 && s.version < versionItems {
			b = binary.LittleEndian.AppendUint32(b, uint32(e.mtime.sec))
		} else if flags&flagSameTime == 0 && old {
			// A time after 2038 does not fit.
			b = binary.LittleEndian.AppendUint32(b, uint32(int32(min(max(e.mtime.sec, math.MinInt32), math.MaxInt32))))
		} else if flags&flagSameTime == 0 {
			b = appendVarlong(b, e.mtime.sec, 4)
		}
		if flags&flagNsec != 0 {
			b = s.conn.appendNumber(b, e.mtime.nsec)
		}
		if flags&flagSameMode == 0 {
			b = append(b, byte(e.mode), byte(e.mode>>8), byte(e.mode>>16), byte(e.mode>>24))
		}
		if s.o.atimes && !e.isDir() && flags&flagSameAtime == 0 {
			b = appendVarlong(b, e.atime.sec, 4)
		}
		// The bits that say that a name follows have another meaning before
		// version 30.
		addID := func(same int, n int32, name string) {
			if flags&same != 0 {
				return
			}
			b = s.conn.appendNumber(b, n)
			if name != "" {
				b = append(append(b, byte(len(name))), name...)
			}
		}
		if s.o.owner {
			addID(flagSameUID, e.uid, user)
		}
		if s.o.group {
			addID(flagSameGID, e.gid, group)
		}
		if device && oldest {
			b = binary.LittleEndian.AppendUint32(b, uint32(joinDevice(e.major, e.minor)))
		} else if device {
			if flags&flagSameMajor == 0 {
				b = s.conn.appendNumber(b, int32(e.major))
			}
			if flags&flagOldMinor != 0 && old {
				b = append(b, byte(e.minor))
			} else {
				b = s.conn.appendNumber(b, int32(e.minor))
			}
		}
		if s.o.links && e.isLink() {
			b = append(s.conn.appendNumber(b, int32(len(e.link))), e.link...)
		}
		if old && flags&flagHardLink != 0 || oldest && s.o.hardLinks && e.isFile() {
			if flags&flagOldDev == 0 {
				c.dev = int64(id[0])
				b = s.conn.appendLong(b, c.dev, 0)
			}
			b = s.conn.appendLong(b, int64(id[1]), 0)
		}
		if s.o.checksum && e.isFile() {
			b = append(b, e.sum...)
		} else if s.o.checksum && oldest {
			b = append(b, make([]byte, s.fileSum.size)...)
		}
	}
	c.keep(e, device)
	if s.o.acls && !e.isLink() {
		b = s.appendACL(b, e)
	}
	if s.o.xattrs {
		b = s.appendXattrs(b, e)
	}
	c.buf = b
	s.conn.write(b)
}

// finish ends the list that is open. code is the error number of the walk.
func (c *listCodec) finish(code int32) {
	out := c.s.conn
	switch {
	case c.s.has(canVarintFlags):
		out.writeVarint(0)
		out.writeVarint(code)
	case code != 0 && (c.s.version >= 31 || c.s.has(canSafeList)):
		out.writeByte(flagExtended)
		out.writeByte(flagErrorAtEnd >> 8)
		out.writeVarint(code)
	default:
		out.writeByte(0)
	}
	c.inList = nil
}
