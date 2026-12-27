//go:build !tinygo && windows

// A build by Go for Windows starts a child through os/exec, with a command
// line that proc joins itself, in a job object of its own.
//
// Windows has no signals between processes, no process groups as Unix has
// them, and no stops. Two things stand in for them:
//
//   - A console process group. A child that starts with
//     CREATE_NEW_PROCESS_GROUP leads a group of its own. Ctrl-C at the
//     console does not reach it, as a program of a job of & ignores SIGINT
//     in bash, and [Kill] can send it Ctrl-Break, which most programs take
//     as Ctrl-C. A child without the flag shares the group of hail, and
//     gets Ctrl-C from the console with hail.
//   - A job object. Each child starts suspended, joins a job object, and
//     then runs, so that every process that it starts joins the job too.
//     [Kill] ends the whole tree with TerminateJobObject.

package proc

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/xo/hail/internal/winprio"
)

// sysProcess is what a build by Go for Windows keeps of a child.
type sysProcess struct {
	cmd *exec.Cmd
	// job is the job object of the child. It is shared by the children of
	// one process group.
	job windows.Handle
	// group is true when the child leads a console process group, and so
	// can get Ctrl-Break alone.
	group bool
	// pgid is the process group of Attr.Setpgid, whose children share the
	// job object, or 0.
	pgid int
	// killed is the signal with which Kill ended the child, or 0.
	killed atomic.Int32
}

// children holds each child that runs, by its process ID, for Kill.
var children sync.Map

// groups holds the job object of each process group that a child leads,
// by the process ID of the leader, for a child that joins the group.
var (
	groupsMu sync.Mutex
	groups   = make(map[int]windows.Handle)
)

// setFiles gives the first three entries of Files to cmd. A nil entry
// stays a nil interface, so os/exec gives the child the null device. On
// Windows, os/exec turns a nil *os.File into an invalid handle, which is not
// a closed descriptor. A program of Windows has no descriptor that a number
// above 2 names, and os/exec refuses ExtraFiles there, so the other entries
// do not reach the child.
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
}

// start starts the child suspended, puts it in its job object, and then
// lets it run. A batch file runs through cmd.exe, with the command line
// that batchCommandLine joins. Every other file gets the command line that
// commandLine joins.
func start(path string, argv []string, attr *Attr) (*Process, error) {
	if attr.Setsid {
		return nil, fmt.Errorf("starting a session: %w", errors.ErrUnsupported)
	}
	app, line := path, ""
	var err error
	if isBatch(path) {
		app = comspec(attr.Env)
		line, err = batchCommandLine(app, path, argv[1:])
	} else {
		line, err = commandLine(argv)
	}
	if err != nil {
		return nil, err
	}
	env := attr.Env
	if env == nil {
		// os/exec gives the child the environment of hail for a nil Env.
		env = []string{}
	}
	// A program of a job of & ignores SIGINT in bash. On Windows, a child
	// in a console process group of its own does not get Ctrl-C.
	group := attr.Setpgid || slices.Contains(attr.Ignore, syscall.SIGINT)
	flags := uint32(windows.CREATE_SUSPENDED)
	if group {
		flags |= windows.CREATE_NEW_PROCESS_GROUP
	}
	if n := attr.Settings.Nice; n != 0 {
		class, err := niceClass(n)
		if err != nil {
			return nil, &AttrError{Setting: SettingNice, Err: err}
		}
		flags |= class
	}
	cmd := &exec.Cmd{
		Path:        app,
		Args:        argv,
		Env:         env,
		Dir:         attr.Dir,
		SysProcAttr: &syscall.SysProcAttr{CmdLine: line, CreationFlags: flags},
	}
	setFiles(cmd, attr.Files)
	if err := cmd.Start(); err != nil {
		if errors.Is(err, exec.ErrNotFound) {
			// os/exec finds no file of that name. execve of Unix gives
			// ENOENT, which the callers know.
			return nil, &os.PathError{Op: "exec", Path: path, Err: syscall.ENOENT}
		}
		return nil, err
	}
	p := &Process{Pid: cmd.Process.Pid, sys: sysProcess{cmd: cmd, group: group}}
	if attr.Setpgid {
		p.sys.pgid = attr.Pgid
		if p.sys.pgid == 0 {
			p.sys.pgid = p.Pid
		}
	}
	if err := p.sys.enter(p.Pid, attr); err != nil {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		return nil, err
	}
	children.Store(p.Pid, p)
	return p, nil
}

