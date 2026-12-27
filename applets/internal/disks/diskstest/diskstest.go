// Package diskstest makes a file system in memory whose block devices have a
// content, for the tests of the package disks and of the applets that use it.
// The devices have the files of /sys that Linux gives them.
package diskstest

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"strings"
	"syscall"

	"github.com/xo/hail/vfs"
)

// FS is a file system with devices. Its other files are those of Mem.
type FS struct {
	*vfs.Mem
	devices map[uint64]content
}

// content is what a device holds. err, when it is not nil, is the error of an
// open.
type content struct {
	data io.ReaderAt
	size int64
	err  error
}

// New returns a file system with the folders /dev and /sys/block.
func New() *FS {
	f := &FS{Mem: vfs.NewMemAs(0, 0, nil), devices: map[uint64]content{}}
	f.must(f.mkdir("dev"))
	f.must(f.mkdir("sys/block"))
	f.must(f.mkdir("sys/dev/block"))
	return f
}

// must panics on an error, because a test cannot go on after it.
func (f *FS) must(err error) {
	if err != nil {
		panic(err)
	}
}

// mkdir makes the folder and those above it.
func (f *FS) mkdir(name string) error {
	for i := range len(name) + 1 {
		if i < len(name) && name[i] != '/' {
			continue
		}
		if err := vfs.Mkdir(f.Mem, name[:i], 0o755); err != nil && !errors.Is(err, fs.ErrExist) {
			return err
		}
	}
	return nil
}

// Write writes a file, and makes the folders above it.
func (f *FS) Write(name, data string) {
	if i := strings.LastIndexByte(name, '/'); i > 0 {
		f.must(f.mkdir(name[:i]))
	}
	file, err := vfs.OpenFile(f.Mem, name, vfs.O_WRONLY|vfs.O_CREATE|vfs.O_TRUNC, 0o644)
	f.must(err)
	_, err = file.Write([]byte(data))
	f.must(err)
	f.must(file.Close())
}

// Disk adds the disk name with the number major:minor and the content data.
func (f *FS) Disk(name string, major, minor uint64, data io.ReaderAt, size int64) {
	f.add("sys/block/"+name, name, major, minor, content{data: data, size: size})
	f.Write("sys/block/"+name+"/queue/logical_block_size", "512\n")
}

// Partition adds the partition name of the disk. It starts at the sector start
// of 512 bytes.
func (f *FS) Partition(disk, name string, number int, major, minor, start uint64, data io.ReaderAt, size int64) {
	dir := "sys/block/" + disk + "/" + name
	f.add(dir, name, major, minor, content{data: data, size: size})
	f.Write(dir+"/partition", fmt.Sprintln(number))
	f.Write(dir+"/start", fmt.Sprintln(start))
}

// Deny makes each open of the device fail with EACCES.
func (f *FS) Deny(major, minor uint64) {
	c := f.devices[major<<8|minor]
	c.err = syscall.EACCES
	f.devices[major<<8|minor] = c
}

func (f *FS) add(dir, name string, major, minor uint64, c content) {
	f.devices[major<<8|minor] = c
	f.must(f.mkdir(dir))
	f.must(f.Mem.Mknod("dev/"+name, fs.ModeDevice|0o660, major<<8|minor))
	f.Write(dir+"/dev", fmt.Sprintf("%d:%d\n", major, minor))
	f.Write(dir+"/size", fmt.Sprintln(c.size/512))
	f.must(vfs.Symlink(f.Mem, "../../"+dir[len("sys/"):], fmt.Sprintf("sys/dev/block/%d:%d", major, minor)))
}

// Resolve returns f and the name of the path p in it.
func (f *FS) Resolve(p string) (fs.FS, string, error) {
	_, name, err := f.Mem.Resolve(p)
	return f, name, err
}

// Open opens the file name to read it.
func (f *FS) Open(name string) (fs.File, error) {
	return f.OpenFile(name, vfs.O_RDONLY, 0)
}

// OpenFile opens the file name. A device gives its content.
func (f *FS) OpenFile(name string, flag int, perm fs.FileMode) (vfs.File, error) {
	info, err := fs.Stat(f.Mem, name)
	if err != nil || info.Mode().Type() != fs.ModeDevice {
		return f.Mem.OpenFile(name, flag, perm)
	}
	st, ok := vfs.StatOf(info)
	if !ok {
		return nil, &fs.PathError{Op: "open", Path: name, Err: syscall.ENXIO}
	}
	c, ok := f.devices[st.Rdev]
	switch {
	case !ok:
		// A test made this node itself.
		return f.Mem.OpenFile(name, flag, perm)
	case c.err != nil:
		return nil, &fs.PathError{Op: "open", Path: name, Err: c.err}
	}
	return &device{SectionReader: io.NewSectionReader(c.data, 0, c.size), info: info}, nil
}

// device is an open device.
type device struct {
	*io.SectionReader
	info fs.FileInfo
}

// Stat returns the information of the node of the device.
func (d *device) Stat() (fs.FileInfo, error) { return d.info, nil }

// Write fails, because no test writes a device.
func (d *device) Write([]byte) (int, error) { return 0, syscall.EBADF }

// Close does nothing.
func (d *device) Close() error { return nil }
