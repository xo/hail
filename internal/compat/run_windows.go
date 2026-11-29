//go:build windows

package compat

// This file holds the parts of running a case that differ on Windows. A job
// object stands for the session of a case: the shell starts suspended,
// joins a job object of its own, and then runs, so that every process that
// the case starts joins the job, and the harness ends them all at the end
// of the case. The shell also leads a console process group of its own, so
// that no Ctrl-C of the console reaches it.

import (
	"bytes"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

// TestPath is the PATH of every case on Windows: HAIL_COMPAT_PATH when it
// is set, or else the programs of Git for Windows, which hold the programs
// of Unix that the cases run, such as cat and sed, and then the folders of
// the system.
var TestPath = testPath()

// testPath returns TestPath.
func testPath() string {
	if p := os.Getenv("HAIL_COMPAT_PATH"); p != "" {
		return p
	}
	var dirs []string
	for _, d := range []string{`C:\Program Files\Git\usr\bin`, `C:\Program Files\Git\mingw64\bin`} {
		if info, err := os.Stat(d); err == nil && info.IsDir() {
			dirs = append(dirs, d)
		}
	}
	root := os.Getenv("SystemRoot")
	if root == "" {
		root = `C:\Windows`
	}
	dirs = append(dirs, filepath.Join(root, "System32"), root)
	return strings.Join(dirs, ";")
}

// systemEnv adds the variables of the host that programs of Windows need,
// and USERPROFILE, which hail takes as the home directory of the user when
// HOME is not set, as bash takes the home of the user on Unix.
func systemEnv(env map[string]string) {
	for _, name := range []string{"SYSTEMROOT", "SYSTEMDRIVE", "WINDIR", "COMSPEC", "PATHEXT", "TEMP", "TMP", "USERPROFILE"} {
		if v := os.Getenv(name); v != "" {
			env[name] = v
		}
	}
}

// session is the job object of a case.
type session struct {
	job  windows.Handle
	done chan struct{}
}

// prepareSession makes the shell of cmd start suspended, in a console
// process group of its own.
func prepareSession(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_SUSPENDED | windows.CREATE_NEW_PROCESS_GROUP}
}

// enterSession puts the suspended shell of cmd in a job object of its own,
// and lets it run.
func enterSession(cmd *exec.Cmd) (session, error) {
	pid := uint32(cmd.Process.Pid)
	const access = windows.PROCESS_SET_QUOTA | windows.PROCESS_TERMINATE | windows.SYNCHRONIZE
	h, err := windows.OpenProcess(access, false, pid)
	if err != nil {
		return session{}, fmt.Errorf("opening process %d: %w", pid, err)
	}
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		_ = windows.CloseHandle(h)
		return session{}, fmt.Errorf("making a job object: %w", err)
	}
	if err := windows.AssignProcessToJobObject(job, h); err != nil {
		_ = windows.CloseHandle(h)
		_ = windows.CloseHandle(job)
		return session{}, fmt.Errorf("putting process %d in a job object: %w", pid, err)
	}
	if err := resume(pid); err != nil {
		_ = windows.CloseHandle(h)
		_ = windows.CloseHandle(job)
		return session{}, err
	}
	s := session{job: job, done: make(chan struct{})}
	go func() {
		defer close(s.done)
		defer windows.CloseHandle(h)
		_, _ = windows.WaitForSingleObject(h, windows.INFINITE)
	}()
	return s, nil
}

// resume lets the suspended process pid run. A process that starts
// suspended has one thread.
func resume(pid uint32) error {
	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPTHREAD, 0)
	if err != nil {
		return fmt.Errorf("listing the threads of process %d: %w", pid, err)
	}
	defer windows.CloseHandle(snap)
	te := windows.ThreadEntry32{Size: uint32(unsafe.Sizeof(windows.ThreadEntry32{}))}
	for err = windows.Thread32First(snap, &te); err == nil; err = windows.Thread32Next(snap, &te) {
		if te.OwnerProcessID != pid {
			continue
		}
		th, err := windows.OpenThread(windows.THREAD_SUSPEND_RESUME, false, te.ThreadID)
		if err != nil {
			return fmt.Errorf("opening a thread of process %d: %w", pid, err)
		}
		_, err = windows.ResumeThread(th)
		_ = windows.CloseHandle(th)
		if err != nil {
			return fmt.Errorf("resuming process %d: %w", pid, err)
		}
		return nil
	}
	return fmt.Errorf("resuming process %d: no thread found", pid)
}

// exited returns a channel that is closed when the shell ends.
func (s session) exited() <-chan struct{} {
	return s.done
}

// kill ends every process that is still in the job object of the case.
func (s session) kill() {
	_ = windows.TerminateJobObject(s.job, 1)
	_ = windows.CloseHandle(s.job)
}

// statusControlCExit is the exit code of a process that Ctrl-C ended,
// STATUS_CONTROL_C_EXIT. hail ends with it when it dies of SIGINT.
const statusControlCExit = 0xC000013A

// setStatus records how the shell ended. An exit code of Ctrl-C is the
// signal SIGINT, as a shell that SIGINT ended on Unix.
func setStatus(out *GoldenCase, ps *os.ProcessState) {
	if ps == nil {
		return
	}
	out.ExitCode = ps.ExitCode()
	if uint32(out.ExitCode) == statusControlCExit {
		out.ExitCode, out.Signal = -1, syscall.SIGINT.String()
	}
}

// executable reports whether hail takes the file at path as one that can
// run, as test -x decides on Windows: its extension is in PATHEXT, or it
// starts with "#!" or "MZ". Windows has no executable bits.
func executable(path string, _ fs.FileInfo, contents []byte) bool {
	exts := os.Getenv("PATHEXT")
	if exts == "" {
		exts = ".COM;.EXE;.BAT;.CMD"
	}
	ext := filepath.Ext(path)
	for _, e := range strings.Split(exts, ";") {
		if ext != "" && strings.EqualFold(e, ext) {
			return true
		}
	}
	return bytes.HasPrefix(contents, []byte("#!")) || bytes.HasPrefix(contents, []byte("MZ"))
}
