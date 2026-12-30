package interp

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/proc"
)

// This file runs an applet in the process of the shell, on the state of the
// shell (D49). The shell runs an applet when the file that the search finds
// is the binary of hail, under the name of an applet (appletfile.go), and
// for a name that the search does not find when applet_fallback is on
// (D48).

// runApplet runs the applet cmd with the arguments args in the process of
// the shell, and returns its status. The applet gets the directory, the
// umask, the exported variables and the descriptors of the shell. A panic
// in the applet gives one line and the status 134, as for a program that
// SIGABRT ended (D49).
//
// The applet acts as the program of a job (W83). In a shell with job
// control, an applet of the foreground that appletJob picks runs as a job
// of its own with a keeper (D29), as runSubshell runs ( list ), so that
// Ctrl-Z reaches it through the group of the keeper, and fg and bg let it
// go on. Any other applet runs in the process of the shell, in the job of
// the shell if there is one, and starts no copy of hail.
func (s *Shell) runApplet(cmd *applet.Command, args []string) int {
	if s.foregroundProgram() && s.appletJob(cmd) && s.fam.takeTask() {
		return s.runAppletJob(cmd, args)
	}
	return s.runAppletWait(cmd, args)
}

// appletJob reports whether the applet cmd runs as a job of its own in a
// shell with job control. The field job of applets/manifest.yaml decides,
// through applet.Known: "always" for an applet that reads the terminal or
// can run long, such as less, top and sleep, and "stdin" for an applet that
// reads its standard input when that input is a terminal, such as cat at
// the prompt. A short applet, such as true or printf, needs no job, and
// the keeper would only cost a start of hail.
func (s *Shell) appletJob(cmd *applet.Command) bool {
	switch applet.Known(cmd.Name).Job {
	case applet.JobAlways:
		return true
	case applet.JobStdin:
		f := s.files.get(0)
		return f != nil && f.f != nil && IsTerminal(f.f)
	}
	return false
}

// runAppletJob runs the applet cmd as a job of the foreground in a
// subshell, and waits until the job ends or stops.
func (s *Shell) runAppletJob(cmd *applet.Command, args []string) int {
	sub := s.subshell()
	fj := newJob(jobForeground, s.commandText1())
	fj.root, fj.pid, fj.changed = sub.pending, sub.bashPid, s.jobs.changed
	sub.job = fj
	s.foregroundGroup(fj, sub)
	go func() {
		defer s.fam.doneTask()
		status := sub.runInSubshell(func() error {
			sub.status = sub.runAppletWait(cmd, args)
			return nil
		})
		// SIGCHLD goes into the queue before the shell can see the end.
		childEnded(s.pending)
		fj.finishBy(status, sub.pending)
		s.fam.ctl.changed(fj)
	}()
	status := s.waitForeground(fj)
	if stopped, _ := fj.stopped(); stopped && !fj.ended() {
		// The applet gives the terminal back its mode at its gate. The
		// shell reads the next line only after that, for a bounded time.
		for range int(appletParkWait / (5 * time.Millisecond)) {
			if fj.pausedCount() > 0 || fj.ended() {
				break
			}
			time.Sleep(5 * time.Millisecond)
		}
	}
	s.reapCoprocs()
	return status
}

// runAppletWait runs the applet cmd on a goroutine of its own, and waits
// for it. A signal that ends a program of the shell ends the context of the
// applet (appletSignal), and the applet then ends with the status of that
// signal.
func (s *Shell) runAppletWait(cmd *applet.Command, args []string) int {
	inv := s.appletInvocation(cmd, args)
	ctl := s.newAppletControl(inv)
	defer ctl.close()
	if s.pending.direct.Load() {
		// The applet runs on a goroutine of hail, and not as a program,
		// so the signals of the subshell go to its queue.
		s.pending.direct.Store(false)
		defer s.pending.direct.Store(true)
	}
	var status int
	done := make(chan struct{})
	go func() {
		defer close(done)
		status = s.runAppletHere(ctl.ctx, cmd, inv, args)
	}()
	s.waitApplet(done, ctl)
	if n := ctl.signal(); n != 0 && status != 0 {
		// A program that a signal ends has the status of the signal,
		// whatever the applet returned after its context ended.
		status = 128 + n
		if !s.isTop() {
			s.pending.killedBy.Store(int32(n))
		}
	}
	return status
}

