package applet

import (
	"bytes"
	"errors"
)

// FileLock is a lock on a file, as the system lists it, for lslocks.
type FileLock struct {
	// PID is the process that holds the lock, or -1 when the system names
	// none.
	PID int
	// Type is the kind of the lock, and Mode is READ or WRITE.
	Type, Mode string
	// Major and Minor are the numbers of the device of the file, and Inode
	// is its number.
	Major, Minor uint32
	Inode        uint64
	// Start and End are the first and the last byte. An End of 0 is the end
	// of the file.
	Start, End int64
	// Path is the path of the file, or empty when the system does not know
	// it.
	Path string
}

// FileLocker lists the locks on files. The part Procs of a system that has a
// list, but no file /proc/locks, can be one.
type FileLocker interface {
	// FileLocks returns the locks. It fails with an error that wraps
	// errors.ErrUnsupported when the system has no list.
	FileLocks() ([]FileLock, error)
}

// FileLocks returns the locks of the system.
func (h *hostProcs) FileLocks() ([]FileLock, error) {
	if src, ok := h.src.(FileLocker); ok {
		return src.FileLocks()
	}
	return nil, unsupported
}

// errLockRecord is the error of a list of locks that hail cannot read.
var errLockRecord = errors.New("the list of the locks has a form that hail does not know")

// The offsets in the structure kinfo_lockf of <sys/user.h> of FreeBSD, and
// its numbers for a mode and a kind.
const (
	lockfRW     = 4
	lockfType   = 8
	lockfPID    = 12
	lockfDev    = 24
	lockfFile   = 40
	lockfStart  = 48
	lockfLength = 56
	lockfPath   = 64

	lockfWrite  = 2
	lockfFlock  = 1
	lockfRemote = 3
)

// decodeFreeBSDLocks reads the value of the parameter kern.lockf. Each record
// starts with its own size.
func decodeFreeBSDLocks(b []byte) ([]FileLock, error) {
	var locks []FileLock
	for len(b) > 0 {
		size := record(b).i32(0)
		if size < lockfPath || size > len(b) {
			return nil, errLockRecord
		}
		r := record(b[:size])
		b = b[size:]
		dev := r.u64(lockfDev)
		l := FileLock{
			PID: r.i32(lockfPID), Type: "POSIX", Mode: "READ", Inode: r.u64(lockfFile),
			// The macros major and minor of FreeBSD.
			Major: uint32(dev>>32)&0xffffff00 | uint32(dev>>8)&0xff,
			Minor: uint32(dev>>24)&0xff00 | uint32(dev)&0xffff00ff,
			Start: int64(r.u64(lockfStart)),
		}
		if r.u32(lockfRW) == lockfWrite {
			l.Mode = "WRITE"
		}
		switch r.u32(lockfType) {
		case lockfFlock:
			l.Type, l.PID = "FLOCK", -1
		case lockfRemote:
			// The process runs on another machine, so its number says
			// nothing here.
			l.Type, l.PID = "REMOTE", -1
		}
		if n := int64(r.u64(lockfLength)); n > 0 {
			l.End = l.Start + n - 1
		}
		path, _, _ := bytes.Cut(r[lockfPath:], []byte{0})
		l.Path = string(path)
		locks = append(locks, l)
	}
	return locks, nil
}
