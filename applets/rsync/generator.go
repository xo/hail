package rsync

import (
	"io"
	"io/fs"
	"slices"
	"strings"
	"time"

	"github.com/xo/hail/vfs"
)

// This file holds the generator: the goroutine of the receiver that looks at
// each file of the lists, makes what needs no data, and asks for the rest.

// The kinds of the basis of a transfer on the wire, beside the number of a
// directory of --link-dest and its family.
const (
	basisFile    = 0x80
	basisPartial = 0x81
)

// job is a file whose data the generator asked for.
type job struct {
	l   *flist
	e   *entry
	ndx int32
	// st is the file that is there, or nil.
	st *stat
	// basis is the file whose blocks the other side can name. has is true
	// when there is one.
	basis place
	has   bool
	head  blockSums
	// redo is true for the second try.
	redo bool
	// turn is the number of turns that were over when the generator asked for
	// the file.
	turn int
}

// result says how a job ended.
type result struct {
	j  *job
	ok bool
}

// linkSet is a set of hard links.
type linkSet struct {
	// path is the first file of the set that is complete, or "".
	path string
	// busy is true while the data of a file of the set comes. waiting holds
	// the others until then.
	busy    bool
	waiting []waiter
	// tried is true after a file of the set had its turn. The others do not
	// wait for a later one any more.
	tried bool
}

type waiter struct {
	l   *flist
	e   *entry
	ndx int32
	// held is true when the list waits for the file.
	held bool
}

// generate goes through the lists.
func (r *receiver) generate() {
	s := r.s
	if s.o.verbose > 1 && s.o.level(infoFlist) > 0 {
		s.info("delta-transmission %s", pick(s.o.whole > 0, "disabled for local transfer or --whole-file", "enabled"))
	}
	var l *flist
	if !s.steps {
		l = r.nextList()
		r.list(l)
		r.endTurn()
		r.settleList(l, 1)
	} else {
		r.steps()
	}
	// The second turn is over when the other side answers.
	r.endTurn()
	s.conn.flush()
	if s.conn.old {
		r.settleList(l, 2)
	}
	r.waitPhase(int(r.lists) + 1)
	r.putDelayed()
	if s.o.del {
		switch s.o.delWhen {
		case deleteDelay:
			for _, p := range r.later {
				name, dir := strings.CutSuffix(p, "/")
				r.delete(name, dir)
			}
		case deleteAfter:
			r.deleteAll()
		}
	}
	if s.turns() > 1 {
		s.conn.writeNdx(ndxDone)
		s.conn.flush()
		r.waitPhase(int(r.lists) + 2)
	}
	r.finishDirs()
	if s.version == protocolLeast && s.announced == protocolLeast {
		// openrsync looks for the last end only a moment after it ended the
		// turn. It fails when the last end comes before that.
		_ = s.inv.Sleep(s.ctx, goodbyeWait)
	}
	if r.spared > 0 {
		s.setStatus(exitDelLimit)
		s.addIOError(ioDelLimit)
		s.warn("Deletions stopped due to --max-delete limit (%d skipped)", r.spared)
	}
	if s.server && s.version >= 31 && s.o.level(infoStats) >= 2 && (s.o.del || s.o.delMissing || s.o.force) {
		s.writeDeleted()
	}
	s.conn.writeNdx(ndxDone)
	s.conn.flush()
	if s.version >= 31 {
		r.waitPhase(int(r.lists) + 3)
		s.conn.writeNdx(ndxDone)
		s.conn.flush()
	}
}

// goodbyeWait is the time that openrsync has before the end of the run.
const goodbyeWait = 100 * time.Millisecond

// endTurn tells the other side that nothing more comes in this turn. A file
// that the generator asks for later belongs to the next one.
func (r *receiver) endTurn() {
	l := r.s.lists
	l.mu.Lock()
	r.turnsOver++
	l.mu.Unlock()
	r.s.conn.writeNdx(ndxDone)
}

// waitPhase waits until the other side ended n turns.
func (r *receiver) waitPhase(n int) {
	r.wait(func(l *lists) bool { return l.phase >= n })
}

// wait waits until ready, which runs with the mutex of the lists, returns
// true. It sends the output before it waits.
func (r *receiver) wait(ready func(l *lists) bool) {
	l := r.s.lists
	flushed := false
	l.mu.Lock()
	for {
		switch {
		case l.err != nil:
			err := l.err
			l.mu.Unlock()
			fail(err)
		case ready(l):
			l.mu.Unlock()
			return
		case !flushed || l.wake:
			l.wake, flushed = false, true
			l.mu.Unlock()
			r.s.conn.flush()
			l.mu.Lock()
		default:
			l.cond.Wait()
		}
	}
}

// nextList waits for the next list. It returns nil after the last one.
func (r *receiver) nextList() *flist {
	var f *flist
	r.wait(func(l *lists) bool {
		if n := int(r.lists) - l.gone; n < len(l.all) {
			f = l.all[n]
			return true
		}
		return l.eof
	})
	if f != nil {
		r.lists++
	}
	return f
}

