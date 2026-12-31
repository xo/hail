package rsync

import (
	"errors"
	"io"
	"io/fs"
	"path"
	"slices"
	"strings"
	"sync"
	"syscall"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/vfs"
)

// This file holds the receiver: the goroutine that reads the lists and the
// data, and writes the files.

// receiver is the side that writes the files. The generator and the reader
// are its two goroutines.
type receiver struct {
	// inList tells whether a file is in the list whose directory the
	// generator makes, when the others in the directory go.
	inList func(p string) bool
	s      *session
	// gen and rec are the directories, one view for each goroutine.
	gen, rec *view
	// alone is the name of the only file, when the destination names a file.
	alone string
	// made is true when this run made the destination, and whole when no
	// directory of the target takes part in a deletion.
	made, whole bool
	umask       uint32

	// The state of the generator.
	lists   int32
	all     *flist
	blocked map[string]bool
	parents map[string]bool
	links   map[int32]*linkSet
	// lastLink holds the last file of each set in the list that is open.
	lastLink  map[int32]int32
	dirs      []dirEnd
	later     []string
	deletions int
	spared    int

	// The mutex of the lists guards what the two share.
	jobs    map[int32]*job
	results []result
	delayed []*job

	backupMu   sync.Mutex
	backupTree *tree

	// tokens reads the data of the files.
	tokens tokenReader
	// request holds what the client asked for, or nil.
	request *request
	// before is a task that writes to the connection before the generator.
	before *applet.Task
	// turnsOver counts the turns that the generator ended. The mutex of lists
	// guards it. twice is true when the other side ends each turn twice, and
	// only the reader uses it.
	turnsOver int
	twice     bool
}

func newReceiver(s *session) *receiver {
	r := &receiver{
		s: s, umask: uint32(s.inv.Umask) & 0o777, blocked: map[string]bool{}, parents: map[string]bool{}, jobs: map[int32]*job{},
	}
	if s.o.hardLinks {
		r.links = map[int32]*linkSet{}
	}
	return r
}

// run receives the files into the directory dest.
func (r *receiver) run(dest string) error {
	s := r.s
	var first *flist
	err := guard(func() {
		if r.before == nil {
			s.conn.flush()
		}
		first = r.firstList()
	})
	if err != nil {
		s.hangUp()
	}
	if r.before != nil {
		if terr := r.before.Wait(); err == nil {
			err = terr
		}
	}
	if err != nil || !s.server && len(first.files) == 0 {
		return err
	}
	if !s.o.listOnly {
		if err := r.openTarget(dest, first); err != nil {
			return err
		}
		defer r.close()
	} else {
		r.gen = &view{r: r, trees: make([]*tree, inDest)}
		r.rec = r.gen.again()
	}
	r.tokens = s.tokenReader()
	defer r.tokens.close()
	var genErr error
	stop := func() {}
	task := applet.Go(func() {
		if genErr = guard(r.generate); genErr != nil {
			s.lists.fail(genErr)
			if asExit(genErr).closed {
				stop = s.linger()
			} else {
				s.hangUp()
			}
		}
	})
	err = guard(r.receive)
	if err != nil {
		s.lists.fail(err)
		s.hangUp()
	}
	if terr := task.Wait(); terr != nil && err == nil {
		s.lists.fail(terr)
		err = terr
	}
	stop()
	if err == nil {
		err = genErr
	}
	if genErr != nil && err != nil {
		// The first error says more than what follows from it.
		s.lists.mu.Lock()
		err = s.lists.err
		s.lists.mu.Unlock()
	}
	return err
}

// close closes the directories.
func (r *receiver) close() {
	r.gen.shut()
	r.rec.shut()
	for i, t := range r.gen.trees {
		if t != nil && i != inBackup {
			t.close()
		}
	}
	r.backupTree.close()
}

