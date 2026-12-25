package ls

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"errors"
	"io/fs"
	"path"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/blocks"
	"github.com/xo/hail/applets/internal/vercmp"
	"github.com/xo/hail/pattern"
	"github.com/xo/hail/vfs"
)

// lister lists files.
type lister struct {
	inv *applet.Invocation
	o   *options
	tty bool
	q   quoter
	// align moves the names without quotes one column right, when other
	// names of a listing have quotes.
	align  bool
	colors *colors
	// blocks is the unit of -s and of the totals, and sizes the unit of
	// the sizes of -l.
	blocks, sizes blocks.Size
	times         timeFormat
	loc           *time.Location
	now           time.Time

	out    *bufio.Writer
	pos    int
	err    error
	status int
	// printed is true after the first header of a directory, so that
	// the next one starts with an empty line.
	printed bool
	// dired holds the offsets of the names, and subdired the offsets of
	// the names of the directories, for -D.
	dired, subdired []int
	users, groups   map[int]string
	host            string
	// active holds the directories that -R is inside.
	active map[[2]uint64]bool
}

// entry is one file to list.
type entry struct {
	// name is the name to show, and path the path that reaches the file.
	name, path string
	// info is the information of the file, or nil when it is not known.
	info fs.FileInfo
	st   *vfs.FileStat
	// typ holds the kind of the file, known without info.
	typ fs.FileMode
	// failed is true when ls needed info and could not get it.
	failed bool
	// target is the text of a symbolic link, for -l, and targetInfo the
	// information of the file that it names, or nil when it is missing.
	target     string
	targetInfo fs.FileInfo
	hasTarget  bool
}

// mode returns the mode of e, or its kind when its mode is not known.
func (e *entry) mode() fs.FileMode {
	if e.info != nil {
		return e.info.Mode()
	}
	return e.typ
}

// isDir reports whether e is a directory.
func (e *entry) isDir() bool {
	return e.mode().IsDir()
}

// nlink returns the number of links of e.
func (e *entry) nlink() uint64 {
	if e.st != nil {
		return e.st.Nlink
	}
	return 1
}

// write writes s, and counts its bytes for -D.
func (l *lister) write(s string) {
	if l.err != nil {
		return
	}
	n, err := l.out.WriteString(s)
	l.pos += n
	l.err = err
}

// eol returns the end of a line: a newline, or NUL for --zero.
func (l *lister) eol() string {
	if l.o.zero {
		return "\x00"
	}
	return "\n"
}

// fail notes a problem of the status status.
func (l *lister) fail(status int) {
	l.status = max(l.status, status)
}

// run lists the operands.
func (l *lister) run(ctx context.Context, operands []string) applet.Result {
	inv, o := l.inv, l.o
	l.out = bufio.NewWriterSize(inv.Stdout, 64*1024)
	l.now = inv.Now()
	l.loc = inv.Zone()
	l.users, l.groups = map[int]string{}, map[int]string{}
	if o.recursive {
		l.active = map[[2]uint64]bool{}
	}
	header := len(operands) > 1 || o.recursive
	if len(operands) == 0 {
		operands = []string{"."}
	}
	var files, dirs []*entry
	for _, p := range operands {
		if ctx.Err() != nil {
			break
		}
		e, ok := l.operand(p)
		switch {
		case !ok:
		case e.isDir() && !o.immediate:
			dirs = append(dirs, e)
		default:
			files = append(files, e)
		}
	}
	if len(files) > 0 {
		l.sortEntries(files, true)
		l.show(files, false, dirs)
		if len(dirs) > 0 {
			l.write("\n")
		}
	}
	l.sortEntries(dirs, true)
	for _, d := range dirs {
		if ctx.Err() != nil {
			break
		}
		l.listDir(ctx, d.path, d.info, header, true)
	}
	if o.dired {
		l.writeDired()
	}
	if l.colors != nil {
		var b strings.Builder
		l.colors.finish(&b)
		l.write(b.String())
	}
	if l.err == nil {
		l.err = l.out.Flush()
	}
	if l.err != nil {
		return inv.WriteError(l.err)
	}
	if ctx.Err() != nil {
		return applet.Canceled(ctx)
	}
	return applet.Exit(l.status)
}

