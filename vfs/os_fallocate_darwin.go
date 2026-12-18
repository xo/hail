//go:build darwin

package vfs

import (
	"errors"
	"io/fs"
	"os"
	"unsafe"

	"golang.org/x/sys/unix"
)

// fpunchhole is struct fpunchhole of macOS, the argument of
// fcntl(F_PUNCHHOLE).
type fpunchhole struct {
	flags    uint32
	reserved uint32
	offset   int64
	length   int64
}

// fallocate does what fallocate(2) of Linux does on f, a file of the os
// backend, with fcntl(2) of macOS. It allocates with F_PREALLOCATE, and
// frees a range with F_PUNCHHOLE. It fails with EOPNOTSUPP for the other
// modes.
func fallocate(f File, mode uint32, off, length int64) error {
	of, ok := f.(*os.File)
	if !ok {
		return &fs.PathError{Op: "fallocate", Err: errors.ErrUnsupported}
	}
	var err error
	switch mode {
	case 0, FallocKeepSize:
		err = preallocate(int(of.Fd()), mode, off, length)
	case FallocPunchHole | FallocKeepSize:
		err = punchHole(int(of.Fd()), off, length)
	default:
		err = unix.EOPNOTSUPP
	}
	if err != nil {
		return &fs.PathError{Op: "fallocate", Path: of.Name(), Err: err}
	}
	return nil
}

// preallocate allocates the blocks of the file fd up to off+length, past
// its end, and sets its size to off+length when mode is 0.
func preallocate(fd int, mode uint32, off, length int64) error {
	var st unix.Stat_t
	if err := unix.Fstat(fd, &st); err != nil {
		return err
	}
	end := off + length
	if end <= st.Size {
		return nil
	}
	// F_PEOFPOSMODE counts from the end of the blocks of the file. The
	// bytes between its size and the end of its last block count twice,
	// so it can allocate one block more than it needs.
	fst := unix.Fstore_t{Flags: unix.F_ALLOCATECONTIG | unix.F_ALLOCATEALL, Posmode: unix.F_PEOFPOSMODE, Length: end - st.Size}
	if err := unix.FcntlFstore(uintptr(fd), unix.F_PREALLOCATE, &fst); err != nil {
		fst.Flags = unix.F_ALLOCATEALL
		if err := unix.FcntlFstore(uintptr(fd), unix.F_PREALLOCATE, &fst); err != nil {
			return err
		}
	}
	if mode == 0 {
		return unix.Ftruncate(fd, end)
	}
	return nil
}

// punchHole frees the range of length bytes at off of the file fd, and
// keeps its size. F_PUNCHHOLE takes whole blocks, so the bytes of a block
// that the range only covers in part become zeros, as on Linux.
func punchHole(fd int, off, length int64) error {
	var st unix.Stat_t
	if err := unix.Fstat(fd, &st); err != nil {
		return err
	}
	end := min(off+length, st.Size)
	if off >= end {
		return nil
	}
	bs := int64(st.Blksize)
	if bs <= 0 {
		bs = 4096
	}
	from := (off + bs - 1) / bs * bs
	to := end / bs * bs
	if from >= to {
		return zeroRange(fd, off, end)
	}
	if err := zeroRange(fd, off, from); err != nil {
		return err
	}
	if err := zeroRange(fd, to, end); err != nil {
		return err
	}
	ph := fpunchhole{offset: from, length: to - from}
	for {
		_, _, errno := unix.Syscall(unix.SYS_FCNTL, uintptr(fd), unix.F_PUNCHHOLE, uintptr(unsafe.Pointer(&ph)))
		switch errno {
		case 0:
			return nil
		case unix.EINTR:
			continue
		}
		return errno
	}
}

// zeroRange writes zeros to the bytes from off to end of the file fd.
func zeroRange(fd int, off, end int64) error {
	if off >= end {
		return nil
	}
	zeros := make([]byte, min(end-off, 1<<16))
	for off < end {
		n, err := unix.Pwrite(fd, zeros[:min(end-off, int64(len(zeros)))], off)
		if err == unix.EINTR {
			continue
		}
		if err != nil {
			return err
		}
		off += int64(n)
	}
	return nil
}