// firstList reads the list that the sender starts with.
func (r *receiver) firstList() *flist {
	f := r.readList(nil)
	s := r.s
	if !s.steps {
		if !s.o.numeric {
			if s.o.owner {
				s.users.readNames(s)
			}
			if s.o.group {
				s.groups.readNames(s)
			}
		}
		if s.conn.old {
			s.addIOError(s.conn.readInt())
		}
		s.lists.mu.Lock()
		s.lists.eof = true
		s.lists.mu.Unlock()
	}
	return f
}

// readList reads a list, whose files are in the directory parent.
func (r *receiver) readList(parent *entry) *flist {
	s := r.s
	before := s.conn.nread.Load()
	s.lists.mu.Lock()
	start := s.lists.next
	s.lists.mu.Unlock()
	s.codec.begin(start)
	dir := ""
	if parent != nil && parent.path() != "." {
		dir = parent.path()
	}
	files, code := s.codec.readList(dir, parent == nil)
	if code != 0 {
		s.addIOError(code)
	}
	if s.version < versionFlags {
		dropSingles(files)
	}
	f := &flist{files: files, parent: parent, plain: s.version < versionItems}
	for _, e := range files {
		if !s.server {
			s.o.changeMode(e)
		}
		r.request.look(s, e)
	}
	f.arrange()
	if s.o.prune {
		r.prune(f)
	}
	s.countAll(f)
	s.lists.add(f)
	s.stats.listSize += s.conn.nread.Load() - before
	return f
}

// dropSingles takes the files that are alone in their set out of it. Before
// version 28, the list does not tell which files have more names.
func dropSingles(files []*entry) {
	n := map[int32]int{}
	for _, e := range files {
		n[e.group]++
	}
	for _, e := range files {
		if n[e.group] == 1 {
			e.group, e.first = -1, false
		}
	}
}

// prune marks the directories without files.
func (r *receiver) prune(f *flist) {
	used := map[string]bool{}
	for i := len(f.files) - 1; i >= 0; i-- {
		e := f.files[i]
		p := e.path()
		if e.dup || p == "." {
			continue
		}
		if e.isDir() && !used[p] {
			// A rule that protects the directory keeps it.
			if err := r.s.rules.enter(e.dir); err != nil {
				fail(asRuleError(err))
			}
			if !r.s.rules.excluded(p, true) {
				e.dup, e.pruned = true, true
				continue
			}
		}
		for d := e.dir; d != "" && !used[d]; d = dirOf(d) {
			used[d] = true
		}
	}
}

// openTarget opens the destination dest and the other directories.
func (r *receiver) openTarget(dest string, first *flist) error {
	s, o := r.s, r.s.o
	inv := s.inv
	if dest == "" {
		dest = "."
	}
	one := (*entry)(nil)
	count := 0
	for _, e := range first.files {
		if !e.dup || e.pruned {
			one = e
			count++
		}
	}
	isDir := strings.HasSuffix(dest, "/") || dest == "."
	fi, err := inv.Stat(dest)
	switch {
	case err == nil && fi.IsDir():
	case err == nil && (count > 1 || isDir || count == 1 && one.isDir()):
		return &exitError{code: exitFile, text: "ERROR: destination must be a directory when copying more than 1 file"}
	case err != nil && !notExist(err):
		return &exitError{code: exitFile, text: "ERROR: cannot stat destination " + s.quoted(inv.Abs(dest)) + ": " + reason(err)}
	case err == nil || count == 1 && !isDir && !one.isDir():
		// The destination is the name of the file.
		dir, base := split(strings.TrimRight(dest, "/"))
		if dir == "" && strings.HasPrefix(dest, "/") {
			dir = "/"
		}
		if err != nil && o.mkpath && dir != "" && !o.dryRun {
			if err := r.mkpath(dir); err != nil {
				return &exitError{code: exitFile, text: "mkpath " + s.quoted(inv.Abs(dir)) + " failed: " + reason(err)}
			}
		}
		if dest = dir; dest == "" {
			dest = "."
		}
		r.alone, r.whole = base, true
	case count == 0:
		// Nothing came, so nothing is made.
		r.gen = &view{r: r, trees: make([]*tree, inDest+len(o.dest))}
		r.rec = r.gen.again()
		return nil
	default:
		if o.dryRun {
			r.gen = &view{r: r, trees: make([]*tree, inDest+len(o.dest))}
			r.gen.trees[inTarget] = &tree{name: dest, abs: inv.Abs(dest), top: nowhere{}}
		} else if err := r.mkpath(dest); err != nil {
			return &exitError{code: exitFile, text: "mkdir " + s.quoted(inv.Abs(strings.TrimRight(dest, "/"))) + " failed: " + reason(err)}
		}
		r.made = !o.mkpath
		if r.made && (o.level(infoName) > 0 || o.verbose > 0) {
			s.info("created directory %s", s.show(strings.TrimRight(dest, "/")))
		}
	}
	if r.gen == nil {
		t, err := openTree(inv, dest)
		if err != nil {
			return &exitError{code: exitSelect, text: "change_dir#3 " + s.quoted(inv.Abs(dest)) + " failed: " + reason(err)}
		}
		r.gen = &view{r: r, trees: make([]*tree, inDest+len(o.dest))}
		r.gen.trees[inTarget] = t
	}
	r.gen.trees[inTarget].follow = o.keepDirlink || o.relative > 0 && o.impliedDirs == 0
	return r.openOthers()
}

