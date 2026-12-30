// Package applet is the interface between hail and the commands that hail
// runs in its own process, the applets (D47, D49). Each applet is a
// [Command] in a package under applets/. It takes its whole world from an
// [Invocation]: its arguments, its files, its working directory, its
// environment and the parts of the system that it asks about. It never
// reaches the process itself, so that many applets can run in one process,
// and a test can give an applet a file system and a clock in memory.
//
// [Main] runs one applet as a whole process. The standalone binaries under
// cmd call it (D54), and so does hail when another program runs a
// link to it under the name of an applet (D48).
package applet

import (
	"context"
	"io"
	"io/fs"
	"path"
	"strings"
	"syscall"

	"github.com/xo/hail/vfs"
)

// Command is one applet.
type Command struct {
	// Name is the name that runs the applet, such as "cp".
	Name string
	// Run runs the applet. It returns when the applet ends, and every
	// goroutine that it started has ended.
	Run func(ctx context.Context, inv *Invocation) Result
	// Lacking is true for a name that the build lists and cannot run, such
	// as curl in a build by TinyGo. Run only says so.
	Lacking bool
}

// Result is how an applet ended: with a status, or by a signal.
type Result struct {
	// Status is the exit status, from 0 to 255. It is 128 plus the number
	// of Signal when Signal is not 0.
	Status int
	// Signal is the signal that ended the applet, or 0.
	Signal syscall.Signal
}

// Exit returns the result of an applet that ends with the status status.
func Exit(status int) Result {
	return Result{Status: status}
}

// Killed returns the result of an applet that a signal ended.
func Killed(sig syscall.Signal) Result {
	return Result{Status: 128 + int(sig), Signal: sig}
}

// Invocation is everything that one run of an applet can see.
type Invocation struct {
	// Args holds the arguments. Args[0] is the name that ran the applet,
	// as the caller gave it, such as "cp" or "/usr/bin/cp".
	Args []string

	// Stdin, Stdout and Stderr are descriptors 0, 1 and 2. A file can
	// also give more methods, such as Stat, Seek and Fd, which an applet
	// finds with a type assertion, as io/fs finds fs.ReadDirFS.
	Stdin  io.Reader
	Stdout io.Writer
	Stderr io.Writer
	// Descriptors gives the descriptors above 2, or is nil when the
	// applet gets none. Find one with [Invocation.Descriptor].
	Descriptors Descriptors

	// FS resolves an absolute path to a file system (D23).
	FS vfs.Namespace
	// Dir is the working directory, an absolute path.
	Dir string
	// Env holds the exported variables, each in the form NAME=value.
	Env Environ
	// Umask is the umask.
	Umask fs.FileMode

	// Host gives what the system gives. A test replaces one part and keeps
	// the others.
	Host Host
	// Runner runs another program, for a wrapper such as env. It is nil
	// where the applet cannot run a program.
	Runner Runner

	// PipeIgnored is true when SIGPIPE is ignored, as after trap '' PIPE.
	// Then a write to a pipe with no reader is an error that the applet
	// reports, and not the end of the applet by SIGPIPE (D49).
	PipeIgnored bool

	// Applet is the name of the applet that runs, the Name of its
	// [Command], such as "cat", whatever name ran it.
	Applet string

	// Direct is true when the applet runs under its own name, as a link
	// named cp or the standalone binary cp, and false when it runs in
	// another way, such as hail --applet=cp (D53).
	Direct bool

	// Whole is true when the applet runs as a whole process of its own,
	// from [Process], so that the process of [Invocation.PID] is the
	// applet alone, as for pgrep, which leaves itself out of its matches.
	// It is false for an applet in the shell.
	Whole bool

	// Self is the command that starts this applet as a process of its own,
	// without the arguments, for an applet that goes on in the background,
	// such as ssh-agent. It is empty where no process can start.
	Self []string

	// Gate holds the applet when its job stops, for an applet that runs
	// in the process of the shell (W83). It is nil for a whole process,
	// which the system stops itself.
	Gate Gate

	// Catcher gives the applet the signals that it catches, when it runs
	// in the process of the shell. It is nil for a whole process, which
	// gets its signals from the system.
	Catcher SignalCatcher

	// cancel ends the context of an applet that runs as a whole process,
	// with a signal as the cause, or is nil. A session of the terminal
	// calls it on SIGINT, SIGQUIT and SIGTERM.
	cancel context.CancelCauseFunc

	// unfinished lists the files that a signal removes when the applet runs
	// as a whole process, or is nil.
	unfinished *unfinished

	// argp is true after Parse of a Spec with Argp, so that a usage
	// error points to --help and --usage, as argp of glibc does.
	argp bool
	// synopsis is the line of Spec.Synopsis, after Parse.
	synopsis string
	// hint is the line of Spec.Hint, after Parse.
	hint string
}

// Name returns the name that ran the applet, Args[0], as it is. The GNU
// programs print it in the messages of getopt and in the line "Try 'NAME
// --help' for more information.", as in "/usr/bin/cat: unrecognized option
// '--foo'".
func (inv *Invocation) Name() string {
	if len(inv.Args) == 0 {
		return ""
	}
	return inv.Args[0]
}

// ShortName returns the last element of Args[0], as getprogname of gnulib
// gives it. The GNU programs print it at the start of the other messages,
// as in "cat: x: No such file or directory" for /usr/bin/cat.
func (inv *Invocation) ShortName() string {
	name := inv.Name()
	if i := strings.LastIndexByte(name, '/'); i >= 0 {
		return name[i+1:]
	}
	return name
}

