package applet

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"syscall"

	"github.com/xo/hail/internal/sigdie"
	"github.com/xo/hail/proc"
	"github.com/xo/hail/vfs"
)

// ProcAttr holds the attributes of a process that a wrapper gives its
// program, such as the new process group of timeout (D56). A wrapper never
// sets them on its own process. The runner of a whole process can set them
// on that process before it executes the program (D57).
type ProcAttr struct {
	// NewGroup starts the program in a process group of its own, as
	// timeout does. A signal of Signals then goes to the whole group.
	NewGroup bool
	// Setsid starts the program in a new session, as setsid does.
	Setsid bool
	// Ignore holds the signals that the program starts with ignored, and
	// Default the signals that it starts with their default action.
	Ignore, Default []syscall.Signal
	// Signals carries signals for the program while it runs. The runner
	// sends each one to the program, or to its group with NewGroup.
	Signals <-chan syscall.Signal

	// Arg0 replaces argv[0] in the arguments that the program sees, when
	// it is not "", as sshd names a login shell "-bash". argv[0] still
	// names the file. It has no effect with Replace.
	Arg0 string

	// Replace says that the wrapper ends when its program starts, as
	// nice, nohup and chroot do. In a whole process, the runner then sets
	// the attributes on that process and replaces it with the program
	// through execve, and RunAttr returns only when that fails (D57). The
	// program is found after the attributes are set, as execvp finds it.
	Replace bool
	// Ctty makes the terminal on descriptor 0 the controlling terminal of
	// the new session of Setsid, as setsid -c does.
	Ctty bool
	// Fork runs the program of Setsid as a new process, even where it
	// could replace the wrapper, as setsid -f does. Without Fork, a whole
	// process that leads its process group cannot start a session, and
	// also runs the program as a new process.
	Fork bool
	// Detach returns status 0 as soon as the program starts as a new
	// process, without waiting for it, as setsid does without -w. In the
	// shell, the program of Setsid starts as a new process only with
	// Fork.
	Detach bool
	// Leave says that the runner does not wait for a process that the
	// program started and left behind, and that still holds the pipe of an
	// output. The runner copies all that the pipe holds when the program
	// ends, and then closes it. It has no effect where the system cannot
	// tell whether a pipe holds something, as on Windows and under TinyGo:
	// there the runner waits.
	Leave bool
	// Settings holds the other attributes, such as a niceness, an
	// affinity or a root directory. Root is relative to the directory of
	// the invocation. With a Root, the program is found in the new root.
	Settings proc.Settings
	// Limits holds limits of the program, as prlimit gives them. They come
	// after those of the shell.
	Limits []LimitRange
	// Namespaces holds the namespaces of the program, as unshare gives
	// them. Linux refuses a new user namespace to a process with more
	// than one thread, so a program with namespaces always starts as a
	// new process, and never replaces the wrapper (D57). With a Root, the
	// program is found in the new root, and Dir of Namespaces is its
	// directory there. With Enter, the program is found in the namespaces
	// that it enters (D127).
	Namespaces *proc.Namespaces
}

// AttrRunner is a [Runner] that gives a program the attributes of a
// [ProcAttr]. A wrapper that needs one of them asserts that inv.Runner is
// an AttrRunner.
type AttrRunner interface {
	Runner
	// RunAttr runs the program as Run does, with the attributes attr.
	RunAttr(ctx context.Context, inv *Invocation, argv []string, attr ProcAttr) (Result, error)
}

// ProcessRunner runs a program as a child process through proc, the only
// package that starts a child (rule 14 of AGENTS.md). It finds the program
// as execvp of glibc does: a name with a slash is a path, and another name
// is a file on PATH, never a function or a builtin of the shell (D48, D56).
type ProcessRunner struct {
	// Starter is the path of a copy of hail that sets the attributes that
	// os/exec cannot set, such as an ignored signal (D6). It is "" where
	// there is none, as in a standalone binary of an applet (D54).
	Starter string
	// Umask is the umask of the process. A program whose invocation has
	// another umask starts through the starter, which sets it. In a whole
	// process without a starter, proc sets the umask of the process
	// around the start instead.
	Umask fs.FileMode
	// Replace is true in a whole process, which holds nothing but the
	// applet (D57). The program of a ProcAttr with Replace then replaces
	// the process.
	Replace bool
	// State holds the state of the shell that each program gets. It is
	// empty in a whole process, whose programs get the state of the
	// process from the kernel.
	State ProgramState
}