// steps goes through the lists while they come.
func (r *receiver) steps() {
	s := r.s
	var open []*flist
	for {
		var res *result
		var done, next, over bool
		r.wait(func(l *lists) bool {
			switch {
			case len(r.results) > 0:
				res = &r.results[0]
				r.results = r.results[1:]
			case len(open) > 0 && open[0].pending == 0:
				done = true
			case int(r.lists)-l.gone < len(l.all):
				next = true
			case l.eof && len(open) == 0:
				over = true
			default:
				return false
			}
			return true
		})
		switch {
		case res != nil:
			r.ended(*res)
		case done:
			s.conn.writeNdx(ndxDone)
			open = open[1:]
		case next:
			f := r.nextList()
			r.list(f)
			open = append(open, f)
		case over:
			return
		}
	}
}

// settleList waits until the files of l have their data. Those that did not
// arrive well get another turn. Before version 30, only the end of a turn tells
// that a file does not come, so the wait is for the end of the turn phase.
func (r *receiver) settleList(f *flist, phase int) {
	for {
		var res *result
		r.wait(func(l *lists) bool {
			if len(r.results) > 0 {
				res = &r.results[0]
				r.results = r.results[1:]
				return true
			}
			if r.s.conn.old {
				return l.phase >= phase
			}
			return f.pending == 0
		})
		if res == nil {
			return
		}
		r.ended(*res)
	}
}

// ended takes the end of a job.
func (r *receiver) ended(res result) {
	j := res.j
	if !res.ok && !j.redo {
		r.ask(&job{l: j.l, e: j.e, ndx: j.ndx, st: j.st, redo: true}, 0, nil)
		r.release(j.l)
		return
	}
	if j.e.group >= 0 && r.links != nil && (!r.s.o.delay || !res.ok) {
		// With --delay-updates, the file gets its place later.
		r.linked(j.e, res.ok)
	}
	r.release(j.l)
}

// hold and release count the files of f that are not complete.
func (r *receiver) hold(f *flist) {
	l := r.s.lists
	l.mu.Lock()
	f.pending++
	l.mu.Unlock()
}

func (r *receiver) release(f *flist) {
	l := r.s.lists
	l.mu.Lock()
	f.pending--
	l.mu.Unlock()
}

// list goes through the list f.
func (r *receiver) list(f *flist) {
	s := r.s
	if s.steps && f.parent != nil {
		// A directory comes with what is in it.
		if !f.parent.done {
			if s.o.del && !r.whole && !f.parent.bare && (s.o.delWhen == deleteDuring || s.o.delWhen == deleteDelay) {
				r.inList = f.has
			}
			r.one(f, f.start-1, f.parent)
		}
	}
	if s.o.del && !r.whole {
		switch {
		case s.steps && f.parent != nil && !f.parent.bare:
			if r.inList == nil && (s.o.delWhen == deleteDuring || s.o.delWhen == deleteDelay) && !r.blocked[f.parent.path()] {
				r.deleteIn(f.parent.path(), f.has)
			}
			r.inList = nil
		case s.o.delWhen == deleteBefore:
			r.all = f
			r.deleteAll()
		default:
			r.all = f
		}
	}
	if r.links != nil {
		r.lastLink = map[int32]int32{}
		for i, e := range f.files {
			if e.group >= 0 && !e.dup {
				r.lastLink[e.group] = f.start + int32(i)
			}
		}
	}
	for i, e := range f.files {
		if e.dup || s.steps && e.isDir() && (!e.bare || e.root || e == f.parent) {
			continue
		}
		if i%64 == 0 {
			r.check()
		}
		e.done = true
		r.one(f, f.start+int32(i), e)
	}
	for _, e := range f.files {
		// The last file of a set does not have its turn after an error.
		if e.group >= 0 && r.links != nil && !e.dup {
			r.settleLinks(e)
		}
	}
}

// check ends the generator after an error of the reader, and sends the
// messages that wait.
func (r *receiver) check() {
	l := r.s.lists
	l.mu.Lock()
	err, wake := l.err, l.wake
	l.wake = false
	l.mu.Unlock()
	if err != nil {
		fail(err)
	}
	if wake {
		r.s.conn.flush()
	}
	r.links0()
}

// links0 makes the hard links to the files that arrived.
func (r *receiver) links0() {
	for {
		l := r.s.lists
		l.mu.Lock()
		if len(r.results) == 0 {
			l.mu.Unlock()
			return
		}
		res := r.results[0]
		if !res.ok && !res.j.redo && !r.s.steps {
			// A second try waits for the second turn.
			l.mu.Unlock()
			return
		}
		r.results = r.results[1:]
		l.mu.Unlock()
		r.ended(res)
	}
}

// has reports whether the list holds the file p.
func (l *flist) has(p string) bool {
	e := &entry{}
	e.dir, e.name = splitEntry(p)
	for _, m := range []uint32{typeFile, typeDir} {
		e.mode = m
		if i, ok := slices.BinarySearchFunc(l.files, e, l.compare); ok {
			// Equal entries are next to each other, and the first one is
			// the one that counts.
			for ; i > 0 && l.compare(l.files[i-1], e) == 0; i-- {
			}
			return !l.files[i].pruned && (l.files[i].kind() != 0)
		}
	}
	return false
}

// deleteAll deletes in every directory of the only list.
func (r *receiver) deleteAll() {
	if r.all == nil {
		return
	}
	for _, e := range r.all.files {
		if e.isDir() && !e.dup && !e.bare && !r.blocked[e.path()] {
			r.deleteIn(e.path(), r.all.has)
		}
	}
}

