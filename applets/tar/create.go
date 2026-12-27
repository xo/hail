package tar

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"errors"
	"io"
	"io/fs"
	"path"
	"strconv"
	"strings"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/lzo"
	"github.com/xo/hail/vfs"
)

// archiveWriter writes the blocks of an archive, and pads the archive to
// whole records at its end.
type archiveWriter struct {
	w       io.Writer
	n       int64
	record  int64
	closers []io.Closer
}

// write writes b to the archive.
func (a *archiveWriter) write(b []byte) error {
	n, err := a.w.Write(b)
	a.n += int64(n)
	return err
}

// finish writes the two blocks of zeros that end an archive, pads it to
// a whole record, and closes the compressor.
func (a *archiveWriter) finish() error {
	end := 2*blockSize + (a.record-(a.n+2*blockSize)%a.record)%a.record
	if err := a.write(make([]byte, end)); err != nil {
		return err
	}
	for i := len(a.closers) - 1; i >= 0; i-- {
		if err := a.closers[i].Close(); err != nil {
			return err
		}
	}
	return nil
}

// openOutput opens the archive to write it, with the compressor that the
// options ask for. head is written first, as the members of an archive
// that tar appends to.
func (t *tarrer) openOutput(head []byte) (*archiveWriter, applet.Result, bool) {
	o := t.o
	var w io.Writer
	var closers []io.Closer
	if o.file == "-" {
		bw := bufio.NewWriter(t.inv.Stdout)
		w, closers = bw, []io.Closer{flusher{bw}}
	} else {
		f, err := t.inv.OpenFile(o.file, vfs.O_WRONLY|vfs.O_CREATE|vfs.O_TRUNC, 0o666)
		if err != nil {
			return nil, t.fatal("%s: Cannot open: %s", t.esc(o.file), applet.ErrorText(err)), false
		}
		bw := bufio.NewWriter(f)
		w, closers = bw, []io.Closer{f, flusher{bw}}
	}
	switch {
	case o.gzip:
		zw := gzip.NewWriter(w)
		w, closers = zw, append(closers, zw)
	case o.lzop:
		zw, err := lzo.NewWriter(w, t.inv.Now().Unix())
		if err != nil {
			return nil, t.fatal("%s: Cannot write: %s", t.esc(o.file), applet.ErrorText(err)), false
		}
		w, closers = zw, append(closers, zw)
	case o.bzip2, o.xz:
		prog := "bzip2"
		if o.xz {
			prog = "xz"
		}
		for i := len(closers) - 1; i >= 0; i-- {
			_ = closers[i].Close()
		}
		return nil, t.fatal("%s: Cannot exec: %s", prog, applet.ErrorText(errors.ErrUnsupported)), false
	}
	a := &archiveWriter{w: w, record: int64(o.blocking) * blockSize, closers: closers}
	if err := a.write(head); err != nil {
		return nil, t.fatal("%s: Cannot write: %s", t.esc(o.file), applet.ErrorText(err)), false
	}
	a.n = int64(len(head))
	return a, applet.Result{}, true
}

// flusher closes a bufio.Writer by flushing it.
type flusher struct{ w *bufio.Writer }

func (f flusher) Close() error { return f.w.Flush() }

// create writes a new archive of the files of the operands.
func (t *tarrer) create() applet.Result {
	if len(t.names) == 0 {
		return t.inv.Usage(statusFail, "Cowardly refusing to create an empty archive")
	}
	a, res, ok := t.openOutput(nil)
	if !ok {
		return res
	}
	return t.store(a, nil)
}

// store writes the files of the operands to a, then ends the archive.
// newer, when not nil, tells whether a file is newer than its copy in
// the archive, for --update.
func (t *tarrer) store(a *archiveWriter, newer func(name string, mtime int64) bool) applet.Result {
	links := map[[2]uint64]string{}
	for _, name := range t.names {
		if t.ctx.Err() != nil {
			return applet.Canceled(t.ctx)
		}
		if err := t.storePath(a, name, true, links, newer); err != nil {
			_ = a.finish()
			return t.fatal("%s: Cannot write: %s", t.esc(t.o.file), applet.ErrorText(err))
		}
	}
	if err := a.finish(); err != nil {
		return t.fatal("%s: Cannot write: %s", t.esc(t.o.file), applet.ErrorText(err))
	}
	return t.end()
}

// osPath returns the path of the file name on the system, under -C.
func (t *tarrer) osPath(name string) string {
	if t.o.dir != "" && !strings.HasPrefix(name, "/") {
		return path.Join(t.o.dir, name)
	}
	return name
}