// openOthers opens the directories that the options name.
func (r *receiver) openOthers() error {
	s, o := r.s, r.s.o
	abs := r.gen.trees[inTarget].abs
	s.rules.root = abs
	s.rules.open = func(dir, name string) (string, bool, error) {
		text, err := r.gen.trees[inTarget].readFile(join(dir, name))
		if err != nil {
			if notExist(err) || errors.Is(err, fs.ErrPermission) {
				return "", false, nil
			}
			return "", false, err
		}
		return text, true, nil
	}
	if o.tempDir != "" && !o.dryRun {
		t, err := openTree(s.inv, r.below(o.tempDir))
		if err != nil {
			return &exitError{code: exitUsage, text: "The temp-dir does not exist: " + s.show(o.tempDir)}
		}
		r.gen.trees[inTemp] = t
	}
	if path.IsAbs(o.partialDir) && !o.dryRun {
		if _, err := mkpath(s.inv, o.partialDir, false); err != nil {
			return &exitError{code: exitFile, text: "mkdir " + s.quoted(o.partialDir) + " failed: " + reason(err)}
		}
		t, err := openTree(s.inv, o.partialDir)
		if err != nil {
			return &exitError{code: exitFile, text: "opening " + s.quoted(o.partialDir) + " failed: " + reason(err)}
		}
		r.gen.trees[inPartial] = t
	}
	kinds := map[int]string{destCompare: "compare", destCopy: "copy", destLink: "link"}
	for i, d := range o.dest {
		t, err := openTree(s.inv, r.below(d))
		if err != nil {
			s.info("--%s-dest arg does not exist: %s", kinds[o.destKind], s.show(s.inv.Abs(r.below(d))))
			continue
		}
		r.gen.trees[inDest+i] = t
	}
	r.rec = r.gen.again()
	return nil
}

// mkpath makes the destination, with its parents for --mkpath, and says so.
func (r *receiver) mkpath(p string) error {
	o := r.s.o
	n, err := mkpath(r.s.inv, p, o.mkpath)
	if err == nil && o.mkpath && n > 0 && (o.level(infoName) > 0 || o.verbose > 0) {
		r.s.info("created %d director%s for %s", n, pick(n == 1, "y", "ies"), r.s.show(strings.TrimRight(p, "/")))
	}
	return err
}

