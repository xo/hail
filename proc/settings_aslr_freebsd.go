//go:build freebsd && !tinygo && (amd64 || arm64 || riscv64)

package proc

import (
	"errors"
	"os"
	"unsafe"

	"golang.org/x/sys/unix"
)

// The values of procctl(2) that turn off the random layout of the address
// space, which golang.org/x/sys/unix does not hold.
const (
	pPID                = 0  // P_PID: the next argument is a process
	procASLRCtl         = 13 // PROC_ASLR_CTL
	procASLRForceOff    = 2  // PROC_ASLR_FORCE_DISABLE
	addrNoRandomize     = 0x0040000
	personalityNoChange = 0
)

// setPersonality gives the process the personality p of Linux. FreeBSD has
// only the flag ADDR_NO_RANDOMIZE. The setting stays when the process calls
// execve, as proccontrol(1) uses it. The call takes a process as a number of
// 64 bits, so this file is for the systems where that is one argument.
func setPersonality(p uint32) error {
	switch p {
	case personalityNoChange:
		return nil
	case addrNoRandomize:
	default:
		return errors.ErrUnsupported
	}
	off := int32(procASLRForceOff)
	if _, _, e := unix.Syscall6(unix.SYS_PROCCTL, pPID, uintptr(os.Getpid()), procASLRCtl, uintptr(unsafe.Pointer(&off)), 0, 0); e != 0 {
		return e
	}
	return nil
}