// waitApplet waits for done, the end of the applet of ctl. A signal that
// ends a program of the shell ends the context of the applet. The shell at
// the top, with the receiver of signals, still ends at once on a signal
// that ends it, as waitTop does.
func (s *Shell) waitApplet(done <-chan struct{}, ctl *appletControl) {
	qs := s.appletQueues()
	woken := make(chan struct{}, 1)
	// Ctrl-C of a host, such as the page of the browser build, sets the
	// flag of the family and wakes the queue at the top, which the applet
	// watches too.
	watched := qs
	if top := s.fam.top; top != nil && !slices.Contains(qs, top) {
		watched = append(slices.Clip(qs), top)
	}
	for _, q := range watched {
		q.addWatcher(woken)
	}
	defer func() {
		for _, q := range watched {
			q.removeWatcher(woken)
		}
	}()
	hub := false
	if t := s.onTopShell(); t != nil && t.fam.hub != nil {
		hub = true
	}
	var bound <-chan time.Time
	var caught []caughtSignal
	defer func() { s.afterCaught(caught) }()
	interrupted := false
	for {
		if bound == nil {
			n, q := s.appletSignal(qs)
			for n != 0 && ctl.deliver(n) {
				// The applet catches the signal, and goes on.
				q.drop(n)
				caught = append(caught, caughtSignal{n: n, q: q})
				n, q = s.appletSignal(qs)
			}
			if n == 0 && !interrupted && s.appletInterrupted() {
				if interrupted = ctl.deliver(sigINT); !interrupted {
					n = sigINT
				}
			}
			if n != 0 {
				ctl.cancel(&applet.SignalCause{Signal: syscall.Signal(n)})
				t := time.NewTimer(appletEndWait)
				defer t.Stop()
				bound = t.C
			}
		}
		if hub {
			s.checkSignals()
		}
		select {
		case <-done:
			return
		case <-woken:
		case <-bound:
			// The applet did not end. The shell waits for it as for any
			// goroutine.
			s.waitTop(done)
			return
		}
	}
}

// caughtSignal is a signal n of the queue q that an applet caught.
type caughtSignal struct {
	n int
	q *sigQueue
}

// afterCaught puts each signal of caught that has a trap back in its queue,
// after the applet that caught it ended. bash runs the trap then. A signal
// without a trap changes nothing more: bash goes on after a program that did
// not die of SIGINT.
func (s *Shell) afterCaught(caught []caughtSignal) {
	for _, c := range caught {
		t := s.traps[c.n]
		if t != nil && t.action != "" && (!t.inherited || c.q == s.fam.top) {
			c.q.push(c.n)
		}
	}
}

// appletInterrupted reports whether the user pressed Ctrl-C while an
// applet of s runs in the foreground, as a host that has no terminal of the
// system reports it, through Interrupt. The applet then ends as SIGINT ends
// it, unless the shell ignores SIGINT.
func (s *Shell) appletInterrupted() bool {
	if !s.fam.interrupted.Load() || s.job != nil && s.job.kind != jobForeground {
		return false
	}
	t := s.traps[sigINT]
	return (t == nil || t.action != "") && !s.ignoresInt(sigINT)
}

// appletQueues returns the queues of signals that reach an applet of s:
// the queue of s, and the queue of the shell at the top when the applet
// runs in the group of hail in the foreground, so that Ctrl-C reaches it.
func (s *Shell) appletQueues() []*sigQueue {
	qs := []*sigQueue{s.pending}
	top := s.fam.top
	if top == nil || top == s.pending || s.fam.hub == nil || s.pending.pgid.Load() != 0 {
		return qs
	}
	if j := s.job; j != nil {
		j.mu.Lock()
		bg := j.background
		j.mu.Unlock()
		if bg {
			return qs
		}
	}
	return append(qs, top)
}

