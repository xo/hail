package rsync

import (
	"errors"
	"io"
	"io/fs"
	"math"
	"path"
	"slices"
	"strings"
	"syscall"

	"github.com/xo/hail/vfs"
)

// This file reads the trees of the sender and makes the lists of files.

// source is a directory that sources of the command line are in. The path of
// an entry in the transfer is also its path below this directory.
type source struct {
	s *session
	// name is the directory as the user wrote it, or "" for the working
	// directory.
	name string
	tree *tree
	// links holds the links to a directory that the walk follows.
	links map[string]bool
}

// maxTrees is the number of sources whose directories stay open.
const maxTrees = 16

// open returns the tree of the source.
func (src *source) open() (*tree, error) {
	if src.tree != nil {
		return src.tree, nil
	}
	w := src.s.walk
	if len(w.open) >= maxTrees {
		w.open[0].close()
		w.open = slices.Delete(w.open, 0, 1)
	}
	t, err := openTree(src.s.inv, pick(src.name == "", ".", src.name))
	if err != nil {
		return nil, err
	}
	t.links = src.links
	src.tree = t
	w.open = append(w.open, src)
	return t, nil
}

func (src *source) close() {
	src.tree.close()
	src.tree = nil
}

// shown returns the path of e as the user would write it.
func (src *source) shown(e *entry) string { return src.full(e.path()) }

func (src *source) full(p string) string {
	p = inTree(p)
	switch {
	case p == ".":
		return pick(src.name == "", ".", src.name)
	case src.name == "":
		return p
	case strings.HasSuffix(src.name, "/"):
		return src.name + p
	}
	return src.name + "/" + p
}

// xattrs returns the attributes of the file of e and the name to ask for.
func (src *source) xattrs(e *entry) (vfs.Xattrs, string, error) {
	if e.followed && !e.isDir() {
		fsys, name, err := src.s.inv.Resolve(src.shown(e))
		if err != nil {
			return nil, "", err
		}
		x, ok := vfs.XattrsOf(fsys)
		if !ok {
			return nil, "", errors.ErrUnsupported
		}
		return x, name, nil
	}
	t, err := src.open()
	if err != nil {
		return nil, "", err
	}
	return t.xattrsAt(e.path())
}

// openFile opens the file of e for its data.
func (src *source) openFile(e *entry) (vfs.File, error) {
	if e.followed {
		return src.s.inv.Open(src.shown(e))
	}
	t, err := src.open()
	if err != nil {
		return nil, err
	}
	d, base, err := t.at(e.path())
	if err != nil {
		return nil, err
	}
	return d.OpenFile(base, vfs.O_RDONLY, 0)
}

// stat returns the information of the file of e now.
func (src *source) stat(e *entry) (*stat, error) {
	if e.followed {
		fi, err := src.s.inv.Stat(src.shown(e))
		if err != nil {
			return nil, err
		}
		return statOf(fi), nil
	}
	t, err := src.open()
	if err != nil {
		return nil, err
	}
	return t.lstat(e.path())
}

// walker makes the lists of the sender.
type walker struct {
	s       *session
	sources []*source
	open    []*source
	// todo holds the directories whose lists did not go out, the next one
	// last.
	todo []int32
	// implied holds the parents that -R added.
	implied map[string]bool
	// rest holds the sources that are below a directory whose list did not
	// go out, by the path of the directory. Each list holds only what is
	// right in its directory.
	rest map[string][]*pathArg
	// cur is the source that the rules work for.
	cur *source
	// list is the list that is open.
	list []*entry
	// waiting counts the files of the lists that the other side did not
	// finish.
	waiting int
}

func newWalker(s *session) *walker {
	return &walker{s: s, implied: map[string]bool{}, rest: map[string][]*pathArg{}}
}

// close closes the trees.
func (w *walker) close() {
	for _, src := range w.open {
		src.close()
	}
	w.open = nil
}

