package patch

import (
	"errors"
	"io/fs"
	"path"
	"strings"
	"syscall"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/vfs"
)

// strip returns the name name without the parts that -p removes, or ""
// when it has fewer parts.
func (p *patcher) strip(name string) string {
	if p.o.strip < 0 {
		return name[strings.LastIndexByte(name, '/')+1:]
	}
	for range p.o.strip {
		i := strings.IndexByte(name, '/')
		if i < 0 {
			return ""
		}
		name = strings.TrimLeft(name[i+1:], "/")
	}
	return name
}

// devNull is the name that a diff gives to a file that does not exist.
const devNull = "/dev/null"

// line returns the name and the rest of its line for a file of rejects. It
// returns /dev/null for a name that the patch does not give.
func (n fileName) line() string {
	if n.name == "" {
		return devNull + "\n"
	}
	return n.name + n.rest
}

// dangerous reports whether the name name is absolute or holds "..", which
// GNU patch refuses.
func dangerous(name string) bool {
	if strings.HasPrefix(name, "/") {
		return true
	}
	return hasDotDot(name)
}

// hasDotDot reports whether a part of the name name is "..".
func hasDotDot(name string) bool {
	for part := range strings.SplitSeq(name, "/") {
		if part == ".." {
			return true
		}
	}
	return false
}

// exists reports whether the file name exists, with each directory before
// a part "..".
func (p *patcher) exists(name string) bool {
	parts := strings.Split(name, "/")
	for i, part := range parts {
		if part == ".." && i > 0 {
			fi, err := p.inv.Stat(strings.Join(parts[:i], "/"))
			if err != nil || !fi.IsDir() {
				return false
			}
		}
	}
	_, err := p.lstat(name)
	return err == nil && p.beneath(name) == nil
}

// lstat returns the information of the file name, without following a link. A
// file that the run removes at its end is missing.
func (p *patcher) lstat(name string) (fs.FileInfo, error) {
	if p.removed[path.Clean(name)] != nil {
		return nil, fs.ErrNotExist
	}
	return p.inv.Lstat(name)
}

// beneath returns an error when a part "..", or a symbolic link in the
// directory of the file name, leads out of the working directory, as GNU
// patch refuses it. A link to an absolute name leads out too, whatever it
// names. beneath does not follow a link that is the last part of name. An
// absolute name, which only the command line can give, has no such rule.
func (p *patcher) beneath(name string) error {
	if vfs.IsAbs(name) || path.IsAbs(name) {
		return nil
	}
	todo := strings.Split(name, "/")
	todo = todo[:len(todo)-1]
	var dir []string
	links := 0
	for len(todo) > 0 {
		part := todo[0]
		todo = todo[1:]
		switch part {
		case "", ".":
			continue
		case "..":
			if len(dir) == 0 {
				return syscall.EXDEV
			}
			dir = dir[:len(dir)-1]
			continue
		}
		dir = append(dir, part)
		cur := strings.Join(dir, "/")
		fi, err := p.inv.Lstat(cur)
		switch {
		case errors.Is(err, fs.ErrNotExist):
			continue
		case err != nil:
			return applet.Unwrap(err)
		case fi.IsDir():
			continue
		case fi.Mode()&fs.ModeSymlink == 0:
			return syscall.ELOOP
		}
		if links++; links > vfs.MaxLinks {
			return syscall.ELOOP
		}
		fsys, rname, err := p.inv.Resolve(cur)
		if err != nil {
			return applet.Unwrap(err)
		}
		to, err := fs.ReadLink(fsys, rname)
		if err != nil {
			return applet.Unwrap(err)
		}
		if vfs.IsAbs(to) || path.IsAbs(to) {
			return syscall.ELOOP
		}
		dir = dir[:len(dir)-1]
		todo = append(strings.Split(to, "/"), todo...)
	}
	return nil
}

// allowed returns the error of [patcher.beneath] for the file name of a backup
// or of rejects. A file that the command line names can be anywhere, and then
// GNU patch writes its backup and its rejects anywhere too.
func (p *patcher) allowed(name string) error {
	if p.named {
		return nil
	}
	return p.beneath(name)
}

// choose returns the name of the file to patch from the names of the
// header h, or "" when none fits. Among the files that exist it takes the
// best name. For a patch that creates a file, it takes the name that needs
// the fewest new directories, and for one that deletes a file, the best
// name, so that the applet can say that the file is missing. The name of a
// line "Index:" counts only when the patch gives no other name.
func (p *patcher) choose(h *header, oldEmpty, newEmpty bool) string {
	var old, new string
	if h.old.name != devNull {
		old = h.old.name
	}
	if h.new.name != devNull {
		new = h.new.name
	}
	if old == "" && new == "" {
		new = h.index
	}
	oldDanger, newDanger := old != "" && dangerous(old), new != "" && dangerous(new)
	// GNU patch warns about a dangerous old name only when the file
	// exists or the patch deletes it.
	if oldDanger && (p.exists(old) || h.new.null) {
		p.say("Ignoring potentially dangerous file name %s\n", p.inv.QuoteFile(old))
		if new == old {
			newDanger, new = false, ""
		}
	}
	if newDanger {
		p.say("Ignoring potentially dangerous file name %s\n", p.inv.QuoteFile(new))
		new = ""
	}
	if oldDanger {
		old = ""
	}
	var cands, existing []string
	for _, n := range []string{old, new} {
		if n == "" {
			continue
		}
		cands = append(cands, n)
		if p.exists(n) {
			existing = append(existing, n)
		}
	}
	switch {
	case len(existing) > 0:
		return best(existing, nil)
	case len(cands) == 0:
		return ""
	case oldEmpty:
		return best(cands, p.missingDirs)
	case newEmpty:
		return best(cands, nil)
	}
	return ""
}

// missingDirs returns the number of directories that the file name needs
// and that do not exist.
func (p *patcher) missingDirs(name string) int {
	n := 0
	for dir := path.Dir(name); dir != "." && dir != "/"; dir = path.Dir(dir) {
		if fi, err := p.inv.Stat(dir); err != nil || !fi.IsDir() {
			n++
		}
	}
	return n
}

// best returns the best of the names: the fewest new directories when cost
// is not nil, then the fewest parts, then the shortest base name, then the
// shortest name, then the first.
func best(names []string, cost func(string) int) string {
	key := func(n string) [4]int {
		c := 0
		if cost != nil {
			c = cost(n)
		}
		return [4]int{c, strings.Count(n, "/"), len(n) - strings.LastIndexByte(n, '/') - 1, len(n)}
	}
	b := names[0]
	for _, n := range names[1:] {
		kb, kn := key(b), key(n)
		for i := range kb {
			if kn[i] != kb[i] {
				if kn[i] < kb[i] {
					b = n
				}
				break
			}
		}
	}
	return b
}