// mkpath makes the directory p, and its parents when all is true. It returns
// the number of the new directories.
func mkpath(inv *applet.Invocation, p string, all bool) (int, error) {
	fi, err := inv.Stat(p)
	if err == nil {
		if fi.IsDir() {
			return 0, nil
		}
		return 0, syscall.ENOTDIR
	}
	n := 0
	if all {
		dir := path.Dir(strings.TrimRight(p, "/"))
		if dir != "." && dir != "/" && dir != p {
			if n, err = mkpath(inv, dir, true); err != nil {
				return n, err
			}
		}
	}
	fsys, name, err := inv.Resolve(p)
	if err != nil {
		return n, err
	}
	if err := vfs.Mkdir(fsys, name, 0o777&^inv.Umask); err != nil {
		return n, err
	}
	return n + 1, nil
}

// receive reads the lists and the data until the end.
func (r *receiver) receive() {
	s := r.s
	c, l := s.conn, s.lists
	for {
		ndx := c.readNdx()
		switch {
		case ndx == ndxDone:
			if r.turn() {
				r.end()
				return
			}
		case ndx == ndxDelStats:
			r.skipDeleted()
		case ndx == ndxFlistEOF:
			l.mu.Lock()
			l.eof = true
			l.cond.Broadcast()
			l.mu.Unlock()
		case ndx <= ndxFlist:
			n := ndxFlist - ndx
			l.mu.Lock()
			bad := !s.steps || l.eof || int(n) >= len(l.dirs)
			var parent *entry
			if !bad {
				parent = l.dirs[n]
			}
			l.mu.Unlock()
			if bad || parent.listed {
				failf(exitStream, "rejecting the list %d", n)
			}
			parent.listed = true
			r.readList(parent)
		case ndx < 0:
			failf(exitStream, "Invalid file index: %d", ndx)
		default:
			r.take(ndx)
		}
	}
}

// turn takes the end of a turn. It returns true at the end of the last one.
func (r *receiver) turn() bool {
	s := r.s
	l := s.lists
	l.mu.Lock()
	l.phase++
	phase, eof, count := l.phase, l.eof, l.gone+len(l.all)
	left := len(l.all)
	r.skipped(phase)
	l.mu.Unlock()
	if s.version < versionItems && !s.server {
		r.skipTwice(phase)
	}
	if s.steps && left > 0 {
		l.drop()
	}
	if !s.steps {
		count = 1
	}
	if !eof && phase > count {
		failf(exitStream, "the sender ended too early")
	}
	last := eof && phase == count+s.turns()
	if !last || s.version < versionItems {
		l.mu.Lock()
		l.cond.Broadcast()
		l.mu.Unlock()
	}
	return last
}

// skipped ends the jobs that the sender left out. Before version 30, a sender
// that cannot read a file does not answer for it, but the end of a turn comes
// after everything that the generator asked for in it. The caller holds the
// mutex of the lists.
func (r *receiver) skipped(phase int) {
	if !r.s.conn.old {
		return
	}
	var gone []int32
	for ndx, j := range r.jobs {
		if j.turn < phase {
			gone = append(gone, ndx)
		}
	}
	slices.Sort(gone)
	for _, ndx := range gone {
		// A second try has no use.
		j := r.jobs[ndx]
		delete(r.jobs, ndx)
		j.redo = true
		r.results = append(r.results, result{j, false})
	}
}

// skipTwice reads the second end of the turn phase. The openrsync of OpenBSD
// as a server ends each turn twice when the client knows a version above 27. It
// writes both ends at once, and no other program does that, because the
// generator waits for the end of the first turn before it ends the second.
func (r *receiver) skipTwice(phase int) {
	s := r.s
	switch {
	case s.announced != protocolLeast || s.o.protocol == protocolLeast:
	case phase == 1:
		r.twice = s.conn.skipDone()
	case r.twice:
		if n := s.conn.readNdx(); n != ndxDone {
			failf(exitStream, "Invalid packet at end of run (%d)", n)
		}
	}
}