// ProgramState holds the state of a shell that every program of an applet
// gets, and that the process of hail does not have (W305). The other parts,
// which are the directory, the environment, the umask and the descriptors,
// come from the invocation. An attribute of the wrapper wins over the state,
// as nohup ignores SIGHUP whatever the shell does. An applet does not see
// the state.
type ProgramState struct {
	// Limits holds the limits that ulimit set.
	Limits []proc.Limit
	// Ignore holds the signals that the shell ignores, and Default those
	// that a program of the shell starts with their default action though
	// the process of hail ignores them.
	Ignore, Default []syscall.Signal
	// Group is the process group of the job of the applet, or 0 when the
	// program stays in the group of hail.
	Group int
	// NoStop is true when the applet has no job in a shell with job
	// control. SIGTSTP from the terminal then cannot stop hail, so the
	// runner makes a program that it stopped go on.
	NoStop bool
}

// apply gives pa the state st. pa holds the attributes of the wrapper.
func (st *ProgramState) apply(pa *proc.Attr) {
	pa.Limits = st.Limits
	ignore, dfl := pa.Ignore, pa.Default
	pa.Ignore = addSignals(ignore, st.Ignore, dfl)
	pa.Default = addSignals(dfl, st.Default, ignore)
	if st.Group != 0 && !pa.Setpgid && !pa.Setsid {
		pa.Setpgid, pa.Pgid = true, st.Group
	}
}

// addSignals returns the signals sigs and those of more that are not in
// sigs and not in except.
func addSignals(sigs, more, except []syscall.Signal) []syscall.Signal {
	out := slices.Clip(sigs)
	for _, sig := range more {
		if !slices.Contains(sigs, sig) && !slices.Contains(except, sig) {
			out = append(out, sig)
		}
	}
	return out
}

// Run runs the program argv[0] with the arguments argv.
func (r *ProcessRunner) Run(ctx context.Context, inv *Invocation, argv []string) (Result, error) {
	return r.RunAttr(ctx, inv, argv, ProcAttr{})
}

