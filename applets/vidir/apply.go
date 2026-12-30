package vidir

import (
	"errors"
	"fmt"
	"io/fs"
	"path"
	"slices"
	"strconv"
	"strings"
	"syscall"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/moreutils"
	"github.com/xo/hail/applets/realpath"
	"github.com/xo/hail/vfs"
)

// apply renames the files as changes asks, in the order of its lines, and
// then removes the files that have no line. It returns false when the
// context ended before it was done.
func (v *vidir) apply(changes []change) bool {
	for _, c := range changes {
		// An item whose name is empty is removed.
		v.items[c.item].listed = c.name != ""
	}
	for i := range v.items {
		if it := &v.items[i]; !it.listed {
			it.id = v.fileID(it.name)
		}
	}
	for _, c := range changes {
		if v.ctx.Err() != nil {
			return false
		}
		if c.name != "" && c.name != v.items[c.item].name {
			v.rename(&v.items[c.item], c.name)
		}
	}
	return v.removeRest()
}

// fileID returns the key of the file name, or nil when there is none.
func (v *vidir) fileID(name string) *[2]uint64 {
	info, err := v.inv.Lstat(name)
	if err != nil {
		return nil
	}
	key, _, ok := vfs.FileID(info)
	if !ok {
		return nil
	}
	return &key
}

// say writes what vidir does, with -v.
func (v *vidir) say(format string, names ...string) {
	if !v.verbose {
		return
	}
	args := make([]any, len(names))
	for i, n := range names {
		args[i] = moreutils.Shown(v.inv, 1, n)
	}
	// The files matter more than the messages.
	_, _ = fmt.Fprintf(v.inv.Stdout, format+"\n", args...)
}

// fail writes a message about the names, and gives vidir the status 1.
func (v *vidir) fail(format string, err error, names ...string) {
	args := make([]any, 0, len(names)+1)
	for _, n := range names {
		args = append(args, moreutils.Shown(v.inv, 2, n))
	}
	v.inv.Errorf(format, append(args, applet.ErrorText(err))...)
	v.status = 1
}

// rename gives the item it the name name. A file that has the name already
// gets another name first, so that no file is lost.
func (v *vidir) rename(it *item, name string) {
	info, err := v.inv.Lstat(it.name)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			v.inv.Errorf("%s does not exist", moreutils.Shown(v.inv, 2, it.name))
			return
		}
		v.fail("failed to rename %s to %s: %s", err, it.name, name)
		return
	}
	if strings.HasSuffix(name, "/") && !info.IsDir() {
		v.fail("failed to rename %s to %s: %s", syscall.ENOTDIR, it.name, name)
		return
	}
	target, err := v.inv.Lstat(name)
	if err != nil {
		if !v.makeParents(name) {
			return
		}
		// A name such as new/../a is there only after the directory new is.
		target, err = v.inv.Lstat(name)
	}
	switch {
	case err == nil && newPlacer(v.inv).same(it.name, name):
		// The two names are one, such as ./a and a.
		it.set(name)
		return
	case err == nil && !v.sameName(info, target, name):
		if !v.moveAside(name) {
			return
		}
	}
	// The item can be in the directory that moved.
	old := it.name
	if err := v.move(old, name); err != nil {
		v.fail("failed to rename %s to %s: %s", err, old, name)
		return
	}
	v.say("'%s' => '%s'", old, name)
	v.moved(old, name)
	it.set(name)
}

// sameName reports whether the file of info has the name name only because
// the file system does not tell it from the name that the file has, such as A
// from a on macOS. target is what name gives. Two hard links are two names.
func (v *vidir) sameName(info, target fs.FileInfo, name string) bool {
	a, _, ok := vfs.FileID(info)
	b, _, bok := vfs.FileID(target)
	if !ok || !bok || a != b {
		return false
	}
	dir, base := path.Split(strings.TrimRight(name, "/"))
	if dir == "" {
		dir = "."
	}
	fsys, rel, err := v.inv.Resolve(dir)
	if err != nil {
		return false
	}
	entries, err := fs.ReadDir(fsys, rel)
	return err == nil && !slices.ContainsFunc(entries, func(e fs.DirEntry) bool { return e.Name() == base })
}

// maxAside is the most names that moveAside tries.
const maxAside = 1 << 20

// moveAside gives the file name the first free name of name~, name~1,
// name~2 and so on. It returns false after a message when it cannot.
func (v *vidir) moveAside(name string) bool {
	base := strings.TrimRight(name, "/")
	for i := range maxAside {
		if v.ctx.Err() != nil {
			return false
		}
		to := base + "~"
		if i > 0 {
			to += strconv.Itoa(i)
		}
		_, err := v.inv.Lstat(to)
		if err == nil {
			continue
		}
		if errors.Is(err, fs.ErrNotExist) {
			err = v.move(name, to)
		}
		if err != nil {
			v.fail("failed to rename %s to %s: %s", err, name, to)
			return false
		}
		v.say("'%s' -> '%s'", name, to)
		v.moved(name, to)
		return true
	}
	v.fail("failed to rename %s: %s", fs.ErrExist, name)
	return false
}