// pathOf returns the path of e in the target.
func (r *receiver) pathOf(e *entry) string {
	if r.alone != "" {
		return r.alone
	}
	return e.path()
}

// one looks at the file e with the index ndx.
func (r *receiver) one(f *flist, ndx int32, e *entry) {
	s := r.s
	o := s.o
	p := r.pathOf(e)
	pl := place{inTarget, p}
	if e.dir != "" && r.blocked[e.dir] {
		if e.isDir() {
			r.blocked[p] = true
		}
		return
	}
	if o.listOnly {
		s.listed(e)
		return
	}
	if !(e.isDir() && e.bare) && o.relative > 0 && o.impliedDirs == 0 && e.dir != "" && !o.dryRun && !r.parents[e.dir] {
		if err := r.gen.mkdirs(inTarget, dirOf(p), 0o777&^fs.FileMode(r.umask)); err != nil {
			s.fileError(exitPartial, err, "recv_generator: mkdir %s failed", r.gen.quoted(place{inTarget, dirOf(p)}))
		}
		r.parents[e.dir] = true
	}
	st, err := r.gen.lstat(pl)
	if err != nil {
		s.fileError(exitPartial, err, "recv_generator: failed to stat %s", r.gen.quoted(pl))
		return
	}
	if st != nil && st.kind() == typeLink && e.isDir() && r.gen.trees[inTarget].follow {
		if d, err := r.gen.trees[inTarget].dir(p); err == nil {
			if fi, err := d.Stat(); err == nil {
				st = statOf(fi)
			}
		}
	}
	if e.kind() == 0 {
		if st != nil {
			r.delete(p, st.isDir())
		}
		return
	}
	if e.isDir() {
		r.directory(ndx, e, pl, st)
		return
	}
	switch {
	case o.existing && st == nil:
		if o.level(infoSkip) > 0 {
			s.info("not creating new file \"%s\"", s.show(p))
		}
		return
	case o.ignoreExisting && st != nil && !st.isDir():
		if o.level(infoSkip) > 0 {
			s.info("%s exists", s.show(p))
		}
		if r.linkDone(e, p); e.group >= 0 && r.links != nil {
			r.settleLinks(e)
		}
		return
	}
	if e.group >= 0 && r.links != nil {
		if r.member(f, ndx, e, pl, st) {
			return
		}
		defer r.settleLinks(e)
	}
	switch {
	case e.isLink():
		r.symlink(ndx, e, pl, st)
	case e.isDevice() || e.isSpecial():
		r.special(ndx, e, pl, st)
	default:
		r.file(f, ndx, e, pl, st)
		return
	}
	if e.group >= 0 && r.links != nil {
		if st, err := r.gen.lstat(pl); o.dryRun || err == nil && st != nil && st.kind() == e.kind() {
			r.linkDone(e, p)
		}
	}
}

// item sends an item. x holds the attributes, when -X is on.
func (r *receiver) item(ndx int32, item int, basis int, name string, x *extrasOf) {
	s := r.s
	c := s.conn
	if item&(itemSignificant|itemTransfer) == 0 && item&itemLocal == 0 && s.o.verbose < 2 && s.o.itemize < 2 {
		return
	}
	if s.version < versionItems {
		// The other side learns only which files need data.
		if item&itemTransfer != 0 {
			c.writeNdx(ndx)
		} else if _, e := s.lists.find(ndx); e != nil {
			r.ownItem(e, item, name)
		}
		return
	}
	if basis >= 0 && basis != basisFile {
		item |= itemBasis
	}
	c.writeNdx(ndx)
	c.writeShort(item)
	if item&itemBasis != 0 {
		c.writeByte(byte(basis))
	}
	if item&itemName != 0 {
		c.writeVstring(name)
	}
	if item&itemXattr != 0 && !s.o.dryRun && s.asksXattrs(item) {
		var list []int32
		if _, e := s.lists.find(ndx); x != nil && e != nil {
			list = s.extras.ask(e.xattr, x.missing)
		}
		s.writeRequest(list)
	}
}

// asksXattrs reports whether the numbers of attributes go with the item.
func (s *session) asksXattrs(item int) bool {
	const both = itemName | itemLocal
	return s.o.xattrs && (s.version < 31 || s.has(keepXattrRequest) || item&both != both)
}

