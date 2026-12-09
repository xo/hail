package interp

import (
	"io"
	"io/fs"
	"os"
	"path"
	"syscall"
	"time"

	"github.com/xo/hail/vfs"
)

// This file gives an applet that runs in the shell the names of /dev/fd. A
// program that the shell starts opens /dev/stdin, /dev/stdout, /dev/stderr
// and /dev/fd/N as its own descriptors, which are the descriptors of the
// command. An applet in the process of the shell opens the same names
// through appletNamespace, and gets the descriptors of the command, not
// those of hail (W124).

// appletNamespace is the namespace of an applet that runs in the shell. It
// resolves the names of /dev/fd to the descriptors of the table t, and
// every other path as ns does.
type appletNamespace struct {
	ns vfs.Namespace
	t  *fdTable
}

// Resolve returns the file system that holds the absolute path p, and the
// name of p in it. A name of /dev/fd resolves to the descriptor that it
// names. Where the system can open the real descriptor again, as Linux
// does through /proc/self/fd, the name resolves to that file, and the
// applet opens what a child opens. Otherwise it resolves to a file system
// of one file, the descriptor.
func (n appletNamespace) Resolve(p string) (fs.FS, string, error) {
	fd, ok := devFd(path.Clean(p))
	if !ok {
		return n.ns.Resolve(p)
	}
	var f *openFile
	if !n.t.private[fd] {
		f = n.t.get(fd)
	}
	if f != nil {
		if name, ok := reopenName(f); ok {
			return n.ns.Resolve(name)
		}
	}
	d := &descriptorFS{f: f}
	// The name keeps the link of the host, such as /dev/stdin, for
	// Lstat and ReadLink. The name need not exist on the host.
	if host, name, err := n.ns.Resolve(p); err == nil {
		d.host, d.hostName = host, name
	}
	return d, ".", nil
}

// descriptorFS is a file system of one file, ".", which is a descriptor of
// a command. Opening it shares the descriptor, as /dev/fd of the BSDs and
// of macOS shares it.
type descriptorFS struct {
	// f is the open file of the descriptor, or nil when the descriptor
	// is not open.
	f *openFile
	// host holds the name on the host, hostName, or is nil.
	host     fs.FS
	hostName string
}

// check returns the error of the operation op on name, or nil when name is
// the open descriptor.
func (d *descriptorFS) check(op, name string) error {
	switch {
	case name != ".":
		return &fs.PathError{Op: op, Path: name, Err: syscall.ENOENT}
	case d.f == nil:
		return &fs.PathError{Op: op, Path: name, Err: errNotOpen}
	}
	return nil
}

// Open opens the descriptor to read.
func (d *descriptorFS) Open(name string) (fs.File, error) {
	return d.OpenFile(name, vfs.O_RDONLY, 0)
}

// OpenFile opens the descriptor with the access mode of flag. It fails with
// EACCES when the descriptor is not open for that access. The other flags,
// such as O_TRUNC, do nothing, as for /dev/fd of the BSDs.
func (d *descriptorFS) OpenFile(name string, flag int, _ fs.FileMode) (vfs.File, error) {
	if err := d.check("open", name); err != nil {
		return nil, err
	}
	access := flag & (vfs.O_WRONLY | vfs.O_RDWR)
	read, write := access != vfs.O_WRONLY, access != vfs.O_RDONLY
	if read && d.f.r == nil || write && d.f.w == nil {
		return nil, &fs.PathError{Op: "open", Path: name, Err: syscall.EACCES}
	}
	return &descriptorFile{fsys: d, rw: appletFile(d.f), read: read, write: write}, nil
}

// Stat returns the facts of the descriptor. A descriptor without a real
// file of the system, such as a pipe between goroutines of the shell, is a
// named pipe.
func (d *descriptorFS) Stat(name string) (fs.FileInfo, error) {
	if err := d.check("stat", name); err != nil {
		return nil, err
	}
	if d.f.f != nil {
		return d.f.f.Stat()
	}
	return streamInfo{name: path.Base(d.hostName)}, nil
}

// Lstat returns the facts of the name on the host, such as the link
// /dev/stdin, or those of the descriptor when the host has no such name.
func (d *descriptorFS) Lstat(name string) (fs.FileInfo, error) {
	if name == "." && d.host != nil {
		if info, err := fs.Lstat(d.host, d.hostName); err == nil {
			return info, nil
		}
	}
	return d.Stat(name)
}

// ReadLink returns the text of the link of the name on the host.
func (d *descriptorFS) ReadLink(name string) (string, error) {
	if name == "." && d.host != nil {
		return fs.ReadLink(d.host, d.hostName)
	}
	return "", &fs.PathError{Op: "readlink", Path: name, Err: syscall.EINVAL}
}

// descriptorFile is a descriptor of a command that an applet opened. Its
// Close never closes the descriptor of the command.
type descriptorFile struct {
	fsys        *descriptorFS
	rw          io.ReadWriter
	read, write bool
	closed      bool
}

// Read reads from the descriptor.
func (f *descriptorFile) Read(p []byte) (int, error) {
	switch {
	case f.closed:
		return 0, os.ErrClosed
	case !f.read:
		return 0, errBadFd
	}
	return f.rw.Read(p)
}

// Write writes to the descriptor.
func (f *descriptorFile) Write(p []byte) (int, error) {
	switch {
	case f.closed:
		return 0, os.ErrClosed
	case !f.write:
		return 0, errBadFd
	}
	return f.rw.Write(p)
}

// Stat returns the facts of the descriptor.
func (f *descriptorFile) Stat() (fs.FileInfo, error) {
	return f.fsys.Stat(".")
}

// Close ends the use of the file. The descriptor stays open.
func (f *descriptorFile) Close() error {
	if f.closed {
		return os.ErrClosed
	}
	f.closed = true
	return nil
}

// streamInfo gives the facts of a descriptor without a real file of the
// system: a named pipe that holds nothing yet.
type streamInfo struct {
	name string
}

// Name returns the last element of the name of the descriptor.
func (i streamInfo) Name() string { return i.name }

// Size returns 0.
func (streamInfo) Size() int64 { return 0 }

// Mode returns a named pipe that its owner can read and write.
func (streamInfo) Mode() fs.FileMode { return fs.ModeNamedPipe | 0o600 }

// ModTime returns the zero time.
func (streamInfo) ModTime() time.Time { return time.Time{} }

// IsDir returns false.
func (streamInfo) IsDir() bool { return false }

// Sys returns nil.
func (streamInfo) Sys() any { return nil }