// makeParents makes the directories of name that are not there. It returns
// false after a message when it cannot.
func (v *vidir) makeParents(name string) bool {
	name = strings.TrimRight(name, "/")
	for i := 1; i < len(name); i++ {
		if name[i] != '/' || name[i-1] == '/' {
			continue
		}
		dir := name[:i]
		if _, err := v.inv.Stat(dir); err == nil {
			continue
		}
		fsys, rel, err := v.inv.Resolve(dir)
		if err == nil {
			err = vfs.Mkdir(fsys, rel, 0o777&^v.inv.Umask)
		}
		if err != nil {
			v.fail("mkdir %s: %s", err, dir)
			return false
		}
		v.say("mkdir %s", dir)
	}
	return true
}

// move renames the file from to to.
func (v *vidir) move(from, to string) error {
	sfs, sname, err := v.inv.Resolve(from)
	if err != nil {
		return err
	}
	dfs, dname, err := v.inv.Resolve(to)
	if err != nil {
		return err
	}
	if sfs != dfs {
		return syscall.EXDEV
	}
	err = vfs.Rename(sfs, sname, dname)
	var le *fs.PathError
	if errors.As(err, &le) {
		return le.Err
	}
	return err
}

// moved gives the items that were from, or in the directory from, their
// names after from became to.
func (v *vidir) moved(from, to string) {
	from, to = tidy(from), strings.TrimRight(to, "/")
	for i := range v.items {
		it := &v.items[i]
		if rest, ok := strings.CutPrefix(it.tidy, from); ok && (rest == "" || rest[0] == '/') {
			it.set(to + rest)
		}
	}
}

// tidy returns the path p without the parts that change nothing: a "./", a
// second "/" and a "/" at the end. It keeps "..", which can follow a link.
func tidy(p string) string {
	parts := strings.Split(p, "/")
	kept := parts[:0]
	for i, part := range parts {
		if part == "" && i > 0 || part == "." {
			continue
		}
		kept = append(kept, part)
	}
	return strings.Join(kept, "/")
}

// removeRest removes the items that have no line, those in a directory
// before the directory. It never removes the file of an item that has a line,
// which can have two names in the list, or a file that got the name of an
// item from a rename through another path. It returns false when the context
// ended before it was done.
func (v *vidir) removeRest() bool {
	var rest []*item
	for i := range v.items {
		if it := &v.items[i]; !it.listed {
			rest = append(rest, it)
		}
	}
	if len(rest) == 0 {
		return true
	}
	places := newPlacer(v.inv)
	stays := make(map[string]string)
	for _, it := range v.items {
		if it.listed {
			stays[places.of(it.name)] = it.name
		}
	}
	slices.SortFunc(rest, func(a, b *item) int { return strings.Compare(a.name, b.name) })
	for _, it := range slices.Backward(rest) {
		if v.ctx.Err() != nil {
			return false
		}
		name := it.name
		if id := v.fileID(name); it.id != nil && id != nil && *id != *it.id {
			v.inv.Errorf("%s stays, because another file has the name now", moreutils.Shown(v.inv, 2, name))
			v.status = 1
			continue
		}
		if other, ok := stays[places.of(name)]; ok {
			v.inv.Errorf("%s stays, because it is %s", moreutils.Shown(v.inv, 2, name), moreutils.Shown(v.inv, 2, other))
			v.status = 1
			continue
		}
		if err := moreutils.Remove(v.inv, name); err != nil {
			v.fail("failed to remove %s: %s", err, name)
			continue
		}
		v.say("removed '%s'", name)
	}
	return true
}

// placer finds the one path of each entry of a directory.
type placer struct {
	inv *applet.Invocation
	// dirs holds the real path of each directory.
	dirs map[string]string
}

// newPlacer returns a placer for the files as they are now.
func newPlacer(inv *applet.Invocation) *placer {
	return &placer{inv: inv, dirs: make(map[string]string)}
}

// same reports whether the paths a and b name one entry of a directory.
func (p *placer) same(a, b string) bool { return p.of(a) == p.of(b) }

// of returns the path of the file name, with the links of its directory
// followed. It does not follow a link at the end.
func (p *placer) of(name string) string {
	dir, base := path.Split(strings.TrimRight(name, "/"))
	if dir == "" {
		dir = "."
	}
	real, ok := p.dirs[dir]
	if !ok {
		var err error
		if real, err = realpath.Canonicalize(p.inv, dir, realpath.Options{Missing: realpath.Any}); err != nil {
			real = p.inv.Abs(dir)
		}
		p.dirs[dir] = real
	}
	return strings.TrimRight(real, "/") + "/" + base
}
