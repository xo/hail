package rsync

import (
	"crypto/rand"
	"errors"
	"io"
	"io/fs"
	"path"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/xo/hail/vfs"
)

// This file changes the files of the receiver.

// The directories that a file of the receiver can be in.
const (
	inTarget = iota
	inTemp
	inPartial
	inBackup
	// inDest is the first directory of --link-dest and its family.
	inDest
)

// place is a file of the receiver.
type place struct {
	where int
	path  string
}

// view holds the directories of the receiver for one goroutine.
type view struct {
	// out is the buffer for the next file that the view writes.
	out   []byte
	r     *receiver
	trees []*tree
	buf   []byte
}

// view returns a view of the directories for another goroutine.
func (v *view) again() *view {
	n := &view{r: v.r}
	for _, t := range v.trees {
		if t != nil {
			t = t.again()
		}
		n.trees = append(n.trees, t)
	}
	return n
}

// shut closes the directories that the view opened.
func (v *view) shut() {
	for _, t := range v.trees {
		if t != nil {
			t.shut()
		}
	}
}

func (v *view) space() []byte {
	if v.buf == nil {
		v.buf = make([]byte, 256<<10)
	}
	return v.buf
}

// at returns the open directory of pl and the name in it.
func (v *view) at(pl place) (vfs.TreeDir, string, error) {
	t := v.trees[pl.where]
	if t == nil {
		return nil, "", &fs.PathError{Op: "open", Path: pl.path, Err: fs.ErrNotExist}
	}
	return t.at(pl.path)
}

// lstat returns the information of pl. A file that is not there gives nil and
// no error.
func (v *view) lstat(pl place) (*stat, error) {
	t := v.trees[pl.where]
	if t == nil {
		return nil, nil
	}
	st, err := t.lstat(pl.path)
	if err != nil {
		if notExist(err) {
			return nil, nil
		}
		return nil, err
	}
	return st, nil
}

// full returns the path of pl for a message.
func (v *view) full(pl place) string {
	t := v.trees[pl.where]
	if t == nil {
		return pl.path
	}
	if pl.path == "." || pl.path == "" {
		return t.abs
	}
	return path.Join(t.abs, pl.path)
}

func (v *view) quoted(pl place) string { return v.r.s.quoted(v.full(pl)) }

// open opens the file pl.
func (v *view) open(pl place, flag int, perm fs.FileMode) (vfs.File, error) {
	d, base, err := v.at(pl)
	if err != nil {
		return nil, err
	}
	return d.OpenFile(base, flag, perm)
}

// remove removes the file or the empty directory pl.
func (v *view) remove(pl place, dir bool) error {
	d, base, err := v.at(pl)
	if err != nil {
		return err
	}
	return d.Remove(base, dir)
}

// mkdirs makes the directory p of the tree where, with its parents.
func (v *view) mkdirs(where int, p string, perm fs.FileMode) error {
	t := v.trees[where]
	if t == nil {
		return fs.ErrNotExist
	}
	if p == "" || p == "." {
		return nil
	}
	if _, err := t.dir(p); err == nil || !notExist(err) {
		return err
	}
	if err := v.mkdirs(where, dirOf(p), perm); err != nil {
		return err
	}
	d, base, err := t.at(p)
	if err != nil {
		return err
	}
	if err := d.Mkdir(base, perm); err != nil && !errors.Is(err, fs.ErrExist) {
		return err
	}
	return nil
}

// tempName returns a name for a temporary file of the file name.
func tempName(name string) string {
	const letters = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789"
	var b [6]byte
	_, _ = rand.Read(b[:])
	for i := range b {
		b[i] = letters[int(b[i])%len(letters)]
	}
	name = strings.TrimPrefix(name, ".")
	const most = 255 - 8
	if len(name) > most {
		name = name[:most]
		// A character of UTF-8 stays whole.
		for i := 1; i < 4; i++ {
			if c := name[len(name)-i]; c >= 0xc0 {
				name = name[:len(name)-i]
				break
			} else if c < 0x80 {
				break
			}
		}
	}
	return "." + name + "." + string(b[:])
}

// maxTemp is the number of names that a temporary file can try.
const maxTemp = 100

