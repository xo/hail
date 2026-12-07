package tree

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"slices"
	"strconv"
	"strings"

	"github.com/xo/hail/applets/internal/vercmp"
	"github.com/xo/hail/vfs"
)

// node is one file of the tree.
type node struct {
	// name is the name that tree shows: the name in its folder, or the
	// argument for a top folder.
	name string
	// path is the path of the file, relative to the working folder.
	path string
	// fi describes the file itself, and target describes the file that a
	// symbolic link points to, or is nil for a broken link.
	fi, tfi fs.FileInfo
	// link is the text of a symbolic link.
	link string
	// dir is true for a folder, or a symbolic link to a folder.
	dir bool
	// children holds the files in a folder that tree opened.
	children []*node
	// opened is true for a folder whose children tree read.
	opened bool
	// err is the note after the name, such as "error opening dir".
	err string
	// counted is true when tree counts err as an error for the status.
	counted bool
	// du is the size of a folder and its contents, for --du.
	du int64
	// limited is true for a folder that --filelimit did not open.
	limited bool
	// virtual is true for a node of --fromfile, which has no file.
	virtual bool
	// file describes the file of a top node of --fromfile, from which
	// tree takes the type of the node.
	file fs.FileInfo
	// top is true for a folder of the command line.
	top bool
}

// isLink reports whether n is a symbolic link.
func (n *node) isLink() bool {
	return n.fi != nil && n.fi.Mode()&fs.ModeSymlink != 0
}

// realDir reports whether n is a folder, or a link to a folder that -l
// follows.
func (t *tree) realDir(n *node) bool {
	if n.virtual {
		return n.dir
	}
	if n.fi == nil {
		return false
	}
	if n.fi.IsDir() {
		return true
	}
	return t.o.follow && n.dir
}

// stat makes the node of the file p, named name.
func (t *tree) stat(name, p string) (*node, error) {
	n := &node{name: name, path: p}
	fi, err := t.inv.Lstat(p)
	if err != nil {
		return nil, err
	}
	n.fi = fi
	if fi.Mode()&fs.ModeSymlink != 0 {
		if fsys, rel, err := t.inv.Resolve(p); err == nil {
			n.link, _ = fs.ReadLink(fsys, rel)
		}
		if tfi, err := t.inv.Stat(p); err == nil {
			n.tfi = tfi
			n.dir = tfi.IsDir()
		}
	} else {
		n.dir = fi.IsDir()
	}
	return n, nil
}

// visit holds the folders that a walk entered, for -l.
type visit struct {
	seen map[[2]uint64]bool
	// dev is the device of the top folder, for -x.
	dev uint64
}

// id returns the device and the inode of the file that fi describes.
func id(fi fs.FileInfo) ([2]uint64, bool) {
	st, ok := vfs.StatOf(fi)
	if !ok {
		return [2]uint64{}, false
	}
	return [2]uint64{st.Dev, st.Ino}, true
}

// read reads the children of the folder n at the depth depth, after the
// filters. matched is true under a folder that -P matched with
// --matchdirs. git holds the rules of .gitignore of the folders above.
func (t *tree) read(n *node, depth int, v *visit, matched bool, git []gitRule) {
	if t.ctx.Err() != nil {
		return
	}
	fi := n.fi
	if n.tfi != nil {
		fi = n.tfi
	}
	if k, ok := id(fi); ok {
		v.seen[k] = true
	}
	fsys, rel, err := t.inv.Resolve(n.path)
	if err != nil {
		t.fault(n, "error opening dir")
		return
	}
	entries, err := fs.ReadDir(fsys, rel)
	if err != nil {
		t.fault(n, "error opening dir")
		return
	}
	if t.o.gitignore {
		git = t.readGitignore(n.path, git)
	}
	var kids []*node
	for _, e := range entries {
		name := e.Name()
		if name == "." || name == ".." {
			continue
		}
		if !t.o.all && strings.HasPrefix(name, ".") {
			continue
		}
		c, err := t.stat(name, joinPath(n.path, name))
		if err != nil {
			continue
		}
		if t.ignored(name) || gitIgnored(git, c.path, t.realDir(c) || c.fi.IsDir()) {
			continue
		}
		if t.o.dirsOnly && !c.dir {
			continue
		}
		if len(t.o.patterns) > 0 && !matched && !t.realDir(c) && !t.matches(name) {
			continue
		}
		kids = append(kids, c)
	}
	if t.o.fileLimit > 0 && len(kids) > t.o.fileLimit {
		t.fault(n, itoa(len(kids))+" entries exceeds filelimit, not opening dir")
		n.limited = true
		return
	}
	n.opened = true
	t.sortNodes(kids)
	for _, c := range kids {
		if !t.realDir(c) || t.o.level > 0 && depth >= t.o.level {
			continue
		}
		cfi := c.fi
		if c.tfi != nil {
			cfi = c.tfi
		}
		k, hasID := id(cfi)
		if c.isLink() && hasID && v.seen[k] {
			c.err = errRecursive
			continue
		}
		if t.o.oneFS && hasID && k[0] != v.dev {
			continue
		}
		sub := matched || t.o.matchDirs && len(t.o.patterns) > 0 && t.matches(c.name)
		t.read(c, depth+1, v, sub, git)
	}
	if t.o.prune {
		kids = slices.DeleteFunc(kids, func(c *node) bool {
			return c.dir && len(c.children) == 0
		})
	}
	n.children = kids
}

