// Package entr is the applet entr, which follows entr (W337). It runs a
// command when a file of its standard input changes. The part Watcher of the
// host tells the changes: with inotify on Linux, with kqueue on macOS and the
// BSD systems, and with ReadDirectoryChangesW on Windows. The rules come from
// the manual and the source of entr, which has the ISC license. No code of entr
// is in it.
package entr

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applet/signame"
	"github.com/xo/hail/applets/internal/moreutils"
	"github.com/xo/hail/applets/internal/quotestyle"
	"github.com/xo/ox"
)

// Entr is the applet entr.
var Entr = &applet.Command{Name: "entr", Run: run}

// The statuses of entr.
const (
	statusFailure = 1
	statusAltered = 2
)

// The times of entr.
const (
	// quiet is how long no event may come before a group of events is whole.
	quiet = 50 * time.Millisecond
	// settle is how long entr waits for more events after the command ended,
	// and after a file got another name.
	settle = time.Millisecond
	// reopenPause is the pause between two tries to open a file that is gone,
	// and reopenTries counts the tries.
	reopenPause = 100 * time.Millisecond
	reopenTries = 10
	// dirTries counts the looks at a directory until it is as it was.
	dirTries = 5
)

// options holds the options of entr.
type options struct {
	aggressive, interactive bool
	postpone, restart       bool
	shell, oneshot          bool
	clear, dirs, status     int
}

// file is a watched file or directory.
type file struct {
	name string
	id   int
	dir  bool
	info fs.FileInfo
	// count is the number of the entries of a directory.
	count int
}

// runner is one run of entr.
type runner struct {
	inv  *applet.Invocation
	ar   applet.AttrRunner
	o    options
	argv []string
	// follow is true when entr watches the target of a symbolic link.
	follow  bool
	files   []*file
	byID    map[int]*file
	fw      applet.FileWatch
	leading *file
	// tty is the terminal that gives the keys, and keys its session, or nil.
	tty  *moreutils.Terminal
	keys *applet.Session
	// signals gets the signals that end entr.
	signals chan syscall.Signal
	// restartSignal ends the command for -r.
	restartSignal syscall.Signal
	child         *child
	status        *statusFilter
}

// stopError ends entr with the result res.
type stopError struct {
	res applet.Result
}

func (*stopError) Error() string { return "entr ends" }

// run runs entr.
func run(ctx context.Context, inv *applet.Invocation) applet.Result {
	r := &runner{inv: inv, byID: map[int]*file{}, o: options{interactive: true}}
	argv, res, ok := inv.Parse(applet.Spec{
		Usage:         "run a command when a file changes, with the names of the files on the standard input",
		Operands:      "COMMAND [ARG|/_]...",
		Status:        statusFailure,
		StopAtOperand: true,
		HelpShort:     "h",
		Flags: ox.Flags().
			Bool("all", "act on each group of changes, and on those during the command too", ox.Short("a"), ox.ShortOnly(), ox.Bind(&r.o.aggressive)).
			Hook("clear", "clear the screen before the command runs, and the lines above it too when given twice", func(*ox.Context) { r.o.clear++ }, ox.Short("c"), ox.ShortOnly()).
			Hook("dirs", "watch the directories of the files too, and end with the status 2 when a file comes or goes. Files that start with a dot count when given twice", func(*ox.Context) { r.o.dirs++ }, ox.Short("d"), ox.ShortOnly()).
			Hook("no-terminal", "read no keys from the terminal", func(*ox.Context) { r.o.interactive = false }, ox.Short("n"), ox.ShortOnly()).
			Bool("postpone", "wait for the first change before the command runs", ox.Short("p"), ox.ShortOnly(), ox.Bind(&r.o.postpone)).
			Bool("restart", "leave the command running, and end and start it again after a change", ox.Short("r"), ox.ShortOnly(), ox.Bind(&r.o.restart)).
			Bool("shell", "run COMMAND with the shell of SHELL, with the name of the first changed file as $0", ox.Short("s"), ox.ShortOnly(), ox.Bind(&r.o.shell)).
			Hook("filter", "write the status of each run through a script of awk, which can use system() only when given twice", func(*ox.Context) { r.o.status++ }, ox.Short("x"), ox.ShortOnly()).
			Bool("once", "end with the status of the command after its first run", ox.Short("z"), ox.ShortOnly(), ox.Bind(&r.o.oneshot)),
	})
	if !ok {
		return res
	}
	r.argv = argv
	switch {
	case len(argv) == 0:
		return inv.Usage(statusFailure, "")
	case r.o.status > 0 && r.o.restart:
		return r.fail("-r and -x may not be combined")
	case r.o.shell && len(argv) > 1:
		return r.fail("-s requires commands to be formatted as a single argument")
	}
	if !r.readSignal() {
		return applet.Exit(statusFailure)
	}
	if r.ar, ok = inv.Runner.(applet.AttrRunner); !ok {
		return r.fail("this build cannot run a program")
	}
	if inv.IsTerminal(0) {
		return inv.Usage(statusFailure, "the standard input is a terminal, and not a list of files")
	}
	stop := r.catch(ctx)
	defer stop()
	defer r.close()
	err := r.start(ctx)
	if err == nil {
		err = r.loop(ctx)
	}
	var se *stopError
	if errors.As(err, &se) {
		return se.res
	}
	return r.fail("%s", applet.ErrorText(err))
}

