package proc

// This file reads the exit code of a child on Windows. It has no build
// constraint, so that its tests run on every system.

import "syscall"

// statusControlCExit is the exit code of a process on Windows that Ctrl-C
// or Ctrl-Break ended, STATUS_CONTROL_C_EXIT.
const statusControlCExit = 0xC000013A

// windowsStatus gives the status of a child on Windows that ended with the
// exit code code. killed is the signal with which [Kill] ended it, or 0.
//
//   - A child that Ctrl-C or Ctrl-Break ended reports SIGINT.
//   - A program of Cygwin, MSYS2 or Git for Windows that a signal ended
//     exits with the number of the signal times 256, as Cygwin tells a
//     parent that is not a program of Cygwin. Such a code reports that
//     signal. A program of Windows that exits with such a code reads the
//     same way.
//   - Code holds the low 8 bits of any other exit code, as wait gives them
//     on Unix, so that $? stays between 0 and 255.
func windowsStatus(code uint32, killed syscall.Signal) Status {
	switch {
	case killed != 0:
		return Status{Code: -1, Signal: killed}
	case code == statusControlCExit:
		return Status{Code: -1, Signal: syscall.SIGINT}
	case code&0xff == 0 && code>>8 >= 1 && code>>8 <= 64:
		return Status{Code: -1, Signal: syscall.Signal(code >> 8)}
	}
	return Status{Code: int(code & 0xff)}
}