// storePath writes the file name, and the files under it when it is a
// folder. top is true for an operand. A write error of the archive is
// returned. Any other error is written, and tar goes on.
func (t *tarrer) storePath(a *archiveWriter, name string, top bool, links map[[2]uint64]string, newer func(string, int64) bool) error {
	if t.excluded(name) || !t.confirm("add", name) {
		return nil
	}
	p := t.osPath(name)
	var fi fs.FileInfo
	var err error
	if t.o.deref {
		fi, err = t.inv.Stat(p)
	} else {
		fi, err = t.inv.Lstat(p)
	}
	if err != nil {
		t.warn("%s: Cannot stat: %s", t.esc(name), applet.ErrorText(err))
		return nil
	}
	if t.o.file != "-" && t.inv.Abs(p) == t.inv.Abs(t.o.file) {
		t.inv.Errorf("%s: file is the archive; not dumped", t.esc(name))
		return nil
	}
	m := &member{name: t.memberName(name, "member names"), mode: int64(fi.Mode().Perm())}
	if fi.Mode()&fs.ModeSetuid != 0 {
		m.mode |= 0o4000
	}
	if fi.Mode()&fs.ModeSetgid != 0 {
		m.mode |= 0o2000
	}
	if fi.Mode()&fs.ModeSticky != 0 {
		m.mode |= 0o1000
	}
	m.mtime = fi.ModTime().Unix()
	st, hasStat := vfs.StatOf(fi)
	uid, gid := 0, 0
	if hasStat {
		uid, gid = st.UID, st.GID
	}
	t.owners(m, uid, gid)
	if t.o.hasMtime {
		m.mtime = t.o.mtime.Unix()
	}
	var data fs.File
	switch mode := fi.Mode(); {
	case mode.IsDir():
		m.typ = typeDir
		if !strings.HasSuffix(m.name, "/") {
			m.name += "/"
		}
	case mode&fs.ModeSymlink != 0:
		m.typ = typeSymlink
		fsys, rel, err := t.inv.Resolve(p)
		if err == nil {
			m.link, err = fs.ReadLink(fsys, rel)
		}
		if err != nil {
			t.warn("%s: Cannot readlink: %s", t.esc(name), applet.ErrorText(err))
			return nil
		}
	case mode&fs.ModeNamedPipe != 0:
		m.typ = typeFifo
	case mode&fs.ModeCharDevice != 0, mode&fs.ModeDevice != 0:
		m.typ = typeBlock
		if mode&fs.ModeCharDevice != 0 {
			m.typ = typeChar
		}
		if hasStat {
			m.devMajor, m.devMinor = int64(devMajor(st.Rdev)), int64(devMinor(st.Rdev))
		}
	case mode.IsRegular():
		m.typ = typeReg
		if hasStat && st.Nlink > 1 {
			key := [2]uint64{st.Dev, st.Ino}
			if first, ok := links[key]; ok {
				m.typ, m.link = typeLink, first
				break
			}
			links[key] = m.name
		}
		m.size = fi.Size()
	default:
		t.inv.Errorf("%s: socket ignored", t.esc(name))
		return nil
	}
	if m.typ == typeLink {
		m.link = t.memberName(m.link, "hard link targets")
	}
	if newer != nil && !newer(m.name, m.mtime) {
		return t.walk(a, name, fi, links, newer)
	}
	if m.typ == typeReg {
		f, err := t.inv.Open(p)
		if err != nil {
			t.warn("%s: Cannot open: %s", t.esc(name), applet.ErrorText(err))
			return nil
		}
		defer f.Close()
		data = f
	}
	hdr, err := encode(m, t.o.format)
	if err != nil {
		t.warn("%s: %s", t.esc(displayName(name, fi)), err.Error())
		return nil
	}
	t.verbose(m, displayName(name, fi), fi.ModTime())
	if err := a.write(hdr); err != nil {
		return err
	}
	if data != nil {
		if err := t.copyData(a, data, m.size, name); err != nil {
			return err
		}
	}
	return t.walk(a, name, fi, links, newer)
}

// displayName returns the name of a file for -v: a folder ends with a
// slash.
func displayName(name string, fi fs.FileInfo) string {
	if fi.IsDir() && !strings.HasSuffix(name, "/") {
		return name + "/"
	}
	return name
}

// walk writes the files of the folder name, in the order of their names,
// unless --no-recursion is given.
func (t *tarrer) walk(a *archiveWriter, name string, fi fs.FileInfo, links map[[2]uint64]string, newer func(string, int64) bool) error {
	if !fi.IsDir() || t.o.noRecursion {
		return nil
	}
	fsys, rel, err := t.inv.Resolve(t.osPath(name))
	if err != nil {
		t.warn("%s: Cannot open: %s", t.esc(name), applet.ErrorText(err))
		return nil
	}
	entries, err := fs.ReadDir(fsys, rel)
	if err != nil {
		t.warn("%s: Cannot open: %s", t.esc(name), applet.ErrorText(err))
		return nil
	}
	for _, e := range entries {
		if t.ctx.Err() != nil {
			return nil
		}
		child := strings.TrimSuffix(name, "/") + "/" + e.Name()
		if err := t.storePath(a, child, false, links, newer); err != nil {
			return err
		}
	}
	return nil
}

