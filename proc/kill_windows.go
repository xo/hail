//go:build !tinygo && windows

package proc

import (
	"errors"
	"fmt"
	"syscall"

	"golang.org/x/sys/windows"
)

// stillActive is the exit code of a process that runs, STILL_ACTIVE.
const stillActive = 259

// Kill sends the signal sig to the process pid, as kill does on Unix. A
// negative pid names the process group -pid. Windows has no signals
// between processes, so Kill maps them:
//
//   - Signal 0 checks that the process runs.
//   - SIGINT and SIGQUIT send Ctrl-Break to a child that leads a console
//     process group, which most programs take as Ctrl-C. A child that
//     shares the group of hail cannot get it alone, and ends as for SIGTERM.
//   - SIGSTOP, SIGTSTP, SIGTTIN, SIGTTOU and SIGCONT fail, as Windows
//     cannot stop a process and start it again.
//   - Any other signal ends the process. A child that hail started ends
//     with every process in its job object, and its status then reports
//     the signal. Another process ends alone, with exit code 1.
func Kill(pid int, sig syscall.Signal) error {
	group := pid < -1
	if group {
		pid = -pid
	}
	if pid <= 0 {
		return fmt.Errorf("signaling process %d: %w", pid, syscall.EINVAL)
	}
	var child *Process
	if v, ok := children.Load(pid); ok {
		child = v.(*Process)
	}
	switch sig {
	case 0:
		return alive(pid)
	case syscall.Signal(19), syscall.Signal(20), syscall.Signal(21), syscall.Signal(22), syscall.Signal(18):
		// SIGSTOP, SIGTSTP, SIGTTIN, SIGTTOU and SIGCONT have no names in
		// the package syscall of Windows. hail gives them the numbers of
		// Linux.
		return fmt.Errorf("signaling process %d: Windows cannot stop a process: %w", pid, errors.ErrUnsupported)
	case syscall.SIGINT, syscall.SIGQUIT:
		if child == nil || child.sys.group {
			// Ctrl-Break reaches only the leader of a console group
			// that shares the console of hail.
			err := windows.GenerateConsoleCtrlEvent(windows.CTRL_BREAK_EVENT, uint32(pid))
			switch {
			case err == nil:
				return nil
			case child != nil:
				return fmt.Errorf("sending Ctrl-Break to process %d: %w", pid, err)
			}
		}
	}
	if child != nil {
		// Every child of the group shares the job object, and ends with it.
		children.Range(func(_, v any) bool {
			if c := v.(*Process); c == child || child.sys.pgid != 0 && c.sys.pgid == child.sys.pgid {
				c.sys.killed.CompareAndSwap(0, int32(sig))
			}
			return true
		})
		if err := windows.TerminateJobObject(child.sys.job, 1); err != nil {
			return fmt.Errorf("ending the job object of process %d: %w", pid, err)
		}
		return nil
	}
	h, err := windows.OpenProcess(windows.PROCESS_TERMINATE, false, uint32(pid))
	if err != nil {
		return fmt.Errorf("opening process %d: %w", pid, mapError(err))
	}
	defer windows.CloseHandle(h)
	if err := windows.TerminateProcess(h, 1); err != nil {
		return fmt.Errorf("ending process %d: %w", pid, mapError(err))
	}
	return nil
}

// alive reports, as kill -0 does, whether the process pid runs.
func alive(pid int) error {
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		return fmt.Errorf("opening process %d: %w", pid, mapError(err))
	}
	defer windows.CloseHandle(h)
	var code uint32
	if err := windows.GetExitCodeProcess(h, &code); err != nil {
		return fmt.Errorf("reading the status of process %d: %w", pid, err)
	}
	if code != stillActive {
		return fmt.Errorf("signaling process %d: %w", pid, syscall.ESRCH)
	}
	return nil
}

// mapError gives the errno of Unix for an error of OpenProcess or
// TerminateProcess, so that kill prints what bash prints: a process that is
// not there is ESRCH, and one that hail may not end is EPERM.
func mapError(err error) error {
	switch {
	case errors.Is(err, windows.ERROR_INVALID_PARAMETER):
		return syscall.ESRCH
	case errors.Is(err, windows.ERROR_ACCESS_DENIED):
		return syscall.EPERM
	}
	return err
}
