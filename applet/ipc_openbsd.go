package applet

import (
	"fmt"
	"runtime"
	"syscall"
	_ "unsafe" // for go:linkname

	"golang.org/x/sys/unix"
)

// OpenBSD lets only its libc make a system call, so the calls go through
// the functions of libc, as golang.org/x/sys/unix makes them.

//go:cgo_import_dynamic libc_msgctl msgctl "libc.so"
//go:cgo_import_dynamic libc_msgget msgget "libc.so"
//go:cgo_import_dynamic libc_semctl semctl "libc.so"
//go:cgo_import_dynamic libc_semget semget "libc.so"
//go:cgo_import_dynamic libc_shmctl shmctl "libc.so"
//go:cgo_import_dynamic libc_shmget shmget "libc.so"

// The addresses of the trampolines in ipc_openbsd.s.
var (
	libc_msgctl_trampoline_addr uintptr
	libc_msgget_trampoline_addr uintptr
	libc_semctl_trampoline_addr uintptr
	libc_semget_trampoline_addr uintptr
	libc_shmctl_trampoline_addr uintptr
	libc_shmget_trampoline_addr uintptr
)

// libcCall calls the C function fn, which returns an int, as
// golang.org/x/sys/unix does. The runtime allows this link.
//
//go:linkname libcCall syscall.syscall6
func libcCall(fn, a1, a2, a3, a4, a5, a6 uintptr) (r1, r2 uintptr, err syscall.Errno)

// ipcControl calls msgctl, semctl or shmctl for the object id with the
// command cmd, which takes no structure. num is the number of a semaphore.
func ipcControl(kind IPCKind, id, num, cmd int) (int, syscall.Errno) {
	var r uintptr
	var errno syscall.Errno
	switch kind {
	case IPCQueue:
		r, _, errno = libcCall(libc_msgctl_trampoline_addr, uintptr(id), uintptr(cmd), 0, 0, 0, 0)
	case IPCSemaphores:
		r, _, errno = libcCall(libc_semctl_trampoline_addr, uintptr(id), uintptr(num), uintptr(cmd), 0, 0, 0)
	default:
		r, _, errno = libcCall(libc_shmctl_trampoline_addr, uintptr(id), uintptr(cmd), 0, 0, 0, 0)
	}
	return int(int32(r)), errno
}

// ipcGet calls msgget, semget or shmget.
func ipcGet(kind IPCKind, key, size, flags uintptr) (int, syscall.Errno) {
	var r uintptr
	var errno syscall.Errno
	switch kind {
	case IPCQueue:
		r, _, errno = libcCall(libc_msgget_trampoline_addr, key, flags, 0, 0, 0, 0)
	case IPCSemaphores:
		r, _, errno = libcCall(libc_semget_trampoline_addr, key, size, flags, 0, 0, 0)
	default:
		r, _, errno = libcCall(libc_shmget_trampoline_addr, key, size, flags, 0, 0, 0)
	}
	return int(int32(r)), errno
}

// ipcInfo returns the structures of the kind kind, from the parameter
// KERN_SYSVIPC_INFO.
func ipcInfo(kind IPCKind) ([]byte, error) {
	const sysvipcInfo = 51
	sub := map[IPCKind]int32{IPCQueue: 1, IPCSemaphores: 2, IPCShared: 3}[kind]
	b, err := getParam([]int32{unix.CTL_KERN, sysvipcInfo, sub}, nil)
	if err != nil {
		return nil, fmt.Errorf("kern.sysvipc_info: %w", err)
	}
	return b, nil
}

// ipcObjects returns the file of the kind kind of /proc/sysvipc.
func ipcObjects(kind IPCKind) ([]byte, error) {
	b, err := ipcInfo(kind)
	if err != nil {
		return nil, err
	}
	return ipcTable(runtime.GOOS, kind, b), nil
}

// ipcLimits returns the file name of /proc/sys/kernel, which holds limits
// of the kind kind.
func ipcLimits(kind IPCKind, name string) ([]byte, error) {
	b, err := ipcInfo(kind)
	if err != nil {
		return nil, err
	}
	return ipcLimit(runtime.GOOS, name, b)
}

// ipcFile makes openbsdSource an ipcSource.
func (openbsdSource) ipcFile(name string) ([]byte, error) {
	return ipcFile(name)
}
