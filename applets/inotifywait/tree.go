package inotifywait

import (
	"io/fs"
	"maps"
	"path"
	"slices"
	"strings"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/realpath"
)

// tree holds the watched files with the names that the output gives them.
type tree struct {
	w  *waiter
	fw applet.FileWatch
	// mask holds the events that the user asked for.
	mask applet.WatchMask
	// except holds the real paths of the directories of @.
	except map[string]bool
	// names holds the name of each watched file, with a slash at the end for a
	// directory.
	names map[int]string
	// roots holds the files of the command line, and real their real paths.
	roots, real []string
	// moved and cookie are the last directory that moved away.
	moved  string
	cookie uint32
}

// pathError is the error of a watch of a file below one of the command line.
type pathError struct {
	path string
	err  error
}

func (e *pathError) Error() string { return e.path + ": " + e.err.Error() }

func (e *pathError) Unwrap() error { return e.err }

// newTree returns a tree without a file.
func newTree(w *waiter, fw applet.FileWatch, mask applet.WatchMask, paths, except []string) *tree {
	t := &tree{w: w, fw: fw, mask: mask, except: map[string]bool{}, names: map[int]string{}, roots: paths}
	for _, p := range except {
		t.except[t.realPath(p)] = true
	}
	for _, p := range paths {
		t.real = append(t.real, t.realPath(p))
	}
	return t
}

// realPath returns the path of p without a symbolic link in the directories
// above it, so that one directory has one path whatever the user typed.
func (t *tree) realPath(p string) string {
	p = strings.TrimRight(p, "/")
	if p == "" {
		return "/"
	}
	base := path.Base(p)
	if base == "." || base == ".." {
		p, base = p+"/", ""
	}
	dir := path.Dir(p)
	if i := strings.LastIndexByte(p, '/'); i >= 0 {
		// path.Dir would remove a dot-dot after a symbolic link.
		dir = p[:i+1]
	}
	real, err := realpath.Canonicalize(t.w.inv, dir, realpath.Options{Missing: realpath.Any})
	if err != nil {
		real = t.w.inv.Abs(dir)
	}
	return path.Join(real, base)
}

// native reports whether the system watches the directories below one itself.
func (t *tree) native() bool {
	return t.w.o.recursive && t.fw.Knows()&applet.WatchTree != 0
}

// root watches the file p of the command line, and with -r each directory
// below it.
func (t *tree) root(p string) error {
	inv, o := t.w.inv, &t.w.o
	fi, err := inv.Lstat(p)
	if err != nil {
		return err
	}
	link := fi.Mode()&fs.ModeSymlink != 0
	if link && !o.noFollow && (o.recursive || strings.HasSuffix(p, "/")) {
		// The walk of -r follows a link of the command line.
		if fi, err = inv.Stat(p); err != nil {
			return err
		}
	}
	name := p
	if fi.IsDir() && !strings.HasSuffix(name, "/") {
		name += "/"
	}
	if !fi.IsDir() || !o.recursive {
		return t.add(name, p, t.mask)
	}
	if t.native() {
		return t.add(name, p, t.mask|applet.WatchTree)
	}
	return t.enterTree(name, true)
}

// scanMask holds the events that the walk itself makes in a directory.
const scanMask = applet.WatchOpen | applet.WatchAccess | applet.WatchCloseNoWrite

// enterTree watches the directory name and each one below it. The walk watches
// a directory before it reads it, so that no new directory is missed. It asks
// for the events that it makes itself only at the end.
func (t *tree) enterTree(name string, top bool) error {
	var names []string
	if err := t.walk(name, top, &names); err != nil {
		return err
	}
	if t.mask&scanMask == 0 {
		return nil
	}
	for _, n := range names {
		if err := t.add(n, n, t.mask); err != nil && !fsError(err) {
			return &pathError{n, err}
		}
	}
	return nil
}

// add watches the file p for the events mask. It has the name name in the
// output.
func (t *tree) add(name, p string, mask applet.WatchMask) error {
	real, err := t.w.inv.WatchPath(p)
	if err != nil {
		return err
	}
	if t.w.o.recursive {
		// These find the directories that come and go.
		mask |= applet.WatchCreate | applet.WatchMovedFrom | applet.WatchMovedTo
	}
	if t.w.o.noFollow {
		mask |= applet.WatchNoFollow
	}
	id, err := t.fw.Add(real, mask)
	if err != nil {
		return err
	}
	if _, ok := t.names[id]; !ok {
		t.names[id] = name
	}
	return nil
}