// source returns the source for the directory name.
func (w *walker) source(name string) *source {
	if n := len(w.sources); n > 0 && w.sources[n-1].name == name {
		return w.sources[n-1]
	}
	src := &source{s: w.s, name: name, links: map[string]bool{}}
	w.sources = append(w.sources, src)
	return src
}

// use makes src the source that the rules work for.
func (w *walker) use(src *source) {
	if w.cur == src {
		return
	}
	w.cur = src
	f := w.s.rules
	f.root, f.entered = w.s.inv.Abs(pick(src.name == "", ".", src.name)), false
	for _, r := range f.rules {
		if r.merge != nil {
			r.merge.levels = nil
		}
	}
	f.open = func(dir, name string) (string, bool, error) {
		t, err := src.open()
		if err == nil {
			var text string
			if text, err = t.readFile(join(dir, name)); err == nil {
				return text, true, nil
			}
		}
		if notExist(err) || errors.Is(err, fs.ErrPermission) {
			return "", false, nil
		}
		return "", false, err
	}
}

// start sends the first list, which holds the sources args.
func (w *walker) start(args []string) {
	s := w.s
	began := s.inv.Now()
	before := s.conn.nwritten.Load()
	s.codec.begin(s.lists.next)
	for _, a := range args {
		w.arg(a)
	}
	if s.o.filesFrom != "" {
		w.fromFile()
	}
	w.send(nil)
	s.stats.listBuild = max(s.inv.Now().Sub(began).Milliseconds(), 1)
	if !s.steps {
		s.lists.eof = true
		if !s.o.numeric {
			if s.o.owner {
				s.users.writeNames(s)
			}
			if s.o.group {
				s.groups.writeNames(s)
			}
		}
		if s.conn.old {
			s.conn.writeInt(s.ioError.Load())
		}
		s.conn.flush()
	}
	s.stats.listSize = s.conn.nwritten.Load() - before
}

// send ends the list that is open.
func (w *walker) send(parent *entry) {
	s := w.s
	s.codec.finish(s.ioError.Load())
	f := &flist{files: w.list, parent: parent, plain: s.version < versionItems}
	w.list = nil
	f.arrange()
	s.countAll(f)
	first := int32(len(s.lists.dirs))
	s.lists.add(f)
	w.waiting += len(f.files)
	if s.steps {
		for i := int32(len(s.lists.dirs)) - 1; i >= first; i-- {
			if d := s.lists.dirs[i]; !d.dup && (!d.bare || len(w.rest[d.path()]) > 0) {
				w.todo = append(w.todo, i)
			}
		}
	}
}

// lookahead is the number of files that the lists hold before the other side
// is done with them.
const lookahead = 1000

// ahead sends more lists while the other side has less than it can work on.
func (w *walker) ahead() {
	s := w.s
	if !s.steps || s.lists.eof {
		return
	}
	for len(w.todo) > 0 && w.waiting < lookahead {
		n := w.todo[len(w.todo)-1]
		w.todo = w.todo[:len(w.todo)-1]
		dir := s.lists.dirs[n]
		if dir.path() == "." {
			// Its files are in the first list.
			continue
		}
		before := s.conn.nwritten.Load()
		s.conn.writeNdx(ndxFlist - n)
		s.codec.begin(s.lists.next)
		if !dir.bare {
			w.dir(dir, false)
		}
		for _, t := range dir.twins {
			w.dir(t, false)
		}
		p := dir.path()
		rest := w.rest[p]
		delete(w.rest, p)
		for _, a := range rest {
			w.step(a)
		}
		w.send(dir)
		dir.twins = nil
		s.stats.listSize += s.conn.nwritten.Load() - before
	}
	if len(w.todo) == 0 {
		s.lists.eof = true
		s.conn.writeNdx(ndxFlistEOF)
	}
}

// arg adds a source of the command line.
func (w *walker) arg(a string) {
	s := w.s
	if a == "" {
		a = "."
	}
	if s.o.relative > 0 {
		w.relative(a)
		return
	}
	dir, base := splitArg(a)
	if base == "." {
		w.top(w.source(dir), ".", a, true)
		return
	}
	w.top(w.source(dir), base, a, false)
}

