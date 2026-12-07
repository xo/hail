//go:build !unix || wasip2

package signame

import "syscall"

// maxSignal is the largest number of a signal that Parse takes.
const maxSignal = 31

// names holds the names of the signals of Linux, by number, where the
// system has no table of its own.
var names = [...]string{"", "HUP", "INT", "QUIT", "ILL", "TRAP", "ABRT", "BUS", "FPE", "KILL",
	"USR1", "SEGV", "USR2", "PIPE", "ALRM", "TERM", "STKFLT", "CHLD", "CONT", "STOP", "TSTP",
	"TTIN", "TTOU", "URG", "XCPU", "XFSZ", "VTALRM", "PROF", "WINCH", "IO", "PWR", "SYS"}

// nameOf returns the name of the signal sig without SIG, or "".
func nameOf(sig syscall.Signal) string {
	if sig > 0 && int(sig) < len(names) {
		return names[sig]
	}
	return ""
}

// realtime reports false: there are no real-time signals here.
func realtime(string) (syscall.Signal, bool) {
	return 0, false
}
