//go:build !tinygo && !js && !wasip1

package git

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"path"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"

	"github.com/go-git/go-billy/v6"
	"github.com/go-git/go-billy/v6/util"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/vfs"
)

// folder is a folder of vfs in the form that go-git takes (D124). Each name
// is relative to the folder, and no name leads out of it with "..".
//
// Each call checks the context of the run first, so that a run that is
// stopped ends at its next step on a file.
type folder struct {
	ctx   context.Context
	umask fs.FileMode
	// root is the absolute path of the folder, in the form of the shell.
	root string
	// fsys holds the folder, and base is its name there.
	fsys fs.FS
	base string
	// guard is true for a work tree. A write then never follows a symbolic
	// link, in the last element of a name or before it. go-git checks this
	// too, and this check does not depend on it.
	guard bool
	// plainLinks is true for a work tree whose links are plain files.
	plainLinks bool
	// noExec is true for a work tree with core.filemode=false, where the
	// bits of a file do not say that it can run.
	noExec bool

	mu sync.Mutex
	// plain is the last folder whose path has no link in it.
	plain string
	// links holds the files that the index has as links, and wrote says of
	// the files that this run changed whether each one is a link.
	links, wrote map[string]bool
	// view holds a file .gitmodules that a read gets in place of the real
	// one, or is nil. See [git.checkoutModules].
	view fs.FS
}

// modulesFile is the file that names the submodules.
const modulesFile = ".gitmodules"

var (
	_ billy.Filesystem = (*folder)(nil)
	_ billy.Chmod      = (*folder)(nil)
)

// errLink is the error of a write through a symbolic link.
var errLink = errors.New("the path goes through a symbolic link")

// newFolder returns the folder at the path p, which does not need to exist.
func newFolder(ctx context.Context, inv *applet.Invocation, p string, guard bool) (*folder, error) {
	fsys, base, err := inv.Resolve(p)
	if err != nil {
		return nil, err
	}
	return &folder{ctx: ctx, umask: inv.Umask, root: inv.Abs(p), fsys: fsys, base: base, guard: guard}, nil
}

