//go:build !tinygo

package proc

// waitContinued is the option of wait4 that reports a child that went on
// after a stop. golang.org/x/sys/unix does not name it for NetBSD, whose
// sys/wait.h gives it this value.
const waitContinued = 0x10