// copyData writes size bytes of the file f to the archive, padded to a
// whole block. A file that shrank is padded with zeros, as GNU tar pads
// it.
func (t *tarrer) copyData(a *archiveWriter, f io.Reader, size int64, name string) error {
	if t.buf == nil {
		t.buf = make([]byte, 32*1024)
	}
	buf, left := t.buf, size
	for left > 0 {
		n, err := f.Read(buf[:min(int64(len(buf)), left)])
		if n > 0 {
			if werr := a.write(buf[:n]); werr != nil {
				return werr
			}
			left -= int64(n)
		}
		if err != nil {
			if left > 0 {
				t.warn("%s: File shrank by %d bytes; padding with zeros", t.esc(name), left)
				if werr := a.write(make([]byte, left)); werr != nil {
					return werr
				}
				left = 0
			}
			break
		}
	}
	if r := size % blockSize; r != 0 {
		return a.write(make([]byte, blockSize-r))
	}
	return nil
}

// owners sets the owner and the group of m from uid and gid, or from
// --owner and --group, with the names of the database of users.
func (t *tarrer) owners(m *member, uid, gid int) {
	m.uid, m.gid = int64(uid), int64(gid)
	m.uname, m.gname = t.userName(uid), t.groupName(gid)
	if s := t.o.owner; s != "" {
		m.uname, m.uid = idSpec(s, m.uid, t.userName, t.userID)
	}
	if s := t.o.group; s != "" {
		m.gname, m.gid = idSpec(s, m.gid, t.groupName, t.groupID)
	}
	if t.o.numericOwner {
		m.uname, m.gname = "", ""
	}
}

// idCache holds what the files of the users gave for each ID and each
// name, so that tar reads those files once for each, and not once for
// each member.
type idCache struct {
	users, groups     map[int]string
	userIDs, groupIDs map[string]int
}

// userName returns the name of the user uid, or "".
func (t *tarrer) userName(uid int) string {
	if name, ok := t.ids.users[uid]; ok {
		return name
	}
	name := ""
	if users := t.inv.Host.Users; users != nil {
		if u, err := users.LookupUser("", uid, true); err == nil {
			name = u.Name
		}
	}
	t.ids.users = put(t.ids.users, uid, name)
	return name
}

// groupName returns the name of the group gid, or "".
func (t *tarrer) groupName(gid int) string {
	if name, ok := t.ids.groups[gid]; ok {
		return name
	}
	name := ""
	if users := t.inv.Host.Users; users != nil {
		if g, err := users.LookupGroup("", gid, true); err == nil {
			name = g.Name
		}
	}
	t.ids.groups = put(t.ids.groups, gid, name)
	return name
}

// userID returns the ID of the user name, and false when there is no
// such user. An ID of -1 in the record marks a name that is missing.
func (t *tarrer) userID(name string) (int, bool) {
	id, ok := t.ids.userIDs[name]
	if !ok {
		id = -1
		if users := t.inv.Host.Users; users != nil {
			if u, err := users.LookupUser(name, 0, false); err == nil {
				id = u.UID
			}
		}
		t.ids.userIDs = put(t.ids.userIDs, name, id)
	}
	return max(id, 0), id >= 0
}

// groupID returns the ID of the group name, and false when there is no
// such group.
func (t *tarrer) groupID(name string) (int, bool) {
	id, ok := t.ids.groupIDs[name]
	if !ok {
		id = -1
		if users := t.inv.Host.Users; users != nil {
			if g, err := users.LookupGroup(name, 0, false); err == nil {
				id = g.GID
			}
		}
		t.ids.groupIDs = put(t.ids.groupIDs, name, id)
	}
	return max(id, 0), id >= 0
}

// put sets m[k] to v, and makes m when it is nil.
func put[K comparable, V any](m map[K]V, k K, v V) map[K]V {
	if m == nil {
		m = make(map[K]V)
	}
	m[k] = v
	return m
}

// idSpec reads the value s of --owner or --group: NAME:ID, a number, or a
// name. It returns the name and the ID to store.
func idSpec(s string, id int64, nameOf func(int) string, idOf func(string) (int, bool)) (string, int64) {
	if name, num, ok := strings.Cut(s, ":"); ok {
		if n, err := strconv.ParseUint(num, 10, 31); err == nil {
			return name, int64(n)
		}
	}
	if n, err := strconv.ParseUint(strings.TrimPrefix(s, "+"), 10, 31); err == nil {
		return nameOf(int(n)), int64(n)
	}
	if n, ok := idOf(s); ok {
		return s, int64(n)
	}
	return s, id
}