// RunAttr runs the program argv[0] with the arguments argv and the
// attributes attr. The program gets the files, the directory and the
// environment of inv. When ctx ends, the program gets the signal of the
// cause of ctx, or SIGKILL.
func (r *ProcessRunner) RunAttr(ctx context.Context, inv *Invocation, argv []string, attr ProcAttr) (Result, error) {
	if len(argv) == 0 {
		return Result{}, errors.New("no program to run")
	}
	if res, ok, err := r.replace(inv, argv, attr); ok {
		return res, err
	}
	if (len(attr.Ignore) > 0 || slices.ContainsFunc(attr.Default, sigdie.Ignored)) && r.Starter == "" && runtime.Compiler != "tinygo" && runtime.GOOS != "windows" {
		// os/exec cannot set the action of a signal in the child, and
		// proc then needs the starter, which a standalone binary lacks.
		return Result{}, &fs.PathError{Op: "exec", Path: argv[0], Err: errNoStarter}
	}
	settings := attr.Settings
	file := argv[0]
	entered := attr.Namespaces != nil && attr.Namespaces.Enter != nil
	if entered {
		// The child finds the program, in the PATH of inv.Env.
	} else if ns := attr.Namespaces; ns != nil && ns.Root != "" {
		f, err := inv.lookPathIn(ns.Root, argv[0])
		if err != nil {
			return Result{}, err
		}
		file = f
	} else if settings.Root != "" {
		// The starter finds the program in the new root.
		settings.Root = inv.Abs(settings.Root)
		settings.Search = true
	} else {
		f, err := inv.LookPath(argv[0])
		if err != nil {
			return Result{}, err
		}
		file = inv.Abs(f)
	}
	name := argv[0]
	if attr.Arg0 != "" {
		argv = append([]string{attr.Arg0}, argv[1:]...)
	}
	if hostWindows && !settings.Search {
		var err error
		if file, argv, err = inv.winScript(file, argv); err != nil {
			return Result{}, execError(name, err)
		}
	}
	limits, err := procLimits(attr.Limits)
	if err != nil {
		return Result{}, err
	}
	files, err := r.files(inv, file)
	if err != nil {
		return Result{}, execError(name, err)
	}
	if hostWindows && argv[0] == name && hasSlash(name) {
		// A program of Windows can use its own name to start itself again, as
		// ssh -J does. The shell gives it the path of Windows too.
		argv = append([]string{vfs.HostMSYS().NativeBackslash(file)}, argv[1:]...)
	}
	file, dir, env := nativeForm(file, inv.Dir, inv.Env)
	pa := &proc.Attr{
		Dir:        dir,
		Env:        env,
		Files:      files.list,
		Setpgid:    attr.NewGroup,
		Setsid:     attr.Setsid,
		Setctty:    attr.Setsid && attr.Ctty,
		Ignore:     attr.Ignore,
		Default:    attr.Default,
		Starter:    r.Starter,
		Settings:   settings,
		Namespaces: attr.Namespaces,
	}
	if pa.Namespaces != nil && pa.Starter == "" {
		// A link to hail has a copy of hail, which takes the steps that
		// os/exec cannot take in the namespaces. A standalone binary has
		// none.
		pa.Starter = inv.Hail()
	}
	if inv.Umask != r.Umask {
		pa.SetUmask, pa.Umask = true, uint32(inv.Umask)
		// A whole process without a starter sets its own umask around
		// the start, as D57 allows.
		pa.OwnUmask = r.Replace && r.Starter == ""
	}
	r.State.apply(pa)
	pa.Limits = append(slices.Clip(pa.Limits), limits...)
	p, err := startProgram(file, argv, pa)
	if errors.Is(err, syscall.ENOEXEC) && !settings.Search && !entered {
		// execvp runs a file that the kernel does not take with the shell.
		p, err = startProgram("/bin/sh", append([]string{argv[0], inv.Abs(file)}, argv[1:]...), pa)
	}
	files.started()
	if err != nil {
		files.finish()
		return Result{}, execError(name, err)
	}
	if attr.Detach && (attr.Fork || r.Replace) {
		// The program goes on alone. A task reaps it when it ends, and
		// the copy of the input goes on while it reads.
		if files.input != nil {
			files.input.leave()
		}
		Go(func() {
			_, _ = p.Wait()
			files.release()
		})
		return Exit(0), nil
	}
	target := p.Pid
	if attr.NewGroup || attr.Setsid {
		target = -p.Pid
	}
	type waited struct {
		st  proc.Status
		err error
	}
	done := make(chan waited, 1)
	waiter := Go(func() {
		st, err := r.State.wait(p)
		done <- waited{st, err}
	})
	var w waited
	ctxDone := ctx.Done()
loop:
	for {
		select {
		case w = <-done:
			break loop
		case sig := <-attr.Signals:
			_ = killChild(target, sig)
		case <-ctxDone:
			sig := syscall.Signal(9)
			var sc *SignalCause
			if errors.As(context.Cause(ctx), &sc) {
				sig = sc.Signal
			}
			_ = killChild(target, sig)
			ctxDone = nil
		}
	}
	_ = waiter.Wait()
	if attr.Leave {
		files.leave()
	}
	files.finish()
	if w.err != nil {
		return Result{}, w.err
	}
	if s, ok := w.st.Signal.(syscall.Signal); ok && s != 0 {
		return Killed(s), nil
	}
	return Exit(w.st.Code & 0xff), nil
}

// errNoStarter is the error of a program whose attributes need the
// starter, in a process that has none.
var errNoStarter = fmt.Errorf("no copy of hail can set the signals of the program: %w", errors.ErrUnsupported)

