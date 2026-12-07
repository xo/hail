// Package signame reads and writes the names of signals for the applets,
// such as timeout -s and env --ignore-signal, as str2sig and sig2str of
// gnulib read them: a number, or a name with or without SIG, such as TERM
// or SIGTERM.
package signame

import (
	"strconv"
	"strings"
	"syscall"
)

// Parse reads the signal s: a number, or a name with or without the prefix
// SIG. The number 0 is valid, as kill -0 takes it.
func Parse(s string) (syscall.Signal, bool) {
	if s != "" && s[0] >= '0' && s[0] <= '9' {
		n, err := strconv.Atoi(s)
		if err != nil || n > maxSignal {
			return 0, false
		}
		return syscall.Signal(n), true
	}
	name := strings.TrimPrefix(strings.ToUpper(s), "SIG")
	for n := 1; n <= maxSignal; n++ {
		if nameOf(syscall.Signal(n)) == name && name != "" {
			return syscall.Signal(n), true
		}
	}
	if sig, ok := realtime(name); ok {
		return sig, true
	}
	return 0, false
}

// Name returns the name of the signal sig without SIG, such as TERM, or
// its number when it has no name.
func Name(sig syscall.Signal) string {
	if name := nameOf(sig); name != "" {
		return name
	}
	return strconv.Itoa(int(sig))
}

// All returns the signals from 1 to 31 that a program can catch: every one
// but SIGKILL and SIGSTOP.
func All() []syscall.Signal {
	var sigs []syscall.Signal
	for n := 1; n <= 31; n++ {
		if name := nameOf(syscall.Signal(n)); name != "" && name != "KILL" && name != "STOP" {
			sigs = append(sigs, syscall.Signal(n))
		}
	}
	return sigs
}