// temp makes a new entry for the file pl with the function f, which gets a
// name that is not there yet.
func (v *view) temp(pl place, f func(d vfs.TreeDir, name string) error) (place, error) {
	dir, base := split(pl.path)
	tmp := place{pl.where, ""}
	if v.trees[inTemp] != nil {
		tmp.where, dir = inTemp, ""
	}
	for range maxTemp {
		tmp.path = join(dir, tempName(base))
		d, name, err := v.at(tmp)
		if err == nil {
			err = f(d, name)
		}
		if err == nil || !errors.Is(err, fs.ErrExist) {
			return tmp, err
		}
	}
	return tmp, fs.ErrExist
}

// create makes a temporary file for pl.
func (v *view) create(pl place) (f vfs.File, tmp place, err error) {
	tmp, err = v.temp(pl, func(d vfs.TreeDir, name string) error {
		var err error
		f, err = d.OpenFile(name, vfs.O_RDWR|vfs.O_CREATE|vfs.O_EXCL, 0o600)
		return err
	})
	return f, tmp, err
}

// rename moves from to the place to, and copies it to another file system.
func (v *view) rename(from, to place) error {
	d, name, err := v.at(from)
	if err != nil {
		return err
	}
	// The next call can close d when both are in one tree.
	if from.where == to.where && dirOf(from.path) == dirOf(to.path) {
		_, base := split(to.path)
		return d.Rename(name, base)
	}
	return v.both(from, to, func(a vfs.TreeDir, name string, b vfs.TreeDir, newname string) error {
		err := a.RenameTo(name, b, newname)
		if errors.Is(err, syscall.EXDEV) {
			err = v.copyAcross(from, to)
		}
		return err
	})
}

// both calls f with the open directories of two places.
func (v *view) both(from, to place, f func(a vfs.TreeDir, name string, b vfs.TreeDir, newname string) error) error {
	a, name, err := v.at(from)
	if err != nil {
		return err
	}
	t := v.trees[to.where]
	if t == nil {
		return fs.ErrNotExist
	}
	if from.where == to.where {
		// Both can be deep in one tree, whose open directories follow one
		// path only.
		t = t.again()
		defer t.shut()
	}
	b, newname, err := t.at(to.path)
	if err != nil {
		return err
	}
	return f(a, name, b, newname)
}

// link makes to a hard link to from. It replaces to.
func (v *view) link(from, to place, exists bool) error {
	return v.both(from, to, func(a vfs.TreeDir, name string, b vfs.TreeDir, newname string) error {
		if !exists {
			return a.LinkTo(name, b, newname)
		}
		for range maxTemp {
			tmp := tempName(newname)
			err := a.LinkTo(name, b, tmp)
			if errors.Is(err, fs.ErrExist) {
				continue
			}
			if err != nil {
				return err
			}
			if err = b.Rename(tmp, newname); err != nil {
				_ = b.Remove(tmp, false)
				return err
			}
			// The rename does nothing when both are one file already.
			_ = b.Remove(tmp, false)
			return nil
		}
		return fs.ErrExist
	})
}

// copyAcross copies the file from to the file to of another file system, and
// removes from.
func (v *view) copyAcross(from, to place) error {
	st, err := v.trees[from.where].lstat(from.path)
	if err != nil {
		return err
	}
	if !st.isFile() {
		return syscall.EXDEV
	}
	tmp, err := v.copyFile(from, to, false)
	if err != nil {
		return err
	}
	if err := v.copyStat(from, tmp, st); err != nil {
		_ = v.remove(tmp, false)
		return err
	}
	if err := v.rename(tmp, to); err != nil {
		_ = v.remove(tmp, false)
		return err
	}
	return v.remove(from, false)
}

// copyStat gives the file to the owner, the mode and the times of from.
func (v *view) copyStat(from, to place, st *stat) error {
	d, base, err := v.at(to)
	if err != nil {
		return err
	}
	if v.r.s.root {
		_ = d.Lchown(base, int(st.uid), int(st.gid))
	}
	if err := d.Chmod(base, fileMode(st.mode&modeBits)); err != nil {
		return err
	}
	return d.Chtimes(base, time.Unix(st.atime.sec, int64(st.atime.nsec)), time.Unix(st.mtime.sec, int64(st.mtime.nsec)))
}

