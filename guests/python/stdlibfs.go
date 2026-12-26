//go:build !tinygo && !js && !wasip1

package python

import (
	"io/fs"
	"os"
	"runtime"
	"strings"

	pyfs "github.com/goccy/go-python/fs"
	"github.com/xo/hail/guests/internal/host"
	"github.com/xo/hail/vfs"
)

// stdlibDir is the directory, as the interpreter names it, that holds the
// standard library of CPython. The library stays in memory, so that a start
// writes no file. A host that has this directory does not see it from the
// guest.
const stdlibDir = "/usr/lib/hail/python3.14"

// stdlibFS is the file system of the interpreter: the files of the host,
// with the standard library in memory at stdlibDir. The library cannot be
// changed.
type stdlibFS struct {
	host  pyfs.FS
	lib   pyfs.FS
	zones *zones
}

// newStdlibFS returns the file system of the interpreter.
func newStdlibFS() (*stdlibFS, error) {
	lib, err := pyfs.NewStdlibMemFS()
	if err != nil {
		return nil, err
	}
	z, err := newZones(lib)
	if err != nil {
		return nil, err
	}
	return &stdlibFS{host: hostFS(), lib: lib, zones: z}, nil
}

// hostFS returns the files of the host. go-python does not know the paths
// that the shell uses on Windows, so hail opens them there.
func hostFS() pyfs.FS {
	if runtime.GOOS != "windows" {
		return pyfs.NewHostFS()
	}
	return shellFS{host.FS{NS: vfs.OS()}}
}

// shellFS is [host.FS] in the form that go-python takes.
type shellFS struct {
	host.FS
}

// OpenFile opens the file name.
func (s shellFS) OpenFile(name string, flag int, perm os.FileMode) (pyfs.File, error) {
	f, err := s.FS.OpenFile(name, flag, perm)
	if err != nil {
		return nil, err
	}
	return f, nil
}

// inLib returns the name of name in the standard library, and whether name
// is in it. A name has no leading slash.
func inLib(name string) (string, bool) {
	mount := stdlibDir[1:]
	switch {
	case name == mount:
		return "", true
	case strings.HasPrefix(name, mount+"/"):
		return name[len(mount)+1:], true
	}
	return name, false
}

// readOnly returns the error of a change in the standard library.
func readOnly(op, name string) error {
	return &fs.PathError{Op: op, Path: "/" + name, Err: fs.ErrPermission}
}

func (s *stdlibFS) OpenFile(name string, flag int, perm os.FileMode) (pyfs.File, error) {
	if n, ok := inLib(name); ok {
		if flag&(os.O_WRONLY|os.O_RDWR|os.O_CREATE|os.O_TRUNC|os.O_APPEND) != 0 {
			return nil, readOnly("open", name)
		}
		if err := s.zones.prepare(n, true); err != nil {
			return nil, err
		}
		return s.lib.OpenFile(n, flag, perm)
	}
	return s.host.OpenFile(name, flag, perm)
}

func (s *stdlibFS) Mkdir(name string, perm os.FileMode) error {
	if _, ok := inLib(name); ok {
		return readOnly("mkdir", name)
	}
	return s.host.Mkdir(name, perm)
}

func (s *stdlibFS) Remove(name string) error {
	if _, ok := inLib(name); ok {
		return readOnly("remove", name)
	}
	return s.host.Remove(name)
}

func (s *stdlibFS) Rename(oldName, newName string) error {
	_, oldLib := inLib(oldName)
	_, newLib := inLib(newName)
	if oldLib || newLib {
		return readOnly("rename", oldName)
	}
	return s.host.Rename(oldName, newName)
}

func (s *stdlibFS) Stat(name string) (os.FileInfo, error) {
	if n, ok := inLib(name); ok {
		if err := s.zones.prepare(n, false); err != nil {
			return nil, err
		}
		return s.lib.Stat(n)
	}
	return s.host.Stat(name)
}

func (s *stdlibFS) Lstat(name string) (os.FileInfo, error) {
	if n, ok := inLib(name); ok {
		if err := s.zones.prepare(n, false); err != nil {
			return nil, err
		}
		return s.lib.Lstat(n)
	}
	return s.host.Lstat(name)
}

func (s *stdlibFS) Symlink(oldName, newName string) error {
	if _, ok := inLib(newName); ok {
		return readOnly("symlink", newName)
	}
	return s.host.Symlink(oldName, newName)
}

func (s *stdlibFS) Readlink(name string) (string, error) {
	if n, ok := inLib(name); ok {
		return s.lib.Readlink(n)
	}
	return s.host.Readlink(name)
}

func (s *stdlibFS) Link(oldName, newName string) error {
	_, oldLib := inLib(oldName)
	_, newLib := inLib(newName)
	if oldLib || newLib {
		return readOnly("link", newName)
	}
	return s.host.Link(oldName, newName)
}