// replace replaces a whole process with the program argv, as D57 says,
// when r, attr and the files of inv allow it. It returns false when the
// program must start as a new process instead. Otherwise it returns only
// when the program could not replace the process.
func (r *ProcessRunner) replace(inv *Invocation, argv []string, attr ProcAttr) (Result, bool, error) {
	if !r.Replace || !attr.Replace || !proc.CanExec || attr.Signals != nil || attr.Detach && !attr.Setsid || attr.Namespaces != nil {
		return Result{}, false, nil
	}
	if attr.Setsid && (attr.Fork || proc.GroupLeader()) {
		return Result{}, false, nil
	}
	files := make([]*os.File, 3)
	for i, s := range []any{inv.Stdin, inv.Stdout, inv.Stderr} {
		switch f := s.(type) {
		case nil:
		case *os.File:
			files[i] = f
		default:
			return Result{}, false, nil
		}
	}
	_, dir, env := nativeForm("", inv.Dir, inv.Env)
	pa := &proc.Attr{
		Dir:      dir,
		Env:      env,
		Files:    files,
		Setpgid:  attr.NewGroup && !attr.Setsid,
		Setsid:   attr.Setsid,
		Setctty:  attr.Setsid && attr.Ctty,
		Ignore:   attr.Ignore,
		Default:  attr.Default,
		Settings: attr.Settings,
	}
	pa.Settings.Search = true
	limits, err := procLimits(attr.Limits)
	if err != nil {
		return Result{}, true, err
	}
	pa.Limits = limits
	if inv.Umask != r.Umask {
		pa.SetUmask, pa.Umask = true, uint32(inv.Umask)
	}
	return Result{}, true, execError(argv[0], proc.Exec(argv[0], argv, pa))
}

// execError returns the error of a program name that did not start: the
// *proc.AttrError of a setting that failed, the *proc.LimitError of a limit, or an *fs.PathError with the
// errno of execve.
func execError(name string, err error) error {
	var ae *proc.AttrError
	if errors.As(err, &ae) {
		return ae
	}
	var ne *proc.NSError
	if errors.As(err, &ne) {
		return ne
	}
	var le *proc.LimitError
	if errors.As(err, &le) {
		return le
	}
	return &fs.PathError{Op: "exec", Path: name, Err: rootError(err)}
}

// rootError returns the errno inside the error err of proc.Start.
func rootError(err error) error {
	var errno syscall.Errno
	if errors.As(err, &errno) {
		return errno
	}
	return err
}

// startProgram starts the program file, as proc.Start does. When the process
// group of the job is gone, as after its keeper died, the program starts in
// the group of hail.
func startProgram(file string, argv []string, pa *proc.Attr) (*proc.Process, error) {
	p, err := proc.Start(file, argv, pa)
	if err != nil && pa.Setpgid && pa.Pgid != 0 && !errors.Is(err, syscall.ENOEXEC) {
		pa.Setpgid, pa.Pgid = false, 0
		p, err = proc.Start(file, argv, pa)
	}
	return p, err
}

// wait waits for the end of the program p.
func (st *ProgramState) wait(p *proc.Process) (proc.Status, error) {
	for {
		ps, err := p.WaitChange()
		if err != nil || !ps.Stopped && !ps.Continued {
			return ps, err
		}
		st.changed(p, ps)
	}
}

// changed acts on ps, a stop or a continue of the program p.
func (st *ProgramState) changed(p *proc.Process, ps proc.Status) {
	if st.NoStop && ps.Stopped {
		goOn(p.Pid, ps)
	}
}

// ProgramFiler is an optional method of a file of an invocation. It gives
// the file of the system that a program gets for it, so that the program of
// a wrapper reads the terminal or the file itself, and not a pipe.
type ProgramFiler interface {
	// ProgramFile returns the file, or nil when the descriptor of the
	// program is closed. It returns false when the system has no such
	// file, and the program then gets a pipe.
	ProgramFile() (*os.File, bool)
}

// ProgramDescriptors is an optional part of [Descriptors]. It gives a
// program the descriptors above 2, as a shell gives them to each program.
// A whole process does not have it, because the kernel gives them there.
type ProgramDescriptors interface {
	// ProgramFiles returns the files of the descriptors from 3 up, with
	// nil for one that is closed. The caller calls started after the start
	// of the program, and ended after its end.
	ProgramFiles() (files []*os.File, started, ended func(), err error)
}

// programFile returns the file of the system that a program gets for the
// file f of an invocation, as [ProgramFiler] gives it.
func programFile(f any) (*os.File, bool) {
	switch f := f.(type) {
	case nil:
		return nil, true
	case *os.File:
		return f, true
	case ProgramFiler:
		return f.ProgramFile()
	}
	return nil, false
}