// walk watches the directory name, which ends in a slash, and each one below
// it, and adds their names to names. It follows no symbolic link below name.
// top is true for a file of the command line, whose errors end the run.
func (t *tree) walk(name string, top bool, names *[]string) error {
	if !top && (t.excluded(name) || !t.dirWanted(name)) {
		return nil
	}
	if err := t.add(name, name, t.mask&^scanMask); err != nil {
		if top || !fsError(err) {
			return &pathError{name, err}
		}
		// The directory is gone again, or the user cannot read it.
		if !isGone(err) {
			t.w.watchFailed(name, err)
		}
		return nil
	}
	*names = append(*names, name)
	fsys, rel, err := t.w.inv.Resolve(name)
	if err != nil {
		return nil
	}
	entries, err := fs.ReadDir(fsys, rel)
	if err != nil {
		if !isGone(err) {
			t.w.watchFailed(name, err)
		}
		return nil
	}
	for _, e := range entries {
		if e.IsDir() {
			if err := t.walk(name+e.Name()+"/", false, names); err != nil {
				return err
			}
		}
	}
	return nil
}

// dirWanted reports whether --exclude takes the directory name. --include
// takes no directory away, because a file in it can match.
func (t *tree) dirWanted(name string) bool {
	if t.w.skip == nil {
		return true
	}
	m, err := t.w.skip.Match(name)
	return err != nil || !m
}

// excluded reports whether @ leaves out the directory p. A file of the command
// line is never left out.
func (t *tree) excluded(p string) bool {
	if len(t.except) == 0 {
		return false
	}
	real := t.realPath(p)
	return t.except[real] && !slices.Contains(t.real, real)
}

// hidden reports whether the directory dir is below one of @. Only a system
// that watches the whole tree gives its events.
func (t *tree) hidden(dir string) bool {
	if len(t.except) == 0 || !t.native() {
		return false
	}
	for p := t.realPath(dir); !slices.Contains(t.real, p); p = path.Dir(p) {
		if t.except[p] {
			return true
		}
		if p == path.Dir(p) {
			break
		}
	}
	return false
}

// place returns the names that the output gives the watched file and the entry
// of the event e. It returns false for a watch that the tree does not hold.
func (t *tree) place(e applet.WatchEvent) (dir, name string, ok bool) {
	dir, ok = t.names[e.ID]
	if i := strings.LastIndexByte(e.Name, '/'); ok && i >= 0 && t.native() {
		return dir + e.Name[:i+1], e.Name[i+1:], true
	}
	return dir, e.Name, ok
}

// follow keeps the tree right after the event e of the entry name of dir: it
// watches a new directory, and gives a directory that moved its new name.
func (t *tree) follow(e applet.WatchEvent, dir, name string) {
	if !t.w.o.recursive || t.native() || name == "" || e.Mask&applet.WatchIsDir == 0 {
		return
	}
	p := dir + name + "/"
	switch {
	case e.Mask&applet.WatchMovedFrom != 0:
		t.moved, t.cookie = p, e.Cookie
	case e.Mask&applet.WatchMovedTo != 0 && t.moved != "" && e.Cookie == t.cookie:
		found := false
		for _, id := range slices.Sorted(maps.Keys(t.names)) {
			if rest, ok := strings.CutPrefix(t.names[id], t.moved); ok {
				found = true
				t.names[id] = p + rest
				if real, err := t.w.inv.WatchPath(p + rest); err == nil {
					t.fw.Moved(id, real)
				}
			}
		}
		t.moved = ""
		if !found {
			t.enter(p)
		}
	case e.Mask&(applet.WatchCreate|applet.WatchMovedTo) != 0:
		t.enter(p)
	}
}

// enter watches the new directory p.
func (t *tree) enter(p string) {
	if !t.dirWanted(p) {
		return
	}
	if t.excluded(p) {
		// A file of the command line can be below the directory again.
		real := t.realPath(p) + "/"
		for _, r := range t.real {
			rest, ok := strings.CutPrefix(r, real)
			if !ok {
				continue
			}
			if fi, err := t.w.inv.Stat(p + rest); err == nil && fi.IsDir() {
				if err := t.enterTree(p+rest+"/", false); err != nil {
					t.w.watchFailed(p+rest, err)
				}
			}
		}
		return
	}
	if t.w.o.quiet == 0 {
		t.w.say("Watching new directory %s", p)
	}
	if err := t.enterTree(p, false); err != nil {
		t.w.watchFailed(p, err)
	}
}

// again looks for new directories after the system lost events.
func (t *tree) again() {
	if !t.w.o.recursive || t.native() {
		return
	}
	for _, p := range t.roots {
		if fi, err := t.w.inv.Stat(p); err == nil && fi.IsDir() {
			if err := t.enterTree(strings.TrimSuffix(p, "/")+"/", false); err != nil {
				t.w.watchFailed(p, err)
			}
		}
	}
}

// forget drops the watch id, which ended.
func (t *tree) forget(id int) {
	delete(t.names, id)
}

// parent returns the directory of the path p.
func parent(p string) string {
	return path.Dir(strings.TrimRight(p, "/"))
}
