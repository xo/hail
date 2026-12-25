package rar

import (
	"io/fs"
	"path"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/vfs"
)

// maxDepth is the most folders inside each other that a scan enters.
const maxDepth = 1000

// found is a file on the disk that the names of the command line take.
type found struct {
	// path is the path on the disk, and name the name in the archive.
	path, name string
	info       fs.FileInfo
	// target is the target of a symbolic link that the archive keeps.
	target string
	// order is the place of the file in the scan, where a folder comes
	// before what is in it.
	order int
}

// scanner finds the files that names take.
type scanner struct {
	p     *program
	files []found
	dirs  []found
	// next is the order of the next file.
	next int
	// count holds how many files have each name in the archive.
	count map[string]int
	// archive is the archive that the command writes, which the scan
	// leaves out.
	archive fs.FileInfo
	// base is the folder of the name of the command line that the scan is
	// at, for -ep1.
	base string
	// above holds the folders above the current one, to find a link that
	// names one of them.
	above []fs.FileInfo
}

// scan finds the files that names take. The folders come after the files,
// the deepest first.
func (p *program) scan(names []string, archive string) ([]found, error) {
	s := &scanner{p: p, count: map[string]int{}}
	if fi, err := p.inv.Stat(archive); err == nil {
		s.archive = fi
	}
	for _, n := range names {
		if err := p.ctx.Err(); err != nil {
			return nil, err
		}
		s.name(n)
	}
	if p.ctx.Err() != nil {
		return nil, p.ctx.Err()
	}
	depth := func(f found) int { return strings.Count(f.name, "/") }
	slices.SortStableFunc(s.dirs, func(a, b found) int {
		n := depth(b) - depth(a)
		if n == 0 && p.o.solid && !p.o.noSort {
			n = compareTypes(a.name, b.name)
		}
		return n
	})
	if p.o.noDirs || p.o.paths == pathsNone {
		s.dirs = nil
	}
	// The last of the files with the same name in the archive stays.
	return slices.DeleteFunc(append(s.files, s.dirs...), func(f found) bool {
		s.count[f.name]--
		return s.count[f.name] > 0
	}), nil
}

// name adds the files that one name of the command line takes.
func (s *scanner) name(n string) {
	p := s.p
	dir, last := path.Split(n)
	s.base = dir
	switch {
	case last == "":
		last, n = "*", n+"*"
	case last == "." || last == "..":
		dir, last, s.base = n+"/", "*", n+"/"
		s.walk(strings.TrimSuffix(dir, "/"), "", true)
		return
	}
	if !hasWildcard(n) && !p.o.recurse {
		fi, target, err := s.stat(n)
		if err != nil {
			p.complain("\nCannot open %s\n%s", shown(n), applet.ErrorText(applet.Unwrap(err)))
			p.setStatus(statusNoFiles)
			return
		}
		if fi.IsDir() {
			order := s.order()
			if !p.o.noRecurse {
				s.enter(n, fi)
			}
			s.add(n, fi, target, order)
			return
		}
		s.add(n, fi, target, s.order())
		return
	}
	if hasWildcard(dir) && !p.o.recurse && !p.o.noRecurse {
		s.masked("", dir, last)
		return
	}
	deep := p.o.recurse || p.o.recurseWild && hasWildcard(last)
	for _, d := range s.folders(dir) {
		s.search(d, last, deep, 0)
	}
}

// folders returns the folders that the pattern dir names, which ends in "/"
// or is "".
func (s *scanner) folders(dir string) []string {
	if !hasWildcard(dir) {
		return []string{dir}
	}
	list := []string{""}
	if strings.HasPrefix(dir, "/") {
		list = []string{"/"}
	}
	for _, part := range strings.Split(strings.Trim(dir, "/"), "/") {
		var next []string
		for _, d := range list {
			if !hasWildcard(part) {
				next = append(next, d+part+"/")
				continue
			}
			names, err := s.p.readDir(d)
			if err != nil {
				continue
			}
			for _, n := range names {
				if !matchText(part, n) {
					continue
				}
				if fi, err := s.p.inv.Stat(d + n); err == nil && fi.IsDir() {
					next = append(next, d+n+"/")
				}
			}
		}
		list = next
	}
	return list
}

