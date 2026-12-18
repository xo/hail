//go:build netbsd || windows

package applet

import (
	"io"
	"io/fs"
	"os"
	"syscall"

	"github.com/xo/hail/vfs"
)

// NetBSD reads a directory that is open as a file, and gives its raw
// entries. Windows fails the read with ERROR_INVALID_FUNCTION, which reads
// as "Incorrect function". Linux fails it with EISDIR, as the file system
// in memory does, and the applets follow Linux. A directory that an applet
// opens to read is a dirFile, whose reads fail in the same way.

// dirFile is a directory of the system that is open to read.
type dirFile struct {
	*os.File
	path string
}

// err returns the error of a read of f.
func (f dirFile) err() error {
	return &fs.PathError{Op: "read", Path: f.path, Err: syscall.EISDIR}
}

// Read fails with EISDIR.
func (f dirFile) Read([]byte) (int, error) {
	return 0, f.err()
}

// ReadAt fails with EISDIR.
func (f dirFile) ReadAt([]byte, int64) (int, error) {
	return 0, f.err()
}

// WriteTo fails with EISDIR. Without it, io.Copy would read through the
// WriteTo of the [*os.File].
func (f dirFile) WriteTo(io.Writer) (int64, error) {
	return 0, f.err()
}

// guardDir returns the file f, opened at the path p with the flags flag,
// as a dirFile when it is a directory of the system that is open to read
// only.
func guardDir(f vfs.File, p string, flag int) vfs.File {
	if flag&(vfs.O_WRONLY|vfs.O_RDWR) != 0 {
		return f
	}
	of, ok := f.(*os.File)
	if !ok {
		return f
	}
	if fi, err := of.Stat(); err != nil || !fi.IsDir() {
		return f
	}
	return dirFile{File: of, path: p}
}