// appletSignal returns a signal of the queues qs that ends an applet of s,
// and its queue, or 0. SIGINT and SIGQUIT end it unless s ignores them, as
// the terminal sends them to the whole group of the foreground. Another
// signal of the queue of a subshell ends the applet when it ends the
// subshell, as it ends the program of a subshell in bash.
func (s *Shell) appletSignal(qs []*sigQueue) (int, *sigQueue) {
	for i, q := range qs {
		for _, n := range q.peek() {
			if t := s.traps[n]; (t != nil && t.action == "") || s.ignoresInt(n) {
				continue
			}
			switch {
			case n == sigINT || n == sigQUIT:
				return n, q
			case i == 0 && !s.isTop() && s.endsAtOnce(n):
				return n, q
			}
		}
	}
	return 0, nil
}

// runAppletHere runs the applet cmd with the invocation inv and the
// context ctx, and returns its status.
func (s *Shell) runAppletHere(ctx context.Context, cmd *applet.Command, inv *applet.Invocation, args []string) (status int) {
	defer func() {
		if v := recover(); v != nil {
			s.errorf("%s: panic: %v", args[0], v)
			if st := applet.PanicStack(v); len(st) > 0 {
				// Only a build with the tag appletdebug has the stack.
				_, _ = s.files.writer(2).Write(st)
			}
			status = 134
		}
	}()
	res := cmd.Run(ctx, inv)
	if res.Signal != 0 {
		return 128 + int(res.Signal)
	}
	return res.Status
}

// appletInvocation returns what the applet cmd sees when the shell runs it
// with the arguments args.
func (s *Shell) appletInvocation(cmd *applet.Command, args []string) *applet.Invocation {
	env := slices.DeleteFunc(s.environ(), func(kv string) bool {
		return strings.HasPrefix(kv, "_=")
	})
	t := s.traps[sigPIPE]
	inv := &applet.Invocation{
		Args:        args,
		Stdin:       appletReader(s.files, 0),
		Stdout:      appletWriter(s.files, 1),
		Stderr:      appletWriter(s.files, 2),
		Descriptors: appletDescriptors{t: s.files},
		FS:          appletNamespace{ns: s.ns, t: s.files},
		Dir:         s.dir,
		Env:         append(env, "_="+args[0]),
		Umask:       s.umask,
		Host:        s.appletHost(),
		PipeIgnored: t != nil && t.action == "",
		Applet:      cmd.Name,
		// The applet runs under its own name, as a link of its name
		// runs it.
		Direct: true,
	}
	// A wrapper, such as env or flock with a command, finds its program
	// as a file on PATH, and runs an applet in the shell when that file is
	// hail (D48).
	inv.Runner = s.wrapperRunner()
	if s.self != "" && s.applets != nil && proc.CanStart {
		inv.Self = []string{s.self, appletOption + cmd.Name}
	}
	return inv
}

// appletHost returns the host of an applet: what the system gives, with the
// terminals of Config.Terms, the users of Config.Users and the system of
// Config.System when the caller gave them.
func (s *Shell) appletHost() applet.Host {
	h := applet.SystemHost()
	if s.fam.terms != nil {
		h.Terms = s.fam.terms
	}
	if s.fam.users != nil {
		h.Users = s.fam.users
	}
	if s.fam.system != nil {
		h.System = s.fam.system
	}
	if len(s.limits) > 0 {
		l := shellLimits{set: s.limits, system: h.Limits, procs: h.ProcLimits}
		h.Limits, h.ProcLimits = l, l
	}
	return h
}

// shellLimits gives an applet the limits that ulimit set in the shell, which
// the process of the shell does not have (D7), and those of the system for the
// other resources.
type shellLimits struct {
	set    map[byte]rlimit
	system applet.Limits
	procs  applet.ProcLimits
}

// Limit returns the soft limit of the resource r.
func (l shellLimits) Limit(r applet.Resource) (uint64, error) {
	if v, ok := l.set[byte(r)]; ok {
		return v.soft, nil
	}
	return l.system.Limit(r)
}

