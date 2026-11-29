//go:build unix

package compat

// This file holds the parts of running a case that differ on Unix: the
// session of a case, and how the shell ended.

import (
	"io/fs"
	"os"
	"os/exec"
	"syscall"
)

// TestPath is the PATH of every case: the directories that the harness of
// brush always puts first. The PATH of the host is left out, so that every
// machine runs the cases the same way.
const TestPath = "/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin"

// systemEnv adds nothing on Unix.
func systemEnv(map[string]string) {}

// session is the session of a case, which its shell leads.
type session struct {
	pid int
}

// prepareSession makes the shell of cmd start a session of its own. It
// keeps the other attributes that cmd sets, such as a controlling terminal
// for the session.
func prepareSession(cmd *exec.Cmd) {
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = new(syscall.SysProcAttr)
	}
	cmd.SysProcAttr.Setsid = true
}

// enterSession returns the session of the shell that cmd started.
func enterSession(cmd *exec.Cmd) (session, error) {
	return session{pid: cmd.Process.Pid}, nil
}

// exited returns a channel that is closed when the shell ends, or nil
// (waitExited).
func (s session) exited() <-chan struct{} {
	return waitExited(s.pid)
}

// kill kills every process that is still in the session (killSession).
func (s session) kill() {
	killSession(s.pid)
}

// setStatus records how the shell ended.
func setStatus(out *GoldenCase, ps *os.ProcessState) {
	if ps == nil {
		return
	}
	out.ExitCode = ps.ExitCode()
	if ws, ok := ps.Sys().(syscall.WaitStatus); ok && ws.Signaled() {
		out.Signal = ws.Signal().String()
	}
}

// executable reports whether the file at path has an executable bit.
func executable(_ string, info fs.FileInfo, _ []byte) bool {
	return info.Mode()&0o111 != 0
}
