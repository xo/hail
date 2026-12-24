package applet

import "time"

// The levels of [KernelLog.Console] that are not levels of messages.
const (
	// ConsoleOff stops the messages of the kernel to the console.
	ConsoleOff = -1
	// ConsoleOn starts them again.
	ConsoleOn = -2
)

// KernelLog reads and controls the ring buffer of the messages of the
// kernel, as syslog(2) does.
type KernelLog interface {
	// Read returns the messages in the buffer as syslog(2) gives them: a
	// line "<pri>[seconds] text" for each message. A system other than
	// Linux can keep no time, and then the line has none.
	Read() ([]byte, error)
	// Clear empties the buffer.
	Clear() error
	// Console sets the level of the messages that the kernel writes to
	// the console, from 1 to 8. [ConsoleOff] and [ConsoleOn] stop and
	// start those messages.
	Console(level int) error
}

// BootTimer is a [KernelLog] that knows the time from which its messages
// count. Linux has none, and there dmesg reads /proc/uptime.
type BootTimer interface {
	// BootTime returns the time at which the system started.
	BootTime() (time.Time, error)
}
