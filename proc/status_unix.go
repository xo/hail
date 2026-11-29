//go:build unix

package proc

import "syscall"

// waitStatus gives the status of a child from the status of wait4.
func waitStatus(ws syscall.WaitStatus) Status {
	switch {
	case ws.Stopped():
		return Status{Code: -1, Signal: ws.StopSignal(), Stopped: true}
	case ws.Continued():
		return Status{Code: -1, Continued: true}
	case ws.Signaled():
		return Status{Code: -1, Signal: ws.Signal(), CoreDumped: ws.CoreDump()}
	}
	return Status{Code: ws.ExitStatus()}
}