// ProcLimit returns the limits of the resource r. The process of the shell has
// the limits of ulimit too, for an applet that names it by $$.
func (l shellLimits) ProcLimit(pid int, r applet.Resource) (soft, hard uint64, err error) {
	if v, ok := l.set[byte(r)]; ok && (pid == 0 || pid == os.Getpid()) {
		return v.soft, v.hard, nil
	}
	return l.procs.ProcLimit(pid, r)
}

// errShellLimit is the error of a limit that ulimit set, and that hail gives to
// each program that it starts.
var errShellLimit = errors.New("only ulimit can change a limit that it set in the shell")

// SetProcLimit sets the limits of the process pid.
func (l shellLimits) SetProcLimit(pid int, r applet.Resource, soft, hard uint64) error {
	if _, ok := l.set[byte(r)]; ok && pid == os.Getpid() {
		return errShellLimit
	}
	return l.procs.SetProcLimit(pid, r, soft, hard)
}

// hostName returns the name of the host: the one of Config.System when it
// gives one, or the one of the system. It is "" when neither gives one. A
// system without uname(2), such as Windows, still has a name.
func (s *Shell) hostName() string {
	if s.fam.system != nil {
		if u, err := s.fam.system.Uname(); err == nil && u.Nodename != "" {
			return u.Nodename
		}
	}
	return hostName()
}

// ids returns the IDs of the user of the shell: those of Config.Users when
// the caller gave it, or those of the process. ok is false when they are
// not known, as for a process of the browser build.
func (s *Shell) ids() (ids applet.IDs, ok bool) {
	if s.fam.users != nil {
		if ids, err := s.fam.users.IDs(); err == nil {
			return ids, true
		}
	}
	if runtime.GOOS == "windows" {
		// Windows has no numbers of its own. These are those of Git Bash.
		ids, err := applet.SystemHost().Users.IDs()
		return ids, err == nil
	}
	ids = applet.IDs{UID: os.Getuid(), EUID: os.Geteuid(), GID: os.Getgid(), EGID: os.Getegid()}
	return ids, ids.UID >= 0
}

// groupIDs returns the IDs of the groups of the shell, as $GROUPS gives
// them: the group first, and then each other group.
func (s *Shell) groupIDs() []string {
	if s.fam.users == nil && runtime.GOOS != "windows" {
		return groupIDs()
	}
	ids, ok := s.ids()
	if !ok {
		return nil
	}
	out := []string{strconv.Itoa(ids.GID)}
	for _, g := range ids.Groups {
		if g != ids.GID {
			out = append(out, strconv.Itoa(g))
		}
	}
	return out
}

// appletDescriptors gives an applet the descriptors of the shell above 2,
// such as the descriptor 9 of "exec 9>lock; flock 9 true". A descriptor
// that a child does not get, such as one of a coprocess, stays out.
type appletDescriptors struct {
	t *fdTable
}

// Descriptor returns the file of the descriptor fd of the shell.
func (d appletDescriptors) Descriptor(fd int) (any, bool) {
	if fd < 3 || d.t.private[fd] {
		return nil, false
	}
	f := d.t.get(fd)
	if f == nil {
		return nil, false
	}
	return appletFile(f), true
}

// ProgramFiles gives a program of the applet the descriptors of the shell
// above 2, as the shell gives them to its own programs. It satisfies
// applet.ProgramDescriptors.
func (d appletDescriptors) ProgramFiles() (files []*os.File, started, ended func(), err error) {
	return d.t.childFilesFrom(3)
}

// appletReader returns the descriptor fd of the table t as the standard
// input of an applet. A descriptor that is not open to read fails each
// read with EBADF.
func appletReader(t *fdTable, fd int) io.Reader {
	f := t.get(fd)
	if f == nil || f.r == nil {
		return badReader{closedFile{f}}
	}
	return appletFile(f)
}

// appletWriter returns the descriptor fd of the table t as the standard
// output or error of an applet. A descriptor that is not open to write
// fails each write with EBADF.
func appletWriter(t *fdTable, fd int) io.Writer {
	f := t.get(fd)
	if f == nil || f.w == nil {
		return badWriter{closedFile{f}}
	}
	w := appletFile(f)
	if o, ok := w.(*appletOSFile); ok {
		o.output = true
	}
	return w
}