// fail writes a message, and returns the status of a failure.
func (r *runner) fail(format string, args ...any) applet.Result {
	quotestyle.Errorf(r.inv, format, args...)
	return applet.Exit(statusFailure)
}

// stopped returns the error that ends entr after the message of fail.
func (r *runner) stopped(format string, args ...any) error {
	return &stopError{r.fail(format, args...)}
}

// restartSignals holds the signals of ENTR_RESTART_SIGNAL.
var restartSignals = []string{"HUP", "INT", "QUIT", "TERM", "USR1", "USR2"}

// readSignal reads the signal of ENTR_RESTART_SIGNAL.
func (r *runner) readSignal() bool {
	r.restartSignal = syscall.SIGTERM
	s, ok := r.inv.Env.Lookup("ENTR_RESTART_SIGNAL")
	if !ok {
		return true
	}
	name := strings.TrimPrefix(s, "SIG")
	sig, ok := signame.Parse(name)
	if !ok || !slices.Contains(restartSignals, name) {
		r.fail("unrecognized signal: %s <> (HUP, INT, QUIT, TERM, USR1, USR2)", s)
		return false
	}
	r.restartSignal = sig
	return true
}

// catch sends the signals that end entr to r.signals, until stop.
func (r *runner) catch(ctx context.Context) (stop func()) {
	r.signals = make(chan syscall.Signal, 4)
	// entr also takes a signal that its parent ignores, such as the SIGINT of
	// a job that a script started with &.
	ch, release := r.inv.CatchSignals(applet.SIGINT, syscall.SIGTERM, applet.SIGHUP)
	done := make(chan struct{})
	task := applet.Go(func() {
		for {
			var sig syscall.Signal
			select {
			case s := <-ch:
				sig, _ = s.(syscall.Signal)
			case <-ctx.Done():
				sig = syscall.SIGTERM
				var sc *applet.SignalCause
				if errors.As(context.Cause(ctx), &sc) {
					sig = sc.Signal
				}
			case <-done:
				return
			}
			select {
			case r.signals <- sig:
			default:
			}
			if ctx.Err() != nil {
				return
			}
		}
	})
	return func() {
		close(done)
		_ = task.Wait()
		release()
	}
}

// close ends the watch, the session of the terminal and the script of -x.
func (r *runner) close() {
	if r.keys != nil {
		_ = r.keys.Close()
	}
	if r.tty != nil {
		r.tty.Close()
	}
	if r.fw != nil {
		_ = r.fw.Close()
	}
	r.status.close()
}

