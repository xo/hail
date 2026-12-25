package applet

import (
	"fmt"
	"math/bits"

	"golang.org/x/sys/unix"
)

// readMessages returns the buffer of the messages from kern.msgbuf. The
// kernel gives the size 0 when a call asks for the size, so readMessages
// takes it from kern.msgbufsize, as dmesg of OpenBSD does.
func readMessages() ([]byte, error) {
	n, err := unix.SysctlUint32("kern.msgbufsize")
	if err != nil {
		return nil, fmt.Errorf("kern.msgbufsize: %w", err)
	}
	// The number leaves out the head of the structure.
	b := make([]byte, min(n, maxParam)+1<<8)
	size, err := paramCall([]int32{unix.CTL_KERN, obsdMsgbuf}, b, nil)
	if err != nil {
		return nil, fmt.Errorf("kern.msgbuf: %w", err)
	}
	return decodeOpenBSDMessages(b[:size], bits.UintSize/8)
}

// obsdMsgbuf is KERN_MSGBUF.
const obsdMsgbuf = 48

// clearMessages fails, because OpenBSD cannot empty the buffer.
func clearMessages() error {
	return fmt.Errorf("clear the messages: %w", unsupported)
}