// splitArg takes a source apart: the directory to work in, and the name in
// it. The name is "." when the user wants what is in the directory.
func splitArg(a string) (dir, base string) {
	trimmed := strings.TrimRight(a, "/")
	if trimmed == "" {
		return "/", "."
	}
	dir, base = split(trimmed)
	if dir == "" && strings.HasPrefix(trimmed, "/") {
		dir = "/"
	}
	switch {
	case base == ".." || len(trimmed) < len(a):
		return trimmed, "."
	case base == ".":
		return pick(dir == "", ".", dir), "."
	}
	return dir, base
}

// top adds the source p of the tree of src.
func (w *walker) top(src *source, p, arg string, content bool) {
	s := w.s
	w.use(src)
	st, followed, link, err := w.stat(src, p, true)
	if err != nil {
		w.noArg(src, p, arg, err)
		return
	}
	if st.isDir() && s.o.recursive == 0 && s.o.dirs == 0 {
		s.info("skipping directory %s", s.show(pick(p == ".", ".", path.Base(p))))
		return
	}
	if p != "." {
		if err := s.rules.enter(dirOf(p)); err != nil {
			fail(asRuleError(err))
		}
		if s.rules.excluded(p, st.isDir()) {
			return
		}
	}
	e := w.make(src, p, st, followed, link)
	if e == nil {
		return
	}
	if e.isDir() {
		e.bare = s.o.recursive == 0 && !content
		e.root = !e.bare
	}
	w.add(e, st)
	if e.isDir() && !e.bare && (p == "." || !s.steps) {
		w.descend(e, st.dev)
	} else if e.isDir() && !e.bare {
		e.dev = st.dev
	}
}

// asRuleError returns the error of a rule in a file as the end of the run.
func asRuleError(err error) error {
	if _, ok := errors.AsType[*exitError](err); ok {
		return err
	}
	return &exitError{code: exitFile, text: "reading filter rules: " + reason(err), err: err}
}

func dirOf(p string) string {
	dir, _ := split(p)
	return dir
}

// noArg reports that the source arg is not there.
func (w *walker) noArg(src *source, p, arg string, err error) {
	s := w.s
	if notExist(err) {
		switch {
		case s.o.delMissing:
			if p != "." {
				e := newEntry(p)
				e.src = src
				w.add(e, &stat{nlink: 1})
			}
			return
		case s.o.ignoreMissing:
			return
		}
	}
	if err, ok := errors.AsType[*linkError](err); ok {
		s.addIOError(ioGeneral)
		s.rep.problem(err.Error())
		s.setStatus(exitPartial)
		return
	}
	s.addIOError(ioGeneral)
	s.fileError(exitPartial, err, "%s %s failed", pick(p == ".", "change_dir", "link_stat"), s.quoted(s.inv.Abs(src.full(p))))
}

// newEntry returns an entry without a type.
func newEntry(p string) *entry {
	e := &entry{group: -1, acl: -1, defaultACL: -1, xattr: -1}
	e.dir, e.name = splitEntry(p)
	return e
}

// linkError says that a link names nothing.
type linkError struct{ text string }

func (e *linkError) Error() string { return e.text }

