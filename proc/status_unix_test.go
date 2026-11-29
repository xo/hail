//go:build unix

package proc

import (
	"syscall"
	"testing"
)

// TestWaitStatus reads each kind of status of wait4 as this system gives
// it. syscall.WaitStatus reads a stop by SIGSTOP on macOS and the BSDs as a
// child that went on.
func TestWaitStatus(t *testing.T) {
	stop := func(sig syscall.Signal) syscall.WaitStatus { return syscall.WaitStatus(uint32(sig)<<8 | 0x7f) }
	tests := []struct {
		name string
		ws   syscall.WaitStatus
		want Status
	}{
		{"exit 0", 0, Status{Code: 0}},
		{"exit 3", 3 << 8, Status{Code: 3}},
		{"exit 255", 255 << 8, Status{Code: 255}},
		{"SIGKILL", syscall.WaitStatus(syscall.SIGKILL), Status{Code: -1, Signal: syscall.SIGKILL}},
		{"SIGABRT with a core", syscall.WaitStatus(syscall.SIGABRT) | 0x80, Status{Code: -1, Signal: syscall.SIGABRT, CoreDumped: true}},
		{"stop by SIGSTOP", stop(syscall.SIGSTOP), Status{Code: -1, Signal: syscall.SIGSTOP, Stopped: true}},
		{"stop by SIGTSTP", stop(syscall.SIGTSTP), Status{Code: -1, Signal: syscall.SIGTSTP, Stopped: true}},
		{"stop by SIGTTOU", stop(syscall.SIGTTOU), Status{Code: -1, Signal: syscall.SIGTTOU, Stopped: true}},
		{"went on", continuedStatus, Status{Code: -1, Continued: true}},
	}
	for _, tt := range tests {
		if got := waitStatus(tt.ws); got != tt.want {
			t.Errorf("%s: waitStatus(%#x) = %+v, want %+v", tt.name, uint32(tt.ws), got, tt.want)
		}
	}
}