// operand returns the entry of the operand p. It writes the error of an
// operand that ls cannot reach, and returns false.
func (l *lister) operand(p string) (*entry, bool) {
	inv, o := l.inv, l.o
	follow := o.deref == derefAlways || o.deref == derefArgs || strings.HasSuffix(p, "/")
	var info fs.FileInfo
	var err error
	if follow {
		info, err = inv.Stat(p)
	} else {
		info, err = inv.Lstat(p)
		if err == nil && info.Mode()&fs.ModeSymlink != 0 && o.deref == derefDirArgs {
			if si, serr := inv.Stat(p); serr == nil && si.IsDir() {
				info = si
			}
		}
	}
	if err != nil {
		inv.Errorf("cannot access %s: %s", inv.QuoteAlways(p), applet.ErrorText(err))
		l.fail(statusSerious)
		return nil, false
	}
	e := &entry{name: p, path: p}
	l.setInfo(e, info)
	if !(info.IsDir() && !o.immediate) {
		l.details(e)
	}
	return e, true
}

// setInfo sets the information of e.
func (l *lister) setInfo(e *entry, info fs.FileInfo) {
	e.info = info
	e.typ = info.Mode().Type()
	e.st, _ = vfs.StatOf(info)
}

// needStat reports whether ls needs the information of each entry, and
// not only its kind.
func (l *lister) needStat() bool {
	o := l.o
	return o.format == formatLong || o.size || o.inode || o.context ||
		o.sort == sortSize || o.sort == sortTime ||
		l.colors != nil || o.dirFirst || o.deref == derefAlways && o.indicator != indNone
}

// needStatEntry reports whether ls needs the information of the entry e
// of a directory. all is the answer of needStat. -F alone needs it only
// for a regular file, to find whether it can run: readdir gives the kind
// of the others.
func (l *lister) needStatEntry(e *entry, all bool) bool {
	switch {
	case all:
		return true
	case l.o.indicator == indClassify && e.typ.Type() == 0:
		return true
	}
	// With -L, the kind of a link is the kind of its target.
	return l.o.deref == derefAlways && l.o.recursive && e.typ&fs.ModeSymlink != 0
}

// details reads what the output needs of a symbolic link: its text and the
// file that it names.
func (l *lister) details(e *entry) {
	o := l.o
	if e.info == nil || e.info.Mode()&fs.ModeSymlink == 0 {
		return
	}
	long := o.format == formatLong
	if !long && l.colors == nil && !o.dirFirst {
		return
	}
	if long {
		if fsys, name, err := l.inv.Resolve(e.path); err == nil {
			if t, err := fs.ReadLink(fsys, name); err == nil {
				e.target, e.hasTarget = t, true
			}
		}
	}
	if ti, err := l.inv.Stat(e.path); err == nil {
		e.targetInfo = ti
	}
}

// join returns the path of the entry name of the directory dir.
func join(dir, name string) string {
	if strings.HasSuffix(dir, "/") {
		return dir + name
	}
	return dir + "/" + name
}

// attach returns the path of the entry name of the directory dir, as the
// messages name it: the name alone in the directory ".".
func attach(dir, name string) string {
	if dir == "." {
		return name
	}
	return join(dir, name)
}

// hidden reports whether ls hides the entry name of a directory.
func (l *lister) hidden(name string) bool {
	o := l.o
	if strings.HasPrefix(name, ".") {
		switch {
		case o.all:
		case o.almostAll:
			if name == "." || name == ".." {
				return true
			}
		default:
			return true
		}
	}
	if o.ignoreBackups && strings.HasSuffix(name, "~") {
		return true
	}
	if len(o.ignore) == 0 && len(o.hide) == 0 {
		return false
	}
	mode := pattern.Period
	if l.inv.UTF8() {
		mode |= pattern.UTF8
	}
	for _, p := range o.ignore {
		if pattern.Match(p, name, mode) {
			return true
		}
	}
	if !o.all && !o.almostAll {
		for _, p := range o.hide {
			if pattern.Match(p, name, mode) {
				return true
			}
		}
	}
	return false
}