// copyFile copies the data of from to a temporary file beside to. inTree makes
// it in the directory of to even with --temp-dir.
func (v *view) copyFile(from, to place, sparse bool) (place, error) {
	in, err := v.open(from, vfs.O_RDONLY, 0)
	if err != nil {
		return place{}, err
	}
	defer in.Close()
	var f vfs.File
	dir, base := split(to.path)
	tmp := to
	for range maxTemp {
		tmp.path = join(dir, tempName(base))
		t := v.trees[to.where]
		if from.where == to.where {
			t = t.again()
			defer t.shut()
		}
		var d vfs.TreeDir
		var name string
		if d, name, err = t.at(tmp.path); err != nil {
			return tmp, err
		}
		if f, err = d.OpenFile(name, vfs.O_RDWR|vfs.O_CREATE|vfs.O_EXCL, 0o600); !errors.Is(err, fs.ErrExist) {
			break
		}
	}
	if err != nil {
		return tmp, err
	}
	w := v.newOutFile(f, sparse)
	defer v.keep(w)
	buf := v.space()
	for {
		n, err := in.Read(buf)
		if n > 0 {
			if werr := w.write(buf[:n]); werr != nil {
				err = werr
			}
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			_ = f.Close()
			_ = v.remove(tmp, false)
			return tmp, err
		}
	}
	err = w.finish(-1)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		_ = v.remove(tmp, false)
	}
	return tmp, err
}

// outFile writes a file in order, with holes for zeros when sparse is true.
type outFile struct {
	f      vfs.File
	sparse bool
	buf    []byte
	// pos is the place of the end of buf, and at that of the descriptor.
	pos, at int64
}

const outSpace = 256 << 10

// hole is the size of a run of zeros that can be a hole.
const hole = 1024

// newOutFile returns the writer of the file f. It takes the buffer of the last
// file of v, and the caller gives it back with v.keep.
func (v *view) newOutFile(f vfs.File, sparse bool) *outFile {
	w := &outFile{f: f, sparse: sparse, buf: v.out}
	v.out = nil
	return w
}

// keep takes the buffer of w, which is done, for the next file.
func (v *view) keep(w *outFile) { v.out = w.buf[:0] }

func (o *outFile) write(p []byte) error {
	if len(o.buf) == 0 && len(p) >= 64<<10 {
		o.pos += int64(len(p))
		return o.put(p, o.pos-int64(len(p)))
	}
	if o.buf == nil {
		o.buf = make([]byte, 0, outSpace)
	}
	for len(p) > 0 {
		n := min(len(p), cap(o.buf)-len(o.buf))
		o.buf = append(o.buf, p[:n]...)
		o.pos += int64(n)
		p = p[n:]
		if len(o.buf) == cap(o.buf) {
			if err := o.flush(); err != nil {
				return err
			}
		}
	}
	return nil
}

func (o *outFile) flush() error {
	if len(o.buf) == 0 {
		return nil
	}
	p := o.buf
	o.buf = o.buf[:0]
	return o.put(p, o.pos-int64(len(p)))
}

// skip goes on n bytes later. The file has the right data there.
func (o *outFile) skip(n int64) error {
	if err := o.flush(); err != nil {
		return err
	}
	o.pos += n
	return nil
}

// put writes p at the place off.
func (o *outFile) put(p []byte, off int64) error {
	for len(p) > 0 {
		n := len(p)
		if o.sparse {
			n = min(n, hole-int(off%hole))
			zero := allZero(p[:n])
			for n < len(p) {
				m := min(len(p)-n, hole)
				if allZero(p[n:n+m]) != zero {
					break
				}
				n += m
			}
			if zero {
				p, off = p[n:], off+int64(n)
				continue
			}
		}
		if err := o.seek(off); err != nil {
			return err
		}
		m, err := o.f.Write(p[:n])
		o.at += int64(m)
		if err != nil {
			return err
		}
		p, off = p[n:], off+int64(n)
	}
	return nil
}