// directory makes or changes a directory.
func (r *receiver) directory(ndx int32, e *entry, pl place, st *stat) {
	s, o := r.s, r.s.o
	p := pl.path
	if o.impliedDirs == 0 && e.bare && e.root && o.relative > 0 {
		// The parents of a source keep what they have.
		return
	}
	if st != nil && !st.isDir() {
		if o.ignoreExisting {
			r.blocked[p] = true
			return
		}
		if !r.makeWay(p, st, e) {
			r.blocked[p] = true
			return
		}
		st = nil
	}
	if st == nil && o.existing {
		if o.level(infoSkip) > 0 {
			s.info("not creating new directory \"%s\"", s.show(p))
		}
		r.blocked[p] = true
		return
	}
	item := 0
	var x *extrasOf
	if st == nil {
		item = r.newDir(e)
		if !o.dryRun {
			if err := r.mkdir(pl, e); err != nil {
				s.fileError(exitPartial, err, "recv_generator: mkdir %s failed", r.gen.quoted(pl))
				s.warn("*** Skipping any contents from this failed directory ***")
				r.blocked[p] = true
				return
			}
			if o.xattrs {
				if _, x = r.changes(r.gen, pl, e, &stat{mode: typeDir}); x.changed {
					item |= itemXattr
				}
			}
		} else if o.xattrs && len(s.extras.set(e.xattr)) > 0 {
			item |= itemXattr
		}
	} else {
		item, x = r.changes(r.gen, pl, e, st)
		if r.made && p == "." {
			if more := r.newDir(e); more&itemNew != 0 {
				item |= more
			} else {
				item = more
			}
		}
	}
	old := st
	if r.made && p == "." {
		old = nil
	}
	if !o.dryRun {
		if item != 0 && item != itemTime {
			r.apply(r.gen, pl, e, old, false)
		}
		r.dirs = append(r.dirs, dirEnd{p, e, old})
	}
	// The files that go come before the directory itself in the output.
	if r.inList != nil {
		r.deleteIn(p, r.inList)
	} else if s.o.del && !s.steps && s.o.delWhen != deleteBefore && s.o.delWhen != deleteAfter && !e.bare && !r.whole {
		r.deleteIn(p, r.all.has)
	}
	if item != itemLocal || o.verbose > 1 || o.itemize > 1 {
		r.item(ndx, item, -1, "", x)
	}
}

// dirEnd is a directory whose times and mode the end of the run sets.
type dirEnd struct {
	path string
	e    *entry
	st   *stat
}

// newDir returns the item of the directory e that is not in the target. One in
// a directory of --link-dest and the like is what it compares with.
func (r *receiver) newDir(e *entry) int {
	for i := range r.s.o.dest {
		at := place{inDest + i, e.path()}
		if st, err := r.gen.lstat(at); err == nil && st != nil && st.isDir() {
			item, _ := r.changes(r.gen, at, e, st)
			return item | itemLocal
		}
	}
	return itemNew | itemLocal
}

// mkdir makes the directory pl for e.
func (r *receiver) mkdir(pl place, e *entry) error {
	m := fs.FileMode(e.mode&0o777)&^fs.FileMode(r.umask) | 0o700
	d, base, err := r.gen.at(pl)
	if err == nil {
		err = d.Mkdir(base, m)
	}
	if notExist(err) && r.s.o.relative > 0 {
		// The parents are not in the list with --no-implied-dirs.
		if err = r.gen.mkdirs(inTarget, dirOf(pl.path), 0o777&^fs.FileMode(r.umask)); err == nil {
			if d, base, err = r.gen.at(pl); err == nil {
				err = d.Mkdir(base, m)
			}
		}
	}
	return err
}

// finishDirs gives the directories their times and modes after everything in
// them is there.
func (r *receiver) finishDirs() {
	s := r.s
	for _, x := range slices.Backward(r.dirs) {
		pl := place{inTarget, x.path}
		st, err := r.gen.lstat(pl)
		if err != nil || st == nil {
			continue
		}
		var d vfs.TreeDir
		base := "."
		if x.path == "." {
			d = r.gen.trees[inTarget].top
		} else if d, base, err = r.gen.at(pl); err != nil {
			continue
		}
		if st.kind() == typeLink {
			continue
		}
		if m := r.wantMode(x.e, x.st); !s.root && m&0o700 != 0o700 && m != st.mode&modeBits {
			if err := d.Chmod(base, fileMode(m)); err != nil {
				s.fileError(exitPartial, err, "failed to set permissions of %s", r.gen.quoted(pl))
			}
		}
		if s.keepsTime(x.e) && st.mtime != x.e.mtime {
			r.setTimes(d, base, x.e, func(err error) {
				s.fileError(exitPartial, err, "failed to set times on %s", r.gen.quoted(pl))
			})
		}
	}
}

// symlink makes or changes a symbolic link.
func (r *receiver) symlink(ndx int32, e *entry, pl place, st *stat) {
	s, o := r.s, r.s.o
	if !o.links {
		r.nonRegular(e)
		return
	}
	if o.safeLinks && unsafeLink(e.link, e.path()) {
		if o.level(infoSymsafe) > 0 {
			s.info("ignoring unsafe symlink \"%s\" -> \"%s\"", s.show(pl.path), s.show(e.link))
		}
		return
	}
	link := e.link
	if o.munge {
		link = mungePrefix + link
	}
	item := itemLocal | itemNew
	if st != nil {
		if st.kind() == typeLink {
			if d, base, err := r.gen.at(pl); err == nil {
				if text, err := d.ReadLink(base); err == nil && text == link {
					r.same(ndx, e, pl, st)
					return
				}
			}
			item = itemLocal | itemChange
		} else if st.isDir() {
			if !r.makeWay(pl.path, st, e) {
				return
			}
		} else {
			item = itemLocal | itemNew
		}
	} else if r.destSpecial(ndx, e, func(v *view, d place, _ *stat) bool {
		t, base, err := v.at(d)
		if err != nil {
			return false
		}
		text, err := t.ReadLink(base)
		return err == nil && text == link
	}, pl) {
		return
	}
	r.replace(ndx, e, pl, st, item, func(d vfs.TreeDir, name string) error { return d.Symlink(link, name) }, "symlink")
}