// readEntries returns the entries of the directory p, in the order of the
// file system.
func (l *lister) readEntries(p string) ([]fs.DirEntry, error) {
	fsys, name, err := l.inv.Resolve(p)
	if err != nil {
		return nil, err
	}
	d, err := vfs.OpenDir(fsys, name)
	if err == nil {
		defer d.Close()
		entries, err := d.ReadDir()
		if err != nil {
			return nil, &fs.PathError{Op: "readdir", Path: p, Err: unwrap(err)}
		}
		return entries, nil
	}
	if !errors.Is(err, syscall.ELOOP) && !errors.Is(err, errors.ErrUnsupported) {
		return nil, &fs.PathError{Op: "open", Path: p, Err: unwrap(err)}
	}
	// The directory is a symbolic link, or the file system cannot open
	// a directory: read it through the link.
	f, err := fsys.Open(name)
	if err != nil {
		return nil, &fs.PathError{Op: "open", Path: p, Err: unwrap(err)}
	}
	defer f.Close()
	rd, ok := f.(fs.ReadDirFile)
	if !ok {
		return nil, &fs.PathError{Op: "readdir", Path: p, Err: syscall.ENOTDIR}
	}
	entries, err := rd.ReadDir(-1)
	if err != nil {
		return nil, &fs.PathError{Op: "readdir", Path: p, Err: unwrap(err)}
	}
	return entries, nil
}

// unwrap returns the error inside a *fs.PathError.
func unwrap(err error) error {
	var pe *fs.PathError
	if errors.As(err, &pe) {
		return pe.Err
	}
	return err
}

// listDir lists the directory p. info is its information, for -R to find
// a loop, or nil. header asks for the line with its name.
func (l *lister) listDir(ctx context.Context, p string, info fs.FileInfo, header, top bool) {
	inv, o := l.inv, l.o
	if key, _, ok := vfs.FileID(info); l.active != nil && ok {
		if l.active[key] {
			inv.Errorf("%s: not listing already-listed directory", inv.QuoteFile(p))
			l.fail(statusSerious)
			return
		}
		l.active[key] = true
		defer delete(l.active, key)
	}
	des, err := l.readEntries(p)
	if err != nil {
		inv.Errorf("cannot open directory %s: %s", inv.QuoteAlways(p), applet.ErrorText(err))
		if top {
			l.fail(statusSerious)
		} else {
			l.fail(statusMinor)
		}
		return
	}
	if header {
		if l.printed {
			l.write("\n")
		}
		l.printed = true
		l.writeHeader(p)
	}
	var entries []*entry
	if o.all {
		for _, n := range []string{".", ".."} {
			entries = append(entries, &entry{name: n, path: attach(p, n), typ: fs.ModeDir})
		}
	}
	for _, de := range des {
		if !l.hidden(de.Name()) {
			entries = append(entries, &entry{name: de.Name(), path: attach(p, de.Name()), typ: de.Type()})
		}
	}
	needStat := l.needStat()
	for _, e := range entries {
		if ctx.Err() != nil {
			return
		}
		if l.needStatEntry(e, needStat) {
			l.statEntry(e)
		}
	}
	l.sortEntries(entries, false)
	l.show(entries, true, nil)
	if !o.recursive {
		return
	}
	for _, e := range entries {
		if ctx.Err() != nil {
			return
		}
		if e.name == "." || e.name == ".." || !e.isDir() {
			continue
		}
		sub := e.info
		if sub == nil {
			sub, _ = l.statDir(e.path)
		}
		l.listDir(ctx, join(p, e.name), sub, true, false)
	}
}

// statDir returns the information of the directory p, after links.
func (l *lister) statDir(p string) (fs.FileInfo, error) {
	return l.inv.Stat(p)
}

// statEntry reads the information of the entry e of a directory. It
// writes the error of an entry that it cannot read.
func (l *lister) statEntry(e *entry) {
	var info fs.FileInfo
	var err error
	if l.o.deref == derefAlways {
		info, err = l.inv.Stat(e.path)
	} else {
		info, err = l.inv.Lstat(e.path)
	}
	if err != nil {
		l.inv.Errorf("cannot access %s: %s", l.inv.QuoteAlways(e.path), applet.ErrorText(err))
		l.fail(statusMinor)
		e.failed = true
		return
	}
	l.setInfo(e, info)
	l.details(e)
}

// writeHeader writes the line that names the directory p.
func (l *lister) writeHeader(p string) {
	t, _ := l.q.Quote(p)
	if l.o.dired {
		l.write("  ")
		l.subdired = append(l.subdired, l.pos)
		l.write(t)
		l.subdired = append(l.subdired, l.pos)
		l.write(":\n")
		return
	}
	l.write(t + ":\n")
}

