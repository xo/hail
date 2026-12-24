package applet

import (
	"fmt"
	"unsafe"

	"golang.org/x/sys/unix"
)

// procInfoMessages is PROC_INFO_CALL_KERNMSGBUF of proc_info(2), which
// reads the buffer of the messages of the kernel for root.
const procInfoMessages = 4

// maxMessages bounds the size of the buffer that kern.msgbuf gives.
const maxMessages = 1 << 26

// readMessages returns the buffer of the messages, as proc_kmsgbuf(3) does.
// The parameter kern.msgbuf of macOS gives the size of the buffer, and not
// the buffer.
func readMessages() ([]byte, error) {
	n, err := unix.SysctlUint32("kern.msgbuf")
	if err != nil {
		return nil, fmt.Errorf("kern.msgbuf: %w", err)
	}
	buf := make([]byte, min(max(int(n), 1<<14), maxMessages))
	r, _, e := unix.Syscall6(unix.SYS_PROC_INFO, procInfoMessages, 0, 0, 0,
		uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	if e != 0 {
		return nil, fmt.Errorf("proc_info: %w", e)
	}
	return buf[:min(int(r), len(buf))], nil
}

// clearMessages fails, because macOS cannot empty the buffer.
func clearMessages() error {
	return fmt.Errorf("clear the messages: %w", unsupported)
}
