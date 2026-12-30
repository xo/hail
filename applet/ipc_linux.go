//go:build linux && !wasip2

package applet

import (
	"encoding/binary"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/unix"
)

// The commands of msgctl, semctl and shmctl that systemIPC sends. They are
// the same on every kind of Linux.
const (
	ipcRmid = 0
	ipcStat = 2
	ipc64   = 0x100
	getPID  = 11
	getVal  = 12
	getNCnt = 14
	getZCnt = 15
)

// systemIPC is the part IPC of Linux.
type systemIPC struct{}

// Remove sends IPC_RMID with msgctl, semctl or shmctl.
func (systemIPC) Remove(kind IPCKind, id int) error {
	var err syscall.Errno
	switch kind {
	case IPCQueue:
		_, _, err = unix.Syscall(unix.SYS_MSGCTL, uintptr(id), ipcRmid, 0)
	case IPCSemaphores:
		_, _, err = unix.Syscall6(unix.SYS_SEMCTL, uintptr(id), 0, ipcRmid, 0, 0, 0)
	default:
		_, _, err = unix.Syscall(unix.SYS_SHMCTL, uintptr(id), ipcRmid, 0)
	}
	if err != 0 {
		return err
	}
	return nil
}

// Semaphore sends GETVAL, GETNCNT, GETZCNT and GETPID with semctl.
func (systemIPC) Semaphore(id, num int) (Semaphore, error) {
	var vals [4]int
	for i, cmd := range [...]uintptr{getVal, getNCnt, getZCnt, getPID} {
		r, _, err := unix.Syscall6(unix.SYS_SEMCTL, uintptr(id), uintptr(num), cmd, 0, 0, 0)
		if err != 0 {
			return Semaphore{}, err
		}
		vals[i] = int(int32(r))
	}
	return Semaphore{Value: vals[0], NCount: vals[1], ZCount: vals[2], PID: vals[3]}, nil
}

// UnlinkQueue calls mq_unlink, which takes the name without its "/".
func (systemIPC) UnlinkQueue(name string) error {
	p, err := queueName(name)
	if err != nil {
		return err
	}
	_, _, errno := unix.Syscall(unix.SYS_MQ_UNLINK, uintptr(unsafe.Pointer(p)), 0, 0)
	if errno != 0 {
		return errno
	}
	return nil
}

// QueueBytes sends IPC_STAT with msgctl and reads msg_qbytes out of the
// struct msqid64_ds. The struct starts with the struct ipc64_perm. On a
// system of 64 bits three times and two counts come before msg_qbytes. On a
// system of 32 bits each time takes two words, so eight words come before
// it.
func (systemIPC) QueueBytes(id int) (uint64, error) {
	var buf [64]uint64
	if errno := msgStat(id, &buf); errno != 0 {
		return 0, errno
	}
	b := unsafe.Slice((*byte)(unsafe.Pointer(&buf[0])), len(buf)*8)
	word := int(unsafe.Sizeof(uintptr(0)))
	off := int(unsafe.Sizeof(unix.SysvIpcPerm{}))
	if word == 8 {
		return binary.NativeEndian.Uint64(b[off+5*8:]), nil
	}
	return uint64(binary.NativeEndian.Uint32(b[off+8*4:])), nil
}

// msgStat sends IPC_STAT for the queue id with msgctl into buf, in the form
// of the struct msqid64_ds. Some kinds of Linux, such as arm and mips of 32
// bits, give that form only for the command with the flag IPC_64. The
// others refuse the flag with EINVAL, so msgStat then sends the command
// without it.
func msgStat(id int, buf *[64]uint64) syscall.Errno {
	p := uintptr(unsafe.Pointer(&buf[0]))
	_, _, errno := unix.Syscall(unix.SYS_MSGCTL, uintptr(id), ipcStat|ipc64, p)
	if errno == syscall.EINVAL {
		_, _, errno = unix.Syscall(unix.SYS_MSGCTL, uintptr(id), ipcStat, p)
	}
	return errno
}

// Make calls msgget, semget or shmget.
func (systemIPC) Make(kind IPCKind, key int32, size uint64, mode uint32) (int, error) {
	var id uintptr
	var errno syscall.Errno
	k, flags := uintptr(uint32(key)), uintptr(mode|ipcCreate|ipcExclusive)
	switch kind {
	case IPCQueue:
		id, _, errno = unix.Syscall(unix.SYS_MSGGET, k, flags, 0)
	case IPCSemaphores:
		id, _, errno = unix.Syscall(unix.SYS_SEMGET, k, uintptr(size), flags)
	default:
		if uint64(uintptr(size)) != size {
			return 0, syscall.EINVAL
		}
		id, _, errno = unix.Syscall(unix.SYS_SHMGET, k, uintptr(size), flags)
	}
	if errno != 0 {
		return 0, errno
	}
	return int(int32(id)), nil
}

// queueName returns the name of a POSIX queue as the calls of the kernel
// take it, without its "/".
func queueName(name string) (*byte, error) {
	if !strings.HasPrefix(name, "/") {
		return nil, syscall.EINVAL
	}
	return unix.BytePtrFromString(name[1:])
}

// openQueue calls mq_open for the queue name.
func openQueue(name string, flags int, mode uint32) (int, error) {
	p, err := queueName(name)
	if err != nil {
		return -1, err
	}
	fd, _, errno := unix.Syscall6(unix.SYS_MQ_OPEN, uintptr(unsafe.Pointer(p)), uintptr(flags|unix.O_CLOEXEC), uintptr(mode), 0, 0, 0)
	if errno != 0 {
		return -1, errno
	}
	return int(fd), nil
}

// MakeQueue makes the queue with the limits that the system gives a new
// queue.
func (systemIPC) MakeQueue(name string, mode uint32) error {
	fd, err := openQueue(name, unix.O_RDWR|unix.O_CREAT, mode)
	if err != nil {
		return err
	}
	return unix.Close(fd)
}

// QueueMessages reads mq_curmsgs, the fourth number of the struct mq_attr.
func (systemIPC) QueueMessages(name string) (int64, error) {
	fd, err := openQueue(name, unix.O_RDONLY|unix.O_NONBLOCK, 0)
	if err != nil {
		return 0, err
	}
	defer unix.Close(fd)
	// The struct has eight numbers of the type long.
	var attr [8]int
	_, _, errno := unix.Syscall(unix.SYS_MQ_GETSETATTR, uintptr(fd), 0, uintptr(unsafe.Pointer(&attr[0])))
	if errno != 0 {
		return 0, errno
	}
	return int64(attr[3]), nil
}