func (o *outFile) seek(off int64) error {
	if o.at == off {
		return nil
	}
	s, ok := o.f.(io.Seeker)
	if !ok {
		return errors.ErrUnsupported
	}
	if _, err := s.Seek(off, io.SeekStart); err != nil {
		return err
	}
	o.at = off
	return nil
}

// finish writes the rest. The file then ends at the last byte. size is the
// size of the file before, or -1 for a new one.
func (o *outFile) finish(size int64) error {
	if err := o.flush(); err != nil {
		return err
	}
	if o.at == o.pos && size <= o.pos {
		return nil
	}
	t, ok := o.f.(interface{ Truncate(size int64) error })
	if !ok {
		return errors.ErrUnsupported
	}
	return t.Truncate(o.pos)
}

func allZero(p []byte) bool {
	for len(p) >= 8 {
		if p[0]|p[1]|p[2]|p[3]|p[4]|p[5]|p[6]|p[7] != 0 {
			return false
		}
		p = p[8:]
	}
	for _, c := range p {
		if c != 0 {
			return false
		}
	}
	return true
}

// wantMode returns the mode that the file of e gets. st is the file that is
// there, or nil.
func (r *receiver) wantMode(e *entry, st *stat) uint32 {
	o := r.s.o
	m := e.mode & modeBits
	switch {
	case o.perms:
		return m
	case st != nil && st.kind() == e.kind():
		old := st.mode & modeBits
		if o.executable && e.isFile() {
			if m&0o111 == 0 {
				old &^= 0o111
			} else if old&0o111 == 0 {
				old |= old & 0o444 >> 2
			}
		}
		return old
	case e.isDir():
		return m & 0o777 &^ r.umask
	}
	if len(o.chmod) == 0 {
		m &= 0o777
	}
	return m &^ r.umask
}

// wantIDs returns the owner and the group that e gets, and -1 for one that
// does not change.
func (r *receiver) wantIDs(e *entry) (uid, gid int32) {
	uid, gid = -1, -1
	s := r.s
	if s.o.owner && s.root {
		uid = s.users.here(e.uid)
	}
	if s.o.group {
		if g := s.groups.here(e.gid); s.root || s.gids[g] {
			gid = g
		}
	}
	return uid, gid
}

// sameTime reports whether two times are equal for --modify-window.
func (o *options) sameTime(a, b stamp) bool {
	if o.window < 0 {
		return a == b
	}
	d := a.sec - b.sec
	return d <= int64(o.window) && -d <= int64(o.window)
}

// extrasOf holds the attributes that a file has and gets.
type extrasOf struct {
	want, have []attr
	missing    []int32
	changed    bool
}

// changes returns the attributes of the file pl that differ from those of e,
// in the bits of an item.
func (r *receiver) changes(v *view, pl place, e *entry, st *stat) (int, *extrasOf) {
	s := r.s
	item := 0
	if s.keepsTime(e) && !s.o.sameTime(st.mtime, e.mtime) {
		item |= itemTime
	}
	if s.o.atimes && !e.isDir() && !e.isLink() && st.atime.sec != e.atime.sec {
		item |= itemAtime
	}
	if (!e.isLink() || vfs.LinkModes && s.o.perms) && r.wantMode(e, st) != st.mode&modeBits {
		item |= itemPerms
	}
	uid, gid := r.wantIDs(e)
	if uid >= 0 && uid != st.uid {
		item |= itemOwner
	}
	if gid >= 0 && gid != st.gid {
		item |= itemGroup
	}
	if s.o.acls && !e.isLink() && r.aclDiffers(v, pl, e, st) {
		item |= itemACL
	}
	var x *extrasOf
	if s.o.xattrs {
		have, err := s.getAttrs(v.trees[pl.where], pl.path)
		if err != nil {
			s.fileError(exitPartial, err, "failed to read the extended attributes of %s", v.quoted(pl))
		}
		x = &extrasOf{have: have}
		x.want, x.missing, x.changed = s.wanted(e.xattr, have)
		if x.changed {
			item |= itemXattr
		}
	}
	return item, x
}

