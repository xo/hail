package proc

import (
	"errors"
	"fmt"
	"os"
	"strconv"
	"syscall"
)

// ErrNotSupported is the error of [Start] in a build that cannot start a
// child: a build by TinyGo for a platform other than Linux, and the
// WebAssembly builds. It wraps [errors.ErrUnsupported].
var ErrNotSupported = fmt.Errorf("this build cannot start a process: %w", errors.ErrUnsupported)

// Attr is what the child gets from hail when it starts.
type Attr struct {
	// Dir is the working directory of the child, as a path of the operating
	// system. An empty Dir gives the child the directory of hail. A relative
	// path of [Start] is relative to Dir.
	Dir string
	// Env is the environment of the child, as "KEY=value" strings. The child
	// gets exactly these strings. A nil Env gives the child an empty
	// environment, not the environment of hail.
	Env []string
	// Files gives the descriptors of the child: Files[i] becomes descriptor
	// i of the child. A nil entry leaves descriptor i closed in the child.
	// When Files has fewer than three entries, the descriptors from len(Files)
	// to 2 are closed too. The child gets no other descriptor of hail.
	//
	// On Windows, the child gets only the first three entries, as a program
	// of Windows has no other descriptors, and a nil entry gives the null
	// device instead of a closed descriptor.
	Files []*os.File

	// Setpgid puts the child in the process group Pgid. When Pgid is 0, the
	// child starts a new group, with its process ID as the ID of the group.
	// On Windows, the child leads a console process group of its own, and
	// joins the job object of the group Pgid, or a new one when Pgid is 0.
	Setpgid bool
	// Pgid is the process group of the child when Setpgid is set.
	Pgid int

	// Setsid starts the child in a new session, as the leader of its own
	// process group. It cannot go with Setpgid. Setctty then makes
	// descriptor 0 of the child its controlling terminal. A test of an
	// interactive shell starts the shell this way on a pseudo-terminal.
	// Windows has neither, and Start there fails when Setsid is set.
	Setsid  bool
	Setctty bool

	// Foreground gives the terminal on the descriptor TTY of hail to the
	// process group of the child. It needs Setpgid.
	Foreground bool
	// TTY is the descriptor of hail that holds the terminal when Foreground
	// is set.
	TTY int

	// SetUmask gives the child the umask Umask. Limits are limits of
	// resources for the child. A child with either one starts through a
	// copy of hail at the path Starter, which sets them and then runs the
	// child in its own process (D6). Windows has neither, and leaves them
	// out. On FreeBSD, a child whose argv[0] is longer than its path
	// starts through the starter too, when Starter is set, so that it
	// keeps its argv[0].
	SetUmask bool
	Umask    uint32
	Limits   []Limit
	Starter  string
	// OwnUmask gives the child the umask of SetUmask without the
	// starter: the process sets its own umask just before the fork and
	// puts it back just after. Only a process that holds nothing but an
	// applet sets it, such as a standalone binary of run-parts (D57).
	// The shell never does (D7).
	OwnUmask bool

	// Ignore holds the signals that the child starts with ignored, as a
	// shell starts the programs of a list that ends with & with SIGINT
	// and SIGQUIT ignored. A signal that hail itself ignores stays ignored
	// in the child anyway. Under Go, a child that must ignore a signal
	// that hail does not ignore starts through the starter, as for a
	// umask, because os/exec cannot set the action of a signal in the
	// child. On Windows, a child that ignores SIGINT leads a console
	// process group of its own, which Ctrl-C at the console does not
	// reach. Windows leaves out the other signals.
	Ignore []syscall.Signal
	// Default holds the signals that the child starts with their default
	// action, though hail ignores them, as an interactive shell with job
	// control ignores SIGTTIN and SIGTTOU and its programs do not. A
	// signal of Ignore wins. Under Go, such a child starts through the
	// starter.
	Default []syscall.Signal

	// Settings holds the attributes that a wrapper, such as nice or
	// chroot, gives the child (D57). A child with one of them starts
	// through the starter, which sets them on its own process before it
	// calls execve. [Exec] sets them on the process itself.
	Settings Settings
	// Namespaces holds the namespaces of the child, when it is not nil.
	Namespaces *Namespaces
}

