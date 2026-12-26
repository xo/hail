//go:build !tinygo && !unix && !windows && !wasip1 && !js

// A build by Go for Plan 9 starts a child through os/exec, with
// no process groups.

package proc

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"syscall"
)

// nextChange waits for the child to end through the exec.Cmd. The platform
// has no stops, so without wait there is nothing to report.
func (p *Process) nextChange(wait bool) (Status, bool, error) {
	if !wait {
		return Status{}, false, nil
	}
	err := p.sys.cmd.Wait()
	var exitErr *exec.ExitError
	if err != nil && !errors.As(err, &exitErr) {
		return Status{}, false, fmt.Errorf("waiting for process %d: %w", p.Pid, err)
	}
	return statusOf(p.sys.cmd.ProcessState), true, nil
}

// setFiles gives Files to cmd. A nil entry stays a nil interface, so os/exec
// gives the child the null device. On Windows, os/exec turns a nil *os.File
// into an invalid handle, which is not a closed descriptor.
func setFiles(cmd *exec.Cmd, files []*os.File) {
	for i, f := range files {
		switch {
		case f == nil:
		case i == 0:
			cmd.Stdin = f
		case i == 1:
			cmd.Stdout = f
		case i == 2:
			cmd.Stderr = f
		}
	}
	if len(files) > 3 {
		cmd.ExtraFiles = files[3:]
	}
}

// sysProcAttr fails when attr asks for a process group or a session,
// because the platform has neither.
func sysProcAttr(attr *Attr) (*syscall.SysProcAttr, error) {
	if attr.Setpgid || attr.Setsid {
		return nil, fmt.Errorf("putting the child in a process group: %w", errors.ErrUnsupported)
	}
	return nil, nil
}

// statusOf gives the status of a child that ended. The platform has no
// signal that ends a child, so the status is always an exit status.
func statusOf(ps *os.ProcessState) Status {
	return Status{Code: ps.ExitCode()}
}