// closedFile is a descriptor that the applet cannot use: f is nil when it is
// closed, or open the other way round.
type closedFile struct {
	f *openFile
}

// ProgramFile gives a program the descriptor as it is.
func (c closedFile) ProgramFile() (*os.File, bool) {
	if c.f == nil {
		return nil, true
	}
	return c.f.programFile()
}

// badReader is the reader of a descriptor that is not open to read.
type badReader struct {
	closedFile
}

// Read fails with EBADF.
func (badReader) Read([]byte) (int, error) {
	return 0, errBadFd
}

// appletFile returns the open file f of the shell as a file of an applet.
// A file with a real descriptor also gives Fd and Stat, so that an applet
// can lock it, ask whether it is a terminal, or find its size. No file of
// an applet closes the descriptor of the shell.
func appletFile(f *openFile) io.ReadWriter {
	if f.f != nil {
		if fd, ok := descriptorOf(f.f); ok {
			out := fd
			if n, ok := descriptorOf(f.screen); ok {
				out = n
			}
			return &appletOSFile{appletStream: appletStream{f: f}, fd: uintptr(fd), outFd: uintptr(out)}
		}
	}
	return &appletStream{f: f}
}

// appletStream is an open file of the shell that an applet reads or
// writes.
type appletStream struct {
	f *openFile
	// ctl is the control of the run of the applet, or nil (W83).
	ctl *appletControl
	// output is true for the standard output and the standard error.
	output bool
	// poll is 0 until polls asks, 1 for a regular file and 2 for a file
	// whose reads wait in poll.
	poll int8
}

// HostFile returns the reader or the writer that the caller of the shell
// gave for the file, such as the console of a host page, so that the part
// Terms of the host can find its terminal behind the file of an applet. It
// satisfies applet.HostFiler.
func (a *appletStream) HostFile() any {
	if a.f.r != nil {
		if l, ok := a.f.r.(*lockedReader); ok {
			return l.r
		}
		return a.f.r
	}
	if l, ok := a.f.w.(*lockedWriter); ok {
		return l.w
	}
	return a.f.w
}

// ProgramFile gives a program the file of the shell itself. It satisfies
// applet.ProgramFiler.
func (a *appletStream) ProgramFile() (*os.File, bool) {
	if a.output && a.f.screen != nil {
		return a.f.screen, true
	}
	return a.f.programFile()
}

// programFile returns the file of the system that a program gets for f, or
// false when it gets a pipe.
func (f *openFile) programFile() (*os.File, bool) {
	if f.f != nil {
		return f.f, true
	}
	if doc, ok := f.r.(*docFile); ok {
		if p, err := doc.file(); err == nil {
			return p, true
		}
	}
	return nil, false
}

// Read reads from the file, or fails with EBADF when it is not open to
// read.
func (a *appletStream) Read(p []byte) (int, error) {
	if a.f.r == nil {
		return 0, errBadFd
	}
	if a.ctl != nil {
		return a.ctl.read(a, p)
	}
	return a.f.r.Read(p)
}

// Write writes to the file, or fails with EBADF when it is not open to
// write.
func (a *appletStream) Write(p []byte) (int, error) {
	if a.f.w == nil {
		return 0, errBadFd
	}
	if a.ctl != nil {
		return a.ctl.write(a, p)
	}
	return a.f.w.Write(p)
}

// appletOSFile is an open file of the shell with a real descriptor.
type appletOSFile struct {
	appletStream
	// fd is the descriptor, and outFd the one of the screen for the terminal
	// of Windows that is open to read and to write. It is fd for any other
	// file.
	fd, outFd uintptr
}

// Fd returns the descriptor. The file stays in the mode it has, as it does
// not for Fd of *os.File, which makes the file blocking.
func (a *appletOSFile) Fd() uintptr {
	return a.fd
}

// OutFd returns the descriptor for the size of the window and for the mode of
// the output, as [vfs.TTY] gives it.
func (a *appletOSFile) OutFd() uintptr {
	return a.outFd
}

// Stat returns the facts of the file.
func (a *appletOSFile) Stat() (fs.FileInfo, error) {
	return a.f.f.Stat()
}