// Settings holds the attributes of a process that a wrapper gives its
// program. The zero value changes nothing. A setting that the system lacks
// fails with an [*AttrError] that wraps [errors.ErrUnsupported].
type Settings struct {
	// Nice adds to the niceness, as nice(2) does. The kernel keeps the
	// result between -20 and 19. On Windows, the result is a priority class
	// (internal/winprio).
	Nice int
	// SetIOPrio gives the process the I/O priority IOPrio, as
	// ioprio_set(2) takes it: the class in the bits from 13 up, and the
	// level in the bits below.
	SetIOPrio bool
	IOPrio    int
	// Sched gives the process a scheduling policy, as sched_setattr(2)
	// does, when it is not nil.
	Sched *Sched
	// CPUs is the CPU affinity, as a mask of 64 processors in each word,
	// the lowest first. A nil CPUs leaves the affinity.
	CPUs []uint64
	// SetPersonality gives the process the execution domain Personality,
	// as personality(2) does.
	SetPersonality bool
	Personality    uint32
	// Root is the root directory, as chroot(2) sets it, relative to Dir.
	// The process then changes its directory to the new root, unless
	// KeepDir is set.
	Root    string
	KeepDir bool
	// SetGroups, SetGID and SetUID give the process the supplementary
	// groups Groups, the group ID GID and the user ID UID, in that order,
	// after Root.
	SetGroups bool
	Groups    []int
	SetGID    bool
	GID       int
	SetUID    bool
	UID       int
	// Search makes the path of [Start] or [Exec] a name to find in the
	// PATH of Env after the other settings, as execvp of glibc finds it.
	// A name with a slash is a path.
	Search bool
	// Privs holds the privileges of setpriv, when it is not nil.
	Privs *Privs
	// SetOOMScore gives the process the adjustment OOMScore, from -1000 to
	// 1000. Linux ends a process with a high one first when it has no
	// memory left. The other systems have none.
	SetOOMScore bool
	OOMScore    int
}

// Sched is a scheduling policy for [Settings].
type Sched struct {
	// Policy is the policy, such as SCHED_FIFO.
	Policy int
	// Priority is the static priority of a real-time policy.
	Priority int
	// ResetOnFork gives the children of the process the default policy.
	ResetOnFork bool
	// Runtime, Deadline and Period are the times of SCHED_DEADLINE, in
	// nanoseconds.
	Runtime, Deadline, Period uint64
}

// changes reports whether s changes an attribute.
func (s *Settings) changes() bool {
	return s.Nice != 0 || s.SetIOPrio || s.Sched != nil || s.CPUs != nil ||
		s.SetPersonality || s.Root != "" || s.SetGroups || s.SetGID || s.SetUID || s.Search || s.Privs != nil || s.SetOOMScore
}

// Changes reports whether s sets an attribute of the child, or asks the
// starter to search for it, so that the child must start as a process.
func (s *Settings) Changes() bool {
	return s.changes()
}

// Setting names an attribute of [Settings] in an [AttrError].
type Setting string

// The settings that can fail.
const (
	SettingNice        Setting = "nice"
	SettingIOPrio      Setting = "ioprio"
	SettingSched       Setting = "sched"
	SettingCPUs        Setting = "cpus"
	SettingPersonality Setting = "personality"
	SettingRoot        Setting = "root"
	SettingChdir       Setting = "chdir"
	SettingGroups      Setting = "groups"
	SettingGID         Setting = "gid"
	SettingUID         Setting = "uid"
	SettingSetsid      Setting = "setsid"
	SettingCtty        Setting = "ctty"
	SettingOOMScore    Setting = "oomscore"
)

// AttrError is the error of a setting that the process could not take.
// No program ran.
type AttrError struct {
	// Setting is the attribute that failed.
	Setting Setting
	// Pid is the process that the setting failed in.
	Pid int
	// Err is the error of the system call, such as [syscall.EPERM].
	Err error
}

func (e *AttrError) Error() string {
	return "setting " + string(e.Setting) + ": " + e.Err.Error()
}

func (e *AttrError) Unwrap() error {
	return e.Err
}

// Process is a child that [Start] started.
type Process struct {
	// Pid is the process ID of the child.
	Pid int

	sys sysProcess
}

// Wait waits for the child to end and gives its status. The error is not
// nil only when the wait itself failed. A child that ended with a status
// other than 0 is not an error. Call Wait or WaitChange until the child
// ended, or it stays a zombie. Call one of them from one goroutine at a
// time.
func (p *Process) Wait() (Status, error) {
	for {
		st, err := p.WaitChange()
		if err != nil || !st.Stopped && !st.Continued {
			return st, err
		}
	}
}