// programFiles holds the descriptors of a program, and what the runner
// closes and ends for them.
type programFiles struct {
	list []*os.File
	// child holds the ends of the pipes that the program holds.
	child []*os.File
	// copies holds the tasks that copy the output, and input the copy of
	// the input, or nil.
	copies []*Task
	output []*outputCopy
	input  *inputCopy
	// aboveStarted and aboveEnded are the functions of ProgramFiles, or nil.
	aboveStarted, aboveEnded func()
}

// started closes the ends of the pipes that the program holds, after its
// start.
func (f *programFiles) started() {
	for _, c := range f.child {
		_ = c.Close()
	}
	if f.aboveStarted != nil {
		f.aboveStarted()
	}
}

// finish ends the copies after the end of the program, or after a start
// that failed.
func (f *programFiles) finish() {
	if f.input != nil {
		f.input.finish()
	}
	for _, t := range f.copies {
		_ = t.Wait()
	}
	f.release()
}

// leave lets the copies of the output end without the end of the pipes.
func (f *programFiles) leave() {
	for _, c := range f.output {
		c.leave()
	}
}

// release ends the copies of the descriptors above 2.
func (f *programFiles) release() {
	if f.aboveEnded != nil {
		f.aboveEnded()
	}
}

// files returns the descriptors of the program at the path program. A file of the system passes
// as it is. Any other reader or writer gets a pipe and a task that copies
// it. The task of a pipe of output ends when the program and every process
// that holds the pipe end. Any other input becomes the shared input of inv,
// and a task copies it into the pipe of the program until the runner
// finishes the copy (sharedInput).
func (r *ProcessRunner) files(inv *Invocation, program string) (*programFiles, error) {
	pf := &programFiles{list: make([]*os.File, 3)}
	if d, ok := inv.Descriptors.(ProgramDescriptors); ok {
		above, started, ended, err := d.ProgramFiles()
		if err != nil {
			return nil, err
		}
		pf.list = append(pf.list, above...)
		pf.aboveStarted, pf.aboveEnded = started, ended
	}
	if f, ok := programFile(inv.Stdin); ok {
		pf.list[0] = f
	} else if pr, pw, err := inputPipe(program); err == nil {
		pf.list[0] = pr
		pf.input = copyInput(shareInput(inv), pr, pw)
	}
	for i, w := range []io.Writer{inv.Stdout, inv.Stderr} {
		if f, ok := programFile(w); ok {
			pf.list[i+1] = f
			continue
		}
		if i == 1 && pf.list[1] != nil && sameWriter(w, inv.Stdout) {
			// One writer for both outputs gets one pipe on both
			// descriptors, so that it gets the writes of the child in
			// their order, as watch needs.
			pf.list[2] = pf.list[1]
			continue
		}
		pr, pw, err := proc.Pipe()
		if err != nil {
			continue
		}
		pf.list[i+1] = pw
		pf.child = append(pf.child, pw)
		c := &outputCopy{from: pr, to: w}
		pf.output = append(pf.output, c)
		pf.copies = append(pf.copies, Go(c.run))
	}
	return pf, nil
}

