package sigdie

import (
	"os"
	"syscall"
)

// Reraise ends the process by the signal n, which it caught. For Ctrl-C and
// Ctrl-Break, the process exits with STATUS_CONTROL_C_EXIT, as a program
// that does not catch them does. The package proc reads that code as SIGINT.
// Any other signal gives the status 128 plus n.
func Reraise(n int) {
	if n == int(syscall.SIGINT) {
		// A constant of this size does not fit in an int of 32 bits.
		status := uint32(0xC000013A)
		os.Exit(int(status))
	}
	Die(n)
}
