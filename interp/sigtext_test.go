package interp

import (
	"testing"
)

// TestSignalText checks the texts that jobs and the notices of jobs give
// a signal, as strsignal of glibc gives them. Every system gives the texts
// of Linux (D43).
func TestSignalText(t *testing.T) {
	for _, tt := range []struct{ sig, want string }{
		{"TERM", "Terminated"},
		{"STOP", "Stopped (signal)"},
		{"TSTP", "Stopped"},
		{"ABRT", "Aborted"},
		{"XCPU", "CPU time limit exceeded"},
	} {
		n, ok := signalNumber(tt.sig, false)
		if !ok {
			// Windows names only the signals of POSIX.
			continue
		}
		if got := signalText(n); got != tt.want {
			t.Errorf("signalText(SIG%s) = %q, want %q", tt.sig, got, tt.want)
		}
	}
}
