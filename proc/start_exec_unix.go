//go:build !tinygo && unix

// A build by Go on a Unix system gives the process group, the session and
// the terminal to os/exec through syscall.SysProcAttr, and waits for each
// child itself with wait4, so that it sees a child that stops.

package proc

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"slices"
	"syscall"

	"golang.org/x/sys/unix"
)

// setFiles gives Files to cmd. A nil entry goes to os/exec as a nil
// *os.File, and not as a nil interface. os/exec gives the child /dev/null
// for a nil interface in Stdin, Stdout or Stderr. It passes a nil *os.File
// on to os.StartProcess, which leaves that descriptor closed in the child,
// as the spawner of TinyGo does. A test of this package checks this.
func setFiles(cmd *exec.Cmd, files []*os.File) {
	var std [3]*os.File
	copy(std[:], files)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = std[0], std[1], std[2]
	if len(files) > 3 {
		cmd.ExtraFiles = files[3:]
	}
}

// sysProcAttr gives the process group, the session and the terminal of
// attr to os/exec. Ctty is a descriptor of hail for Foreground, and a
// descriptor of the child for Setctty.
func sysProcAttr(attr *Attr) (*syscall.SysProcAttr, error) {
	sys, err := sysProcGroup(attr)
	if err != nil || attr.Namespaces == nil {
		return sys, err
	}
	if sys == nil {
		sys = &syscall.SysProcAttr{}
	}
	if err := setNamespaces(sys, attr.Namespaces); err != nil {
		return nil, err
	}
	return sys, nil
}

// sysProcGroup gives the process group, the session and the terminal of
// attr to os/exec.
func sysProcGroup(attr *Attr) (*syscall.SysProcAttr, error) {
	switch {
	case attr.Setsid:
		return &syscall.SysProcAttr{Setsid: true, Setctty: attr.Setctty, Ctty: 0}, nil
	case attr.Setpgid:
		return &syscall.SysProcAttr{
			Setpgid:    true,
			Pgid:       attr.Pgid,
			Foreground: attr.Foreground,
			Ctty:       attr.TTY,
		}, nil
	}
	return nil, nil
}

// needsIgnore reports whether a child of attr must start through the
// starter so that it ignores a signal, or takes the default action of one.
// A child keeps each signal that hail ignores, and os/exec can change
// neither.
func needsIgnore(attr *Attr) bool {
	for _, sig := range attr.Ignore {
		if !signal.Ignored(sig) {
			return true
		}
	}
	for _, sig := range attr.Default {
		if signal.Ignored(sig) && !slices.Contains(attr.Ignore, sig) {
			return true
		}
	}
	return false
}

// nextChange takes the next change of the child with wait4, and tells a stop
// and a continue apart from an end. Without wait, it returns false when the
// child has no change. os/exec does not report a stop, so hail never calls Wait
// of the exec.Cmd, and releases its process once the child ended.
func (p *Process) nextChange(wait bool) (Status, bool, error) {
	options := unix.WUNTRACED | waitContinued
	if !wait {
		options |= unix.WNOHANG
	}
	var ws syscall.WaitStatus
	for {
		pid, err := syscall.Wait4(p.Pid, &ws, options, nil)
		if errors.Is(err, syscall.EINTR) {
			continue
		}
		if err != nil {
			return Status{}, false, fmt.Errorf("waiting for process %d: %w", p.Pid, err)
		}
		if pid == 0 {
			return Status{}, false, nil
		}
		break
	}
	st := waitStatus(ws)
	if !st.Stopped && !st.Continued && p.sys.cmd != nil {
		_ = p.sys.cmd.Process.Release()
	}
	return st, true, nil
}