// nonRegular says that a file of this kind is left out.
func (r *receiver) nonRegular(e *entry) {
	if r.s.o.level(infoNonreg) > 0 {
		r.s.info("skipping non-regular file %s", r.s.quoted(r.pathOf(e)))
	}
}

// special makes or changes a device or another special file.
func (r *receiver) special(ndx int32, e *entry, pl place, st *stat) {
	s, o := r.s, r.s.o
	if e.isDevice() && !(o.devices && s.root) || e.isSpecial() && !o.specials {
		r.nonRegular(e)
		return
	}
	if o.dropD {
		return
	}
	equal := func(st *stat) bool {
		if st.kind() != e.kind() {
			return false
		}
		if !e.isDevice() {
			return true
		}
		major, minor := splitDevice(st.rdev)
		return major == e.major && minor == e.minor
	}
	item := itemLocal | itemNew
	if st != nil {
		if equal(st) {
			r.same(ndx, e, pl, st)
			return
		}
		if st.kind() == e.kind() {
			item = itemLocal | itemChange
		}
		if st.isDir() && !r.makeWay(pl.path, st, e) {
			return
		}
	} else if r.destSpecial(ndx, e, func(_ *view, _ place, st *stat) bool { return equal(st) }, pl) {
		return
	}
	r.replace(ndx, e, pl, st, item, func(d vfs.TreeDir, name string) error {
		return d.Mknod(name, fileMode(e.mode&typeMask|0o600), joinDevice(e.major, e.minor))
	}, "mknod")
}

// replace makes a file without data with the function f, and puts it in the
// place pl.
func (r *receiver) replace(ndx int32, e *entry, pl place, st *stat, item int, f func(d vfs.TreeDir, name string) error, what string) {
	s := r.s
	if st != nil && item&itemNew == 0 {
		more, _ := r.changes(r.gen, pl, e, st)
		item |= more
		if !s.keepsTime(e) {
			item |= itemTime
		}
	}
	var x *extrasOf
	if s.o.xattrs {
		set := s.extras.set(e.xattr)
		x = &extrasOf{}
		if x.want, x.missing, x.changed = s.wanted(e.xattr, nil); len(set) > 0 {
			item |= itemXattr
		}
	}
	if s.o.dryRun {
		r.item(ndx, item, -1, "", x)
		return
	}
	tmp, err := r.gen.temp(place{inTarget, pl.path}, f)
	if err != nil {
		s.fileError(exitPartial, err, "%s %s failed", what, r.gen.quoted(pl))
		return
	}
	r.apply(r.gen, tmp, e, nil, true)
	if st != nil && !st.isDir() && s.o.backup && !r.backup(r.gen, pl.path, false) {
		_ = r.gen.remove(tmp, false)
		return
	}
	if err := r.gen.rename(tmp, pl); err != nil {
		_ = r.gen.remove(tmp, false)
		s.fileError(exitPartial, err, "%s %s failed", what, r.gen.quoted(pl))
		return
	}
	r.item(ndx, item, -1, "", x)
	if s.o.removeSource {
		r.succeed(ndx)
	}
}

// same handles a file that has the right contents already.
func (r *receiver) same(ndx int32, e *entry, pl place, st *stat) {
	item, x := r.changes(r.gen, pl, e, st)
	if item&itemACL != 0 && !r.s.o.dryRun && (r.wantMode(e, st)^st.mode)&modeBits&^0o777 == 0 {
		// The new list holds the mode.
		item &^= itemPerms
	}
	if item&itemSignificant != 0 && !strings.Contains(r.s.o.format, "%i") && r.s.o.level(infoName) > 1 {
		r.s.info("%s", r.s.show(inTree(pl.path)))
	}
	r.tellSame(e, pl, item)
	r.item(ndx, item, -1, "", x)
	// With -c, a file also gets the part of its time below a second, which no
	// line tells.
	exact := r.s.o.checksum && e.isFile() && r.s.keepsTime(e) && st.mtime != e.mtime
	if (item&itemSignificant != 0 || exact) && !r.s.o.dryRun {
		r.apply(r.gen, pl, e, st, exact || item&(itemTime|itemAtime|itemOwner|itemGroup|itemXattr) != 0)
	}
	if r.s.o.removeSource && !e.isDir() {
		r.succeed(ndx)
	}
}

// tellSame says that the file pl has nothing new.
func (r *receiver) tellSame(e *entry, pl place, item int) {
	o := r.s.o
	if item&itemSignificant == 0 && !e.isDir() && o.level(infoName) > 1 && !strings.Contains(o.format, "%i") {
		r.s.info("%s is uptodate", r.s.show(inTree(pl.path)))
	}
}

// succeed tells the sender that the file ndx is here, for
// --remove-source-files.
func (r *receiver) succeed(ndx int32) {
	if r.s.o.dryRun {
		return
	}
	r.s.conn.post(msgSuccess, []byte{byte(ndx), byte(ndx >> 8), byte(ndx >> 16), byte(ndx >> 24)})
	r.s.poke()
}

// The hard links.

