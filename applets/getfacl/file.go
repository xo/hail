package getfacl

import (
	"errors"
	"io/fs"
	"path"
	"runtime"
	"syscall"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/walk"
	"github.com/xo/hail/vfs"
)

// errNoACLs is the error of a system whose ACLs hail does not read: macOS and
// Windows have lists of another kind. The mode of a file does not show them,
// so hail does not show the mode as if it were all.
var errNoACLs = errors.New("the ACLs of this system are not of POSIX, and hail does not read them")

// file is a file whose ACLs a run reads or changes.
type file struct {
	// path is the path for the output.
	path string
	info fs.FileInfo
	// acls reads and changes the ACLs of the file name. It is nil on a
	// system that has no ACLs, such as OpenBSD.
	acls   vfs.ACLs
	name   string
	follow bool
	// chmod and chown change the file, and follow a link only when follow
	// is true.
	chmod func(mode fs.FileMode) error
	chown func(uid, gid int) error
}

// aclsOf returns the ACLs of fsys, or nil on a system without any.
func aclsOf(fsys any) (vfs.ACLs, error) {
	a, ok := vfs.ACLsOf(fsys)
	if !ok && runtime.GOOS != "openbsd" {
		return nil, errNoACLs
	}
	return a, nil
}

// openFile finds the file p. When physical is true, a link at the end of p is
// an error.
func openFile(inv *applet.Invocation, p string, physical bool) (*file, error) {
	if applet.NamesDir(p) || path.Base(p) == ".." {
		// No link is left at the end of such a path.
		physical = false
	}
	stat := inv.Stat
	if physical {
		stat = inv.Lstat
	}
	info, err := stat(p)
	if err != nil {
		return nil, err
	}
	if info.Mode()&fs.ModeSymlink != 0 {
		return nil, syscall.ELOOP
	}
	fsys, name, err := inv.Resolve(p)
	if err != nil {
		return nil, err
	}
	acls, err := aclsOf(fsys)
	if err != nil {
		return nil, err
	}
	f := &file{path: p, info: info, acls: acls, name: name, follow: !physical}
	if !physical {
		f.chmod = func(mode fs.FileMode) error { return vfs.Chmod(fsys, name, mode) }
		f.chown = func(uid, gid int) error { return vfs.Chown(fsys, name, uid, gid) }
		return f, nil
	}
	// inParent works in the open directory of the file, where a link that
	// takes the place of the file gives an error.
	inParent := func(do func(d vfs.Dir, name string) error) error {
		d, err := walk.Parent(inv, p)
		if err != nil {
			return err
		}
		defer d.Close()
		return do(d, path.Base(p))
	}
	f.chmod = func(mode fs.FileMode) error {
		return inParent(func(d vfs.Dir, name string) error { return d.Chmod(name, mode) })
	}
	f.chown = func(uid, gid int) error {
		return inParent(func(d vfs.Dir, name string) error { return d.Lchown(name, uid, gid) })
	}
	return f, nil
}

// inDir returns the entry name of the open directory d as a file. The name
// "." is d itself. No operation on it follows a link.
func inDir(d vfs.Dir, p, name string, info fs.FileInfo) (*file, error) {
	acls, err := aclsOf(d)
	if err != nil {
		return nil, err
	}
	return &file{
		path: p, info: info, acls: acls, name: name,
		chmod: func(mode fs.FileMode) error { return d.Chmod(name, mode) },
		chown: func(uid, gid int) error { return d.Lchown(name, uid, gid) },
	}, nil
}

// inTree returns the file e of a walk. It follows a link, which only a walk
// that is [walk.Logical] visits.
func inTree(inv *applet.Invocation, e walk.AttrFile) (*file, error) {
	if e.Link {
		return openFile(inv, e.Path, false)
	}
	return inDir(e.In, e.Path, e.Name, e.Info)
}

// noACLs reports whether err says that a file has no ACLs, but only a mode.
func noACLs(err error) bool { return errors.Is(err, syscall.ENOTSUP) }

// get returns the ACL kind of f. A file without an access ACL has the one that
// its mode says.
func (f *file) get(kind vfs.ACLKind) (vfs.ACL, error) {
	var a vfs.ACL
	if f.acls != nil && (kind == vfs.AccessACL || f.info.IsDir()) {
		var err error
		if a, err = f.acls.GetACL(f.name, kind, f.follow); err != nil && !noACLs(err) {
			return nil, err
		}
	}
	if len(a) == 0 && kind == vfs.AccessACL {
		return vfs.ModeACL(f.info.Mode()), nil
	}
	return a, nil
}

// set sets the ACL kind of f to a. On a file system without ACLs, it sets the
// mode when the mode can hold all of a.
func (f *file) set(kind vfs.ACLKind, a vfs.ACL) error {
	err := error(syscall.ENOTSUP)
	if f.acls != nil {
		err = f.acls.SetACL(f.name, kind, a, f.follow)
	}
	switch {
	case !noACLs(err):
		return err
	case kind == vfs.AccessACL && a.Minimal():
		return f.chmod(f.info.Mode()&^fs.ModePerm | a.Mode())
	case kind == vfs.DefaultACL && len(a) == 0:
		return nil
	}
	return err
}

// errText returns the text of err, without its path.
func errText(err error) string {
	switch err = applet.Unwrap(err); err {
	case vfs.ErrOtherACL:
		return "This file system has ACLs of NFSv4, which hail does not read"
	case errors.ErrUnsupported:
		return "The ACLs of this kind of file are not supported on this system"
	}
	return applet.ErrorText(err)
}
