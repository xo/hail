package lsof

import (
	"errors"
	"fmt"
	"io/fs"
	"path"
	"strings"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/proc"
	"github.com/xo/hail/vfs"
)

// item is a file or a file system that the command line names.
type item struct {
	// name is what the column NAME shows for the file.
	name string
	// path is the whole path, for a socket and for a system without inodes.
	path string
	dev  uint64
	ino  uint64
	// whole says that the item is a file system.
	whole bool
	// socket says that the item is a socket of the kind unix.
	socket bool
	// hasID says that dev and ino are known.
	hasID bool
	found bool
}

// match reports whether the open file f is the item.
func (it *item) match(f *file) bool {
	switch {
	case it.whole:
		return f.hasFileDev && f.fileDev == it.dev
	case it.socket:
		return f.socketPath != "" && (f.socketPath == it.name || f.socketPath == it.path)
	case it.hasID:
		return f.hasFileDev && f.hasInode && f.inode == it.ino && (f.fileDev == it.dev || f.pathDev == it.dev)
	}
	return f.path != "" && proc.SameName(f.path, it.path)
}

// fileID names a file on a system with inodes.
type fileID struct{ dev, ino uint64 }

// index holds the items, so that an open file finds its own fast, also among
// the many files of +D.
type index struct {
	items []*item
	// byID holds the numbers of the items that a device and an inode name.
	byID map[fileID][]int
	// others holds the numbers of the sockets and of the files without an
	// inode, and systems those of the file systems.
	others, systems []int
}

// newIndex returns the index of items.
func newIndex(items []*item) *index {
	x := &index{items: items, byID: make(map[fileID][]int)}
	for i, it := range items {
		switch {
		case it.whole:
			x.systems = append(x.systems, i)
		case it.hasID && !it.socket:
			id := fileID{it.dev, it.ino}
			x.byID[id] = append(x.byID[id], i)
		default:
			x.others = append(x.others, i)
		}
	}
	return x
}

// find marks each item that the open file f is as found, and returns the
// first one, or nil. A file system counts only when no file is there.
func (x *index) find(f *file) *item {
	first := len(x.items)
	mark := func(list []int) {
		for _, i := range list {
			if x.items[i].match(f) {
				x.items[i].found = true
				first = min(first, i)
			}
		}
	}
	mark(x.others)
	if f.hasInode {
		mark(x.byID[fileID{f.fileDev, f.inode}])
		if f.pathDev != f.fileDev {
			mark(x.byID[fileID{f.pathDev, f.inode}])
		}
	}
	if first == len(x.items) {
		mark(x.systems)
	}
	if first == len(x.items) {
		return nil
	}
	return x.items[first]
}

// maxLinksFollowed is the most links that a name can go through.
const maxLinksFollowed = 40

// follow resolves the links at the end of the name name, as text, so that
// the column NAME shows the name of the file.
func follow(inv *applet.Invocation, name string) string {
	for range maxLinksFollowed {
		if t := strings.TrimRight(name, "/"); t != "" {
			name = t
		}
		info, err := inv.Lstat(name)
		if err != nil || info.Mode()&fs.ModeSymlink == 0 {
			break
		}
		fsys, rel, err := inv.Resolve(name)
		if err != nil {
			break
		}
		target, err := fs.ReadLink(fsys, rel)
		if err != nil {
			break
		}
		name = cleanJoin(name, target)
	}
	return name
}

// newItem returns the item for the file name, which info describes.
func newItem(inv *applet.Invocation, name string, info fs.FileInfo) *item {
	it := &item{name: name, path: path.Clean(inv.Abs(name)), socket: info.Mode()&fs.ModeSocket != 0}
	if st, ok := vfs.StatOf(info); ok && st.Ino != 0 {
		it.dev, it.ino, it.hasID = st.Dev, st.Ino, true
	}
	return it
}