// stat returns the information of the path p of src. followed is true when p
// is a link that stands for its target, and link is the text of a link.
func (w *walker) stat(src *source, p string, top bool) (st *stat, followed bool, link string, err error) {
	s := w.s
	t, err := src.open()
	if err != nil {
		return nil, false, "", err
	}
	if st, err = t.lstat(p); err != nil {
		return nil, false, "", err
	}
	if st.kind() != typeLink {
		return st, false, "", nil
	}
	d, base, err := t.at(p)
	if err == nil {
		link, err = d.ReadLink(base)
	}
	if err != nil {
		return nil, false, "", err
	}
	if s.o.munge {
		link = strings.TrimPrefix(link, mungePrefix)
	}
	switch {
	case s.o.copyLinks:
	case s.o.copyUnsafe && unsafeLink(link, p):
		if s.o.level(infoSymsafe) > 0 {
			s.info("copying unsafe symlink \"%s\" -> \"%s\"", s.show(p), s.show(link))
		}
	case s.o.copyDirlinks:
		fi, err := s.inv.Stat(src.full(p))
		if err != nil || !fi.IsDir() {
			return st, false, link, nil
		}
	default:
		return st, false, link, nil
	}
	fi, err := s.inv.Stat(src.full(p))
	if err != nil {
		if notExist(err) {
			if top {
				return nil, false, "", err
			}
			err = &linkError{"symlink has no referent: " + s.quoted(s.inv.Abs(src.full(p)))}
		}
		return nil, false, "", err
	}
	if fi.IsDir() {
		src.links[inTree(p)] = true
	}
	return statOf(fi), true, "", nil
}

// mungePrefix is what --munge-links puts before a link.
const mungePrefix = "/rsyncd-munged/"

// unsafeLink reports whether the link text of the file p of the transfer can
// lead out of the transfer.
func unsafeLink(text, p string) bool {
	if text == "" || text[0] == '/' || vfs.IsAbs(text) {
		return true
	}
	depth := strings.Count(inTree(p), "/")
	leading := true
	for elem := range strings.SplitSeq(text, "/") {
		switch elem {
		case "", ".":
		case "..":
			if !leading {
				return true
			}
			if depth--; depth < 0 {
				return true
			}
		default:
			leading = false
		}
	}
	return false
}

// maxHops is the number of links to directories in one path.
const maxHops = 40

// make returns the entry of the file p of src, or nil after an error.
func (w *walker) make(src *source, p string, st *stat, followed bool, link string) *entry {
	s := w.s
	if len(p) >= maxPath-1 {
		s.addIOError(ioGeneral)
		s.fileError(exitPartial, nil, "skipping overly long name: %s", s.show(p))
		return nil
	}
	e := newEntry(p)
	if n := len(w.list); n > 0 && w.list[n-1].dir == e.dir {
		e.dir = w.list[n-1].dir
	}
	e.src, e.followed, e.link = src, followed, link
	e.mode, e.size, e.mtime, e.atime = st.mode, st.size, st.mtime, st.atime
	e.uid, e.gid = st.uid, st.gid
	if e.isLink() && len(link) > maxLink-1 {
		s.addIOError(ioGeneral)
		s.fileError(exitPartial, nil, "skipping %s: its text is too long", s.quoted(p))
		return nil
	}
	if e.isDevice() || e.isSpecial() {
		e.size = 0
		if e.isDevice() {
			e.major, e.minor = splitDevice(st.rdev)
			if s.version < versionFlags && s.sendsDevice(e) && st.rdev > math.MaxUint32 {
				s.addIOError(ioGeneral)
				s.fileError(exitPartial, nil, "skipping %s: protocol %d has no place for the number of the device", s.quoted(p), s.version)
				return nil
			}
		}
	}
	if !s.server {
		s.o.changeMode(e)
	}
	if !s.steps && !s.o.numeric {
		if s.o.owner {
			s.users.use(e.uid)
		}
		if s.o.group {
			s.groups.use(e.gid)
		}
	}
	if s.o.checksum && e.isFile() {
		sum, err := s.hashFile(func() (vfs.File, error) { return src.openFile(e) })
		if err != nil {
			// The other side sees a sum that fits no file.
			sum = make([]byte, s.fileSum.size)
		}
		e.sum = string(sum)
	}
	if s.o.acls && !e.isLink() {
		if err := w.acls(e, st); err != nil {
			s.addIOError(ioGeneral)
			s.fileError(exitPartial, err, "failed to read the access control list of %s", s.quote(e))
			return nil
		}
	}
	if s.o.xattrs {
		if err := w.attrs(e); err != nil {
			s.addIOError(ioGeneral)
			s.fileError(exitPartial, err, "failed to read the extended attributes of %s", s.quote(e))
			return nil
		}
	}
	return e
}