// memberName returns the name name as tar stores it: without a leading
// slash or a leading part that ends with "..", unless -P is given. It
// writes once for each such part that it removes from the kind of names
// kind.
func (t *tarrer) memberName(name, kind string) string {
	if t.o.absolute {
		return name
	}
	prefix := unsafePrefix(name)
	if prefix == "" {
		return name
	}
	key := kind + "\x00" + prefix
	if !t.removed[key] {
		t.removed[key] = true
		_ = t.out.Flush()
		t.inv.Errorf("Removing leading `%s' from %s", prefix, kind)
	}
	rest := name[len(prefix):]
	if rest == "" {
		rest = "."
	}
	return rest
}

// unsafePrefix returns the leading part of name that tar removes: the
// slashes at its start, and everything up to the last ".." part.
func unsafePrefix(name string) string {
	end := 0
	for end < len(name) && name[end] == '/' {
		end++
	}
	for i := 0; i < len(name); {
		j := strings.IndexByte(name[i:], '/')
		part := name[i:]
		next := len(name)
		if j >= 0 {
			part, next = name[i:i+j], i+j+1
		}
		if part == ".." {
			end = next
		}
		i = next
	}
	return name[:end]
}

// hasDotDot reports whether a part of name is "..".
func hasDotDot(name string) bool {
	for _, part := range strings.Split(name, "/") {
		if part == ".." {
			return true
		}
	}
	return false
}

// devMajor and devMinor return the parts of a device number of Linux.
func devMajor(dev uint64) uint64 {
	return (dev>>8)&0xfff | (dev>>32)&^0xfff
}

func devMinor(dev uint64) uint64 {
	return dev&0xff | (dev>>12)&^0xff
}

// readNames returns the operands, and the names of each file of -T.
func (t *tarrer) readNames(operands []string) ([]string, bool) {
	names := append([]string(nil), operands...)
	for _, file := range t.o.filesFrom {
		b, ok := t.readFile(file, "Cannot stat: ")
		if !ok {
			return nil, false
		}
		sep := byte('\n')
		if t.o.null {
			sep = 0
		}
		for _, line := range bytes.Split(b, []byte{sep}) {
			if len(line) > 0 {
				names = append(names, string(line))
			}
		}
	}
	return names, true
}

// readExcludes adds the patterns of each file of -X to the patterns of
// --exclude.
func (t *tarrer) readExcludes() bool {
	for _, file := range t.o.excludeFrom {
		b, ok := t.readFile(file, "")
		if !ok {
			return false
		}
		for _, line := range strings.Split(string(b), "\n") {
			if line != "" {
				t.o.excludes = append(t.o.excludes, line)
			}
		}
	}
	return true
}

// readFile reads the file name of -T or -X, or the standard input for -.
func (t *tarrer) readFile(name, what string) ([]byte, bool) {
	var r io.Reader = t.inv.Stdin
	if name != "-" {
		f, err := t.inv.Open(name)
		if err != nil {
			t.inv.Errorf("%s: %s%s", t.esc(name), what, applet.ErrorText(err))
			t.inv.Errorf("Error is not recoverable: exiting now")
			return nil, false
		}
		defer f.Close()
		r = f
	}
	b, err := io.ReadAll(r)
	if err != nil {
		t.inv.Errorf("%s: Cannot read: %s", t.esc(name), applet.ErrorText(err))
		t.inv.Errorf("Error is not recoverable: exiting now")
		return nil, false
	}
	return b, true
}

// excluded reports whether the name matches a pattern of --exclude: the
// whole name, or any part of it after a slash.
func (t *tarrer) excluded(name string) bool {
	name = strings.TrimSuffix(name, "/")
	for _, p := range t.o.excludes {
		p = strings.TrimSuffix(p, "/")
		for s := name; ; {
			if ok, _ := path.Match(p, s); ok {
				return true
			}
			if pre, ok := matchPrefix(p, s); ok && pre {
				return true
			}
			i := strings.IndexByte(s, '/')
			if i < 0 {
				break
			}
			s = s[i+1:]
		}
	}
	return false
}

// matchPrefix reports whether the pattern p matches the leading parts of
// s, so that a folder that matches leaves out the files under it.
func matchPrefix(p, s string) (bool, bool) {
	parts := strings.Split(s, "/")
	for i := 1; i < len(parts); i++ {
		if ok, _ := path.Match(p, strings.Join(parts[:i], "/")); ok {
			return true, true
		}
	}
	return false, true
}
