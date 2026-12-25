package applet

import (
	"errors"
	"fmt"
	"runtime"
	"syscall"
	"unsafe"

	"github.com/xo/hail/vfs"
)

// macOS keeps its users in Open Directory, and only the accounts of the
// system in /etc/passwd and /etc/group. This file asks the C library for the
// others, as procs_darwin.go asks libSystem, without cgo (W227).

//go:cgo_import_dynamic libc_getpwnam_r getpwnam_r "/usr/lib/libSystem.B.dylib"
//go:cgo_import_dynamic libc_getpwuid_r getpwuid_r "/usr/lib/libSystem.B.dylib"
//go:cgo_import_dynamic libc_getgrnam_r getgrnam_r "/usr/lib/libSystem.B.dylib"
//go:cgo_import_dynamic libc_getgrgid_r getgrgid_r "/usr/lib/libSystem.B.dylib"
//go:cgo_import_dynamic libc_getgrouplist getgrouplist "/usr/lib/libSystem.B.dylib"
//go:cgo_import_dynamic libc_getlogin_r getlogin_r "/usr/lib/libSystem.B.dylib"

// The addresses of the trampolines in users_darwin.s.
var (
	libc_getpwnam_r_trampoline_addr   uintptr
	libc_getpwuid_r_trampoline_addr   uintptr
	libc_getgrnam_r_trampoline_addr   uintptr
	libc_getgrgid_r_trampoline_addr   uintptr
	libc_getgrouplist_trampoline_addr uintptr
	libc_getlogin_r_trampoline_addr   uintptr
)

// The sizes of the buffer for the strings of an entry. A group with many
// members needs more than the first one.
const (
	minEntrySize = 4 << 10
	maxEntrySize = 4 << 20
)

// systemUsers returns the part Users of the system.
func systemUsers() Users {
	return &darwinUsers{FileUsers{FS: vfs.OS()}}
}

// darwinUsers is the part Users of macOS. It reads the files first, and then
// asks the C library.
type darwinUsers struct {
	FileUsers
}

// entry calls the function fn, one of getpwnam_r and its family, with the
// name or the number key. It returns the structure of size bytes and the
// buffer that its pointers point into.
func entry(fn, key uintptr, size int) ([]byte, cMemory, error) {
	for n := minEntrySize; n <= maxEntrySize; n *= 4 {
		// The structure holds pointers, so it must be aligned to 8 bytes.
		st := make([]uint64, size/8)
		buf := make([]byte, n)
		found := new(uintptr)
		r, _, _ := syscall_syscall6(fn, key, uintptr(unsafe.Pointer(unsafe.SliceData(st))),
			uintptr(unsafe.Pointer(unsafe.SliceData(buf))), uintptr(n), uintptr(unsafe.Pointer(found)), 0)
		switch errno := syscall.Errno(uint32(r)); {
		case errno == syscall.ERANGE:
			continue
		case errno == syscall.EINTR:
			n /= 4
			continue
		case errno != 0 && errno != syscall.ENOENT && errno != syscall.ESRCH:
			return nil, cMemory{}, errno
		case *found == 0:
			return nil, cMemory{}, ErrNotFound
		}
		mem := cMemory{buf: buf, base: uint64(uintptr(unsafe.Pointer(unsafe.SliceData(buf))))}
		return unsafe.Slice((*byte)(unsafe.Pointer(unsafe.SliceData(st))), size), mem, nil
	}
	return nil, cMemory{}, syscall.ERANGE
}

// lookup calls byName with name, or byNumber with id when byID is true.
func lookup(byName, byNumber uintptr, name string, id int, byID bool, size int) ([]byte, cMemory, error) {
	if byID {
		return entry(byNumber, uintptr(uint32(id)), size)
	}
	p, err := syscall.BytePtrFromString(name)
	if err != nil {
		// No name holds a NUL.
		return nil, cMemory{}, ErrNotFound
	}
	st, mem, err := entry(byName, uintptr(unsafe.Pointer(p)), size)
	runtime.KeepAlive(p)
	return st, mem, err
}

// LookupUser finds a user in /etc/passwd or in Open Directory.
func (u *darwinUsers) LookupUser(name string, uid int, byID bool) (User, error) {
	usr, err := u.FileUsers.LookupUser(name, uid, byID)
	if !errors.Is(err, ErrNotFound) {
		return usr, err
	}
	st, mem, err := lookup(libc_getpwnam_r_trampoline_addr, libc_getpwuid_r_trampoline_addr, name, uid, byID, passwdSize)
	if err != nil {
		return User{}, fmt.Errorf("user database: %w", err)
	}
	return decodePasswd(st, mem), nil
}

// LookupGroup finds a group in /etc/group or in Open Directory.
func (u *darwinUsers) LookupGroup(name string, gid int, byID bool) (Group, error) {
	g, err := u.FileUsers.LookupGroup(name, gid, byID)
	if !errors.Is(err, ErrNotFound) {
		return g, err
	}
	st, mem, err := lookup(libc_getgrnam_r_trampoline_addr, libc_getgrgid_r_trampoline_addr, name, gid, byID, groupSize)
	if err != nil {
		return Group{}, fmt.Errorf("group database: %w", err)
	}
	return decodeGroup(st, mem), nil
}

// UserGroups returns the groups of the user name, as getgrouplist gives
// them. A group with no name is left out.
func (u *darwinUsers) UserGroups(name string, gid int) ([]Group, error) {
	p, err := syscall.BytePtrFromString(name)
	if err != nil {
		return nil, nil
	}
	for n := 64; n <= 1<<16; n *= 4 {
		ids, count := make([]int32, n), new(int32)
		*count = int32(n)
		r, _, _ := syscall_syscall6(libc_getgrouplist_trampoline_addr, uintptr(unsafe.Pointer(p)), uintptr(uint32(gid)),
			uintptr(unsafe.Pointer(unsafe.SliceData(ids))), uintptr(unsafe.Pointer(count)), 0, 0)
		if int32(r) == -1 {
			// The buffer is too small.
			continue
		}
		var groups []Group
		for _, id := range ids[:min(max(int(*count), 0), n)] {
			if int(uint32(id)) == gid {
				continue
			}
			g, err := u.LookupGroup("", int(uint32(id)), true)
			if errors.Is(err, ErrNotFound) {
				continue
			}
			if err != nil {
				return nil, err
			}
			groups = append(groups, g)
		}
		return groups, nil
	}
	return nil, fmt.Errorf("groups of %s: %w", name, syscall.ERANGE)
}

// LoginName returns the user of the login session, as getlogin gives it.
func (u *darwinUsers) LoginName() (string, error) {
	buf := make([]byte, 256)
	r, _, _ := syscall_syscall6(libc_getlogin_r_trampoline_addr,
		uintptr(unsafe.Pointer(unsafe.SliceData(buf))), uintptr(len(buf)), 0, 0, 0, 0)
	if name := cText(buf); int32(r) == 0 && name != "" {
		return name, nil
	}
	return "", fmt.Errorf("login name: %w", ErrNotFound)
}