// changeMode applies --chmod to e.
func (o *options) changeMode(e *entry) {
	if e.isLink() || e.kind() == 0 {
		return
	}
	for i, m := range o.chmod {
		if k := o.chmodDirs[i]; k == 'D' && !e.isDir() || k == 'F' && e.isDir() {
			continue
		}
		e.mode = e.mode&typeMask | m.Apply(e.mode&modeBits, e.isDir(), 0)&modeBits
	}
}

// hashFile returns the checksum of a whole file.
func (s *session) hashFile(open func() (vfs.File, error)) ([]byte, error) {
	f, err := open()
	if err != nil {
		return nil, err
	}
	defer f.Close()
	h := s.fileSum.make()
	if _, err := io.CopyBuffer(struct{ io.Writer }{h}, struct{ io.Reader }{f}, s.space()); err != nil {
		return nil, err
	}
	return h.Sum(nil), nil
}

// space returns a buffer for the goroutine of the generator or the sender.
func (s *session) space() []byte {
	if s.buf == nil {
		s.buf = make([]byte, 256<<10)
	}
	return s.buf
}

// acls reads the access control lists of e.
func (w *walker) acls(e *entry, st *stat) error {
	x, base, err := e.src.xattrs(e)
	if err != nil && !noAttr(err) {
		return err
	}
	a, err := readACLOf(x, base, aclAccess, st.mode)
	if err != nil {
		return err
	}
	e.acl = w.s.extras.keepACL(0, a)
	if e.isDir() {
		if a, err = readACLOf(x, base, aclDefault, st.mode); err != nil {
			return err
		}
		e.defaultACL = w.s.extras.keepACL(1, a)
	}
	return nil
}

// attrs reads the extended attributes of e.
func (w *walker) attrs(e *entry) error {
	x, base, err := e.src.xattrs(e)
	if err != nil && !noAttr(err) {
		return err
	}
	list, err := w.s.attrsOf(x, base)
	if err != nil {
		return err
	}
	for i := range list {
		list[i] = list[i].brief()
	}
	e.xattr = w.s.extras.keepAttrs(list)
	return nil
}

// add puts e into the list that is open.
func (w *walker) add(e *entry, st *stat) {
	s := w.s
	s.codec.write(e, [2]uint64{st.dev, st.ino}, st.nlink)
	w.list = append(w.list, e)
}

// descend adds what is in the directory e, and below it when the whole tree
// is in one list.
func (w *walker) descend(e *entry, dev uint64) {
	e.dev = dev
	w.dir(e, true)
}

// dir adds the files of the directory e. deep is true to go on below it, for
// a transfer without steps.
func (w *walker) dir(e *entry, deep bool) {
	s := w.s
	w.use(e.src)
	p := e.path()
	at := pick(p == ".", "", p)
	if err := s.rules.enter(at); err != nil {
		fail(asRuleError(err))
	}
	t, err := e.src.open()
	var names []fs.DirEntry
	if err == nil {
		var d vfs.TreeDir
		if d, err = t.dir(at); err == nil {
			names, err = d.ReadDir()
		}
	}
	if err != nil {
		if notExist(err) {
			s.addIOError(ioVanished)
			s.fileError(exitVanished, nil, "directory has vanished: %s", s.quoted(e.src.shown(e)))
			return
		}
		s.addIOError(ioGeneral)
		s.fileError(exitPartial, err, "opendir %s failed", s.quoted(s.inv.Abs(e.src.shown(e))))
		return
	}
	var below []*entry
	for _, de := range names {
		name := de.Name()
		if len(s.rules.rules) > 0 && de.Type()&fs.ModeSymlink == 0 && s.rules.excluded(join(at, name), de.IsDir()) {
			continue
		}
		c := w.child(e, join(at, name), len(s.rules.rules) > 0 && de.Type()&fs.ModeSymlink != 0)
		if c == nil {
			continue
		}
		if deep && c.isDir() && !c.bare {
			below = append(below, c)
		}
	}
	names = nil
	if s.steps {
		return
	}
	for _, c := range below {
		w.dir(c, true)
	}
}

