package mv

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path"
	"slices"
	"syscall"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/walk"
	"github.com/xo/hail/vfs"
)

// copier copies a tree to another file system, for a move that rename(2)
// cannot make.
type copier struct {
	m   *mover
	ctx context.Context
	sfs fs.FS
	dfs fs.FS
	// links maps the device and the inode of a file with more than one
	// link to the name of its copy, so that the copy keeps the links.
	links map[[2]uint64]string
	// backup is the name of the backup of the target, for -v.
	backup string
}

// across moves the file sname of sfs, the path src, to dname of dfs, the
// path dest, on another file system. It copies the tree, and then removes
// it, as GNU mv does. exists is true when dest exists, and backupName is the
// name of its backup, or "". It reports whether
// it passed.
func (m *mover) across(ctx context.Context, sfs fs.FS, sname, src string, dfs fs.FS, dname, dest string, exists bool, backupName string) bool {
	inv := m.inv
	if exists {
		err := error(syscall.EINVAL)
		if !dots(dest) {
			err = vfs.Remove(dfs, dname)
		}
		if err != nil {
			inv.Errorf("inter-device move failed: %s to %s; unable to remove target: %s",
				inv.QuoteAlways(src), inv.QuoteAlways(dest), applet.ErrorText(applet.Unwrap(err)))
			return false
		}
	}
	c := &copier{m: m, ctx: ctx, sfs: sfs, dfs: dfs, links: m.links, backup: backupName}
	if !c.copy(sname, src, dname, dest) {
		return false
	}
	if dots(src) {
		inv.Errorf("refusing to remove '.' or '..' directory: skipping %s", inv.QuoteAlways(src))
		return false
	}
	parent, err := walk.Parent(inv, src)
	if err != nil {
		inv.Errorf("cannot remove %s: %s", inv.QuoteAlways(src), applet.ErrorText(applet.Unwrap(err)))
		return false
	}
	defer parent.Close()
	return m.remove(ctx, parent, path.Base(sname), src)
}

// copy copies the file sname, the path src, to dname, the path dest, and
// each file in it. It reports whether it passed.
func (c *copier) copy(sname, src, dname, dest string) bool {
	inv := c.m.inv
	q := inv.QuoteAlways
	if c.ctx.Err() != nil {
		return false
	}
	info, err := fs.Lstat(c.sfs, sname)
	if err != nil {
		inv.Errorf("cannot stat %s: %s", q(src), applet.ErrorText(applet.Unwrap(err)))
		return false
	}
	st, hasStat := vfs.StatOf(info)
	m := info.Mode()
	switch {
	case m.IsDir():
		if err := vfs.Mkdir(c.dfs, dname, 0o700); err != nil {
			inv.Errorf("cannot create directory %s: %s", q(dest), applet.ErrorText(applet.Unwrap(err)))
			return false
		}
		if c.m.verbose {
			fmt.Fprintf(inv.Stdout, "created directory %s\n", q(dest))
			c.backup = ""
		}
		entries, err := readdir(c.sfs, sname)
		if err != nil {
			inv.Errorf("cannot access %s: %s", q(src), applet.ErrorText(applet.Unwrap(err)))
			return false
		}
		// GNU mv copies the entries in the order of their inodes, and
		// keeps the order of readdir(3) for one inode.
		inodes := make(map[string]uint64, len(entries))
		for _, e := range entries {
			if i, err := e.Info(); err == nil {
				if est, ok := vfs.StatOf(i); ok {
					inodes[e.Name()] = est.Ino
				}
			}
		}
		slices.SortStableFunc(entries, func(a, b fs.DirEntry) int {
			ia, ib := inodes[a.Name()], inodes[b.Name()]
			switch {
			case ia < ib:
				return -1
			case ia > ib:
				return 1
			}
			return 0
		})
		ok := true
		for _, e := range entries {
			n := e.Name()
			if !c.copy(path.Join(sname, n), join(src, n), path.Join(dname, n), join(dest, n)) {
				ok = false
			}
		}
		if !ok {
			return false
		}
	case m&fs.ModeSymlink != 0:
		text, err := fs.ReadLink(c.sfs, sname)
		if err == nil {
			err = vfs.Symlink(c.dfs, text, dname)
		}
		if err != nil {
			inv.Errorf("cannot create symbolic link %s: %s", q(dest), applet.ErrorText(applet.Unwrap(err)))
			return false
		}
	case hasStat && !m.IsDir() && c.links[[2]uint64{st.Dev, st.Ino}] != "":
		if err := vfs.Link(c.dfs, c.links[[2]uint64{st.Dev, st.Ino}], dname); err != nil {
			inv.Errorf("cannot create hard link %s: %s", q(dest), applet.ErrorText(applet.Unwrap(err)))
			return false
		}
		// GNU mv does not report a link that it makes.
		return true
	case m.IsRegular():
		if !c.data(sname, src, dname, dest) {
			return false
		}
	default:
		var rdev uint64
		if hasStat {
			rdev = st.Rdev
		}
		if err := vfs.Mknod(c.dfs, dname, m&(fs.ModeType|fs.ModePerm), rdev); err != nil {
			inv.Errorf("cannot create special file %s: %s", q(dest), applet.ErrorText(applet.Unwrap(err)))
			return false
		}
	}
	if hasStat && st.Nlink > 1 && !m.IsDir() {
		c.links[[2]uint64{st.Dev, st.Ino}] = dname
	}
	c.keep(info, dname, dest)
	if !m.IsDir() {
		c.verbose(src, dest)
	}
	return true
}