// aclDiffers reports whether the access control lists of pl differ from those
// of e.
func (r *receiver) aclDiffers(v *view, pl place, e *entry, st *stat) bool {
	t := v.trees[pl.where]
	m := r.wantMode(e, st)
	want, _ := r.s.wantACL(e.acl, false, m)
	have, err := t.getACL(pl.path, aclAccess, st.mode)
	if want, have = want.beyond(m), have.beyond(st.mode); err != nil || !want.equal(have) {
		return true
	}
	if !e.isDir() {
		return false
	}
	want, _ = r.s.wantACL(e.defaultACL, true, 0)
	have, err = t.getACL(pl.path, aclDefault, st.mode)
	return err != nil || !want.equal(have)
}

// setACL gives pl the access control lists of e.
func (r *receiver) setACL(v *view, pl place, e *entry, m uint32) error {
	t := v.trees[pl.where]
	x, base, err := t.xattrsAt(pl.path)
	if err != nil {
		if errors.Is(err, errors.ErrUnsupported) {
			return nil
		}
		return err
	}
	set := func(name string, a acl, on bool) error {
		if on {
			return x.Setxattr(base, name, a.encode(), false)
		}
		if err := x.Removexattr(base, name, false); err != nil && !noAttr(err) {
			return err
		}
		return nil
	}
	a, on := r.s.wantACL(e.acl, false, m)
	if err := set(aclAccess, a, on); err != nil {
		return err
	}
	if e.isDir() {
		a, on = r.s.wantACL(e.defaultACL, true, 0)
		return set(aclDefault, a, on)
	}
	return nil
}

// fillAttrs puts the values into want that did not come, because a file that
// is there already has them.
func (r *receiver) fillAttrs(v *view, e *entry, want []attr) {
	places := []place{{inTarget, r.pathOf(e)}}
	for i := range r.s.o.dest {
		places = append(places, place{inDest + i, e.path()})
	}
	for _, pl := range places {
		if !slices.ContainsFunc(want, func(a attr) bool { return a.digest }) {
			return
		}
		if v.trees[pl.where] == nil {
			continue
		}
		have, err := r.s.getAttrs(v.trees[pl.where], pl.path)
		if err != nil {
			continue
		}
		for i, a := range want {
			for _, h := range have {
				if a.digest && h.name == a.name && h.size == a.size && h.brief().data == a.data {
					want[i] = h
				}
			}
		}
	}
}

// apply gives the file pl the attributes of e. old is the file that was there
// before, and decides the mode without --perms. It returns false after an
// error. Without times, the times stay as they are.
func (r *receiver) apply(v *view, pl place, e *entry, old *stat, times bool) bool {
	s := r.s
	st, err := v.lstat(pl)
	if err != nil || st == nil {
		if err == nil {
			err = fs.ErrNotExist
		}
		s.fileError(exitPartial, err, "stat of %s failed", v.quoted(pl))
		return false
	}
	good := true
	bad := func(err error, what string) {
		good = false
		s.fileError(exitPartial, err, "failed to set %s %s", what, v.quoted(pl))
	}
	if s.o.xattrs && e.xattr >= 0 {
		have, err := s.getAttrs(v.trees[pl.where], pl.path)
		if err == nil {
			want, _, changed := s.wanted(e.xattr, have)
			if changed {
				r.fillAttrs(v, e, want)
				err = s.setAttrs(v.trees[pl.where], pl.path, want, have)
			}
		}
		if err != nil {
			bad(err, "the extended attributes of")
		}
	}
	var d vfs.TreeDir
	base := "."
	if pl.path == "." || pl.path == "" {
		d = v.trees[pl.where].top
	} else if d, base, err = v.at(pl); err != nil {
		bad(err, "attributes of")
		return false
	}
	uid, gid := r.wantIDs(e)
	if uid == st.uid {
		uid = -1
	}
	if gid == st.gid {
		gid = -1
	}
	if uid >= 0 || gid >= 0 {
		if err := d.Lchown(base, int(uid), int(gid)); err != nil {
			bad(err, "the owner of")
		} else {
			// A change of the owner takes bits away.
			st.mode |= 1 << 31
		}
	}
	if !e.isLink() {
		m := r.wantMode(e, old)
		if e.isDir() && !s.root {
			// The run needs access to the directory until its end.
			m |= 0o700
		}
		hadACL := false
		if s.o.acls {
			if err := r.setACL(v, pl, e, m); err != nil {
				if !errors.Is(err, errors.ErrUnsupported) {
					bad(err, "the access control list of")
				}
			}
			hadACL = true
		}
		if m != st.mode&^typeMask || hadACL {
			if err := d.Chmod(base, fileMode(m)); err != nil {
				bad(err, "permissions of")
			}
		}
	}
	if e.isLink() && vfs.LinkModes && r.s.o.perms && e.mode&modeBits != st.mode&modeBits {
		if err := vfs.ChmodLink(d, base, fileMode(e.mode&modeBits)); err != nil && !errors.Is(err, errors.ErrUnsupported) {
			bad(err, "permissions of")
		}
	}
	if times {
		r.setTimes(d, base, e, func(err error) { bad(err, "times on") })
	}
	return good
}