// Abs returns the path p made absolute with the working directory. It does
// not clean the path.
func (inv *Invocation) Abs(p string) string {
	return vfs.Abs(inv.Dir, p)
}

// Resolve returns the file system that holds the path p, which can be
// relative to the working directory, and the name of p in that file system.
func (inv *Invocation) Resolve(p string) (fs.FS, string, error) {
	if p == "" {
		return nil, "", &fs.PathError{Op: "open", Path: p, Err: syscall.ENOENT}
	}
	abs := inv.Abs(p)
	if !vfs.IsAbs(abs) {
		// The working directory is gone, and has no path.
		return nil, "", &fs.PathError{Op: "open", Path: p, Err: syscall.ENOENT}
	}
	fsys, name, err := inv.FS.Resolve(abs)
	if err != nil {
		return nil, "", &fs.PathError{Op: "open", Path: p, Err: unwrapPath(err)}
	}
	return fsys, name, nil
}

// NamesDir reports whether the path p ends in a slash or in the element ".",
// so that it can only name a directory.
func NamesDir(p string) bool {
	return strings.HasSuffix(p, "/") || strings.HasSuffix(p, "/.")
}

// unwrapPath returns the error inside a *fs.PathError, so that a caller can
// wrap it again with the path as the user wrote it.
func unwrapPath(err error) error {
	if pe, ok := err.(*fs.PathError); ok {
		return pe.Err
	}
	return err
}

// Open opens the file at the path p to read. The path "-" is not the
// standard input here. An applet that reads "-" as the standard input
// checks for it first.
func (inv *Invocation) Open(p string) (vfs.File, error) {
	return inv.OpenFile(p, vfs.O_RDONLY, 0)
}

// OpenFile opens the file at the path p with the flags flag, and creates it
// with the mode perm less the umask. A slash at the end of p names a
// directory: another file gives ENOTDIR, and O_CREATE gives EISDIR, as
// open(2) of Linux does.
func (inv *Invocation) OpenFile(p string, flag int, perm fs.FileMode) (vfs.File, error) {
	fsys, name, err := inv.Resolve(p)
	if err != nil {
		return nil, err
	}
	if NamesDir(p) {
		if flag&vfs.O_CREATE != 0 {
			return nil, &fs.PathError{Op: "open", Path: p, Err: syscall.EISDIR}
		}
		if fi, err := fs.Stat(fsys, name); err == nil && !fi.IsDir() {
			return nil, &fs.PathError{Op: "open", Path: p, Err: syscall.ENOTDIR}
		}
	}
	f, err := vfs.OpenFile(fsys, name, flag, perm&^inv.Umask)
	if err != nil {
		inv.unfinished.settle()
		return nil, &fs.PathError{Op: "open", Path: p, Err: unwrapPath(err)}
	}
	return guardDir(f, p, flag), nil
}

// Stat returns the information of the file at the path p, after it follows
// each symbolic link. A slash at the end of p gives ENOTDIR for a file that
// is not a directory.
func (inv *Invocation) Stat(p string) (fs.FileInfo, error) {
	fsys, name, err := inv.Resolve(p)
	if err != nil {
		return nil, err
	}
	fi, err := fs.Stat(fsys, name)
	if err != nil {
		return nil, &fs.PathError{Op: "stat", Path: p, Err: unwrapPath(err)}
	}
	if NamesDir(p) && !fi.IsDir() {
		return nil, &fs.PathError{Op: "stat", Path: p, Err: syscall.ENOTDIR}
	}
	return fi, nil
}

// Lstat returns the information of the file at the path p, and does not
// follow a symbolic link at the end of p. With a slash after the link, it
// follows it, as lstat(2) does.
func (inv *Invocation) Lstat(p string) (fs.FileInfo, error) {
	if NamesDir(p) {
		return inv.Stat(p)
	}
	fsys, name, err := inv.Resolve(p)
	if err != nil {
		return nil, err
	}
	fi, err := fs.Lstat(fsys, name)
	if err != nil {
		return nil, &fs.PathError{Op: "lstat", Path: p, Err: unwrapPath(err)}
	}
	return fi, nil
}

// Environ holds environment variables, each in the form NAME=value.
type Environ []string

// Lookup returns the value of the variable name, and whether it is set.
// When a name is set twice, the last one wins, as getenv of glibc finds the
// first and the shell never gives two.
func (e Environ) Lookup(name string) (string, bool) {
	for i := len(e) - 1; i >= 0; i-- {
		if v, ok := strings.CutPrefix(e[i], name); ok && strings.HasPrefix(v, "=") {
			return v[1:], true
		}
	}
	return "", false
}

// Get returns the value of the variable name, or "" when it is not set.
func (e Environ) Get(name string) string {
	v, _ := e.Lookup(name)
	return v
}

// Runner runs another program through the dispatch of hail (D48), for a
// wrapper such as env, timeout or xargs. A wrapper finds its program as GNU
// does: a file on PATH, and never a function, an alias or a builtin.
type Runner interface {
	// Run runs the program that argv[0] names, with the files, the
	// directory and the environment of inv, and returns how it ended. It
	// fails with an error that wraps fs.ErrNotExist when no file of that
	// name is found, and with another error when the file cannot run.
	Run(ctx context.Context, inv *Invocation, argv []string) (Result, error)
}

// base returns the last element of the name name, without a suffix .exe,
// so that the binary cp.exe runs as cp on Windows.
func base(name string) string {
	name = path.Base(strings.ReplaceAll(name, `\`, "/"))
	if n, ok := strings.CutSuffix(name, ".exe"); ok {
		return n
	}
	return name
}