// member handles a file that has other names. It returns true when nothing is
// left to do.
func (r *receiver) member(f *flist, ndx int32, e *entry, pl place, st *stat) bool {
	set := r.links[e.group]
	if set == nil {
		set = &linkSet{}
		r.links[e.group] = set
	}
	if set.path == "" && !set.busy && !set.tried && st == nil && e.isFile() && ndx < r.lastLink[e.group] {
		// A later file of the set can be there already, so that less data
		// comes. The last one takes the data when none is there.
		held := !r.s.o.delay
		if held {
			r.hold(f)
		}
		set.waiting = slices.Insert(set.waiting, 0, waiter{f, e, ndx, held})
		return true
	}
	if set.busy {
		held := !r.s.o.delay
		set.waiting = append(set.waiting, waiter{f, e, ndx, held})
		if held {
			r.hold(f)
		}
		return true
	}
	if set.path == "" {
		return false
	}
	r.linkTo(set.path, ndx, e, pl, st)
	return true
}

// linkDone notes that the file p of the set of e is complete.
func (r *receiver) linkDone(e *entry, p string) {
	if e.group < 0 || r.links == nil {
		return
	}
	if set := r.links[e.group]; set != nil && set.path == "" {
		set.path = p
	}
}

// settleLinks goes on with the files that waited for e, when no data comes for
// it.
func (r *receiver) settleLinks(e *entry) {
	set := r.links[e.group]
	if set == nil || set.busy || len(set.waiting) == 0 {
		return
	}
	set.tried = true
	r.wake(set)
}

// linked goes on with the files that wait for the file of e.
func (r *receiver) linked(e *entry, ok bool) {
	set := r.links[e.group]
	if set == nil {
		return
	}
	set.busy = false
	if ok {
		set.path = r.pathOf(e)
	}
	set.tried = true
	r.wake(set)
}

// wake looks again at the files that wait.
func (r *receiver) wake(set *linkSet) {
	waiting := set.waiting
	set.waiting = nil
	for i, w := range waiting {
		if set.busy {
			// The first of them took the place of the one that failed.
			set.waiting = append(set.waiting, waiting[i:]...)
			return
		}
		r.one(w.l, w.ndx, w.e)
		if w.held {
			r.release(w.l)
		}
	}
}

// linkTo makes the file pl a hard link to the file first.
func (r *receiver) linkTo(first string, ndx int32, e *entry, pl place, st *stat) {
	s := r.s
	from := place{inTarget, first}
	if st != nil {
		if a, err := r.gen.lstat(from); err == nil && a != nil && a.dev == st.dev && a.ino == st.ino && a.ino != 0 {
			item, _ := r.changes(r.gen, pl, e, st)
			r.tellSame(e, pl, item&^itemXattr)
			r.item(ndx, item&^itemXattr, -1, "", nil)
			if s.o.removeSource {
				r.succeed(ndx)
			}
			return
		}
	}
	item := itemLocal | itemName
	if st == nil {
		item |= itemNew
	} else if st.kind() == e.kind() {
		more, _ := r.changes(r.gen, pl, e, st)
		item |= more &^ itemXattr
	}
	if !s.o.dryRun {
		if st != nil && st.isDir() {
			if !r.makeWay(pl.path, st, e) {
				return
			}
			st = nil
		}
		if st != nil && s.o.backup {
			if !r.backup(r.gen, pl.path, false) {
				return
			}
			st = nil
		}
		if err := r.gen.link(from, pl, st != nil); err != nil {
			s.fileError(exitPartial, err, "link %s => %s failed", r.gen.quoted(pl), s.show(first))
			return
		}
	}
	r.item(ndx, item, -1, first, nil)
	if s.o.removeSource {
		r.succeed(ndx)
	}
}

// file handles a regular file.
func (r *receiver) file(f *flist, ndx int32, e *entry, pl place, st *stat) {
	s, o := r.s, r.s.o
	p := pl.path
	switch {
	case o.maxSize >= 0 && e.size > o.maxSize:
		if o.level(infoSkip) > 0 {
			s.info("%s is over max-size", s.show(p))
		}
		return
	case o.minSize >= 0 && e.size < o.minSize:
		if o.level(infoSkip) > 0 {
			s.info("%s is under min-size", s.show(p))
		}
		return
	case o.update && st != nil && st.isFile() && !o.sameTime(st.mtime, e.mtime) && st.mtime.sec > e.mtime.sec:
		if o.level(infoSkip) > 0 {
			s.info("%s is newer", s.show(p))
		}
		return
	}
	j := &job{l: f, e: e, ndx: ndx, st: st}
	if st != nil && !st.isFile() {
		if st.isDir() || o.inplace {
			if !r.makeWay(p, st, e) {
				return
			}
			j.st = nil
		}
		st = nil
	}
	changed := false
	if st != nil {
		equal, differs := r.equal(r.gen, pl, e, st)
		if equal {
			r.same(ndx, e, pl, st)
			r.linkDone(e, p)
			return
		}
		if o.appendMode > 0 && st.size >= e.size {
			return
		}
		changed = differs
		j.basis, j.has = pl, true
	}
	item := itemTransfer
	basis := basisFile
	var x *extrasOf
	if o.xattrs {
		var have []attr
		if st != nil {
			have, _ = s.getAttrs(r.gen.trees[inTarget], p)
		}
		x = &extrasOf{}
		if x.want, x.missing, x.changed = s.wanted(e.xattr, have); x.changed {
			item |= itemXattr
		}
	}
	if st == nil {
		var done bool
		if done, basis = r.dest(f, ndx, e, pl, j); done {
			return
		}
		if basis == basisFile {
			item |= itemNew
		}
	}
	if o.partialDir != "" && !o.inplace {
		at := r.partialOf(p)
		if pst, err := r.gen.lstat(at); err == nil && pst != nil && pst.isFile() {
			j.basis, j.has, basis = at, true, basisPartial
			st = pst
		}
	}
	if j.has {
		base := st
		if base == nil {
			base, _ = r.gen.lstat(j.basis)
		}
		if basis == basisPartial && j.st == nil {
			item |= itemNew
		} else if base != nil {
			from := base
			if j.st != nil {
				from = j.st
			}
			if from.size != e.size {
				item |= itemSize
			}
			more, _ := r.changes(r.gen, pick2(j.st != nil, pl, j.basis), e, from)
			item |= more &^ itemXattr
			if !s.keepsTime(e) {
				item |= itemTime
			}
			if changed {
				item |= itemChange
			}
		}
	}
	r.askWith(j, item, basis, x)
}