// end reads what follows the last turn.
func (r *receiver) end() {
	s := r.s
	c, l := s.conn, s.lists
	if s.version < versionItems && !s.server && c.ended() {
		// openrsync sends the numbers only with -v.
		return
	}
	if !s.server {
		s.stats.sent = c.readVarlong(3)
		s.stats.received = c.readVarlong(3)
		s.stats.totalSize = c.readVarlong(3)
		if s.version >= versionItems {
			s.stats.listBuild = c.readVarlong(3)
			s.stats.listSend = c.readVarlong(3)
		}
	}
	next := func() {
		l.mu.Lock()
		l.phase++
		l.cond.Broadcast()
		l.mu.Unlock()
	}
	l.mu.Lock()
	l.cond.Broadcast()
	l.mu.Unlock()
	if s.version >= 31 {
		n := c.readNdx()
		for ; n == ndxDelStats; n = c.readNdx() {
			r.skipDeleted()
		}
		if n != ndxDone {
			failf(exitStream, "Invalid packet at end of run (%d)", n)
		}
		next()
	}
}

// skipDeleted reads the numbers of the deleted files that the sender returns.
// The generator has them already.
func (r *receiver) skipDeleted() {
	for range 5 {
		_ = r.s.conn.readVarint()
	}
}

// take reads the item with the index ndx.
func (r *receiver) take(ndx int32) {
	s := r.s
	c, l := s.conn, s.lists
	f, e := l.find(ndx)
	if f == nil {
		failf(exitProtocol, "File-list index %d is not in the lists", ndx)
	}
	item := itemTransfer
	if s.version >= versionItems {
		item = c.readShort()
	}
	if item&itemBasis != 0 {
		// The generator told the reader of this process already.
		_ = c.readByte()
	}
	name := ""
	if item&itemName != 0 {
		name = c.readVstring(maxPath)
	}
	if item&itemXattr != 0 && !s.o.dryRun && s.asksXattrs(item) {
		s.readValues(e)
		if item&itemTransfer == 0 {
			r.lateAttrs(e)
		}
	}
	if item&itemTransfer == 0 {
		s.countItem(e, item)
		s.item(e, item, name, nil, true)
		return
	}
	if !e.isFile() {
		failf(exitProtocol, "received request to transfer non-regular file: %d", ndx)
	}
	s.countItem(e, item)
	if s.o.dryRun {
		s.stats.transferred++
		s.stats.sentSize += e.size
		s.checking.Store(s.lists.place(ndx))
		s.item(e, item, name, nil, false)
		s.item(e, item, name, nil, true)
		return
	}
	l.mu.Lock()
	j := r.jobs[ndx]
	delete(r.jobs, ndx)
	l.mu.Unlock()
	if j == nil {
		failf(exitProtocol, "the sender sent the file %d, which nobody asked for", ndx)
	}
	s.item(e, item, name, nil, false)
	m := &moved{}
	before := c.taken()
	s.checking.Store(l.place(ndx))
	ok := r.data(j, m)
	m.bytes = c.taken() - before
	s.item(e, item, name, m, true)
	r.finished(j, ok)
}

// finished gives the end of a job to the generator.
func (r *receiver) finished(j *job, ok bool) {
	l := r.s.lists
	l.mu.Lock()
	r.results = append(r.results, result{j, ok})
	l.cond.Broadcast()
	l.mu.Unlock()
}

// gone takes the news that the sender cannot send the file ndx.
func (s *session) gone(ndx int32) {
	r := s.recv
	if r == nil {
		return
	}
	l := s.lists
	l.mu.Lock()
	j := r.jobs[ndx]
	delete(r.jobs, ndx)
	l.mu.Unlock()
	if j != nil {
		// A second try has no use.
		j.redo = true
		r.finished(j, false)
	}
}