// ended returns the error that ends entr by the signal sig, after the end of
// the command. entr ends with the status 0 after Ctrl-C.
func (r *runner) ended(sig syscall.Signal) error {
	r.endChild(sig)
	if sig == applet.SIGINT || sig == applet.SIGHUP {
		return &stopError{applet.Exit(0)}
	}
	return &stopError{applet.Killed(sig)}
}

// start reads the names of the files, watches them, and opens the terminal.
func (r *runner) start(ctx context.Context) error {
	if r.o.status > 0 {
		s, err := startStatus(ctx, r)
		if err != nil {
			return err
		}
		r.status = s
	}
	fw, err := r.inv.OpenWatch()
	if err != nil {
		return r.stopped("cannot create kqueue: %s", applet.ErrorText(err))
	}
	r.fw = fw
	_, r.follow = r.inv.Env.Lookup("ENTR_FOLLOW_SYMLINK")
	if err := r.readFiles(); err != nil {
		return err
	}
	if len(r.files) == 0 {
		return r.stopped("No regular files to watch")
	}
	for _, f := range r.files {
		if err := r.watch(ctx, f); err != nil {
			return err
		}
	}
	r.leading = r.files[0]
	if !r.o.interactive {
		return nil
	}
	const message = "unable to get terminal attributes, use '-n' to run non-interactively"
	tty, err := moreutils.OpenTerminal(r.inv)
	if err != nil {
		return r.stopped(message)
	}
	r.tty = tty
	if r.keys, err = r.inv.OpenSession(tty.In, tty.Out); err != nil {
		return r.stopped(message)
	}
	return nil
}

// stat returns the information of the file name, or of the link itself.
func (r *runner) stat(name string) (fs.FileInfo, error) {
	if r.follow {
		return r.inv.Stat(name)
	}
	return r.inv.Lstat(name)
}

// readFiles reads the names of the files from the standard input. With -d it
// adds the directory of each file.
func (r *runner) readFiles() error {
	in := bufio.NewReader(r.inv.Stdin)
	for {
		line, err := in.ReadString('\n')
		if name := strings.TrimSuffix(line, "\n"); name != "" {
			if err := r.addFile(name); err != nil {
				return err
			}
		}
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return r.stopped("standard input: %s", applet.ErrorText(err))
		}
	}
}

// addFile adds the file name of the standard input.
func (r *runner) addFile(name string) error {
	fi, err := r.stat(name)
	if errors.Is(err, syscall.ENAMETOOLONG) {
		return r.stopped("path too long: %s..", name[:min(len(name), 100)])
	}
	if err != nil {
		quotestyle.Errorf(r.inv, "unable to stat '%s'", name)
		return nil
	}
	if fi.Mode().IsRegular() || fi.Mode()&fs.ModeSymlink != 0 {
		r.files = append(r.files, &file{name: name, info: fi})
		if r.o.dirs == 0 {
			return nil
		}
		name = path.Dir(strings.TrimRight(name, "/"))
		for _, f := range r.files {
			if f.dir && f.name == name {
				return nil
			}
		}
		if fi, err = r.inv.Stat(name); err != nil {
			quotestyle.Errorf(r.inv, "unable to stat '%s'", name)
			return nil
		}
	}
	if fi.IsDir() {
		n, err := r.entries(name)
		if err != nil {
			return r.stopped("unable to open directory: '%s'", name)
		}
		r.files = append(r.files, &file{name: name, dir: true, info: fi, count: n})
	}
	return nil
}

// entries counts the entries of the directory name. Those that start with a
// dot count with -dd only.
func (r *runner) entries(name string) (int, error) {
	fsys, rel, err := r.inv.Resolve(name)
	if err != nil {
		return 0, err
	}
	list, err := fs.ReadDir(fsys, rel)
	if err != nil {
		return 0, err
	}
	n := 0
	for _, e := range list {
		if r.o.dirs == 2 || !strings.HasPrefix(e.Name(), ".") {
			n++
		}
	}
	return n, nil
}