// child adds the file p of the directory e. filter is true when the rules did
// not see the file yet.
func (w *walker) child(e *entry, p string, filter bool) *entry {
	s := w.s
	st, followed, link, err := w.stat(e.src, p, false)
	if err != nil {
		w.lost(e.src, p, err)
		return nil
	}
	if filter && s.rules.excluded(p, st.isDir()) {
		return nil
	}
	hops := e.hops
	if followed && st.isDir() {
		if hops++; hops > maxHops {
			s.addIOError(ioGeneral)
			s.fileError(exitPartial, nil, "too many symbolic links: %s", s.quoted(e.src.full(p)))
			return nil
		}
	}
	mount := s.o.oneFS > 0 && st.dev != e.dev && st.isDir()
	if mount && s.o.oneFS > 1 {
		if s.o.level(infoMount) > 0 {
			s.info("[%s] skipping mount-point dir %s", strings.ToLower(s.role()), s.show(p))
		}
		return nil
	}
	c := w.make(e.src, p, st, followed, link)
	if c == nil {
		return nil
	}
	c.hops, c.dev = hops, st.dev
	c.bare = c.isDir() && (s.o.recursive == 0 || mount)
	w.add(c, st)
	return c
}

// lost reports that a file of a directory is gone or cannot be read.
func (w *walker) lost(src *source, p string, err error) {
	s := w.s
	if le, ok := errors.AsType[*linkError](err); ok {
		s.addIOError(ioGeneral)
		s.rep.problem(le.text)
		s.setStatus(exitPartial)
		return
	}
	if notExist(err) {
		s.addIOError(ioVanished)
		s.fileError(exitVanished, nil, "file has vanished: %s", s.quoted(s.inv.Abs(src.full(p))))
		return
	}
	s.addIOError(ioGeneral)
	s.fileError(exitPartial, err, "readlink_stat(%s) failed", s.quoted(s.inv.Abs(src.full(p))))
}

// relative adds the source a with its whole path.
func (w *walker) relative(a string) {
	s := w.s
	dir, p := "", a
	if before, after, ok := cutDot(a); ok {
		dir, p = before, after
	} else if strings.HasPrefix(a, "/") {
		dir = "/"
	}
	content := strings.HasSuffix(p, "/") || p == "" || strings.HasSuffix(p, "/.") || p == "."
	var elems []string
	for elem := range strings.SplitSeq(p, "/") {
		switch elem {
		case "", ".":
		case "..":
			s.addIOError(ioGeneral)
			s.fileError(exitPartial, nil, "found \"..\" dir in relative path: %s", s.quoted(a))
			return
		default:
			elems = append(elems, elem)
		}
	}
	src := w.source(dir)
	if len(elems) == 0 {
		w.top(src, ".", a, true)
		return
	}
	w.use(src)
	if strings.HasPrefix(a, "./") && !w.parent(src, ".", a) {
		return
	}
	if dir == "/" && strings.HasPrefix(p, "/") {
		elems[0] = "/" + elems[0]
	}
	w.step(&pathArg{src: src, elems: elems, arg: a, content: content})
}

// pathArg is a source with the directories that lead to it.
type pathArg struct {
	src *source
	// elems holds the path, and done is the number of directories that are
	// in the lists.
	elems   []string
	done    int
	arg     string
	content bool
}

// step adds the next directory of a, or its file at the end.
func (w *walker) step(a *pathArg) {
	w.use(a.src)
	for a.done < len(a.elems)-1 {
		a.done++
		p := strings.Join(a.elems[:a.done], "/")
		if !w.parent(a.src, p, a.arg) {
			return
		}
		if w.s.steps {
			w.rest[p] = append(w.rest[p], a)
			return
		}
	}
	w.top(a.src, strings.Join(a.elems, "/"), a.arg, a.content)
}

