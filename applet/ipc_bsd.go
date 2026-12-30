//go:build darwin || freebsd || netbsd || openbsd

package applet

import (
	"fmt"
	"syscall"
)

// The commands of msgctl, semctl and shmctl that systemIPC sends, from
// <sys/ipc.h> and <sys/sem.h>. They are the same on macOS and the BSD
// systems.
const (
	ipcRmid = 0
	getNCnt = 3
	getPID  = 4
	getVal  = 5
	getZCnt = 7
)

// systemIPC is the part IPC of macOS and the BSD systems. It reaches the
// objects of System V IPC. Each system keeps POSIX objects in its own way,
// so the functions for POSIX message queues fail.
type systemIPC struct{}

// Remove sends IPC_RMID with msgctl, semctl or shmctl.
func (systemIPC) Remove(kind IPCKind, id int) error {
	_, errno := ipcControl(kind, id, 0, ipcRmid)
	return errOf(errno)
}

// errOf returns errno as an error.
func errOf(errno syscall.Errno) error {
	if errno != 0 {
		return errno
	}
	return nil
}

// Semaphore sends GETVAL, GETNCNT, GETZCNT and GETPID with semctl.
func (systemIPC) Semaphore(id, num int) (Semaphore, error) {
	var vals [4]int
	for i, cmd := range [...]int{getVal, getNCnt, getZCnt, getPID} {
		n, errno := ipcControl(IPCSemaphores, id, num, cmd)
		if errno != 0 {
			return Semaphore{}, errno
		}
		vals[i] = n
	}
	return Semaphore{Value: vals[0], NCount: vals[1], ZCount: vals[2], PID: vals[3]}, nil
}

// Make calls msgget, semget or shmget.
func (systemIPC) Make(kind IPCKind, key int32, size uint64, mode uint32) (int, error) {
	if uint64(uintptr(size)) != size {
		return 0, syscall.EINVAL
	}
	id, errno := ipcGet(kind, uintptr(key), uintptr(size), uintptr(mode|ipcCreate|ipcExclusive))
	return id, errOf(errno)
}

// UnlinkQueue fails.
func (systemIPC) UnlinkQueue(string) error {
	return fmt.Errorf("mq_unlink: %w", unsupported)
}

// ipcFile returns the file name of ipcFiles, in the layout of /proc of
// Linux.
func ipcFile(name string) ([]byte, error) {
	kind := ipcFiles[name]
	if name == "sysvipc/msg" || name == "sysvipc/sem" || name == "sysvipc/shm" {
		return ipcObjects(kind)
	}
	b, err := ipcLimits(kind, name)
	if err != nil {
		return nil, fmt.Errorf("reading the limits of System V IPC: %w", err)
	}
	return b, nil
}