// WaitChange waits until the child ends, stops or goes on after a stop,
// and gives its status, as a shell with job control waits. Status.Stopped
// and Status.Continued tell the two changes that are not an end. Windows
// has no stops, and there WaitChange waits for the end.
func (p *Process) WaitChange() (Status, error) {
	st, _, err := p.nextChange(true)
	return st, err
}

// PollChange gives the next change of the child, as WaitChange does, but does
// not wait. It returns false when the child has no change to report. The system
// keeps only the last stop or continue that no wait took, and forgets an older
// one. So after a stop from WaitChange, the last change that PollChange gives
// says whether the child is still stopped. PollChange follows the rule of
// WaitChange: one goroutine at a time.
func (p *Process) PollChange() (Status, bool, error) {
	return p.nextChange(false)
}

// Status is how a child ended.
type Status struct {
	// Code is the exit status of the child, or -1 when a signal ended it.
	Code int
	// Signal is the signal that ended the child, or nil when the child
	// exited. Where the package syscall has the type Signal, Signal holds a
	// [syscall.Signal].
	Signal os.Signal
	// CoreDumped is true when the signal that ended the child also wrote a
	// core file.
	CoreDumped bool
	// Stopped is true when the child did not end but stopped, from
	// WaitChange. Signal then holds the signal that stopped it, and Code
	// is -1.
	Stopped bool
	// Continued is true when the child did not end but went on after a
	// stop, from WaitChange. Code is then -1.
	Continued bool
}

// Exited reports whether the child ended with an exit status, and not by a
// signal. A child that stopped or went on did not end.
func (s Status) Exited() bool {
	return s.Signal == nil && !s.Stopped && !s.Continued
}

// String gives the status as os/exec does, as in "exit status 1" or
// "signal: killed".
func (s Status) String() string {
	switch {
	case s.Stopped:
		return "stop signal: " + s.Signal.String()
	case s.Continued:
		return "continued"
	case s.Signal == nil:
		return "exit status " + strconv.Itoa(s.Code)
	}
	str := "signal: " + s.Signal.String()
	if s.CoreDumped {
		str += " (core dumped)"
	}
	return str
}

// Start starts the file at path, with the arguments argv and the attributes
// attr. path is the file to run, already found by the caller: Start does
// not search $PATH. argv[0] is the name that the child sees. A nil attr is
// the same as an empty [Attr].
//
// Start returns after the child called execve, or with the error of the step
// that failed. The error of execve wraps its errno, such as
// [syscall.ENOENT], [syscall.EACCES] or [syscall.ENOEXEC]. When Start fails,
// no child is left behind.
func Start(path string, argv []string, attr *Attr) (*Process, error) {
	if attr == nil {
		attr = &Attr{}
	}
	switch {
	case len(argv) == 0:
		return nil, fmt.Errorf("starting %s: the argument list is empty", path)
	case attr.Foreground && !attr.Setpgid:
		return nil, fmt.Errorf("starting %s: Foreground needs Setpgid", path)
	case attr.Setsid && attr.Setpgid:
		return nil, fmt.Errorf("starting %s: Setsid cannot go with Setpgid", path)
	case attr.Setctty && !attr.Setsid:
		return nil, fmt.Errorf("starting %s: Setctty needs Setsid", path)
	}
	if err := checkSettings(&attr.Settings); err != nil {
		return nil, fmt.Errorf("starting %s: %w", path, err)
	}
	if err := checkNamespaces(attr.Namespaces); err != nil {
		return nil, fmt.Errorf("starting %s: %w", path, err)
	}
	if err := checkEnter(attr); err != nil {
		return nil, fmt.Errorf("starting %s: %w", path, err)
	}
	attr = keepDir(tellIgnored(path, attr))
	var p *Process
	var err error
	if needsStarter(path, argv, attr) {
		p, err = startStarter(path, argv, attr)
	} else if attr.SetUmask && attr.OwnUmask {
		withUmask(attr.Umask, func() {
			p, err = start(path, argv, attr)
		})
	} else {
		p, err = start(path, argv, attr)
	}
	if err != nil {
		return nil, fmt.Errorf("starting %s: %w", path, err)
	}
	return p, nil
}
