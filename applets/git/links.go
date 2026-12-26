//go:build !tinygo && !js && !wasip1

package git

import (
	"errors"
	"io"
	"io/fs"
	"path"
	"runtime"
	"strings"

	"github.com/go-git/go-git/v6/plumbing/filemode"
	"github.com/go-git/go-git/v6/plumbing/format/index"

	"github.com/xo/hail/vfs"
)

// This file holds what a work tree does with the symbolic links of a
// repository. go-git v6.0.0-beta.2 does not know the setting core.symlinks.
//
// With core.symlinks=false, which is the default on Windows, Git makes no
// link. It writes a plain file that holds the target of the link. The index
// still says that the file is a link, and Git takes the kind of the file
// from there. The folder of a work tree does the same: go-git asks it for a
// link, and gets the plain file as a link.

// maxTarget is the most bytes of a plain file that stands for a link. Linux
// allows 4096 bytes for the target of a link, and Windows 32767 characters.
const maxTarget = 1 << 20

// errTarget is the error of a plain file that is too large to be the target
// of a link.
var errTarget = errors.New("the file is too large for the target of a link")

// wantsLinks reports whether the work tree of r has real links.
func (g *git) wantsLinks(r *repo) bool {
	return g.isTrue(r, "core.symlinks", runtime.GOOS != "windows")
}

// canLink reports whether the file system of the repository dir can have a
// link.
func (g *git) canLink(dir string) bool {
	fsys, name, err := g.inv.Resolve(dir + "/tmp_link")
	if err != nil {
		return false
	}
	if err := vfs.Symlink(fsys, "testing", name); err != nil {
		return false
	}
	fi, err := fs.Lstat(fsys, name)
	_ = vfs.Remove(fsys, name)
	return err == nil && fi.Mode()&fs.ModeSymlink != 0
}

// setLinks tells the folder which files the index idx has as links. When the
// index is stored, it knows more than the folder, which then forgets what
// this run wrote.
func (d *folder) setLinks(idx *index.Index, stored bool) {
	if d == nil || !d.plainLinks {
		return
	}
	links := map[string]bool{}
	for _, e := range idx.Entries {
		if e.Mode == filemode.Symlink {
			links[e.Name] = true
		}
	}
	d.mu.Lock()
	d.links = links
	if stored {
		d.wrote = nil
	}
	d.mu.Unlock()
}

// noteLink says whether the file p, which this run wrote, moved or removed,
// is now a link.
func (d *folder) noteLink(p string, link bool) {
	if !d.plainLinks {
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.wrote == nil {
		d.wrote = map[string]bool{}
	}
	d.wrote[inFolder(p)] = link
}

// isLink reports whether the plain file p stands for a link.
func (d *folder) isLink(p string) bool {
	if !d.plainLinks {
		return false
	}
	p = inFolder(p)
	d.mu.Lock()
	defer d.mu.Unlock()
	if link, ok := d.wrote[p]; ok {
		return link
	}
	return d.links[p]
}

// inFolder returns the name p as the index has it.
func inFolder(p string) string { return strings.TrimPrefix(path.Clean("/"+slash(p)), "/") }

// info returns the information fi of the file p, whose name in the file
// system is name, as go-git gets it: a plain file that stands for a link is
// a link, and the size of a link is the length of its target. go-git gives
// no file of the index the bit to run when core.filemode is false, so the
// files have none either.
func (d *folder) info(p, name string, fi fs.FileInfo) fs.FileInfo {
	switch {
	case fi.Mode().IsRegular() && d.isLink(p):
		return &fileInfo{fi, linkMode, fi.Size()}
	case fi.Mode().IsRegular() && d.noExec && fi.Mode()&0o111 != 0:
		return &fileInfo{fi, fi.Mode() &^ 0o111, fi.Size()}
	case runtime.GOOS == "windows" && fi.Mode()&fs.ModeSymlink != 0:
		// Windows gives a link the size 0
		if target, err := fs.ReadLink(d.fsys, name); err == nil {
			return &fileInfo{fi, linkMode, int64(len(target))}
		}
	}
	return fi
}

// writeLink writes the plain file name, which stands for a link to target.
func (d *folder) writeLink(target, name string) error {
	f, err := vfs.OpenFile(d.fsys, name, vfs.O_WRONLY|vfs.O_CREATE|vfs.O_EXCL|vfs.O_NOFOLLOW, 0o666&^d.umask)
	if err != nil {
		return err
	}
	_, err = io.WriteString(f, target)
	return errors.Join(err, f.Close())
}

// readLink returns the target of the link name, which can be a plain file.
func (d *folder) readLink(p, name string) (string, error) {
	target, err := fs.ReadLink(d.fsys, name)
	if err == nil || !d.isLink(p) {
		return target, err
	}
	f, err := vfs.OpenFile(d.fsys, name, vfs.O_RDONLY|vfs.O_NOFOLLOW, 0)
	if err != nil {
		return "", err
	}
	b, err := io.ReadAll(io.LimitReader(f, maxTarget+1))
	if err := errors.Join(err, f.Close()); err != nil {
		return "", err
	}
	if len(b) > maxTarget {
		return "", &fs.PathError{Op: "readlink", Path: p, Err: errTarget}
	}
	return string(b), nil
}

// linkMode is the mode of a link.
const linkMode = fs.ModeSymlink | 0o777

// fileInfo is the information of a file with another mode and size.
type fileInfo struct {
	fs.FileInfo
	mode fs.FileMode
	size int64
}

func (i *fileInfo) Mode() fs.FileMode { return i.mode }
func (i *fileInfo) Size() int64       { return i.size }

// fileEntry is the entry of a folder for a file or a link, whose name in the
// file system is name.
type fileEntry struct {
	fs.DirEntry
	d       *folder
	p, name string
	link    bool
}

func (e *fileEntry) Type() fs.FileMode {
	if e.link {
		return fs.ModeSymlink
	}
	return e.DirEntry.Type()
}

func (e *fileEntry) Info() (fs.FileInfo, error) {
	fi, err := e.DirEntry.Info()
	if err != nil {
		return nil, err
	}
	return e.d.info(e.p, e.name, fi), nil
}
