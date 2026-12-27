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
	"strings"
	"syscall"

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
	// Settings holds the other attributes, such as a niceness, an
	// affinity or a root directory. Root is relative to the directory of
	// the invocation. With a Root, the program is found in the new root.
	Settings proc.Settings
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
	if (len(attr.Ignore) > 0 || len(attr.Default) > 0) && r.Starter == "" && runtime.Compiler != "tinygo" && runtime.GOOS != "windows" {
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
	files, closeChild, copies, input := r.files(inv)
	file, dir, env := nativeForm(file, inv.Dir, inv.Env)
	pa := &proc.Attr{
		Dir:        dir,
		Env:        env,
		Files:      files,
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
	p, err := proc.Start(file, argv, pa)
	if errors.Is(err, syscall.ENOEXEC) && !settings.Search && !entered {
		// execvp runs a file that the kernel does not take with the shell.
		p, err = proc.Start("/bin/sh", append([]string{argv[0], inv.Abs(file)}, argv[1:]...), pa)
	}
	closeChild()
	if err != nil {
		if input != nil {
			input.finish()
		}
		for _, t := range copies {
			_ = t.Wait()
		}
		return Result{}, execError(name, err)
	}
	if attr.Detach && (attr.Fork || r.Replace) {
		// The program goes on alone. A task reaps it when it ends, and
		// the copy of the input goes on while it reads.
		if input != nil {
			input.leave()
		}
		Go(func() {
			_, _ = p.Wait()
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
		st, err := p.Wait()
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
	if input != nil {
		input.finish()
	}
	for _, t := range copies {
		_ = t.Wait()
	}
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
	if inv.Umask != r.Umask {
		pa.SetUmask, pa.Umask = true, uint32(inv.Umask)
	}
	return Result{}, true, execError(argv[0], proc.Exec(argv[0], argv, pa))
}

// execError returns the error of a program name that did not start: the
// *proc.AttrError of a setting that failed, or an *fs.PathError with the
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

// files returns the descriptors 0, 1 and 2 of the child. A file of the
// system passes as it is. Any other reader or writer gets a pipe and a
// task that copies it. closeChild closes the ends of the pipes that the
// child holds, after the start. The task of a pipe of output ends when the
// child and every process that holds the pipe end. Any other input
// becomes the shared input of inv, and input copies it into the pipe of
// the child until the runner finishes the copy (sharedInput).
func (r *ProcessRunner) files(inv *Invocation) (files []*os.File, closeChild func(), copies []*Task, input *inputCopy) {
	files = make([]*os.File, 3)
	var child []*os.File
	if f, ok := inv.Stdin.(*os.File); ok {
		files[0] = f
	} else if inv.Stdin != nil {
		if pr, pw, err := os.Pipe(); err == nil {
			files[0] = pr
			input = copyInput(shareInput(inv), pr, pw)
		}
	}
	for i, w := range []io.Writer{inv.Stdout, inv.Stderr} {
		if f, ok := w.(*os.File); ok {
			files[i+1] = f
			continue
		}
		if w == nil {
			continue
		}
		if i == 1 && files[1] != nil && sameWriter(w, inv.Stdout) {
			// One writer for both outputs gets one pipe on both
			// descriptors, so that it gets the writes of the child in
			// their order, as watch needs.
			files[2] = files[1]
			continue
		}
		pr, pw, err := os.Pipe()
		if err != nil {
			continue
		}
		files[i+1] = pw
		child = append(child, pw)
		out := w
		copies = append(copies, Go(func() {
			_, _ = io.Copy(out, pr)
			_ = pr.Close()
		}))
	}
	return files, func() {
		for _, f := range child {
			_ = f.Close()
		}
	}, copies, input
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
