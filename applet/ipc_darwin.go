package applet

import (
	"errors"
	"fmt"
	"runtime"
	"unsafe"

	"golang.org/x/sys/unix"
)

// semctlTrap is the number of the system call of semctl.
const semctlTrap = unix.SYS_SEMCTL

// ipcsCommand is the structure IPCS_command of <sys/ipcs.h>, with which
// ipcs of macOS asks for the limits, or for one object after another.
type ipcsCommand struct {
	magic, op, cursor, size int32
	data                    unsafe.Pointer
}

// ipcAsk sends the operation op of the kind kind, and returns the structure
// of size bytes that the kernel writes, and the next cursor.
func ipcAsk(kind IPCKind, op, cursor int32, size int) (b []byte, next int32, err error) {
	name := map[IPCKind]string{
		IPCQueue: "kern.sysv.ipcs.msg", IPCSemaphores: "kern.sysv.ipcs.sem", IPCShared: "kern.sysv.ipcs.shm",
	}[kind]
	mib, err := nameMIB(name)
	if err != nil {
		return nil, 0, err
	}
	b = make([]byte, size)
	// The operations of each kind are at their own bits: 1 and 2 for
	// segments, 0x10 and 0x20 for semaphores, 0x100 and 0x200 for queues.
	op <<= map[IPCKind]int32{IPCShared: 0, IPCSemaphores: 4, IPCQueue: 8}[kind]
	c := &ipcsCommand{magic: 1, op: op, cursor: cursor, size: int32(size), data: unsafe.Pointer(&b[0])}
	cmd := unsafe.Slice((*byte)(unsafe.Pointer(c)), unsafe.Sizeof(*c))
	_, err = paramCall(mib, cmd, cmd)
	runtime.KeepAlive(b)
	if err != nil {
		return nil, 0, fmt.Errorf("%s: %w", name, err)
	}
	return b, c.cursor, nil
}

// maxIPC is the most objects of a kind that ipcObjects reads. An ID has 16
// bits for the index.
const maxIPC = 1 << 16

// ipcObjects returns the file of the kind kind of /proc/sysvipc. The kernel
// gives the object at the cursor or after it, and sets the cursor to the one
// after that object. It fails with ENOENT or ERANGE after the last one.
func ipcObjects(kind IPCKind) ([]byte, error) {
	l := ipcLayouts[runtime.GOOS][kind]
	table := ipcHeader(kind)
	for cursor := int32(0); cursor < maxIPC; {
		b, next, err := ipcAsk(kind, 2, cursor, l.size)
		switch {
		case errors.Is(err, unix.ENOENT), errors.Is(err, unix.ERANGE):
			return table, nil
		case err != nil:
			return nil, err
		case next <= cursor:
			return table, nil
		}
		table = l.ipcEntry(table, kind, int(next-1), b)
		cursor = next
	}
	return table, nil
}

// ipcLimits returns the file name of /proc/sys/kernel, which holds limits
// of the kind kind.
func ipcLimits(kind IPCKind, name string) ([]byte, error) {
	size := map[IPCKind]int{IPCQueue: 6 * 4, IPCSemaphores: 10 * 4, IPCShared: 5 * 8}[kind]
	b, _, err := ipcAsk(kind, 1, 0, size)
	if err != nil {
		return nil, err
	}
	return ipcLimit(runtime.GOOS, name, b)
}

// ipcFile makes darwinSource an ipcSource.
func (darwinSource) ipcFile(name string) ([]byte, error) {
	return ipcFile(name)
}