// sortEntries sorts the entries es as the flags ask. args is true for the
// operands, which keep their order for -U.
func (l *lister) sortEntries(es []*entry, args bool) {
	o := l.o
	if o.sort == sortNone {
		return
	}
	byName := func(a, b *entry) int { return strings.Compare(a.name, b.name) }
	var f func(a, b *entry) int
	switch o.sort {
	case sortName:
		f = byName
	case sortSize:
		f = func(a, b *entry) int {
			return cmp.Or(cmp.Compare(b.size(), a.size()), byName(a, b))
		}
	case sortTime:
		f = func(a, b *entry) int {
			return cmp.Or(l.when(b).Compare(l.when(a)), byName(a, b))
		}
	case sortVersion:
		f = func(a, b *entry) int {
			return cmp.Or(vercmp.Compare([]byte(a.name), []byte(b.name)), byName(a, b))
		}
	case sortExt:
		f = func(a, b *entry) int {
			return cmp.Or(strings.Compare(ext(a.name), ext(b.name)), byName(a, b))
		}
	case sortWidth:
		f = func(a, b *entry) int {
			_, wa := l.q.Quote(a.name)
			_, wb := l.q.Quote(b.name)
			return cmp.Or(cmp.Compare(wa, wb), byName(a, b))
		}
	}
	g := f
	if o.reverse {
		g = func(a, b *entry) int { return f(b, a) }
	}
	if o.dirFirst {
		h := g
		g = func(a, b *entry) int {
			da, db := l.dirLike(a), l.dirLike(b)
			switch {
			case da && !db:
				return -1
			case db && !da:
				return 1
			}
			return h(a, b)
		}
	}
	slices.SortStableFunc(es, g)
}

// dirLike reports whether e is a directory, or a link to one, for
// --group-directories-first.
func (l *lister) dirLike(e *entry) bool {
	if e.isDir() {
		return true
	}
	return e.mode()&fs.ModeSymlink != 0 && e.targetInfo != nil && e.targetInfo.IsDir()
}

// ext returns the extension of the name name for -X: from its last ".".
func ext(name string) string {
	if i := strings.LastIndexByte(name, '.'); i >= 0 {
		return name[i:]
	}
	return ""
}

// size returns the size of e in bytes, or 0 when it is not known.
func (e *entry) size() int64 {
	if e.info == nil {
		return 0
	}
	return e.info.Size()
}

// when returns the time of e that the flags choose, and whether it is
// known.
func (l *lister) whenOK(e *entry) (time.Time, bool) {
	if e.st == nil {
		if e.info != nil && l.o.time == timeMod {
			return e.info.ModTime(), true
		}
		return time.Time{}, false
	}
	switch l.o.time {
	case timeAccess:
		return e.st.Atime, true
	case timeChange:
		return e.st.Ctime, true
	case timeBirth:
		return time.Time{}, false
	}
	return e.st.Mtime, true
}

// when returns the time of e that the flags choose, or the zero time.
func (l *lister) when(e *entry) time.Time {
	t, _ := l.whenOK(e)
	return t
}

// writeDired writes the offsets of -D at the end.
func (l *lister) writeDired() {
	list := func(label string, offsets []int) {
		var b bytes.Buffer
		b.WriteString(label)
		for _, n := range offsets {
			b.WriteByte(' ')
			b.WriteString(itoa(n))
		}
		b.WriteByte('\n')
		l.write(b.String())
	}
	if len(l.dired) > 0 {
		list("//DIRED//", l.dired)
	}
	if len(l.subdired) > 0 {
		list("//SUBDIRED//", l.subdired)
	}
	l.write("//DIRED-OPTIONS// --quoting-style=" + styleWords[l.o.quoting] + "\n")
}

// hyperlink returns the start and the end of the link of a terminal to
// the file p, or "" and "" without --hyperlink.
func (l *lister) hyperlink(p string) (string, string) {
	if l.o.links != whenAlways {
		return "", ""
	}
	if l.host == "" && l.inv.Host.System != nil {
		if u, err := l.inv.Host.System.Uname(); err == nil {
			l.host = u.Nodename
		}
	}
	abs := path.Clean(l.inv.Abs(p))
	var b strings.Builder
	b.WriteString("\x1b]8;;file://")
	b.WriteString(l.host)
	const hex = "0123456789ABCDEF"
	for i := 0; i < len(abs); i++ {
		c := abs[i]
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9',
			c == '-', c == '.', c == '_', c == '~', c == '/':
			b.WriteByte(c)
		default:
			b.WriteByte('%')
			b.WriteByte(hex[c>>4])
			b.WriteByte(hex[c&15])
		}
	}
	b.WriteString("\x1b\\")
	return b.String(), "\x1b]8;;\x1b\\"
}