// inputPipe returns the two ends of a pipe that the program at the path program
// reads. ssh.exe of Windows needs one of its own kind.
func inputPipe(program string) (r, w *os.File, err error) {
	if base := program[strings.LastIndexAny(program, `/\`)+1:]; hostWindows && (strings.EqualFold(base, "ssh.exe") || strings.EqualFold(base, "ssh")) {
		return proc.OverlappedPipe()
	}
	return os.Pipe()
}

// sameWriter reports whether a and b are the same writer. Writers of a
// type that cannot be compared are never the same.
func sameWriter(a, b io.Writer) bool {
	t := reflect.TypeOf(a)
	return t == reflect.TypeOf(b) && t.Comparable() && a == b
}

// LookPath finds the program name as execvp of glibc does. A name with a
// slash names a file, relative to the working directory. Another name is
// searched in each folder of PATH, where an empty folder is the working
// directory. Without PATH, the folders are /bin and /usr/bin. It returns a
// path that inv resolves, or an *fs.PathError: ENOENT when no file of that
// name exists, and EACCES when one exists but cannot run.
//
// On Windows, as in Git Bash, a name is tried as it is and then with each
// extension of PATHEXT, and a file can run when its extension is in
// PATHEXT or it starts with "#!" or "MZ" (W21). A name with a slash must
// then exist.
func (inv *Invocation) LookPath(name string) (string, error) {
	if name == "" {
		return "", &fs.PathError{Op: "exec", Path: name, Err: syscall.ENOENT}
	}
	var exts []string
	if hostWindows {
		exts = vfs.PathExts(inv.Env.Get("PATHEXT"))
	}
	if hasSlash(name) {
		if !hostWindows {
			return name, nil
		}
		for _, p := range candidates(name, exts) {
			if fi, err := inv.Stat(p); err == nil && !fi.IsDir() {
				return p, nil
			}
		}
		return "", &fs.PathError{Op: "exec", Path: name, Err: syscall.ENOENT}
	}
	path, ok := inv.Env.Lookup("PATH")
	if !ok {
		path = "/bin:/usr/bin"
	}
	if hostWindows {
		path = vfs.HostMSYS().ShellList(path)
	}
	denied := false
	for _, dir := range strings.Split(path, ":") {
		if dir == "" {
			dir = "."
		}
		for _, c := range candidates(name, exts) {
			p := dir + "/" + c
			fi, err := inv.Stat(p)
			if err != nil || fi.IsDir() {
				continue
			}
			fsys, rel, err := inv.Resolve(p)
			if err != nil {
				continue
			}
			if !inv.canRun(fsys, rel, exts) {
				denied = true
				continue
			}
			return p, nil
		}
	}
	if denied {
		return "", &fs.PathError{Op: "exec", Path: name, Err: syscall.EACCES}
	}
	return "", &fs.PathError{Op: "exec", Path: name, Err: syscall.ENOENT}
}

// Runnable reports whether the file p, which is not a directory, can run:
// as access(2) with X_OK decides, and on Windows as Cygwin decides, by its
// extension or its first bytes (W21).
func (inv *Invocation) Runnable(p string) bool {
	fsys, rel, err := inv.Resolve(p)
	if err != nil {
		return false
	}
	var exts []string
	if hostWindows {
		exts = vfs.PathExts(inv.Env.Get("PATHEXT"))
	}
	return inv.canRun(fsys, rel, exts)
}

// canRun reports whether the file name of fsys, which is not a directory,
// can run. For a file of Windows, Access reads only the mode bits, which
// never allow a file to run, so canRun decides as Cygwin does, with the
// extensions exts of PATHEXT. A file in memory keeps its modes, so the
// modes decide there.
func (inv *Invocation) canRun(fsys fs.FS, name string, exts []string) bool {
	if hostWindows && vfs.IsOS(fsys) {
		return vfs.CanRunWindows(fsys, name, exts)
	}
	return vfs.Access(fsys, name, vfs.AccessExec) == nil
}

// lookPathIn finds the program name as LookPath does, inside the folder
// root, which becomes the root directory of the program. It returns the
// path of the program inside root.
func (inv *Invocation) lookPathIn(root, name string) (string, error) {
	if name == "" {
		return "", &fs.PathError{Op: "exec", Path: name, Err: syscall.ENOENT}
	}
	base := strings.TrimSuffix(inv.Abs(root), "/")
	dirs := []string{""}
	if !strings.Contains(name, "/") {
		path, ok := inv.Env.Lookup("PATH")
		if !ok {
			path = "/bin:/usr/bin"
		}
		dirs = strings.Split(path, ":")
	}
	denied := false
	for _, dir := range dirs {
		p := name
		switch {
		case dir != "":
			p = dir + "/" + name
		case !strings.Contains(name, "/"):
			p = "./" + name
		}
		full := base + "/" + strings.TrimPrefix(p, "/")
		fi, err := inv.Stat(full)
		if err != nil {
			continue
		}
		fsys, rel, err := inv.Resolve(full)
		if err != nil {
			continue
		}
		if fi.IsDir() || vfs.Access(fsys, rel, vfs.AccessExec) != nil {
			denied = true
			continue
		}
		return p, nil
	}
	if denied {
		return "", &fs.PathError{Op: "exec", Path: name, Err: syscall.EACCES}
	}
	return "", &fs.PathError{Op: "exec", Path: name, Err: syscall.ENOENT}
}