// setTimes gives the file base of d the times of e.
func (r *receiver) setTimes(d vfs.TreeDir, base string, e *entry, bad func(error)) {
	var atime, mtime time.Time
	if r.s.keepsTime(e) {
		mtime = time.Unix(e.mtime.sec, int64(e.mtime.nsec))
	}
	if r.s.o.atimes && !e.isDir() && !e.isLink() {
		atime = time.Unix(e.atime.sec, 0)
	}
	if mtime.IsZero() && atime.IsZero() {
		return
	}
	if err := d.Chtimes(base, atime, mtime); err != nil && !(e.isLink() && errors.Is(err, errors.ErrUnsupported)) {
		bad(err)
	}
}

// backup moves the file p of the target out of the way. It returns false when
// that failed, and the file must then stay.
func (r *receiver) backup(v *view, p string, copyIt bool) bool {
	s := r.s
	from, to := place{inTarget, p}, place{inTarget, p + s.o.suffix}
	if s.o.backupDir != "" {
		to.where = inBackup
		if v.trees[inBackup] == nil {
			t, err := r.openBackup()
			if err != nil {
				s.fileError(exitPartial, err, "failed to make the directory %s", s.quoted(s.o.backupDir))
				return false
			}
			v.trees[inBackup] = t
		}
		if err := v.backupDirs(dirOf(p)); err != nil {
			s.fileError(exitPartial, err, "failed to make the directory of %s", v.quoted(to))
			return false
		}
	}
	if st, err := v.lstat(to); err == nil && st != nil && st.isDir() {
		if err := v.remove(to, true); err != nil {
			s.fileError(exitPartial, err, "failed to back up %s: %s is a directory", v.quoted(from), v.quoted(to))
			return false
		}
	}
	var err error
	if copyIt {
		var tmp place
		if tmp, err = v.copyFile(from, to, false); err == nil {
			var st *stat
			if st, err = v.trees[inTarget].lstat(p); err == nil {
				_ = v.copyStat(from, tmp, st)
				err = v.rename(tmp, to)
			}
		}
	} else {
		err = v.rename(from, to)
	}
	if err != nil {
		if notExist(err) {
			return true
		}
		s.fileError(exitPartial, err, "failed to back up %s to %s", v.quoted(from), v.quoted(to))
		return false
	}
	if s.o.level(infoBackup) > 0 {
		s.info("backed up %s to %s", s.show(p), s.show(join(s.o.backupDir, p)+s.o.suffix))
	}
	return true
}

// backupDirs makes the directory p for backups. A new directory gets what the
// one in the target has.
func (v *view) backupDirs(p string) error {
	if p == "" || p == "." {
		return nil
	}
	if _, err := v.trees[inBackup].dir(p); err == nil || !notExist(err) {
		return err
	}
	if err := v.backupDirs(dirOf(p)); err != nil {
		return err
	}
	to := place{inBackup, p}
	d, base, err := v.at(to)
	if err != nil {
		return err
	}
	if err := d.Mkdir(base, 0o755); err != nil {
		if errors.Is(err, fs.ErrExist) {
			return nil
		}
		return err
	}
	from := place{inTarget, p}
	if st, err := v.lstat(from); err == nil && st != nil && st.isDir() {
		return v.copyStat(from, to, st)
	}
	return nil
}

