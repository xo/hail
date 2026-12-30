package walk

import (
	"bytes"
	"context"
	"io/fs"
	"slices"
	"strings"
	"syscall"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/vfs"
)

// maxAttrDepth is the number of directories that an [AttrWalk] goes down.
// Each one stays open, so the system stops most walks before.
const maxAttrDepth = 4096

// AttrFile is a file of an [AttrWalk].
type AttrFile struct {
	// Path is the path of the file for the output.
	Path string
	// In is the open directory that holds the file, and Name the name of
	// the file in it. A visitor that works on them stays in the tree when
	// another user puts a link in place of a directory.
	In   vfs.Dir
	Name string
	// Info describes the file, or the directory that a link names when the
	// walk follows it.
	Info fs.FileInfo
	// Link is true for a symbolic link.
	Link bool
}

// AttrWalk walks a tree in the way of -R of the programs of attr and acl, such
// as getfattr and setfacl. It names the entries of "./d" as "d/x", visits a
// directory only when it can open it, and goes into no directory twice on one
// path. It walks with directories that are open, and only a walk that is
// [Logical] follows a link in the tree.
type AttrWalk struct {
	Inv *applet.Invocation
	// Follow says which links to directories the walk follows.
	Follow Follow
	// OneFS keeps the walk on the file system of the root.
	OneFS bool
	// SkipLinks leaves out the links of the tree, unless the walk is
	// [Logical].
	SkipLinks bool
	// KeepDot keeps the "./" at the start of a path, as nftw(3) of C does.
	KeepDot bool
	// Visit is called for each file below the root, before the entries of
	// a directory. Its error stops the walk.
	Visit func(f AttrFile) error
	// Fail is called for each file that the walk cannot read.
	Fail func(path string, err error)
}

// Open opens the directory p of the command line for a walk. It returns
// no directory for another file, and for a link that the walk does not follow.
func (w *AttrWalk) Open(p string) (vfs.Dir, fs.FileInfo, error) {
	info, err := w.Inv.Lstat(p)
	if err != nil {
		// The read of the attributes gives the error.
		return nil, nil, nil
	}
	if info.Mode()&fs.ModeSymlink != 0 {
		if w.Follow == Physical {
			return nil, nil, nil
		}
		if info, err = w.Inv.Stat(p); err != nil {
			// The attributes of a link that names nothing can still show.
			return nil, nil, nil
		}
	}
	if !info.IsDir() {
		return nil, nil, nil
	}
	fsys, name, err := Target(w.Inv, p)
	if err != nil {
		return nil, nil, err
	}
	d, err := vfs.OpenDir(fsys, name)
	return d, info, err
}

// Walk visits the files below the directory p of the command line, which Open
// opened as d, and which info describes. It leaves d open. The error is that of
// Visit or of the context.
func (w *AttrWalk) Walk(ctx context.Context, p string, d vfs.Dir, info fs.FileInfo) error {
	s := &attrWalker{AttrWalk: w}
	if st, ok := vfs.StatOf(info); ok {
		s.dev = st.Dev
	}
	s.path = append(s.path, p...)
	if !strings.HasSuffix(p, "/") {
		s.path = append(s.path, '/')
	}
	if !w.KeepDot {
		s.path = bytes.TrimPrefix(s.path, []byte("./"))
	}
	return s.dir(ctx, d, info)
}

// attrWalker holds the state of one walk.
type attrWalker struct {
	*AttrWalk
	// path is the path of the directory that the walk is in, with a slash
	// at its end, or empty for the working directory.
	path []byte
	// dev is the device of the root, for OneFS.
	dev uint64
	// stack holds the directories that the walk is in, to find a loop of
	// links.
	stack []fs.FileInfo
}

// dir visits the entries of the open directory d, which info describes.
func (w *attrWalker) dir(ctx context.Context, d vfs.Dir, info fs.FileInfo) error {
	entries, err := d.ReadDir()
	if err != nil {
		p := strings.TrimSuffix(string(w.path), "/")
		if p == "" {
			p = "."
		}
		w.Fail(p, err)
		return nil
	}
	w.stack = append(w.stack, info)
	n := len(w.path)
	defer func() { w.stack, w.path = w.stack[:len(w.stack)-1], w.path[:n] }()
	for _, e := range entries {
		if err := ctx.Err(); err != nil {
			return err
		}
		if w.SkipLinks && w.Follow == Physical && e.Type()&fs.ModeSymlink != 0 {
			continue
		}
		w.path = append(w.path[:n], e.Name()...)
		if err := w.entry(ctx, d, e.Name()); err != nil {
			return err
		}
	}
	return nil
}

// entry visits the entry name of the open directory d, and walks into it
// when it is a directory. The path of the walk is that of the entry. As in
// the references, a directory that does not open gets no visit, and a
// loop of links ends at the first directory that the walk is in already. That
// directory gets a visit under the name of a link alone.
func (w *attrWalker) entry(ctx context.Context, d vfs.Dir, name string) error {
	info, err := d.Lstat(name)
	if err != nil {
		w.Fail(string(w.path), err)
		return nil
	}
	link := info.Mode()&fs.ModeSymlink != 0
	if link && w.SkipLinks && w.Follow != Logical {
		return nil
	}
	var sub vfs.Dir
	switch {
	case info.IsDir():
		sub, err = d.OpenDir(name)
	case link && w.Follow == Logical:
		// A logical walk asks to leave the tree here.
		p := string(w.path)
		if t, serr := w.Inv.Stat(p); serr == nil && t.IsDir() {
			info = t
			var fsys fs.FS
			var target string
			if fsys, target, err = Target(w.Inv, p); err == nil {
				sub, err = vfs.OpenDir(fsys, target)
			}
		}
	}
	if err == nil && sub != nil && len(w.stack) >= maxAttrDepth {
		sub.Close()
		err = syscall.ENAMETOOLONG
	}
	if err != nil {
		w.Fail(string(w.path), err)
		return nil
	}
	if sub == nil {
		return w.Visit(AttrFile{Path: string(w.path), In: d, Name: name, Info: info, Link: link})
	}
	defer sub.Close()
	if now, err := sub.Stat(); err == nil {
		info = now
	}
	if st, ok := vfs.StatOf(info); w.OneFS && ok && st.Dev != w.dev {
		return nil
	}
	loop := slices.ContainsFunc(w.stack, func(up fs.FileInfo) bool { return vfs.SameFile(up, info) })
	if loop && !link {
		return nil
	}
	if err := w.Visit(AttrFile{Path: string(w.path), In: d, Name: name, Info: info, Link: link}); err != nil || loop {
		return err
	}
	w.path = append(w.path, '/')
	return w.dir(ctx, sub, info)
}