// search adds the files of the folder dir whose names match the pattern
// last, and with deep those of the folders below it.
func (s *scanner) search(dir, last string, deep bool, depth int) {
	names, err := s.p.readDir(dir)
	if err != nil {
		if depth > 0 || !notFound(err) {
			s.unreadable(dir, err)
			return
		}
		s.p.complain("\nCannot open %s\n%s", shown(dir+last), applet.ErrorText(applet.Unwrap(err)))
		s.p.setStatus(statusNoFiles)
		return
	}
	for _, n := range names {
		fi, target, err := s.stat(dir + n)
		if err != nil {
			if matchText(last, n) {
				s.unread(dir+n, err)
			}
			continue
		}
		match := matchText(last, n)
		switch {
		case !fi.IsDir():
			if match {
				s.add(dir+n, fi, target, s.order())
			}
		case !deep:
		case match:
			order := s.order()
			s.enter(dir+n, fi)
			s.add(dir+n, fi, target, order)
		case s.p.ctx.Err() == nil && s.p.o.listed(storedName(dir+n), true):
			s.below(dir+n, fi, func() { s.search(dir+n+"/", last, deep, depth+1) })
		}
	}
}

// unread writes the error of a file that the scan cannot read.
func (s *scanner) unread(name string, err error) {
	s.p.fail(statusOpen, "Cannot open", name, err)
}

// unreadable writes the error of a folder that the scan cannot read.
func (s *scanner) unreadable(dir string, err error) {
	name := path.Clean(s.p.inv.Abs(dir))
	s.p.fail(statusOpen, "Cannot read contents of", name, err)
}

// stat returns the information of the file name, and the target of a link
// that the archive keeps.
func (s *scanner) stat(name string) (fs.FileInfo, string, error) {
	inv := s.p.inv
	if s.p.o.links == linksFollow {
		fi, err := inv.Stat(name)
		return fi, "", err
	}
	fi, err := inv.Lstat(name)
	if err != nil || fi.Mode()&fs.ModeSymlink == 0 {
		return fi, "", err
	}
	fsys, rel, err := inv.Resolve(name)
	if err != nil {
		return nil, "", err
	}
	target, err := fs.ReadLink(fsys, rel)
	return fi, target, err
}

// enter adds what is in the folder dir.
func (s *scanner) enter(dir string, fi fs.FileInfo) {
	if !s.p.o.listed(storedName(dir), true) && inList(s.p.o.exclude, storedName(dir), true) {
		return
	}
	s.below(dir, fi, func() { s.walk(dir, "/", false) })
}

// below runs walk for the folder dir, unless a link made it one of the
// folders above it.
func (s *scanner) below(dir string, fi fs.FileInfo, walk func()) {
	if len(s.above) >= maxDepth || slices.ContainsFunc(s.above, func(a fs.FileInfo) bool { return vfs.SameFile(a, fi) }) {
		s.unread(dir, syscall.ELOOP)
		return
	}
	s.above = append(s.above, fi)
	walk()
	s.above = s.above[:len(s.above)-1]
}

// masked adds the files below the folder dir for the pattern folders, a path
// with a wildcard, and the pattern last. As in RAR, a file matches when its
// folder or one above it matches folders, and "*" also takes "/".
func (s *scanner) masked(dir, folders, last string) {
	if dir == "" {
		// The walk starts at the folders before the first wildcard.
		i := strings.IndexAny(folders, "*?")
		dir = folders[:strings.LastIndex(folders[:i], "/")+1]
	}
	names, err := s.p.readDir(dir)
	if err != nil {
		s.unreadable(dir, err)
		return
	}
	mask := strings.TrimSuffix(folders, "/")
	inside := func(d string) bool {
		for d = strings.TrimSuffix(d, "/"); d != "" && d != "."; d = path.Dir(d) {
			if matchText(mask, d) {
				return true
			}
			if !strings.Contains(d, "/") || d == "/" {
				break
			}
		}
		return false
	}
	here := inside(dir)
	for _, n := range names {
		if s.p.ctx.Err() != nil {
			return
		}
		name := dir + n
		fi, target, err := s.stat(name)
		match := here && matchText(last, n)
		switch {
		case err != nil && match:
			s.unread(name, err)
		case err != nil:
		case !fi.IsDir() && match:
			s.add(name, fi, target, s.order())
		case !fi.IsDir():
		case match && !hasWildcard(last):
			order := s.order()
			s.enter(name, fi)
			s.add(name, fi, target, order)
		default:
			order := s.order()
			if s.p.o.listed(storedName(name), true) {
				s.below(name, fi, func() { s.masked(name+"/", folders, last) })
			}
			if match || matchText(last, "") && inside(name) {
				s.add(name, fi, target, order)
			}
		}
	}
}