// operands returns the items for the operands. ok is false when one of them
// is not there.
func (g *gatherer) operands() (items []*item, ok bool) {
	o, inv := g.o, g.inv
	ok = true
	for _, arg := range o.names {
		if o.avoid {
			inv.Errorf("status error on %s: Resource temporarily unavailable", g.safe(arg))
			ok = false
			continue
		}
		name := follow(inv, arg)
		info, err := inv.Stat(name)
		if err != nil {
			if o.nameKind > 0 {
				inv.Errorf("not a file system: %s", g.safe(arg))
			} else {
				inv.Errorf("status error on %s: %s", g.safe(arg), applet.ErrorText(err))
			}
			ok = false
			continue
		}
		it := newItem(inv, name, info)
		if o.nameKind >= 0 {
			if dev, found := g.fileSystem(name, info, it); found {
				it.dev, it.whole, it.socket = dev, true, false
			} else if o.nameKind > 0 {
				inv.Errorf("not a file system: %s", g.safe(arg))
				ok = false
				continue
			}
		}
		items = append(items, it)
	}
	return items, ok
}

// fileSystem returns the device of the file system that the name names: a
// folder at which it is mounted, or the block device that holds it.
func (g *gatherer) fileSystem(name string, info fs.FileInfo, it *item) (uint64, bool) {
	if !it.hasID {
		return 0, false
	}
	whole, err := g.inv.PhysicalPath(name, true)
	if err != nil {
		whole = it.path
	}
	block := info.Mode()&fs.ModeDevice != 0 && info.Mode()&fs.ModeCharDevice == 0
	if !info.IsDir() && !block {
		return 0, false
	}
	for _, m := range g.mounts {
		if info.IsDir() && m.Point == whole {
			return it.dev, true
		}
		if block && m.Source == whole {
			if mi, err := g.inv.Stat(m.Point); err == nil {
				if st, ok := vfs.StatOf(mi); ok {
					return st.Dev, true
				}
			}
		}
	}
	return 0, false
}

// maxWalk is the most files that +D takes.
const maxWalk = 10_000_000

// walk returns the items for the folder name and what it holds, for +d, and
// for +D with all the folders under it.
func (p *parser) walk(name string, deep bool) ([]*item, error) {
	inv, o := p.inv, p.o
	if o.avoid {
		return nil, fmt.Errorf("can't stat(%s): Resource temporarily unavailable", name)
	}
	top := follow(inv, name)
	info, err := inv.Stat(top)
	if err != nil {
		return nil, fmt.Errorf("can't stat(%s): %s", name, applet.ErrorText(err))
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("not a directory: %s", name)
	}
	first := newItem(inv, top, info)
	items := []*item{first}
	seen := map[fileID]bool{{first.dev, first.ino}: first.hasID}
	for todo := []string{top}; len(todo) > 0; {
		if len(items) > maxWalk {
			return nil, fmt.Errorf("the folder %s holds more than %d files", name, maxWalk)
		}
		if err := p.ctx.Err(); err != nil {
			return nil, err
		}
		dir := todo[0]
		todo = todo[1:]
		fsys, rel, err := inv.Resolve(dir)
		if err != nil {
			continue
		}
		entries, err := fs.ReadDir(fsys, rel)
		if err != nil {
			if o.warn && !errors.Is(err, fs.ErrNotExist) {
				inv.Errorf("WARNING: can't opendir(%s): %s", escape(dir, inv.UTF8(), false), applet.ErrorText(err))
			}
			continue
		}
		for _, e := range entries {
			child := strings.TrimSuffix(dir, "/") + "/" + e.Name()
			info, err := inv.Lstat(child)
			if err != nil {
				continue
			}
			if info.Mode()&fs.ModeSymlink != 0 {
				if !o.crossLinks {
					continue
				}
				if info, err = inv.Stat(child); err != nil {
					continue
				}
			}
			it := newItem(inv, child, info)
			if it.hasID && first.hasID && it.dev != first.dev && !o.crossMounts {
				continue
			}
			items = append(items, it)
			if k := (fileID{it.dev, it.ino}); deep && info.IsDir() && (!it.hasID || !seen[k]) && len(child) < maxPath {
				seen[k] = true
				todo = append(todo, child)
			}
		}
	}
	return items, nil
}

// maxPath is the longest name of a folder that walk goes into, so that a loop
// of links on a system without inodes has an end.
const maxPath = 4096
