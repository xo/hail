package interp

import (
	"runtime"
	"strconv"
	"testing"
)

// TestSignalText checks the texts that jobs and the notices of jobs give
// a signal, as strsignal of the C library of each system gives them: glibc
// on Linux, and sys_siglist on macOS and the BSD systems, where the text of
// macOS ends with the number of the signal. The texts of the BSD systems
// are those that bash 5.3 printed in hail-freebsd and hail-netbsd on
// 2026-11-29, and those of bash 3.2 in hail-macos.
func TestSignalText(t *testing.T) {
	for _, tt := range []struct{ sig, linux, bsd string }{
		{"TERM", "Terminated", "Terminated"},
		{"STOP", "Stopped (signal)", "Suspended (signal)"},
		{"TSTP", "Stopped", "Suspended"},
		{"ABRT", "Aborted", "Abort trap"},
		{"XCPU", "CPU time limit exceeded", "Cputime limit exceeded"},
	} {
		n, ok := signalNumber(tt.sig, false)
		if !ok {
			// Windows names only the signals of POSIX.
			continue
		}
		want := tt.linux
		switch {
		case runtime.GOOS == "netbsd" && tt.sig == "XCPU":
			// NetBSD gives the text of Linux here.
		case runtime.GOOS == "darwin", runtime.GOOS == "dragonfly", runtime.GOOS == "freebsd",
			runtime.GOOS == "netbsd", runtime.GOOS == "openbsd":
			want = tt.bsd
		}
		if runtime.GOOS == "darwin" {
			want += ": " + strconv.Itoa(n)
		}
		if got := signalText(n); got != want {
			t.Errorf("signalText(SIG%s) = %q, want %q", tt.sig, got, want)
		}
	}
}
