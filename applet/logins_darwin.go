package applet

import (
	"sync"
	"unsafe"
)

// macOS keeps its logins in the Apple System Log, whose files only root can
// read. A daemon answers for them, so this file asks the C library, as last of
// macOS does, without cgo. See users_darwin.go.

//go:cgo_import_dynamic libc_setutxent_wtmp setutxent_wtmp "/usr/lib/libSystem.B.dylib"
//go:cgo_import_dynamic libc_getutxent_wtmp getutxent_wtmp "/usr/lib/libSystem.B.dylib"
//go:cgo_import_dynamic libc_endutxent_wtmp endutxent_wtmp "/usr/lib/libSystem.B.dylib"
//go:cgo_import_dynamic libc_memcpy memcpy "/usr/lib/libSystem.B.dylib"

// The addresses of the trampolines in logins_darwin.s.
var (
	libc_setutxent_wtmp_trampoline_addr uintptr
	libc_getutxent_wtmp_trampoline_addr uintptr
	libc_endutxent_wtmp_trampoline_addr uintptr
	libc_memcpy_trampoline_addr         uintptr
)

// maxLogins bounds the entries that a run reads.
const maxLogins = 1 << 20

// systemLogins returns the part Logins of the system.
func systemLogins() Logins { return darwinLogins{} }

// darwinLogins is the part Logins of macOS.
type darwinLogins struct{}

// loginsLock guards the place in the log, which the C library keeps for the
// whole process.
var loginsLock sync.Mutex

// EachLogin gives the entries of the log.
func (darwinLogins) EachLogin(yield func(Login) bool) error {
	loginsLock.Lock()
	defer loginsLock.Unlock()
	// The argument 0 starts at the newest entry.
	syscall_syscall6(libc_setutxent_wtmp_trampoline_addr, 0, 0, 0, 0, 0, 0)
	defer syscall_syscall6(libc_endutxent_wtmp_trampoline_addr, 0, 0, 0, 0, 0, 0)
	for range maxLogins {
		p, _, _ := syscall_syscall6(libc_getutxent_wtmp_trampoline_addr, 0, 0, 0, 0, 0, 0)
		if p == 0 {
			break
		}
		// The entry is in memory of the C library.
		b := new([utmpxSize]byte)
		syscall_syscall6(libc_memcpy_trampoline_addr, uintptr(unsafe.Pointer(b)), p, utmpxSize, 0, 0, 0)
		if !yield(decodeUtmpx(b)) {
			break
		}
	}
	return nil
}
