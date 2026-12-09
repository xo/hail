package file

import (
	"errors"
	"io"
	"io/fs"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/vfs"
	"github.com/xo/magic"
)

// files is the file system that magic.DetectFS reads: the files of the
// invocation, through vfs. A relative name is relative to the folder of
// the invocation.
type files struct {
	inv *applet.Invocation
}

// Open opens the file at name to read, without a wait for a writer of a
// FIFO, as libmagic opens it with O_NONBLOCK.
func (f files) Open(name string) (fs.File, error) {
	fl, err := f.inv.OpenFile(name, vfs.O_RDONLY|vfs.O_NONBLOCK, 0)
	if err != nil {
		return nil, glibcError(err)
	}
	r := file{f: fl}
	if ra, ok := fl.(io.ReaderAt); ok {
		return fileAt{file: r, ra: ra}, nil
	}
	return r, nil
}

// Stat returns what DetectFS reads of the file at name, after it follows
// each symbolic link.
func (f files) Stat(name string) (magic.FileInfo, error) {
	fi, err := f.inv.Stat(name)
	if err != nil {
		return magic.FileInfo{}, glibcError(err)
	}
	return info(fi), nil
}

// Lstat returns what DetectFS reads of the file at name, which it does
// not follow.
func (f files) Lstat(name string) (magic.FileInfo, error) {
	fi, err := f.inv.Lstat(name)
	if err != nil {
		return magic.FileInfo{}, glibcError(err)
	}
	return info(fi), nil
}

// ReadLink returns the target of the symbolic link at name.
func (f files) ReadLink(name string) (string, error) {
	fsys, rel, err := f.inv.Resolve(name)
	if err != nil {
		return "", glibcError(err)
	}
	target, err := fs.ReadLink(fsys, rel)
	if err != nil {
		return "", glibcError(err)
	}
	return target, nil
}

// Access returns nil when the user may use the file at name with mode,
// which is magic.AccessWrite or magic.AccessExecute.
func (f files) Access(name string, mode uint32) error {
	fsys, rel, err := f.inv.Resolve(name)
	if err != nil {
		return glibcError(err)
	}
	var m vfs.AccessMode
	if mode&magic.AccessWrite != 0 {
		m |= vfs.AccessWrite
	}
	if mode&magic.AccessExecute != 0 {
		m |= vfs.AccessExec
	}
	return glibcError(vfs.Access(fsys, rel, m))
}

// info returns the mode, the size and the device number of fi.
func info(fi fs.FileInfo) magic.FileInfo {
	i := magic.FileInfo{Mode: fi.Mode(), Size: fi.Size()}
	if st, ok := vfs.StatOf(fi); ok {
		i.Rdev = st.Rdev
	}
	return i
}

// file is a file that DetectFS reads.
type file struct {
	f vfs.File
}

// Stat returns the information of the file.
func (f file) Stat() (fs.FileInfo, error) {
	fi, err := f.f.Stat()
	return fi, glibcError(err)
}

// Read reads from the file.
func (f file) Read(p []byte) (int, error) {
	n, err := f.f.Read(p)
	return n, glibcError(err)
}

// Close closes the file.
func (f file) Close() error {
	return glibcError(f.f.Close())
}

// fileAt is a file that DetectFS can also read at an offset, so that a
// rule can read the end of a large file.
type fileAt struct {
	file
	ra io.ReaderAt
}

// ReadAt reads from the file at the offset off.
func (f fileAt) ReadAt(p []byte, off int64) (int, error) {
	n, err := f.ra.ReadAt(p, off)
	return n, glibcError(err)
}

// textError is an error of the file system, with the text that glibc
// gives for it.
type textError struct {
	text string
}

func (e textError) Error() string {
	return e.text
}

// glibcError returns err with the text that glibc gives for it, as the
// other applets print it. magic prints the text of an error that wraps no
// syscall.Errno as it is. It gives the text of glibc to fs.ErrNotExist and
// fs.ErrPermission, but prints the text of the system for another errno,
// which on Windows is not the text of glibc. io.EOF and
// io.ErrUnexpectedEOF stay as they are, because they end a read.
func glibcError(err error) error {
	if err == nil || errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		return err
	}
	return textError{text: applet.ErrorText(err)}
}
