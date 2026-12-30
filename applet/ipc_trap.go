//go:build darwin || freebsd || netbsd

package applet

import (
	"syscall"

	"golang.org/x/sys/unix"
)

// ipcControl calls msgctl, semctl or shmctl for the object id with the
// command cmd, which takes no structure. num is the number of a semaphore.
func ipcControl(kind IPCKind, id, num, cmd int) (int, syscall.Errno) {
	var r uintptr
	var errno syscall.Errno
	switch kind {
	case IPCQueue:
		r, _, errno = unix.Syscall(unix.SYS_MSGCTL, uintptr(id), uintptr(cmd), 0)
	case IPCSemaphores:
		r, _, errno = unix.Syscall6(semctlTrap, uintptr(id), uintptr(num), uintptr(cmd), 0, 0, 0)
	default:
		r, _, errno = unix.Syscall(unix.SYS_SHMCTL, uintptr(id), uintptr(cmd), 0)
	}
	return int(int32(r)), errno
}

// ipcGet calls msgget, semget or shmget.
func ipcGet(kind IPCKind, key, size, flags uintptr) (int, syscall.Errno) {
	var r uintptr
	var errno syscall.Errno
	switch kind {
	case IPCQueue:
		r, _, errno = unix.Syscall(unix.SYS_MSGGET, key, flags, 0)
	case IPCSemaphores:
		r, _, errno = unix.Syscall(unix.SYS_SEMGET, key, size, flags)
	default:
		r, _, errno = unix.Syscall(unix.SYS_SHMGET, key, size, flags)
	}
	return int(int32(r)), errno
}
