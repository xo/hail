//go:build darwin || dragonfly || freebsd || netbsd || openbsd

package interp

import "runtime"

// sysSignalTexts holds the texts of the signals that differ from those of
// Linux, as sys_siglist of the C library of macOS and of the BSD systems
// gives them. NetBSD gives the texts of Linux for SIGXCPU and SIGXFSZ.
var sysSignalTexts = bsdSignalTexts()

// bsdSignalTexts returns the texts of sysSignalTexts for the system.
func bsdSignalTexts() map[string]string {
	m := map[string]string{
		"SIGTRAP": "Trace/BPT trap", "SIGABRT": "Abort trap",
		"SIGSTOP": "Suspended (signal)", "SIGTSTP": "Suspended",
	}
	if runtime.GOOS != "netbsd" {
		m["SIGXCPU"] = "Cputime limit exceeded"
		m["SIGXFSZ"] = "Filesize limit exceeded"
	}
	return m
}

// signalTextNumber is true on macOS, whose strsignal ends each text with
// the number of the signal.
const signalTextNumber = runtime.GOOS == "darwin"
