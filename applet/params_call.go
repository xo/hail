//go:build darwin || dragonfly || freebsd || netbsd || openbsd

package applet

import (
	"unsafe"

	"golang.org/x/sys/unix"
)

// This file calls sysctl(3) by the numbers of a parameter.
// golang.org/x/sys/unix only reads a parameter by its name, and cannot list
// the names or set a value.

// paramCall calls sysctl(3) for the numbers mib. It writes the value to old,
// or returns only its size when old is nil, and sets the value set when it
// is not nil.
func paramCall(mib []int32, old, set []byte) (int, error) {
	if len(mib) == 0 {
		return 0, unix.EINVAL
	}
	var oldp, setp unsafe.Pointer
	if len(old) > 0 {
		oldp = unsafe.Pointer(&old[0])
	}
	if len(set) > 0 {
		setp = unsafe.Pointer(&set[0])
	}
	n := uintptr(len(old))
	_, _, e := unix.Syscall6(sysctlTrap, uintptr(unsafe.Pointer(&mib[0])), uintptr(len(mib)),
		uintptr(oldp), uintptr(unsafe.Pointer(&n)), uintptr(setp), uintptr(len(set)))
	if e != 0 {
		return 0, e
	}
	return int(n), nil
}

// getParam returns the value of the parameter mib. set is the value that
// the call also hands to the kernel, as a query of a name needs, or nil.
func getParam(mib []int32, set []byte) ([]byte, error) {
	return readGrowing(func(buf []byte) (int, error) {
		return paramCall(mib, buf, set)
	}, func(err error) bool {
		return err == unix.ENOMEM
	})
}

// setParam sets the parameter mib to data.
func setParam(mib []int32, data []byte) error {
	if _, _, e := setCall(mib, data); e != 0 {
		return e
	}
	return nil
}

// setCall is the call of setParam, with no place for the old value.
func setCall(mib []int32, data []byte) (uintptr, uintptr, unix.Errno) {
	if len(mib) == 0 {
		return 0, 0, unix.EINVAL
	}
	var p unsafe.Pointer
	if len(data) > 0 {
		p = unsafe.Pointer(&data[0])
	}
	return unix.Syscall6(sysctlTrap, uintptr(unsafe.Pointer(&mib[0])), uintptr(len(mib)),
		0, 0, uintptr(p), uintptr(len(data)))
}