// walk adds the files in the folder dir, and those of the folders in it.
func (s *scanner) walk(dir, slash string, top bool) {
	if top {
		slash = "/"
	}
	names, err := s.p.readDir(dir)
	if err != nil {
		s.unreadable(dir, err)
		return
	}
	for _, n := range names {
		if s.p.ctx.Err() != nil {
			return
		}
		name := dir + slash + n
		fi, target, err := s.stat(name)
		if err != nil {
			if s.p.o.listed(storedName(name), false) {
				s.unread(name, err)
			}
			continue
		}
		order := s.order()
		if fi.IsDir() {
			s.enter(name, fi)
		}
		s.add(name, fi, target, order)
	}
}

// order returns the next place in the scan.
func (s *scanner) order() int {
	s.next++
	return s.next
}

// add adds one file.
func (s *scanner) add(name string, fi fs.FileInfo, target string, order int) {
	o := s.p.o
	m := fi.Mode()
	dir := fi.IsDir()
	if m&fs.ModeSymlink != 0 && o.links == linksSkip {
		// RAR counts the size in its percentages all the same.
		s.p.skipped += fi.Size()
	}
	switch {
	case m&(fs.ModeNamedPipe|fs.ModeDevice|fs.ModeCharDevice|fs.ModeSocket|fs.ModeIrregular) != 0,
		m&fs.ModeSymlink != 0 && o.links == linksSkip,
		s.archive != nil && !dir && vfs.SameFile(s.archive, fi),
		!o.listed(storedName(name), dir):
		return
	}
	if !dir && (o.smaller >= 0 && fi.Size() >= o.smaller || o.larger >= 0 && fi.Size() <= o.larger) {
		return
	}
	if !s.p.inTime(fi.ModTime()) {
		return
	}
	stored := s.stored(name)
	if stored == "" {
		return
	}
	s.count[stored]++
	f := found{path: name, name: stored, info: fi, target: target, order: order}
	if dir {
		s.dirs = append(s.dirs, f)
	} else {
		s.files = append(s.files, f)
	}
}

// inTime reports whether -ta, -tb, -tn and -to take a file
// with the time t.
func (p *program) inTime(t time.Time) bool {
	o := p.o
	const layout = "20060102150405"
	clock := t.In(p.inv.Zone()).Format(layout)
	if !o.after.IsZero() && clock < o.after.Format(layout) || !o.before.IsZero() && clock >= o.before.Format(layout) {
		return false
	}
	now := p.inv.Now()
	return (o.newerThan == 0 || !t.Before(now.Add(-o.newerThan))) && (o.olderThan == 0 || t.Before(now.Add(-o.olderThan)))
}

// storedName returns the name in the archive of the path name: without the
// first "/", and without what comes before the last "..".
func storedName(name string) string {
	var parts []string
	for _, s := range strings.Split(name, "/") {
		switch s {
		case "", ".":
		case "..":
			parts = nil
		default:
			parts = append(parts, s)
		}
	}
	return strings.Join(parts, "/")
}

// stored returns the name in the archive of the path name, after the
// switches change it.
func (s *scanner) stored(name string) string {
	o := s.p.o
	stored := storedName(name)
	switch o.paths {
	case pathsNone:
		stored = path.Base(stored)
	case pathsNoBase:
		stored = storedName(strings.TrimPrefix(name, s.base))
	case pathsFull:
		stored = storedName(path.Clean(s.p.inv.Abs(name)))
	case pathsNoPrefix:
		prefix := storedName(o.prefix)
		if stored == prefix {
			return ""
		}
		if t, ok := strings.CutPrefix(stored, prefix+"/"); ok {
			stored = t
		}
	}
	if o.inside != "" && stored != "" {
		stored = join(storedName(o.inside), stored)
	}
	return o.foldCase(stored)
}

// foldCase changes the case of a name, for -cl and -cu.
func (o *options) foldCase(name string) string {
	switch {
	case o.lower:
		return strings.ToLower(name)
	case o.upper:
		return strings.ToUpper(name)
	}
	return name
}

// join joins the names of a folder and of a file in it.
func join(dir, name string) string {
	if dir == "" {
		return name
	}
	return dir + "/" + name
}