// cutDot splits a at its last "/./".
func cutDot(a string) (before, after string, ok bool) {
	if rest, ok := strings.CutPrefix(a, "./"); ok && !strings.Contains(rest, "/./") {
		return "", strings.TrimLeft(rest, "/"), true
	}
	i := strings.LastIndex(a, "/./")
	if i < 0 {
		return "", "", false
	}
	return pick(i == 0, "/", a[:i]), strings.TrimLeft(a[i+3:], "/"), true
}

// parent adds the directory p that leads to the source arg.
func (w *walker) parent(src *source, p, arg string) bool {
	s := w.s
	key := src.name + "\x00" + p
	if w.implied[key] {
		return true
	}
	t, err := src.open()
	var st *stat
	if err == nil {
		st, err = t.lstat(p)
	}
	if err == nil && st.kind() == typeLink {
		var fi fs.FileInfo
		if fi, err = s.inv.Stat(src.full(p)); err == nil {
			st = statOf(fi)
			src.links[inTree(p)] = true
		}
	}
	if err == nil && !st.isDir() {
		err = &fs.PathError{Op: "stat", Path: p, Err: syscall.ENOTDIR}
	}
	if err != nil {
		w.noArg(src, p, arg, err)
		return false
	}
	w.implied[key] = true
	if err := s.rules.enter(dirOf(p)); err != nil {
		fail(asRuleError(err))
	}
	if s.rules.excluded(p, true) {
		return false
	}
	e := w.make(src, p, st, false, "")
	if e == nil {
		return false
	}
	e.bare, e.root = true, true
	w.add(e, st)
	return true
}

// fromFile adds the sources of --files-from.
func (w *walker) fromFile() {
	s := w.s
	base := ""
	if len(s.args) > 0 {
		base = s.args[0]
	}
	each := func(name string) {
		name = strings.TrimLeft(name, "/")
		if name == "" {
			return
		}
		// No name of the file leads above the directory.
		for elem := range strings.SplitSeq(name, "/") {
			if elem == ".." {
				s.addIOError(ioGeneral)
				s.fileError(exitPartial, nil, "found \"..\" dir in relative path: %s", s.quoted(name))
				return
			}
		}
		if s.o.relative > 0 {
			w.relative(strings.TrimRight(base, "/") + pick(base == "/", "", "/") + "./" + name)
			return
		}
		w.arg(join(strings.TrimRight(base, "/"), name))
	}
	if s.names != nil {
		s.names(each)
	}
}

// readACLOf reads one access control list.
func readACLOf(x vfs.Xattrs, base, name string, m uint32) (acl, error) {
	if x == nil {
		return pickACL(name, m), nil
	}
	b, err := x.Getxattr(base, name, false)
	switch {
	case err == nil && len(b) > 0:
		a, ok := decodeACL(b)
		if !ok {
			return a, errors.New("wrong access control list")
		}
		return a, nil
	case err != nil && !noAttr(err):
		return emptyACL(), err
	}
	return pickACL(name, m), nil
}

// pickACL returns the list of a file that has no list of its own.
func pickACL(name string, m uint32) acl {
	if name == aclDefault {
		return emptyACL()
	}
	return modeACL(m)
}

// hashOf returns the checksum of a file of the receiver.
func (s *session) hashOf(t *tree, p string) ([]byte, error) {
	return s.hashFile(func() (vfs.File, error) {
		d, base, err := t.at(p)
		if err != nil {
			return nil, err
		}
		return d.OpenFile(base, vfs.O_RDONLY, 0)
	})
}

// quoted returns name between quotation marks for a message.
func (s *session) quoted(name string) string { return `"` + s.show(name) + `"` }

// quote returns the path of e for a message.
func (s *session) quote(e *entry) string {
	if e.src != nil {
		return s.quoted(s.inv.Abs(e.src.shown(e)))
	}
	return s.quoted(e.path())
}