// readdir returns the entries of the directory name of fsys in the order
// that readdir(3) gives.
func readdir(fsys fs.FS, name string) ([]fs.DirEntry, error) {
	d, err := vfs.OpenDir(fsys, name)
	if errors.Is(err, errors.ErrUnsupported) {
		return fs.ReadDir(fsys, name)
	}
	if err != nil {
		return nil, err
	}
	defer d.Close()
	entries, err := d.ReadDir()
	if err != nil {
		return nil, err
	}
	// The entries give the kind that readdir gives. mv needs the inode of
	// each, so it reads it while the directory is open.
	for i, e := range entries {
		if info, err := e.Info(); err == nil {
			entries[i] = fs.FileInfoToDirEntry(info)
		}
	}
	return entries, nil
}

// verbose reports the copy of src to dest with -v.
func (c *copier) verbose(src, dest string) {
	if !c.m.verbose {
		return
	}
	q := c.m.inv.QuoteAlways
	fmt.Fprintf(c.m.inv.Stdout, "copied %s -> %s", q(src), q(dest))
	if c.backup != "" {
		// Only the first copy, of the operand, replaces a file.
		fmt.Fprintf(c.m.inv.Stdout, " (backup: %s)", q(c.backup))
		c.backup = ""
	}
	fmt.Fprintln(c.m.inv.Stdout)
}

// data copies the bytes of the regular file sname to the new file dname.
func (c *copier) data(sname, src, dname, dest string) bool {
	inv := c.m.inv
	q := inv.QuoteAlways
	in, err := c.sfs.Open(sname)
	if err != nil {
		inv.Errorf("cannot open %s for reading: %s", q(src), applet.ErrorText(applet.Unwrap(err)))
		return false
	}
	defer in.Close()
	out, err := vfs.OpenFile(c.dfs, dname, vfs.O_WRONLY|vfs.O_CREATE|vfs.O_EXCL, 0o600)
	if err != nil {
		inv.Errorf("cannot create regular file %s: %s", q(dest), applet.ErrorText(applet.Unwrap(err)))
		return false
	}
	_, err = io.Copy(out, in)
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		inv.Errorf("error writing %s: %s", q(dest), applet.ErrorText(applet.Unwrap(err)))
		return false
	}
	return true
}

// keep gives the copy dname the owner, the mode and the times of the file
// that info describes, as far as the system allows. A user who is not root
// cannot give a file to another user, and GNU mv then keeps the group if it
// can, and drops the bits of set-user-ID and set-group-ID.
func (c *copier) keep(info fs.FileInfo, dname, dest string) {
	st, ok := vfs.StatOf(info)
	link := info.Mode()&fs.ModeSymlink != 0
	if ok {
		if err := vfs.Lchown(c.dfs, dname, st.UID, st.GID); err != nil {
			_ = vfs.Lchown(c.dfs, dname, -1, st.GID)
		}
	}
	if !link {
		perm := info.Mode() & (fs.ModePerm | fs.ModeSetuid | fs.ModeSetgid | fs.ModeSticky)
		if ok {
			if dst, err := fs.Lstat(c.dfs, dname); err == nil {
				if d, dok := vfs.StatOf(dst); dok && (d.UID != st.UID || d.GID != st.GID) {
					perm &^= fs.ModeSetuid | fs.ModeSetgid
				}
			}
		}
		if err := vfs.Chmod(c.dfs, dname, perm); err != nil {
			c.m.inv.Errorf("failed to preserve permissions for %s: %s", c.m.inv.QuoteAlways(dest), applet.ErrorText(applet.Unwrap(err)))
		}
	}
	if ok {
		err := vfs.Chtimes(c.dfs, dname, st.Atime, st.Mtime, false)
		if err != nil && !errors.Is(err, errors.ErrUnsupported) {
			c.m.inv.Errorf("failed to preserve times for %s: %s", c.m.inv.QuoteAlways(dest), applet.ErrorText(applet.Unwrap(err)))
		}
	}
}

// remove removes the entry name of the open directory parent, the path p,
// and each file in it, in the order that readdir(3) gives, as GNU mv does
// after a copy. It reports whether it passed.
func (m *mover) remove(ctx context.Context, parent vfs.Dir, name, p string) bool {
	inv := m.inv
	if ctx.Err() != nil {
		return false
	}
	info, err := parent.Lstat(name)
	if err != nil {
		inv.Errorf("cannot remove %s: %s", inv.QuoteAlways(p), applet.ErrorText(applet.Unwrap(err)))
		return false
	}
	if info.IsDir() {
		d, err := parent.OpenDir(name)
		if err != nil {
			inv.Errorf("cannot remove %s: %s", inv.QuoteAlways(p), applet.ErrorText(applet.Unwrap(err)))
			return false
		}
		entries, err := d.ReadDir()
		ok := err == nil
		for _, e := range entries {
			if !m.remove(ctx, d, e.Name(), join(p, e.Name())) {
				ok = false
			}
		}
		d.Close()
		if !ok {
			if err != nil {
				inv.Errorf("cannot remove %s: %s", inv.QuoteAlways(p), applet.ErrorText(applet.Unwrap(err)))
			}
			return false
		}
	}
	if err := parent.Remove(name, info.IsDir()); err != nil {
		inv.Errorf("cannot remove %s: %s", inv.QuoteAlways(p), applet.ErrorText(applet.Unwrap(err)))
		return false
	}
	if m.verbose {
		what := "removed"
		if info.IsDir() {
			what = "removed directory"
		}
		fmt.Fprintf(inv.Stdout, "%s %s\n", what, inv.QuoteAlways(p))
	}
	return true
}