// fault sets the error msg of the folder n. tree counts the error for the
// status when n is below a top folder, unless it read the whole tree
// first.
func (t *tree) fault(n *node, msg string) {
	n.err = msg
	if !n.top && !t.fullTree() {
		n.counted = true
		t.status = 2
	}
}

// errRecursive is the note of a link to a folder that -l entered.
const errRecursive = "recursive, not followed"

// itoa returns n in decimal.
func itoa(n int) string {
	return strconv.Itoa(n)
}

// joinPath returns the path of the file name in the folder dir, as tree
// writes it for -f: "./a" in ".".
func joinPath(dir, name string) string {
	if strings.HasSuffix(dir, "/") {
		return dir + name
	}
	return dir + "/" + name
}

// ignored reports whether -I leaves out the name name.
func (t *tree) ignored(name string) bool {
	for _, p := range t.o.ignores {
		if patMatch(p, name, t.o.ignoreCase) {
			return true
		}
	}
	return false
}

// matches reports whether the name name matches a pattern of -P.
func (t *tree) matches(name string) bool {
	for _, p := range t.o.patterns {
		if patMatch(p, name, t.o.ignoreCase) {
			return true
		}
	}
	return false
}

// sortNodes sorts the nodes ns in the order of the options.
func (t *tree) sortNodes(ns []*node) {
	o := &t.o
	if o.sort == sortNone {
		if o.reverse {
			slices.Reverse(ns)
		}
		return
	}
	cmp := func(a, b *node) int {
		var c int
		switch o.sort {
		case sortVersion:
			c = vercmp.Compare([]byte(a.name), []byte(b.name))
		case sortSize:
			c = cmpInt(size(b), size(a))
		case sortMtime:
			c = mtime(a).Compare(mtime(b))
		case sortCtime:
			c = ctime(a).Compare(ctime(b))
		}
		if c == 0 {
			c = strings.Compare(a.name, b.name)
		}
		if o.reverse {
			c = -c
		}
		return c
	}
	slices.SortStableFunc(ns, cmp)
	if o.dirsFirst || o.filesFirst {
		slices.SortStableFunc(ns, func(a, b *node) int {
			da, db := a.dir, b.dir
			switch {
			case da == db:
				return 0
			case da == o.dirsFirst:
				return -1
			}
			return 1
		})
	}
}

// cmpInt compares a and b.
func cmpInt(a, b int64) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	}
	return 0
}

// fromFile reads the paths of the file name, or of the standard input for
// ".", into a tree whose top is named name. It returns an error when it
// cannot open or read the file, and writes the message of tree for the
// former.
func (t *tree) fromFile(name string, tab bool) (*node, error) {
	var r io.Reader
	if name == "." {
		r = t.inv.Stdin
	} else {
		f, err := t.inv.Open(name)
		if err != nil {
			_, _ = fmt.Fprintf(t.inv.Stderr, "%s: Error opening %s for reading.\n", t.inv.ShortName(), name)
			return nil, err
		}
		defer f.Close()
		r = f
	}
	top := &node{name: name, path: name, virtual: true, top: true, opened: true}
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64*1024), 1<<20)
	// stack holds the nodes of the current path of --fromtabfile.
	stack := []*node{top}
	for sc.Scan() {
		if t.ctx.Err() != nil {
			break
		}
		line := sc.Text()
		if tab {
			depth := 0
			for depth < len(line) && line[depth] == '\t' {
				depth++
			}
			elem := line[depth:]
			if elem == "" {
				continue
			}
			if depth+1 > len(stack) {
				depth = len(stack) - 1
			}
			stack = stack[:depth+1]
			parent := stack[depth]
			c := child(parent, elem)
			stack = append(stack, c)
			continue
		}
		p := strings.TrimLeft(line, "/")
		for strings.HasPrefix(p, "./") {
			p = strings.TrimLeft(p[2:], "/")
		}
		cur := top
		for _, elem := range strings.Split(p, "/") {
			if elem == "" || elem == "." {
				continue
			}
			cur = child(cur, elem)
		}
	}
	// A folder opens, but does not read. A line that is too long ends the
	// file.
	if err := sc.Err(); err != nil && !errors.Is(err, bufio.ErrTooLong) {
		return nil, err
	}
	t.finishVirtual(top, 0)
	return top, nil
}

// child returns the child named name of the virtual node n, and makes it
// when it is not there.
func child(n *node, name string) *node {
	for _, c := range n.children {
		if c.name == name {
			return c
		}
	}
	c := &node{name: name, path: joinPath(n.path, name), virtual: true, opened: true}
	n.children = append(n.children, c)
	n.dir = true
	return c
}

// finishVirtual applies the filters, the sort and the level to the virtual
// node n at the depth depth.
func (t *tree) finishVirtual(n *node, depth int) {
	kids := n.children[:0]
	for _, c := range n.children {
		if !t.o.all && strings.HasPrefix(c.name, ".") || t.ignored(c.name) {
			continue
		}
		if t.o.dirsOnly && !c.dir {
			continue
		}
		if len(t.o.patterns) > 0 && !c.dir && !t.matches(c.name) {
			continue
		}
		kids = append(kids, c)
	}
	t.sortNodes(kids)
	for _, c := range kids {
		if t.o.level > 0 && depth+1 >= t.o.level {
			c.children = nil
			c.opened = false
			continue
		}
		t.finishVirtual(c, depth+1)
	}
	if t.o.prune {
		kids = slices.DeleteFunc(kids, func(c *node) bool {
			return c.dir && len(c.children) == 0
		})
	}
	n.children = kids
}