// slash returns the name p with the separator "/".
func slash(p string) string {
	if runtime.GOOS == "windows" {
		return strings.ReplaceAll(p, `\`, "/")
	}
	return p
}

// name returns the name of p in the file system of the folder.
func (d *folder) name(op, p string) (string, error) {
	if err := d.ctx.Err(); err != nil {
		return "", err
	}
	s := slash(p)
	for e := range strings.SplitSeq(s, "/") {
		if e == ".." {
			return "", &fs.PathError{Op: op, Path: p, Err: billy.ErrCrossedBoundary}
		}
	}
	return path.Join(d.base, strings.TrimLeft(s, "/")), nil
}

// target returns the name of p for a call that writes, after it checked
// that no folder before p is a symbolic link.
func (d *folder) target(op, p string) (string, error) {
	name, err := d.name(op, p)
	if err != nil || !d.guard || name == d.base {
		return name, err
	}
	dir := path.Dir(name)
	d.mu.Lock()
	defer d.mu.Unlock()
	if dir == d.base || dir == d.plain {
		return name, nil
	}
	rel := strings.TrimPrefix(dir, d.base+"/")
	if d.base == "." {
		rel = dir
	}
	cur := d.base
	for e := range strings.SplitSeq(rel, "/") {
		cur = path.Join(cur, e)
		fi, err := fs.Lstat(d.fsys, cur)
		if errors.Is(err, fs.ErrNotExist) {
			// the rest does not exist, and so is no link
			return name, nil
		}
		if err != nil {
			return "", err
		}
		if fi.Mode()&fs.ModeSymlink != 0 {
			return "", &fs.PathError{Op: op, Path: p, Err: errLink}
		}
	}
	d.plain = dir
	return name, nil
}

// changed forgets the folder that target checked, after a call that can put
// a link in its path.
func (d *folder) changed() {
	d.mu.Lock()
	d.plain = ""
	d.mu.Unlock()
}

func (d *folder) Create(p string) (billy.File, error) {
	return d.OpenFile(p, vfs.O_RDWR|vfs.O_CREATE|vfs.O_TRUNC, 0o666)
}

func (d *folder) Open(p string) (billy.File, error) {
	return d.OpenFile(p, vfs.O_RDONLY, 0)
}

func (d *folder) OpenFile(p string, flag int, perm fs.FileMode) (billy.File, error) {
	// a pack can be renamed or removed while it is open
	flag |= vfs.O_SHARE_DELETE
	if flag&(vfs.O_WRONLY|vfs.O_RDWR|vfs.O_CREATE|vfs.O_TRUNC) == 0 {
		name, err := d.name("open", p)
		if err != nil {
			return nil, err
		}
		fsys := d.fsys
		if d.view != nil && slash(p) == modulesFile {
			fsys, name = d.view, modulesFile
		}
		f, err := vfs.OpenFile(fsys, name, flag, 0)
		if err != nil {
			return nil, err
		}
		return &file{File: f, ctx: d.ctx, name: p}, nil
	}
	name, err := d.target("open", p)
	if err != nil {
		return nil, err
	}
	if d.guard {
		flag |= vfs.O_NOFOLLOW
	}
	f, err := vfs.OpenFile(d.fsys, name, flag, perm&^d.umask)
	if errors.Is(err, fs.ErrNotExist) && flag&vfs.O_CREATE != 0 {
		if err := d.mkdirAll(path.Dir(name), 0o777); err != nil {
			return nil, err
		}
		f, err = vfs.OpenFile(d.fsys, name, flag, perm&^d.umask)
	}
	if err != nil {
		return nil, err
	}
	d.noteLink(p, false)
	return &file{File: f, ctx: d.ctx, name: p}, nil
}

func (d *folder) Stat(p string) (fs.FileInfo, error) {
	name, err := d.name("stat", p)
	if err != nil {
		return nil, err
	}
	return fs.Stat(d.fsys, name)
}

func (d *folder) Lstat(p string) (fs.FileInfo, error) {
	name, err := d.name("lstat", p)
	if err != nil {
		return nil, err
	}
	fi, err := fs.Lstat(d.fsys, name)
	if err != nil {
		return nil, err
	}
	return d.info(p, name, fi), nil
}

func (d *folder) Rename(from, to string) error {
	defer d.changed()
	a, err := d.target("rename", from)
	if err != nil {
		return err
	}
	b, err := d.target("rename", to)
	if err != nil {
		return err
	}
	if err := d.mkdirAll(path.Dir(b), 0o777); err != nil {
		return err
	}
	if err := vfs.Rename(d.fsys, a, b); err != nil {
		return err
	}
	d.noteLink(to, d.isLink(from))
	d.noteLink(from, false)
	return nil
}

func (d *folder) Remove(p string) error {
	defer d.changed()
	name, err := d.target("remove", p)
	if err != nil {
		return err
	}
	if name == d.base {
		return &fs.PathError{Op: "remove", Path: p, Err: billy.ErrBaseDirCannotBeRemoved}
	}
	if err := vfs.Remove(d.fsys, name); err != nil {
		return err
	}
	d.noteLink(p, false)
	return nil
}

func (d *folder) Join(elem ...string) string { return filepath.Join(elem...) }

func (d *folder) TempFile(dir, prefix string) (billy.File, error) {
	return util.TempFile(d, dir, prefix)
}

func (d *folder) ReadDir(p string) ([]fs.DirEntry, error) {
	name, err := d.name("open", p)
	if err != nil {
		return nil, err
	}
	list, err := fs.ReadDir(d.fsys, name)
	for i, e := range list {
		if link := e.Type()&fs.ModeSymlink != 0; link || e.Type().IsRegular() {
			file := path.Join(slash(p), e.Name())
			list[i] = &fileEntry{e, d, file, path.Join(name, e.Name()), link || d.isLink(file)}
		}
	}
	return list, err
}

func (d *folder) MkdirAll(p string, perm fs.FileMode) error {
	name, err := d.target("mkdir", p)
	if err != nil {
		return err
	}
	return d.mkdirAll(name, perm)
}

// mkdirAll makes the folder name and the folders before it.
func (d *folder) mkdirAll(name string, perm fs.FileMode) error {
	fi, err := fs.Stat(d.fsys, name)
	switch {
	case err == nil && fi.IsDir():
		return nil
	case err == nil:
		return &fs.PathError{Op: "mkdir", Path: name, Err: syscall.ENOTDIR}
	case !errors.Is(err, fs.ErrNotExist):
		return err
	}
	if up := path.Dir(name); up != name {
		if err := d.mkdirAll(up, perm); err != nil {
			return err
		}
	}
	err = vfs.Mkdir(d.fsys, name, perm&^d.umask)
	if errors.Is(err, fs.ErrExist) {
		// another call made it, or a link that names nothing is there
		if fi, serr := fs.Stat(d.fsys, name); serr == nil && fi.IsDir() {
			return nil
		}
	}
	return err
}

func (d *folder) Symlink(target, p string) error {
	defer d.changed()
	name, err := d.target("symlink", p)
	if err != nil {
		return err
	}
	if err := d.mkdirAll(path.Dir(name), 0o777); err != nil {
		return err
	}
	if !d.plainLinks {
		return vfs.Symlink(d.fsys, target, name)
	}
	if err := d.writeLink(target, name); err != nil {
		return err
	}
	d.noteLink(p, true)
	return nil
}

func (d *folder) Readlink(p string) (string, error) {
	name, err := d.name("readlink", p)
	if err != nil {
		return "", err
	}
	return d.readLink(p, name)
}

func (d *folder) Chmod(p string, mode fs.FileMode) error {
	name, err := d.target("chmod", p)
	if err != nil {
		return err
	}
	return vfs.Chmod(d.fsys, name, mode)
}

func (d *folder) Chroot(p string) (billy.Filesystem, error) {
	name, err := d.name("chroot", p)
	if err != nil {
		return nil, err
	}
	root := strings.TrimRight(d.root, "/") + "/" + strings.Trim(path.Clean("/"+slash(p)), "/")
	return &folder{ctx: d.ctx, umask: d.umask, root: root, fsys: d.fsys, base: name, guard: d.guard, plainLinks: d.plainLinks, noExec: d.noExec}, nil
}

// Root returns the path of the folder in the form of the system. go-git
// uses it to make one path relative to another.
func (d *folder) Root() string { return hostPath(d.root) }

// hostPath returns the path p of the shell in the form of the system.
func hostPath(p string) string {
	if runtime.GOOS == "windows" {
		return vfs.HostMSYS().NativeBackslash(p)
	}
	return p
}

// file is an open file of a folder.
type file struct {
	vfs.File
	ctx  context.Context
	name string
}

var _ billy.File = (*file)(nil)

// unsupported returns the error of a file that does not have the call op.
func (f *file) unsupported(op string) error {
	return &fs.PathError{Op: op, Path: f.name, Err: errors.ErrUnsupported}
}

func (f *file) Name() string { return f.name }

func (f *file) Read(p []byte) (int, error) {
	if err := f.ctx.Err(); err != nil {
		return 0, err
	}
	return f.File.Read(p)
}

func (f *file) Write(p []byte) (int, error) {
	if err := f.ctx.Err(); err != nil {
		return 0, err
	}
	return f.File.Write(p)
}

func (f *file) ReadAt(p []byte, off int64) (int, error) {
	if err := f.ctx.Err(); err != nil {
		return 0, err
	}
	r, ok := f.File.(io.ReaderAt)
	if !ok {
		return 0, f.unsupported("read")
	}
	return r.ReadAt(p, off)
}

func (f *file) WriteAt(p []byte, off int64) (int, error) {
	if err := f.ctx.Err(); err != nil {
		return 0, err
	}
	w, ok := f.File.(io.WriterAt)
	if !ok {
		return 0, f.unsupported("write")
	}
	return w.WriteAt(p, off)
}

func (f *file) Seek(off int64, whence int) (int64, error) {
	s, ok := f.File.(io.Seeker)
	if !ok {
		return 0, f.unsupported("seek")
	}
	return s.Seek(off, whence)
}

func (f *file) Truncate(size int64) error {
	t, ok := f.File.(interface{ Truncate(size int64) error })
	if !ok {
		return f.unsupported("truncate")
	}
	return t.Truncate(size)
}
