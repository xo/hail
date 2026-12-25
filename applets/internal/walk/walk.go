// Package walk walks a tree of files for the applets that change a tree,
// such as rm -r, chmod -R and chown -R, and for du. It walks with
// directories that are open, through [vfs.DirFS], so that a symbolic link
// that replaces a directory during the walk does not take the walk out of
// the tree (D56). It never falls back to a walk by names.
package walk

import (
	"context"
	"errors"
	"io/fs"
	"path"
	"strings"
	"syscall"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/vfs"
)

// Follow says which symbolic links to directories the walk follows.
type Follow int

// The kinds of Follow, as -P, -H and -L of chown name them.
const (
	// Physical follows no link.
	Physical Follow = iota
	// CommandLine follows a link that is the root of the walk.
	CommandLine
	// Logical follows every link.
	Logical
)

// Entry is one file of a walk.
type Entry struct {
	// Path is the path of the file, from the root as the user wrote it.
	Path string
	// Info is the information of the file, from lstat, or from stat when
	// the walk follows the link.
	Info fs.FileInfo
	// Parent is the directory that holds the file, open. It is nil for the
	// root.
	Parent vfs.Dir
	// Name is the name of the file in Parent.
	Name string
	// Depth is 0 for the root.
	Depth int
	// Post is true on the second visit of a directory, after its entries.
	Post bool
	// Err is the error that stopped the walk into a directory: the read of
	// its entries, or its open. The walk visits the directory again with
	// Post and Err, and does not go into it.
	Err error
	// FS and FSName give the file system and the name of the root, for
	// operations on the root by name.
	FS     fs.FS
	FSName string
}

// SkipDir is the error that a visit before the entries of a directory
// returns to skip them.
var SkipDir = errors.New("skip this directory")

// Options holds how a walk goes.
type Options struct {
	// Follow says which links to directories the walk follows.
	Follow Follow
	// Post asks for a visit of each directory after its entries, too.
	Post bool
	// OneFS keeps the walk on the file system of the root.
	OneFS bool
}

// Visit is called for each file. Before the entries of a directory, it can
// return SkipDir. Another error stops the walk and Walk returns it.
type Visit func(e *Entry) error

// Walk walks the tree at the path p, and calls visit for each file. The
// root is visited first, then each entry of a directory, sorted by name,
// and each directory again after its entries when o.Post is set.
func Walk(ctx context.Context, inv *applet.Invocation, p string, o Options, visit Visit) error {
	fsys, name, err := inv.Resolve(p)
	if err != nil {
		return visit(&Entry{Path: p, Err: err})
	}
	info, err := fs.Lstat(fsys, name)
	followed := false
	// A slash or "/." after a link names the directory that the link names, and only
	// a directory can have one.
	slash := applet.NamesDir(p)
	if err == nil && info.Mode()&fs.ModeSymlink != 0 && (o.Follow != Physical || slash) {
		if target, serr := fs.Stat(fsys, name); serr == nil {
			info, followed = target, true
		} else if slash {
			err = serr
		}
	}
	if err == nil && slash && !info.IsDir() {
		err = &fs.PathError{Op: "lstat", Path: p, Err: syscall.ENOTDIR}
	}
	root := &Entry{Path: p, Info: info, FS: fsys, FSName: name, Err: err}
	if err != nil {
		return visit(root)
	}
	if err := visit(root); err != nil || !info.IsDir() {
		if errors.Is(err, SkipDir) {
			err = nil
		}
		return err
	}
	dirName := name
	if followed {
		// The root is a link that the walk follows: open what it names.
		fsys, dirName, err = Target(inv, p)
		if err != nil {
			root.Post, root.Err = true, err
			return visit(root)
		}
	}
	d, err := vfs.OpenDir(fsys, dirName)
	if err != nil {
		root.Post, root.Err = true, err
		return visit(root)
	}
	w := &walker{ctx: ctx, inv: inv, o: o, visit: visit, dev: devOf(info)}
	err = w.dir(d, root)
	d.Close()
	return err
}

// walker holds the state of one walk.
type walker struct {
	ctx   context.Context
	inv   *applet.Invocation
	o     Options
	visit Visit
	// dev is the device of the root, for OneFS.
	dev uint64
	// stack holds the device and the inode of each directory that the walk
	// is in, to find a loop of links with Logical.
	stack [][2]uint64
}

// devOf returns the device of the file that info describes, or 0.
func devOf(info fs.FileInfo) uint64 {
	if st, ok := vfs.StatOf(info); ok {
		return st.Dev
	}
	return 0
}

// id returns the device and the inode of the file that info describes.
func id(info fs.FileInfo) ([2]uint64, bool) {
	key, _, ok := vfs.FileID(info)
	return key, ok
}

// ErrLoop is the error of a directory that a link of a Logical walk makes
// a loop with.
var ErrLoop = errors.New("directory loop")