// lateAttrs gives the file of e the attributes whose values came with the
// item.
func (r *receiver) lateAttrs(e *entry) {
	s := r.s
	pl := place{inTarget, r.pathOf(e)}
	t := r.rec.trees[inTarget]
	have, err := s.getAttrs(t, pl.path)
	if err == nil {
		want, _, changed := s.wanted(e.xattr, have)
		if !changed {
			return
		}
		err = s.setAttrs(t, pl.path, want, have)
	}
	if err != nil && !notExist(err) {
		s.fileError(exitPartial, err, "failed to set the extended attributes of %s", r.rec.quoted(pl))
	}
}

// basisReader reads the blocks of the file that is there.
type basisReader struct {
	f    vfs.File
	buf  []byte
	off  int64
	have int
}

// block returns n bytes at the place off, which stay good until the next
// call.
func (b *basisReader) block(off int64, n int) ([]byte, error) {
	if off >= b.off && off+int64(n) <= b.off+int64(b.have) {
		return b.buf[off-b.off : off-b.off+int64(n)], nil
	}
	if b.buf == nil {
		b.buf = make([]byte, 256<<10)
	}
	r, ok := b.f.(io.ReaderAt)
	if !ok {
		return nil, errors.ErrUnsupported
	}
	m, err := r.ReadAt(b.buf, off)
	b.off, b.have = off, m
	if m < n {
		if err == nil || err == io.EOF {
			err = io.ErrUnexpectedEOF
		}
		return nil, err
	}
	return b.buf[:n], nil
}