func pick2(c bool, a, b place) place {
	if c {
		return a
	}
	return b
}

// equal reports whether the file pl has the contents of e, as far as the
// options look. differs is true when a checksum told them apart.
func (r *receiver) equal(v *view, pl place, e *entry, st *stat) (equal, differs bool) {
	o := r.s.o
	if !o.timeOnly && st.size != e.size {
		return false, o.checksum
	}
	switch {
	case o.checksum:
		sum, err := r.s.hashOf(v.trees[pl.where], pl.path)
		equal = err == nil && string(sum) == e.sum
		return equal, !equal
	case o.sizeOnly:
		return true, false
	case o.ignoreTimes:
		return false, false
	}
	return o.sameTime(st.mtime, e.mtime), false
}

// dest looks for e in the directories of --link-dest and its family. done is
// true when the file needs no data.
func (r *receiver) dest(f *flist, ndx int32, e *entry, pl place, j *job) (done bool, basis int) {
	o := r.s.o
	basis = basisFile
	if len(o.dest) == 0 {
		return false, basis
	}
	best, level := -1, 0
	var found *stat
	for i := range o.dest {
		at := place{inDest + i, e.path()}
		st, err := r.gen.lstat(at)
		if err != nil || st == nil || !st.isFile() {
			continue
		}
		n := 1
		if equal, _ := r.equal(r.gen, at, e, st); equal {
			n = 2
			if item, _ := r.changes(r.gen, at, e, st); item == 0 {
				n = 3
			}
		}
		if n > level {
			best, level, found = i, n, st
		}
		if level == 3 {
			break
		}
	}
	if best < 0 {
		return false, basis
	}
	at := place{inDest + best, e.path()}
	switch {
	case level == 3 && o.destKind == destCompare:
		r.item(ndx, 0, -1, "", nil)
		return true, basis
	case level == 3 && o.destKind == destLink:
		if !o.dryRun {
			if err := r.gen.link(at, pl, false); err != nil {
				// A copy takes the place of a link that cannot be.
				if !r.copyDest(at, pl, e) {
					return false, basis
				}
			}
		}
		if o.verbose > 1 || o.itemize > 1 {
			r.item(ndx, itemLocal|itemName, -1, "", nil)
		}
		r.linkDone(e, pl.path)
		return true, basis
	case level >= 2:
		item, x := r.changes(r.gen, at, e, found)
		if !o.dryRun && !r.copyDest(at, pl, e) {
			return false, basis
		}
		if item&itemSignificant != 0 || o.verbose > 1 || o.itemize > 1 {
			r.item(ndx, item|itemLocal, -1, "", x)
		}
		r.linkDone(e, pl.path)
		return true, basis
	}
	j.basis, j.has = at, true
	return false, best
}

// copyDest copies the file at to pl, with the attributes of e.
func (r *receiver) copyDest(at, pl place, e *entry) bool {
	s := r.s
	tmp, err := r.gen.copyFile(at, pl, s.o.sparse)
	if err == nil {
		r.apply(r.gen, tmp, e, nil, true)
		if err = r.gen.rename(tmp, pl); err != nil {
			_ = r.gen.remove(tmp, false)
		}
	}
	if err != nil {
		s.fileError(exitPartial, err, "copying %s to %s failed", r.gen.quoted(at), r.gen.quoted(pl))
		return false
	}
	if s.o.level(infoCopy) > 1 {
		s.info("%s", s.show(pl.path))
	}
	return true
}

// destSpecial looks for a file without data in the directories of --link-dest
// and its family.
func (r *receiver) destSpecial(ndx int32, e *entry, equal func(v *view, pl place, st *stat) bool, pl place) bool {
	o := r.s.o
	for i := range o.dest {
		at := place{inDest + i, e.path()}
		st, err := r.gen.lstat(at)
		if err != nil || st == nil || st.kind() != e.kind() || !equal(r.gen, at, st) {
			continue
		}
		if item, _ := r.changes(r.gen, at, e, st); item != 0 {
			continue
		}
		switch o.destKind {
		case destCompare:
			r.item(ndx, 0, -1, "", nil)
			return true
		case destLink:
			if !o.dryRun && r.gen.link(at, pl, false) != nil {
				continue
			}
			if o.verbose > 1 || o.itemize > 1 {
				r.item(ndx, itemLocal|itemName, -1, "", nil)
			}
			return true
		}
	}
	return false
}