// mask returns the events of a watch. A program that writes a file closes it
// at the end, so entr waits for the close where the system tells it.
func (r *runner) mask() applet.WatchMask {
	mask := applet.WatchAttrib | applet.WatchMovedFrom | applet.WatchMovedTo | applet.WatchCreate |
		applet.WatchDelete | applet.WatchDeleteSelf | applet.WatchMoveSelf | applet.WatchCloseWrite
	if _, ok := r.inv.Env.Lookup("ENTR_INOTIFY_WORKAROUND"); ok || r.fw.Knows()&applet.WatchCloseWrite == 0 {
		mask |= applet.WatchModify
	}
	return mask & r.fw.Knows()
}

// watch watches the file f. It waits up to a second for a file that is not
// there, because an editor can write a file under another name and then
// rename it.
func (r *runner) watch(ctx context.Context, f *file) error {
	for i := 0; ; i++ {
		real, err := r.inv.WatchPath(f.name)
		if err == nil {
			mask := r.mask()
			if !r.follow && f.info.Mode()&fs.ModeSymlink != 0 {
				mask |= applet.WatchNoFollow
			}
			f.id, err = r.fw.Add(real, mask)
			if mask&applet.WatchNoFollow != 0 && errors.Is(err, errors.ErrUnsupported) {
				// The system watches only the target of a link.
				f.id, err = r.fw.Add(real, mask&^applet.WatchNoFollow)
			}
		}
		if err == nil {
			r.byID[f.id] = f
			return nil
		}
		switch {
		case errors.Is(err, applet.ErrWatchLimit):
			r.endChild(0)
			return r.stopped("Unable to allocate memory for kernel queue. Please consult http://eradman.com/entrproject/limits.html")
		case errors.Is(err, fs.ErrPermission):
			r.endChild(0)
			return r.stopped("failed to register VNODE event: %s", applet.ErrorText(rootCause(err)))
		case !errors.Is(err, fs.ErrNotExist) || i >= reopenTries:
			r.endChild(0)
			return r.stopped("cannot open '%s': %s", f.name, applet.ErrorText(rootCause(err)))
		}
		if err := r.pause(ctx, reopenPause); err != nil {
			return err
		}
	}
}

// rootCause returns the error of the system inside err.
func rootCause(err error) error {
	var errno syscall.Errno
	if errors.As(err, &errno) {
		return errno
	}
	return err
}

// pause waits d, and ends entr after a signal.
func (r *runner) pause(ctx context.Context, d time.Duration) error {
	wctx, cancel := context.WithCancel(ctx)
	defer cancel()
	timer := applet.Go(func() { _ = r.inv.Sleep(wctx, d) })
	select {
	case <-timer.Done():
		if ctx.Err() == nil {
			return nil
		}
		return r.ended(<-r.signals)
	case sig := <-r.signals:
		cancel()
		_ = timer.Wait()
		return r.ended(sig)
	}
}

// shellArgs returns the command of -s: the shell, with the name of the first
// changed file as $0.
func (r *runner) shellArgs() []string {
	shell := r.inv.Env.Get("SHELL")
	if shell == "" {
		shell = "/bin/sh"
	}
	return []string{shell, "-c", r.argv[0], r.leading.name}
}

// command returns the command of a run. The first /_ becomes the name of the
// first changed file.
func (r *runner) command() []string {
	if r.o.shell {
		return r.shellArgs()
	}
	argv := append([]string(nil), r.argv...)
	for i, a := range argv {
		if a == "/_" {
			argv[i] = r.leading.name
			break
		}
	}
	return argv
}

// say writes the text s, which is no name, to the standard output.
func (r *runner) say(s string) {
	_, _ = fmt.Fprint(r.inv.Stdout, s)
}