// dir walks the entries of the open directory d, whose entry is e, and
// visits e again after them when the walk asks for it.
func (w *walker) dir(d vfs.Dir, e *Entry) error {
	if key, ok := id(e.Info); ok {
		w.stack = append(w.stack, key)
		defer func() { w.stack = w.stack[:len(w.stack)-1] }()
	}
	entries, err := d.ReadDir()
	if err != nil {
		e.Post, e.Err = true, err
		return w.visit(e)
	}
	for _, de := range entries {
		if err := w.ctx.Err(); err != nil {
			return err
		}
		if err := w.entry(d, e, de.Name()); err != nil {
			return err
		}
	}
	if !w.o.Post {
		return nil
	}
	e.Post, e.Err = true, nil
	return w.visit(e)
}

// entry visits the entry name of the open directory d, whose entry is
// parent, and walks into it when it is a directory.
func (w *walker) entry(d vfs.Dir, parent *Entry, name string) error {
	info, err := d.Lstat(name)
	child := &Entry{Path: join(parent.Path, name), Info: info, Parent: d, Name: name, Depth: parent.Depth + 1, Err: err}
	if err != nil {
		return w.visit(child)
	}
	link := info.Mode()&fs.ModeSymlink != 0
	var target string
	if link && w.o.Follow == Logical {
		target = child.Path
		if t, err := w.inv.Stat(child.Path); err == nil {
			child.Info, info = t, t
		}
	}
	if err := w.visit(child); err != nil || !info.IsDir() {
		if errors.Is(err, SkipDir) {
			err = nil
		}
		return err
	}
	if w.o.OneFS && devOf(info) != w.dev {
		return nil
	}
	if key, ok := id(info); ok && link {
		for _, k := range w.stack {
			if k == key {
				child.Post, child.Err = true, ErrLoop
				return w.visit(child)
			}
		}
	}
	var sub vfs.Dir
	if link {
		var fsys fs.FS
		var dname string
		fsys, dname, err = Target(w.inv, target)
		if err == nil {
			sub, err = vfs.OpenDir(fsys, dname)
		}
	} else {
		sub, err = d.OpenDir(name)
	}
	if err != nil {
		child.Post, child.Err = true, err
		return w.visit(child)
	}
	err = w.dir(sub, child)
	sub.Close()
	return err
}

// Target returns the file system and the name of the file that the path p
// names after each symbolic link at its end is followed.
func Target(inv *applet.Invocation, p string) (fs.FS, string, error) {
	p = inv.Abs(p)
	for range vfs.MaxLinks {
		fsys, name, err := inv.Resolve(p)
		if err != nil {
			return nil, "", err
		}
		info, err := fs.Lstat(fsys, name)
		if err != nil {
			return nil, "", err
		}
		if info.Mode()&fs.ModeSymlink == 0 {
			return fsys, name, nil
		}
		t, err := fs.ReadLink(fsys, name)
		if err != nil {
			return nil, "", err
		}
		if !path.IsAbs(t) {
			t = path.Join(path.Dir(lastLink(p)), t)
		}
		p = t
	}
	return nil, "", &fs.PathError{Op: "stat", Path: p, Err: syscall.ELOOP}
}

// Root reports whether info describes the root directory "/". When it
// does, Root writes the message of GNU that refuses to go into the
// directory p, which --preserve-root asks for.
func Root(inv *applet.Invocation, p string, info fs.FileInfo) bool {
	if info == nil || !info.IsDir() {
		return false
	}
	root, err := inv.Stat("/")
	if err != nil || !vfs.SameFile(info, root) {
		return false
	}
	RefuseRoot(inv, p)
	return true
}

// RefuseRoot writes that a program does not work on p with -R, because p is
// the root directory.
func RefuseRoot(inv *applet.Invocation, p string) {
	if p == "/" {
		inv.Errorf("it is dangerous to operate recursively on %s", inv.QuoteAlways(p))
	} else {
		inv.Errorf("it is dangerous to operate recursively on %s (same as %s)", inv.QuoteAlways(p), inv.QuoteAlways("/"))
	}
	inv.Errorf("use --no-preserve-root to override this failsafe")
}

// Parent opens the directory that holds the path p, whose name in it is
// path.Base of p. The path to the directory can end in a link.
func Parent(inv *applet.Invocation, p string) (vfs.Dir, error) {
	fsys, name, err := ParentName(inv, p)
	if err != nil {
		return nil, err
	}
	return vfs.OpenDir(fsys, name)
}

// ParentName returns the file system and the name of the directory that holds
// the path p.
func ParentName(inv *applet.Invocation, p string) (fs.FS, string, error) {
	// path.Dir removes "l/.." from a path, which is wrong for a link l.
	dir, _ := path.Split(strings.TrimRight(p, "/"))
	if dir == "" {
		dir = "."
	}
	return Target(inv, dir)
}

// lastLink returns the path p without the slashes and the elements "." at its
// end, which name the directory that a link before them names.
func lastLink(p string) string {
	for {
		t := strings.TrimRight(p, "/")
		if !strings.HasSuffix(t, "/.") {
			return t
		}
		p = t[:len(t)-1]
	}
}

// join returns the path of the entry name under the directory p, as the
// GNU programs print it: "d/x" for "d" and for "d/".
func join(p, name string) string {
	if strings.HasSuffix(p, "/") {
		return p + name
	}
	return p + "/" + name
}