// data reads the data of the job j and writes the file. It returns false when
// the file did not arrive well.
func (r *receiver) data(j *job, m *moved) bool {
	s := r.s
	c, e := s.conn, j.e
	h := readSumHead(c)
	if h.count != j.head.count || h.block != j.head.block || h.rest != j.head.rest {
		failf(exitProtocol, "the sender changed the numbers of the blocks of %s", s.quote(e))
	}
	pl := place{inTarget, r.pathOf(e)}
	appending := s.o.appendMode > 0 && !j.redo && h.count > 0

	var basis basisReader
	var err error
	if h.count > 0 && !s.o.inplace {
		if basis.f, err = r.rec.open(j.basis, vfs.O_RDONLY, 0); err != nil {
			s.fileError(exitPartial, err, "failed to open %s", r.rec.quoted(j.basis))
			basis.f = nil
		}
	}
	// The file to write.
	var out vfs.File
	tmp := pl
	old := int64(-1)
	if s.o.inplace {
		if j.st != nil && s.o.backup && !j.redo {
			r.backup(r.rec, pl.path, true)
		}
		out, err = r.rec.open(pl, vfs.O_RDWR|vfs.O_CREATE, 0o600)
		if errors.Is(err, fs.ErrPermission) && j.st != nil {
			// The user owns the file but cannot write to it.
			if d, base, derr := r.rec.at(pl); derr == nil && d.Chmod(base, fileMode(j.st.mode&modeBits|0o600)) == nil {
				out, err = r.rec.open(pl, vfs.O_RDWR, 0)
			}
		}
		if err != nil {
			s.fileError(exitPartial, err, "open %s failed", r.rec.quoted(pl))
		} else {
			basis.f = out
			if fi, err := out.Stat(); err == nil {
				old = fi.Size()
			}
		}
	} else {
		if out, tmp, err = r.rec.create(pl); err != nil {
			s.fileError(exitPartial, err, "mkstemp %s failed", r.rec.quoted(tmp))
		}
	}
	if err != nil {
		out = nil
	}
	defer func() {
		if basis.f != nil && !s.o.inplace {
			_ = basis.f.Close()
		}
	}()
	w := r.rec.newOutFile(out, s.o.sparse && old <= 0)
	defer r.rec.keep(w)
	done := false
	started := false
	if out != nil {
		defer func() {
			if !done {
				// The run ends here. The file goes, or stays for the
				// next run.
				r.interrupted(j, w, tmp, pl, started)
			}
		}()
		if s.o.preallocate && e.size > 0 && old < e.size {
			_ = vfs.Fallocate(out, 0, 0, e.size)
		}
	}
	bad := func(err error) {
		failf(exitFile, "write failed on %s: %s", r.rec.quoted(pl), reason(err))
	}

	sum := s.newSum()
	broken := false
	if appending {
		// The old data stays, and the new data goes after it.
		for off := int64(0); s.o.appendMode > 1 && off < h.size; {
			p, err := basis.block(off, int(min(int64(256<<10), h.size-off)))
			if err != nil {
				broken = true
				break
			}
			_, _ = sum.Write(p)
			off += int64(len(p))
		}
		if out != nil {
			if err := w.skip(h.size); err != nil {
				bad(err)
			}
		}
		s.stats.matched += h.size
	}
	r.tokens.begin()
	pos := w.pos
	for {
		p, n, end := r.tokens.next()
		if end {
			break
		}
		if p != nil {
			if pos += int64(len(p)); pos < 0 {
				failf(exitStream, "the file %s is too large", s.quote(e))
			}
			_, _ = sum.Write(p)
			s.stats.literal += int64(len(p))
			if out != nil {
				started = true
				if err := w.write(p); err != nil {
					bad(err)
				}
			}
			s.prog.at(pos, e.size)
			continue
		}
		if n < 0 || n >= h.count || appending {
			failf(exitProtocol, "Invalid block %d of %s", n, s.quote(e))
		}
		size := int(h.length(n))
		off := int64(n) * int64(h.block)
		var b []byte
		err := error(fs.ErrInvalid)
		if basis.f != nil {
			b, err = basis.block(off, size)
		}
		if err != nil {
			// The checksum finds it, and the file gets another turn.
			b, broken = make([]byte, size), true
		}
		_, _ = sum.Write(b)
		r.tokens.matched(b)
		s.stats.matched += int64(size)
		pos += int64(size)
		if out == nil {
			continue
		}
		if s.o.inplace && off == w.pos {
			err = w.skip(int64(size))
		} else {
			if s.o.inplace {
				// The buffer of the writer can hold data that the
				// reader of the blocks needs in the file.
				b = append([]byte(nil), b...)
			}
			err = w.write(b)
		}
		if err != nil {
			bad(err)
		}
		s.prog.at(pos, e.size)
	}
	if out != nil {
		if err := w.finish(old); err != nil {
			bad(err)
		}
		if s.o.preallocate {
			if t, ok := out.(interface{ Truncate(size int64) error }); ok {
				_ = t.Truncate(w.pos)
			}
		}
		if s.o.fsync {
			if y, ok := out.(interface{ Sync() error }); ok {
				if err := y.Sync(); err != nil {
					bad(err)
				}
			}
		}
		if err := out.Close(); err != nil {
			bad(err)
		}
	}
	done = true
	want := c.readString(s.transferSum.size)
	got := sum.Sum(nil)
	ok := out != nil && !broken && (want == string(got) || s.transferSum.name == "none")
	m.sum = got
	s.stats.transferred++
	s.stats.sentSize += e.size
	s.prog.end(e.size)
	if out == nil {
		j.redo = true
		return false
	}
	return r.settle(j, tmp, pl, ok)
}

// interrupted cleans up after a transfer that did not end. It keeps what came
// with --partial.
func (r *receiver) interrupted(j *job, w *outFile, tmp, pl place, started bool) {
	s := r.s
	err := w.flush()
	_ = w.f.Close()
	if s.o.inplace {
		return
	}
	if s.o.partial && started && err == nil {
		r.keepPartial(j, tmp, pl)
		return
	}
	_ = r.rec.remove(tmp, false)
}