// ask asks for the data of a job again.
func (r *receiver) ask(j *job, item int, x *extrasOf) {
	pl := place{inTarget, r.pathOf(j.e)}
	st, err := r.gen.lstat(pl)
	basis := basisFile
	if err == nil && st != nil && st.isFile() {
		j.basis, j.has = pl, true
		more, _ := r.changes(r.gen, pl, j.e, st)
		item |= more &^ itemXattr
		if st.size != j.e.size {
			item |= itemSize
		}
	}
	if r.s.o.partialDir != "" {
		at := r.partialOf(pl.path)
		if pst, err := r.gen.lstat(at); err == nil && pst != nil && pst.isFile() {
			j.basis, j.has, basis = at, true, basisPartial
		}
	}
	if j.st == nil {
		item |= itemNew
	}
	r.askWith(j, item|itemTransfer, basis, x)
}

// askWith asks for the data of j. The other side can name the blocks of its
// basis.
func (r *receiver) askWith(j *job, item, basis int, x *extrasOf) {
	s, o := r.s, r.s.o
	if !j.has {
		basis = basisFile
	}
	if s.conn.old && r.turnsOver > 1 {
		// The sender takes nothing more. This is another name of a file that
		// did not arrive twice, and the user knows why.
		return
	}
	if o.dryRun {
		r.item(j.ndx, item, basis, "", x)
		r.linkDone(j.e, r.pathOf(j.e))
		return
	}
	var in vfs.File
	var size int64
	appending := o.appendMode > 0 && !j.redo
	if j.has && (o.whole <= 0 || appending) && o.sumChoice != "none" {
		var err error
		if in, err = r.gen.open(j.basis, vfs.O_RDONLY, 0); err == nil {
			defer in.Close()
			if fi, err := in.Stat(); err == nil && fi.Mode().IsRegular() {
				size = fi.Size()
			}
		} else {
			s.fileError(exitPartial, err, "failed to open %s, continuing", r.gen.quoted(j.basis))
			j.has = false
		}
	}
	if size > 0 {
		h := &j.head
		h.block = o.blockSize
		if h.block == 0 {
			h.block = blockLength(size)
		}
		most := s.transferSum.size
		h.strong = strongLength(size, h.block, most)
		if j.redo {
			h.strong = int32(min(16, most))
		}
		n := (size + int64(h.block) - 1) / int64(h.block)
		if n > 1<<31-1 {
			h.block = maxBlock
			n = (size + int64(h.block) - 1) / int64(h.block)
		}
		h.count, h.rest = int32(n), int32(size%int64(h.block))
		h.size = size
	}
	l := s.lists
	l.mu.Lock()
	r.jobs[j.ndx] = j
	j.turn = r.turnsOver
	j.l.pending++
	l.mu.Unlock()
	if j.e.group >= 0 && r.links != nil {
		r.links[j.e.group].busy = true
	}
	r.item(j.ndx, item, basis, "", x)
	j.head.writeHead(s.conn)
	if j.head.count == 0 || appending {
		return
	}
	r.sums(in, &j.head)
}

// sums sends the checksums of the blocks of in.
func (r *receiver) sums(in io.Reader, h *blockSums) {
	s := r.s
	strong := s.blockSum()
	buf := r.gen.space()
	size := int(h.block)
	buf = buf[:max(len(buf)/size, 1)*size]
	left := h.size
	var out []byte
	for left > 0 {
		n := int(min(left, int64(len(buf))))
		if m, err := io.ReadFull(in, buf[:n]); err != nil {
			// The file got shorter. The checksum of the whole file finds
			// what this breaks.
			clear(buf[m:n])
		}
		out = out[:0]
		for p := buf[:n]; len(p) > 0; {
			b := p[:min(len(p), size)]
			p = p[len(b):]
			v := newRolling(b).sum()
			out = append(out, byte(v), byte(v>>8), byte(v>>16), byte(v>>24))
			k := len(out)
			out = strong(out, b)[:k+int(h.strong)]
		}
		s.conn.write(out)
		left -= int64(n)
	}
}

// putDelayed puts the files of --delay-updates in their places.
func (r *receiver) putDelayed() {
	s := r.s
	if !s.o.delay {
		return
	}
	l := s.lists
	l.mu.Lock()
	list := r.delayed
	r.delayed = nil
	l.mu.Unlock()
	for _, j := range list {
		p := r.pathOf(j.e)
		at, pl := r.partialOf(p), place{inTarget, p}
		ok := true
		if j.st != nil && s.o.backup && !r.backup(r.gen, p, false) {
			ok = false
		}
		if ok {
			if err := r.gen.rename(at, pl); err != nil {
				s.fileError(exitPartial, err, "rename failed for %s (from %s)", r.gen.quoted(pl), r.gen.quoted(at))
				ok = false
			}
		}
		r.dropPartialDir(r.gen, at)
		if ok && s.o.removeSource {
			r.succeed(j.ndx)
		}
		if j.e.group >= 0 && r.links != nil {
			r.linked(j.e, ok)
		}
	}
}