// openBackup opens the directory of --backup-dir, which the first file makes.
func (r *receiver) openBackup() (*tree, error) {
	r.backupMu.Lock()
	defer r.backupMu.Unlock()
	if r.backupTree == nil {
		p := r.below(r.s.o.backupDir)
		if _, err := mkpath(r.s.inv, p, true); err != nil {
			return nil, err
		}
		t, err := openTree(r.s.inv, p)
		if err != nil {
			return nil, err
		}
		r.backupTree = t
	}
	return r.backupTree.again(), nil
}

// below returns the path p of the command line, which counts from the
// destination.
func (r *receiver) below(p string) string {
	if path.IsAbs(p) || vfs.IsAbs(p) {
		return p
	}
	// The path keeps its "..", because the target can be a link.
	return strings.TrimRight(r.gen.trees[inTarget].abs, "/") + "/" + p
}

// partialOf returns the place where --partial-dir keeps the file p.
func (r *receiver) partialOf(p string) place {
	dir, base := split(p)
	if r.gen.trees[inPartial] != nil {
		return place{inPartial, base}
	}
	return place{inTarget, join(dir, join(r.s.o.partialDir, base))}
}

// dropPartialDir removes the directory of --partial-dir when it is empty.
func (r *receiver) dropPartialDir(v *view, pl place) {
	if pl.where == inTarget {
		_ = v.remove(place{inTarget, dirOf(pl.path)}, true)
	}
}

// Deletion.

// deleteIn deletes the files of the directory dir of the target that are not
// in the list. has reports whether the list holds a name.
func (r *receiver) deleteIn(dir string, has func(p string) bool) {
	s := r.s
	if !r.mayDelete() {
		return
	}
	at := pick(dir == ".", "", dir)
	if err := s.rules.enter(at); err != nil {
		fail(asRuleError(err))
	}
	t := r.gen.trees[inTarget]
	d, err := t.dir(at)
	if err != nil {
		return
	}
	names, err := d.ReadDir()
	if s.o.dryRun && errors.Is(err, fs.ErrNotExist) {
		// The run would make the directory, so it holds nothing to delete.
		return
	}
	if err != nil {
		s.fileError(exitPartial, err, "opendir %s failed", r.gen.quoted(place{inTarget, dir}))
		return
	}
	dev := uint64(0)
	if s.o.oneFS > 0 {
		if st, err := t.lstat(pick(at == "", ".", at)); err == nil {
			dev = st.dev
		}
	}
	type victim struct {
		p   string
		dir bool
	}
	var list []victim
	for _, de := range names {
		p := join(at, de.Name())
		if has(p) || de.Type()&fs.ModeSymlink == 0 && de.IsDir() && s.o.oneFS > 0 && r.mounted(p, dev) {
			continue
		}
		if len(s.rules.rules) > 0 && s.rules.excluded(p, de.IsDir()) {
			continue
		}
		list = append(list, victim{p, de.IsDir()})
	}
	slices.SortFunc(list, func(a, b victim) int { return -compareNames(a.p, a.dir, true, b.p, b.dir, true) })
	for _, x := range list {
		if s.o.delWhen == deleteDelay {
			r.later = append(r.later, pick(x.dir, x.p+"/", x.p))
			continue
		}
		r.delete(x.p, x.dir)
	}
}

// mounted reports whether the directory p is on another file system than dev.
func (r *receiver) mounted(p string, dev uint64) bool {
	st, err := r.gen.trees[inTarget].lstat(p)
	return err == nil && st.dev != dev
}

// mayDelete reports whether the lists are whole, so that a file that is not in
// them can go.
func (r *receiver) mayDelete() bool {
	s := r.s
	if s.ioError.Load()&^ioDelLimit == 0 || s.o.ignoreErrs {
		return true
	}
	if s.once("delete") {
		s.info("IO error encountered -- skipping file deletion")
	}
	return false
}

// delete deletes the file p, and a directory with what is in it. It returns
// false when p stays.
func (r *receiver) delete(p string, dir bool) bool { return r.deleteAt(p, dir, 0, true) }