// keepPartial keeps the temporary file tmp for the next run.
func (r *receiver) keepPartial(j *job, tmp, pl place) bool {
	s := r.s
	to := pl
	if s.o.partialDir != "" {
		to = r.partialOf(pl.path)
		if to.where == inTarget {
			if err := r.rec.mkdirs(inTarget, dirOf(to.path), 0o700); err != nil {
				s.fileError(exitPartial, err, "failed to make the directory of %s", r.rec.quoted(to))
				_ = r.rec.remove(tmp, false)
				return false
			}
		}
	}
	r.apply(r.rec, tmp, j.e, j.st, false)
	if err := r.rec.rename(tmp, to); err != nil {
		s.fileError(exitPartial, err, "rename %s -> %s failed", r.rec.quoted(tmp), r.rec.quoted(to))
		_ = r.rec.remove(tmp, false)
		return false
	}
	return true
}

// settle puts the file tmp in its place. ok is false when its checksum is
// wrong.
func (r *receiver) settle(j *job, tmp, pl place, ok bool) bool {
	s := r.s
	e := j.e
	if !ok {
		kept := "discarded"
		switch {
		case s.o.inplace:
			kept = "retained"
		case s.o.partial:
			if r.keepPartial(j, tmp, pl) {
				kept = pick(s.o.partialDir != "", "put into partial-dir", "retained")
			}
		default:
			_ = r.rec.remove(tmp, false)
		}
		if j.redo {
			s.fileError(exitPartial, nil, "ERROR: %s failed verification -- update %s.", s.show(pl.path), kept)
		} else if s.o.level(infoName) > 0 {
			s.info("WARNING: %s failed verification -- update %s (will try again).", s.show(pl.path), kept)
		}
		return false
	}
	r.apply(r.rec, tmp, e, j.st, true)
	usedPartial := s.o.partialDir != "" && j.has && j.basis == r.partialOf(pl.path)
	switch {
	case s.o.inplace:
	case s.o.delay:
		to := r.partialOf(pl.path)
		err := error(nil)
		if to.where == inTarget {
			err = r.rec.mkdirs(inTarget, dirOf(to.path), 0o700)
		}
		if err == nil {
			err = r.rec.rename(tmp, to)
		}
		if err != nil {
			s.fileError(exitPartial, err, "rename %s -> %s failed", r.rec.quoted(tmp), r.rec.quoted(to))
			_ = r.rec.remove(tmp, false)
			return true
		}
		s.lists.mu.Lock()
		r.delayed = append(r.delayed, j)
		s.lists.mu.Unlock()
		return true
	default:
		if j.st != nil && s.o.backup && !r.backup(r.rec, pl.path, false) {
			_ = r.rec.remove(tmp, false)
			return true
		}
		if err := r.rec.rename(tmp, pl); err != nil {
			s.fileError(exitPartial, err, "rename %s -> %s failed", r.rec.quoted(tmp), r.rec.quoted(pl))
			_ = r.rec.remove(tmp, false)
			j.redo = true
			return false
		}
	}
	if usedPartial {
		_ = r.rec.remove(j.basis, false)
		r.dropPartialDir(r.rec, j.basis)
	}
	if s.o.removeSource {
		r.succeed(j.ndx)
	}
	return true
}

// countItem adds an item to the numbers of the run.
func (s *session) countItem(e *entry, item int) {
	if item&itemNew != 0 {
		s.stats.created.add(e)
	}
}

// nowhere is the directory of a dry run that would make its destination.
type nowhere struct{ vfs.TreeDir }

func missingName(name string) error {
	return &fs.PathError{Op: "open", Path: name, Err: fs.ErrNotExist}
}

func (nowhere) Stat() (fs.FileInfo, error)             { return nil, missingName(".") }
func (nowhere) ReadDir() ([]fs.DirEntry, error)        { return nil, missingName(".") }
func (nowhere) Lstat(name string) (fs.FileInfo, error) { return nil, missingName(name) }
func (nowhere) OpenDir(name string) (vfs.Dir, error)   { return nil, missingName(name) }
func (nowhere) ReadLink(name string) (string, error)   { return "", missingName(name) }
func (nowhere) Close() error                           { return nil }
func (nowhere) OpenFile(name string, _ int, _ fs.FileMode) (vfs.File, error) {
	return nil, missingName(name)
}
