//go:build linux && !wasip2

package vfs

import (
	"encoding/binary"
	"errors"
	"io/fs"
	"os"
	"unsafe"

	"golang.org/x/sys/unix"
)

const (
	// maxDedupe is the length of one call. Btrfs takes no more at once.
	maxDedupe = 16 << 20
	// fiemapCount is the number of extents of one call.
	fiemapCount = 128
	// iocFiemap is FS_IOC_FIEMAP of linux/fs.h.
	iocFiemap = 0xc020660b
)

// osFiles returns a and b as files of the os backend.
func osFiles(op string, a, b File) (x, y *os.File, err error) {
	x, ok1 := a.(*os.File)
	y, ok2 := b.(*os.File)
	if !ok1 || !ok2 {
		return nil, nil, &fs.PathError{Op: op, Err: errors.ErrUnsupported}
	}
	return x, y, nil
}

// dedupe shares the blocks of src with dst.
func dedupe(dst, src File, size int64) (bool, error) {
	d, s, err := osFiles("dedupe", dst, src)
	if err != nil {
		return false, err
	}
	for off := int64(0); off < size; {
		r := unix.FileDedupeRange{
			Src_offset: uint64(off),
			Src_length: uint64(min(size-off, maxDedupe)),
			Info:       []unix.FileDedupeRangeInfo{{Dest_fd: int64(d.Fd()), Dest_offset: uint64(off)}},
		}
		err := unix.IoctlFileDedupeRange(int(s.Fd()), &r)
		if err == nil && r.Info[0].Status < 0 {
			err = unix.Errno(-r.Info[0].Status)
		}
		if err != nil {
			return false, &fs.PathError{Op: "dedupe", Path: d.Name(), Err: err}
		}
		if r.Info[0].Status == unix.FILE_DEDUPE_RANGE_DIFFERS || r.Info[0].Bytes_deduped == 0 {
			return false, nil
		}
		off += int64(min(r.Info[0].Bytes_deduped, r.Src_length))
	}
	return true, nil
}

// sharesBlocks compares the extents of a and b.
func sharesBlocks(a, b File) (bool, error) {
	x, y, err := osFiles("fiemap", a, b)
	if err != nil {
		return false, err
	}
	for start := uint64(0); ; {
		l1, err := extents(x, start)
		if err != nil {
			return false, err
		}
		l2, err := extents(y, start)
		if err != nil {
			return false, err
		}
		same, last := sameExtents(l1, l2)
		if !same || last {
			return same, nil
		}
		e := l1[len(l1)-1]
		if e.logical+e.length <= start {
			return false, nil
		}
		start = e.logical + e.length
	}
}

// extents returns the first extents of f from the offset start on.
func extents(f *os.File, start uint64) ([]extent, error) {
	// A slice of uint64 has the alignment of struct fiemap.
	words := make([]uint64, (fiemapHeader+fiemapCount*fiemapExtent)/8)
	buf := unsafe.Slice((*byte)(unsafe.Pointer(&words[0])), len(words)*8)
	binary.NativeEndian.PutUint64(buf, start)
	binary.NativeEndian.PutUint64(buf[8:], ^uint64(0)-start)
	binary.NativeEndian.PutUint32(buf[16:], fiemapSync)
	binary.NativeEndian.PutUint32(buf[24:], fiemapCount)
	_, _, errno := unix.Syscall(unix.SYS_IOCTL, f.Fd(), iocFiemap, uintptr(unsafe.Pointer(&words[0])))
	if errno != 0 {
		return nil, &fs.PathError{Op: "fiemap", Path: f.Name(), Err: errno}
	}
	return parseExtents(buf), nil
}