// deleteAt does the same for the file p, which is depth directories below the
// one that the deletion started with.
func (r *receiver) deleteAt(p string, dir bool, depth int, tell bool) bool {
	s := r.s
	full := func() bool { return s.o.maxDelete >= 0 && r.deletions >= s.o.maxDelete }
	pl := place{inTarget, p}
	if dir {
		empty := true
		at := place{inTarget, p}
		var names []fs.DirEntry
		d, err := r.gen.trees[inTarget].dir(p)
		if err == nil {
			names, err = d.ReadDir()
		}
		if err == nil && len(names) > 0 {
			if err := s.rules.enter(p); err != nil {
				fail(asRuleError(err))
			}
			type victim struct {
				p   string
				dir bool
			}
			var list []victim
			for _, de := range names {
				c := join(p, de.Name())
				if len(s.rules.rules) > 0 && s.rules.check(c, de.IsDir(), true) < 0 {
					empty = false
					continue
				}
				list = append(list, victim{c, de.IsDir()})
			}
			slices.SortFunc(list, func(a, b victim) int { return -compareNames(a.p, a.dir, true, b.p, b.dir, true) })
			for _, x := range list {
				if !r.deleteAt(x.p, x.dir, depth+1, true) {
					empty = false
				}
			}
		}
		if err != nil && !notExist(err) {
			s.fileError(exitPartial, err, "opendir %s failed", r.gen.quoted(at))
		}
		if !empty {
			if depth > 0 && full() {
				r.spared++
			}
			s.info("cannot delete non-empty directory: %s", s.show(p))
			return false
		}
	}
	if full() {
		r.spared++
		return false
	}
	r.deletions++
	if !s.o.dryRun {
		var err error
		if !dir && s.o.backup && (s.o.backupDir != "" || !strings.HasSuffix(p, s.o.suffix)) {
			if !r.backup(r.gen, p, false) {
				return false
			}
		} else {
			err = r.gen.remove(pl, dir)
		}
		if dir && errors.Is(err, fs.ErrExist) {
			// A backup stays in the directory.
			s.info("cannot delete non-empty directory: %s", s.show(p))
			return false
		}
		if err != nil && !notExist(err) {
			s.fileError(exitPartial, err, "delete_file: %s(%s) failed", pick(dir, "rmdir", "unlink"), s.show(p))
			return false
		}
	}
	k := &entry{mode: typeFile}
	if dir {
		k.mode = typeDir
	}
	s.stats.deleted.add(k)
	if tell {
		r.tellDeleted(p, dir)
	}
	return true
}

// tellDeleted prints or sends the name of a deleted file.
func (r *receiver) tellDeleted(p string, dir bool) {
	s := r.s
	if s.server && s.version >= versionItems {
		s.conn.post(msgDeleted, []byte(p+pick(dir, "\x00", "")))
	}
	s.deleted(p + pick(dir, "/", ""))
}

// makeWay removes the file p of another kind, so that the file of e can take
// its place.
func (r *receiver) makeWay(p string, st *stat, e *entry) bool {
	s := r.s
	if st.isDir() {
		if !s.o.force && !s.o.del {
			// Only an empty directory goes.
			if s.o.dryRun {
				return true
			}
			if err := r.gen.remove(place{inTarget, p}, true); err != nil {
				s.info("cannot delete non-empty directory: %s", s.show(p))
				s.fileError(exitPartial, nil, "could not make way for new %s: %s", kindName(e), s.show(p))
				return false
			}
			return true
		}
		// The new file tells that the directory is gone.
		if !r.deleteAt(p, true, 0, false) {
			s.fileError(exitPartial, nil, "could not make way for new %s: %s", kindName(e), s.show(p))
			return false
		}
		return true
	}
	if s.o.dryRun {
		return true
	}
	if s.o.backup {
		return r.backup(r.gen, p, false)
	}
	if err := r.gen.remove(place{inTarget, p}, false); err != nil && !notExist(err) {
		s.fileError(exitPartial, err, "delete_file: unlink(%s) failed", s.show(p))
		return false
	}
	return true
}

func kindName(e *entry) string {
	switch {
	case e.isDir():
		return "directory"
	case e.isLink():
		return "symlink"
	case e.isDevice():
		return "device file"
	case e.isSpecial():
		return "special file"
	}
	return "regular file"
}
