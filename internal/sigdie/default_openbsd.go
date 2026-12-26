//go:build amd64 || arm64 || riscv64

package sigdie

import (
	"syscall"
	"unsafe"
)

//go:cgo_import_dynamic libc_sigaction sigaction "libc.so"

// libc_sigaction_trampoline_addr is the address of the trampoline in
// default_openbsd.s.
var libc_sigaction_trampoline_addr uintptr //nolint:revive,staticcheck // the assembly names it

//go:linkname syscall_rawSyscall syscall.rawSyscall
func syscall_rawSyscall(fn, a1, a2, a3 uintptr) (r1, r2 uintptr, err syscall.Errno) //nolint:revive,staticcheck // as in x/sys

// Default gives the signal n its default action with the function
// sigaction of the C library, because OpenBSD takes a system call only from
// there. A struct sigaction of zeros is SIG_DFL with no flags and an empty
// mask.
func Default(n int) {
	var dfl [2]uintptr
	_, _, _ = syscall_rawSyscall(libc_sigaction_trampoline_addr, uintptr(n), uintptr(unsafe.Pointer(&dfl)), 0)
}
