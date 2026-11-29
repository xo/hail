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
	return p.waitChange()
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
	var p *Process
	var err error
	if needsStarter(path, argv, attr) {
		p, err = startStarter(path, argv, attr)
	} else {
		p, err = start(path, argv, attr)
	}
	if err != nil {
		return nil, fmt.Errorf("starting %s: %w", path, err)
	}
	return p, nil
}