// niceClass returns the priority class of a child whose niceness is that of
// hail and n more. Windows starts a child in a class that its parent may ask
// for without a right of its own, and winprio never gives the class of real
// time.
func niceClass(n int) (uint32, error) {
	class, err := windows.GetPriorityClass(windows.CurrentProcess())
	if err != nil {
		return 0, fmt.Errorf("reading the priority class: %w", err)
	}
	return winprio.Class(winprio.OfClass(class) + n), nil
}

// comspec returns the path of cmd.exe: COMSPEC of the environment of the
// child, or of hail, or the one in the folder of the system.
func comspec(env []string) string {
	for _, kv := range env {
		if name, value, ok := strings.Cut(kv, "="); ok && strings.EqualFold(name, "COMSPEC") && value != "" {
			return value
		}
	}
	if v := os.Getenv("COMSPEC"); v != "" {
		return v
	}
	dir, err := windows.GetSystemDirectory()
	if err != nil {
		return `C:\Windows\System32\cmd.exe`
	}
	return dir + `\cmd.exe`
}

// enter puts the suspended child pid in its job object, and lets it run: a
// new job object, or the job object of the group that attr names.
func (s *sysProcess) enter(pid int, attr *Attr) error {
	const access = windows.PROCESS_SET_QUOTA | windows.PROCESS_TERMINATE | windows.PROCESS_QUERY_LIMITED_INFORMATION
	h, err := windows.OpenProcess(access, false, uint32(pid))
	if err != nil {
		return fmt.Errorf("opening process %d: %w", pid, err)
	}
	defer windows.CloseHandle(h)
	joined := false
	if attr.Setpgid && attr.Pgid != 0 {
		groupsMu.Lock()
		job, ok := groups[attr.Pgid]
		groupsMu.Unlock()
		if !ok {
			return fmt.Errorf("joining process group %d: %w", attr.Pgid, syscall.ESRCH)
		}
		// Each child holds its own handle of the job of its group.
		if err := windows.DuplicateHandle(windows.CurrentProcess(), job, windows.CurrentProcess(), &s.job, 0, false, windows.DUPLICATE_SAME_ACCESS); err != nil {
			return fmt.Errorf("joining process group %d: %w", attr.Pgid, err)
		}
		joined = true
	} else if s.job, err = windows.CreateJobObject(nil, nil); err != nil {
		return fmt.Errorf("making a job object: %w", err)
	}
	if err := windows.AssignProcessToJobObject(s.job, h); err != nil {
		_ = windows.CloseHandle(s.job)
		return fmt.Errorf("putting process %d in its job object: %w", pid, err)
	}
	if attr.Setpgid && !joined {
		var dup windows.Handle
		if windows.DuplicateHandle(windows.CurrentProcess(), s.job, windows.CurrentProcess(), &dup, 0, false, windows.DUPLICATE_SAME_ACCESS) == nil {
			groupsMu.Lock()
			groups[pid] = dup
			groupsMu.Unlock()
		}
	}
	if err := resume(pid); err != nil {
		_ = windows.CloseHandle(s.job)
		return err
	}
	return nil
}

// resume lets the suspended process pid run. A process that starts
// suspended has one thread.
func resume(pid int) error {
	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPTHREAD, 0)
	if err != nil {
		return fmt.Errorf("listing the threads of process %d: %w", pid, err)
	}
	defer windows.CloseHandle(snap)
	te := windows.ThreadEntry32{Size: uint32(unsafe.Sizeof(windows.ThreadEntry32{}))}
	resumed := 0
	for err = windows.Thread32First(snap, &te); err == nil; err = windows.Thread32Next(snap, &te) {
		if te.OwnerProcessID != uint32(pid) {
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
		resumed++
	}
	if resumed == 0 {
		return fmt.Errorf("resuming process %d: it has no thread: %w", pid, syscall.ESRCH)
	}
	return nil
}

// nextChange waits for the child to end through the exec.Cmd. Windows has
// no stops, so without wait there is nothing to report.
func (p *Process) nextChange(wait bool) (Status, bool, error) {
	if !wait {
		return Status{}, false, nil
	}
	err := p.sys.cmd.Wait()
	children.Delete(p.Pid)
	groupsMu.Lock()
	if job, ok := groups[p.Pid]; ok {
		_ = windows.CloseHandle(job)
		delete(groups, p.Pid)
	}
	groupsMu.Unlock()
	_ = windows.CloseHandle(p.sys.job)
	var exitErr *exec.ExitError
	if err != nil && !errors.As(err, &exitErr) {
		return Status{}, false, fmt.Errorf("waiting for process %d: %w", p.Pid, err)
	}
	return windowsStatus(uint32(p.sys.cmd.ProcessState.ExitCode()), syscall.Signal(p.sys.killed.Load())), true, nil
}
