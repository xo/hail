package interp

// This file follows src/commands.rs and src/pathsearch.rs of brush-core:
// how the shell finds an external command and starts it. Every child
// starts through proc (rule 14 of AGENTS.md).

import (
	"bytes"
	"errors"
	"io"
	"io/fs"
	"maps"
	"os"
	"slices"
	"strings"
	"sync/atomic"
	"syscall"

	"github.com/xo/hail/proc"
	"github.com/xo/hail/vfs"
)

// errIsDir is the error of a command whose path names a directory.
var errIsDir = syscall.EISDIR

// errNotFound is the error of a command that no directory of PATH holds.
var errNotFound = errors.New("command not found")

// resolve returns the file system and the name of path, which is absolute
// or relative to the directory of the shell.
func (s *Shell) resolve(path string) (fs.FS, string, error) {
	return s.ns.Resolve(vfs.Abs(s.dir, path))
}

// lookPath finds the file that runs for the command name. A name with a "/"
// is a path. Another name is looked up in each directory of PATH. The first
// file that the user can run wins. When no file can run, the first file
// that exists wins, so that the start fails with "Permission denied", as in
// bash. A directory never wins.
func (s *Shell) lookPath(name string) (string, error) {
	return s.lookPathIn(name, false)
}

// lookPathIn is lookPath, and std searches the default PATH of command -p
// without the table of remembered files, as CMDSRCH_STDPATH of bash does.
func (s *Shell) lookPathIn(name string, std bool) (string, error) {
	if std && !s.hasSlash(name) {
		path, dot, err := s.searchPathDot(name, defaultPath)
		if err == nil && s.opts.on("hashall") {
			// bash remembers the file that it found, as for any search.
			s.hashFound(name, path, dot)
		}
		return path, err
	}
	if !s.hasSlash(name) && s.opts.on("hashall") {
		if p, ok := s.hashSearch(name); ok {
			// bash runs the remembered file without a look at it, unless
			// shopt checkhash or the POSIX mode asks for one.
			if !s.opts.shopt["checkhash"] && !s.opts.on("posix") || s.executableFile(p) {
				return p, nil
			}
			delete(s.hash, name)
		}
		path, dot, err := s.searchPathDot(name, "")
		if err == nil {
			s.hashFound(name, path, dot)
		}
		return path, err
	}
	return s.searchPath(name, "")
}

// hashFound remembers the file path, which the search of PATH found for
// the command name, as search_for_command of bash does. dot tells if a
// directory of PATH that is the working directory came before the file.
func (s *Shell) hashFound(name, path string, dot bool) {
	if path == name {
		// With PATH unset, the command is the file of its name in the
		// working directory. bash remembers it only if it runs.
		if _, set := s.vars.get("PATH"); !set {
			dot = true
		}
		if !s.executableFile(path) {
			return
		}
	} else if (s.opts.shopt["checkhash"] || s.opts.on("posix")) && !s.executableFile(path) {
		return
	}
	s.hashPut(name, path, 1, true)
	s.hash[name].chkDot = dot
}

// hashSearch returns the file that the shell remembers for the command
// name, as phash_search of bash does. The look counts as a hit. A file
// remembered by a relative path, or after a directory of PATH that is the
// working directory, is looked for in the working directory first. ok is
// false when name is not remembered, or when the file was found in the
// working directory and is no longer there, so that PATH is searched again.
func (s *Shell) hashSearch(name string) (path string, ok bool) {
	e := s.hash[name]
	if e == nil {
		return "", false
	}
	e.hits++
	path = e.path
	rel := !strings.HasPrefix(path, "/") && !vfs.IsAbs(path)
	if !e.chkDot && !rel {
		return path, true
	}
	tail := name
	if rel {
		tail = path
	}
	dotted := tail
	if !strings.HasPrefix(tail, "./") {
		dotted = "./" + tail
	}
	if s.executableFile(dotted) {
		return dotted, true
	}
	if strings.HasPrefix(path, ".") {
		if i := strings.LastIndexByte(path, '/'); i >= 0 && s.sameAsDot(path[:i]) {
			return "", false
		}
	}
	return path, true
}

// executableFile reports whether path names a file that the user can run,
// and not a directory, as executable_file of bash does.
func (s *Shell) executableFile(path string) bool {
	fsys, n, err := s.resolve(s.exeFile(path))
	if err != nil {
		return false
	}
	info, err := fs.Stat(fsys, n)
	return err == nil && !info.IsDir() && s.canExec(fsys, n)
}

// sameAsDot reports whether dir is the working directory, as same_file of
// bash compares it with ".": the same device and inode.
func (s *Shell) sameAsDot(dir string) bool {
	a, err := s.stat(".", false)
	if err != nil {
		return false
	}
	b, err := s.stat(dir, false)
	return err == nil && sameFile(a, b)
}

// hashEntry is a command that the shell remembers, as hash shows it.
type hashEntry struct {
	path string
	hits int
	// seq tells when the shell added the command, for the order of hash.
	seq int64
	// chkDot is HASH_CHKDOT of bash: a directory of PATH that is the
	// working directory came before the file. hashSearch then looks for
	// the command in the working directory first.
	chkDot bool
}

// isFile reports whether path names a file that is not a directory.
func (s *Shell) isFile(path string) bool {
	info, err := s.stat(path, false)
	return err == nil && !info.IsDir()
}

// searchPath finds the file of the command name, as lookPath does, without
// the table of hash. A path that is not empty is searched in place of
// $PATH, as command -p asks.
func (s *Shell) searchPath(name, path string) (string, error) {
	p, _, err := s.searchPathDot(name, path)
	return p, err
}

// searchPathDot is searchPath. dot tells if a directory of PATH that is the
// working directory came before the file, as dot_found_in_search of bash
// tells. bash checks only the directories that start with ".", such as
// "./" or "../b".
func (s *Shell) searchPathDot(name, path string) (found string, dot bool, err error) {
	if s.hasSlash(name) {
		fsys, n, err := s.resolve(s.exeFile(name))
		if err != nil {
			return "", false, err
		}
		info, err := fs.Stat(fsys, n)
		switch {
		case err != nil:
			return "", false, err
		case info.IsDir():
			return "", false, errIsDir
		}
		return name, false, nil
	}
	// With PATH unset, bash looks in the working directory only, and runs
	// the command by its name.
	dirs := []string{""}
	if path != "" {
		dirs = s.splitPath(path)
	} else if p, ok := s.vars.get("PATH"); ok {
		dirs = s.splitPath(p)
	}
	first := ""
	for _, dir := range dirs {
		if !dot && strings.HasPrefix(dir, ".") {
			dot = s.sameAsDot(dir)
		}
		for i, file := range s.candidates(name) {
			candidate := file
			switch dir {
			case "":
			case ".":
				candidate = "./" + file
			default:
				candidate = s.joinDir(dir, file)
			}
			fsys, n, err := s.resolve(candidate)
			if err != nil {
				continue
			}
			info, err := fs.Stat(fsys, n)
			if err != nil || info.IsDir() {
				continue
			}
			if s.canExec(fsys, n) {
				return s.hideExe(candidate, i), dot, nil
			}
			if first == "" && i == 0 {
				first = candidate
			}
		}
	}
	if first != "" {
		return first, dot, nil
	}
	return "", dot, errNotFound
}

// splitPath splits a value of PATH into its directories. An empty one is
// the working directory. On Windows the separator is ":" too, as in Git
// Bash (D36).
func (s *Shell) splitPath(path string) []string {
	dirs := strings.Split(path, ":")
	for i, d := range dirs {
		if d == "" {
			dirs[i] = "."
		}
	}
	return dirs
}

// allPaths returns every file in the directories of PATH that runs for the
// command name, as type -a lists them.
func (s *Shell) allPaths(name string) []string {
	p, ok := s.vars.get("PATH")
	if !ok {
		return nil
	}
	var out []string
	for _, dir := range s.splitPath(p) {
		for i, file := range s.candidates(name) {
			candidate := s.joinDir(dir, file)
			fsys, n, err := s.resolve(candidate)
			if err != nil {
				continue
			}
			if info, err := fs.Stat(fsys, n); err == nil && !info.IsDir() && s.canExec(fsys, n) {
				out = append(out, s.hideExe(candidate, i))
			}
		}
	}
	return out
}

// runExternal runs an external command, and sets $? to its status.
func (s *Shell) runExternal(args []string) error {
	name := args[0]
	// command -p asks for the default PATH for this command only, and not
	// for the commands of command_not_found_handle.
	std := s.stdPath
	s.stdPath = false
	if s.restrictedCommand(name) {
		return nil
	}
	if cmd := s.appletFirst(name); cmd != nil {
		return s.runNoFile(cmd, args)
	}
	path, err := s.lookPathIn(name, std)
	if err != nil && errors.Is(err, errNotFound) && s.appletFallback() {
		// No file has the name, and an applet of this build runs (D48).
		if cmd := s.appletFor(name); cmd != nil {
			return s.runNoFile(cmd, args)
		}
	}
	if err != nil {
		if fn, ok := s.funcs["command_not_found_handle"]; ok && errors.Is(err, errNotFound) && s.canSubshell() == nil {
			// bash runs the function in a subshell, with the command and
			// its arguments, and takes its status.
			sub := s.subshell()
			s.status = sub.runInSubshell(func() error {
				return sub.call(fn, append([]string{"command_not_found_handle"}, args...))
			})
			childEnded(s.pending)
			return nil
		}
		if errors.Is(err, errNotFound) {
			s.errorf("%s: command not found", printableName(name))
			s.status = 127
			return nil
		}
		s.errorf("%s: %s", name, errText(err))
		s.status = execStatus(err)
		return nil
	}
	if s.applets != nil && s.appletInShell() {
		// A file that is hail under the name of an applet runs the
		// applet in the shell, when the kernel would run the file as it
		// is. Its stat also checks a hashed path again (D48, D56). A
		// guest starts as a copy of hail (D52).
		if cmd := s.appletOfFile(path); cmd != nil && s.appletInShellAs(cmd.Name) {
			s.status = s.runApplet(cmd, args)
			return nil
		}
	}
	s.status = s.start(path, args)
	return nil
}

// execStatus returns the status of a command that could not run with the
// error err, as shell_execve of bash gives it: 127 for a command that the
// search did not find or a file that does not exist, and 126 for any other
// error, as for a name too long or a file on the path that is not a
// directory.
func execStatus(err error) int {
	if errors.Is(err, errNotFound) || errors.Is(err, fs.ErrNotExist) && !errors.Is(err, errIsDir) {
		return 127
	}
	return 126
}

// runFile runs the file at path with the arguments args, and sets $? to
// its status.
func (s *Shell) runFile(path string, args []string) error {
	s.status = s.start(path, args)
	return nil
}

// start starts the file at path with the arguments args, waits for it, and
// returns its status. The child gets the directory of the shell, its
// exported variables, and its table of descriptors (D7). It also gets _
// with path, as bash gives each program that it starts.
func (s *Shell) start(path string, args []string) int {
	env := slices.DeleteFunc(s.environ(), func(kv string) bool {
		return strings.HasPrefix(kv, "_=")
	})
	return s.startEnv(path, args, append(env, "_="+path))
}

// startEnv starts the file at path as start does, with the environment
// env and nothing more. exec gives it the exported variables, without the
// _ that start adds, as exec of bash does, and exec -c gives it none.
func (s *Shell) startEnv(path string, args, env []string) int {
	// shown is the path that an error names, before Windows changes it.
	shown := path
	if !proc.CanStart {
		// No child can start, as in a WebAssembly build, so the shell
		// makes no pipe for one.
		return s.startFailed(path, shown, args, proc.ErrNotSupported)
	}
	if s.fam.win {
		// Windows runs only programs and batch files. A script runs
		// through the interpreter of its #! line (windows.go). A path
		// without .exe, as type -P shows it, names the program with .exe.
		file, argv, err := s.winCommand(s.exeFile(path), args)
		if err != nil {
			return s.startFailed(path, shown, args, err)
		}
		path, args = file, argv
	}
	if hostWindows {
		// A program gets its paths in the form of Windows, as Git Bash
		// gives them (D36, msys.go). A program of MSYS2 reads the form
		// of the shell, and gets its arguments as they are.
		native := !s.isMSYSProgram(path)
		if native {
			args = msysArgs(s.fam.msys, args, env)
			if path != s.self {
				args[0] = msysProgram(s.fam.msys, s.dir, path, args[0])
			}
		}
		env = msysEnviron(s.fam.msys, s.dir, env, native)
		if !native {
			args = msysMountArgs(s.fam.msys, args, env)
		}
		path = s.fam.msys.NativeBackslash(path)
	}
	files, done, wait, err := s.files.childFiles()
	if err != nil {
		s.errorf("%s: %s", args[0], errText(err))
		return 126
	}
	// A relative path stays relative to the directory of the child, so
	// that a script started as ./prog sees ./prog as its $0, as in bash.
	attr := s.childAttr(env, files)
	fg := s.foregroundProgram()
	switch {
	case fg:
		// With job control, a program of the foreground leads a process
		// group of its own, and gets the terminal.
		attr.Setpgid = true
		if c := &s.fam.ctl; c.hasTTY {
			attr.Foreground, attr.TTY = true, c.tty
		}
	case s.pending.pgid.Load() != 0:
		// A program of a job joins the process group of the job.
		attr.Setpgid, attr.Pgid = true, int(s.pending.pgid.Load())
	}
	p, err := proc.Start(path, args, attr)
	if err != nil && attr.Setpgid && attr.Pgid != 0 {
		// The group of the job is gone, as when its keeper died.
		attr.Setpgid, attr.Pgid = false, 0
		p, err = proc.Start(path, args, attr)
	}
	done()
	if j := s.job; err == nil && j != nil && j.root == s.pending && s.pending.direct.Load() && s.funcDepth == 0 && j.files != nil {
		// The program is the whole job, as in bash, where it replaces the
		// process of the job. The job keeps no descriptor of its own, so
		// that a pipe that the program does not use, such as the output
		// of a stage around the job, sees its end when the stage ends.
		s.files.releaseFiles()
		j.files.releaseFiles()
	}
	if err != nil {
		wait()
		return s.startFailed(path, shown, args, err)
	}
	pr := &program{pid: p.Pid, changed: make(chan struct{}, 1)}
	var fj *job
	if fg {
		fj = newJob(jobForeground, s.commandText1())
		fj.pid, fj.pgid, fj.changed = p.Pid, p.Pid, s.jobs.changed
		fj.addProgram(pr)
	}
	j := s.job
	if j != nil {
		j.addProgram(pr)
	}
	s.pending.addChild(p.Pid)
	q := s.pending
	// copied closes when the copies of the descriptors end, after the
	// program stopped and its copies went on without the shell.
	copied := make(chan struct{})
	var detached atomic.Bool
	go func() {
		// A program of the foreground is a job itself, and any other program
		// can be a part of the job of its shell.
		own := j
		if fj != nil {
			own = fj
		}
		for {
			st, err := p.WaitChange()
			if err != nil {
				st = proc.Status{Code: 127}
			} else if st.Stopped || st.Continued {
				st = own.programChanged(p, pr, st)
				if own != nil && st.Stopped {
					s.fam.ctl.changed(own)
				}
			}
			if err == nil && !st.Stopped && !st.Continued {
				// SIGCHLD goes into the queue before the shell can see
				// the end, so that a trap of SIGCHLD that the shell sets
				// after the program ends does not run for it.
				q.removeChild(p.Pid)
				childEnded(q)
			}
			if !st.Stopped && !st.Continued {
				// The jobs learn how the program ended before the
				// program shows its end to the shell that waits for it.
				if j != nil {
					j.programEnded(pr.pid, st)
				}
				if fj != nil {
					fj.programEnded(pr.pid, st)
				}
				pr.set(st)
			}
			if err != nil {
				break
			}
			if st.Stopped || st.Continued {
				continue
			}
			if fj != nil {
				// The job of a program that stopped ends after the copies
				// of its output, so that fg returns after the output, as
				// for a program that never stopped.
				if detached.Load() {
					<-copied
				}
				fj.finish(exitStatus(st))
				s.fam.ctl.changed(fj)
			}
			break
		}
	}()
	status, st, ok := s.waitProgram(pr, fj)
	s.reapCoprocs()
	if !ok {
		// The program stopped, or a signal ends the shell: the copies of
		// its descriptors go on until it ends.
		detached.Store(true)
		go func() {
			wait()
			close(copied)
		}()
		return status
	}
	wait()
	if fg {
		s.takeTerminal()
	}
	if sig, ok := st.Signal.(syscall.Signal); ok {
		s.programKilled(p.Pid, int(sig), st.CoreDumped)
	} else if s.dropsInt() {
		s.pending.drop(sigINT)
	}
	return status
}

// dropsInt reports whether s ignores a SIGINT that came while it waited for
// a program that did not die of it, as bash does. A shell that traps SIGINT
// does not, and neither does an interactive shell at the top.
func (s *Shell) dropsInt() bool {
	t := s.traps[sigINT]
	if s.isTop() {
		return s.fam.hub != nil && (t == nil || s.intReset) && !s.opts.interactive
	}
	return t == nil || t.inherited || s.intReset
}

// exitStatus returns the status of a program that ended, as $? gives it.
func exitStatus(st proc.Status) int {
	if st.Signal != nil {
		if sig, ok := st.Signal.(syscall.Signal); ok {
			return 128 + int(sig)
		}
		return 128
	}
	return st.Code
}

// waitProgram waits for the program pr of s to end. It returns its status
// and how it ended, and true. With job control, a program of the
// foreground that stops makes its job fj a job of the table, and
// waitProgram returns the status of the stop and false. A signal that ends
// s also stops the wait, with false. SIGINT never stops it: the program can
// handle it, and the shell looks at it after the program ends.
func (s *Shell) waitProgram(pr *program, fj *job) (int, proc.Status, bool) {
	s.forwardSignals(pr.pid)
	if s.busyRoot {
		// The program goes on after hail ends, as the process of the job
		// does in bash (jobBusy).
		s.fam.busy.add(-1)
		defer s.fam.busy.add(1)
	}
	for {
		stopped, ended, st := pr.state()
		if ended {
			// The signals that the program sent to hail reach the queue
			// before the shell goes on, as in bash.
			s.flushSignals()
			if !s.isTop() {
				// A program of a subshell can send one too. The shell at
				// the top looks for it when it goes on (runPending).
				s.fam.subProgramEnded.Store(true)
			}
			if st.Signal != nil && s.job != nil && !s.isTop() {
				// So do the signals that it sent to the group of the job.
				s.job.flushKeeper()
			}
			return exitStatus(st), st, true
		}
		if stopped && fj != nil && s.jobControl() {
			return s.stopForeground(fj), st, false
		}
		select {
		case <-pr.changed:
		case <-s.pending.woken:
			if s.forwardSignals(pr.pid) {
				continue
			}
			if status := s.checkSignalsBut(sigINT); status != 0 {
				return status, proc.Status{}, false
			}
		case <-s.topWoken():
			// A signal that ends the shell at the top ends hail, while
			// this subshell on its goroutine waits.
			if status := s.checkSignalsBut(sigINT); status != 0 {
				return status, proc.Status{}, false
			}
		}
	}
}

// forwardSignals gives the program pid each signal that would end s, when
// s is a subshell that runs one program: the program is its process, as in
// bash. It reports whether s is such a subshell.
func (s *Shell) forwardSignals(pid int) bool {
	if !s.pending.direct.Load() || s.isTop() {
		return false
	}
	for _, n := range s.pending.peek() {
		if s.endsAtOnce(n) {
			s.pending.drop(n)
			_ = sendSignal(pid, n)
		}
	}
	return true
}

// foregroundProgram reports whether a program that s starts now runs as a
// job of the foreground of its own: with job control, from the shell at
// the top itself, outside a command substitution.
func (s *Shell) foregroundProgram() bool {
	return s.jobControl() && s.job == nil && s.substDepth == 0
}

// programKilled acts on a program that the signal n ended: the shell at the
// top reports it, as bash reports a command of the foreground, and acts on
// SIGINT as if it got the signal itself.
func (s *Shell) programKilled(pid, n int, core bool) {
	s.killedAs(pid, n, core, s.commandText1())
}

// killedAs is programKilled for the program or the job with the text
// text, as jobs prints it.
func (s *Shell) killedAs(pid, n int, core bool, text string) {
	if !s.isTop() || s.fam.hub == nil || s.substDepth != 0 || s.execing {
		// The program of exec takes the place of the shell, which then
		// says nothing of it.
		return
	}
	if n == sigINT {
		jc := s.jobControl()
		if !jc && !s.receivedSignal(sigINT) {
			// SIGINT reached the program alone, as kill sends it. bash
			// acts on it only when it got SIGINT too, as from the
			// keyboard (wait_sigint_received of jobs.c).
			return
		}
		t := s.traps[sigINT]
		switch {
		case jc && s.opts.interactive && t != nil && s.loopDepth == 0:
			// The program had the terminal, so the shell did not get
			// SIGINT. An interactive bash ends the line, and runs the
			// trap only in a loop (wait_for of jobs.c).
			_, _ = io.WriteString(s.files.writer(1), "\n")
		case t != nil && t.action != "":
			s.pending.push(sigINT)
		case t != nil:
		case s.opts.interactive:
			s.interruptedByChild()
		default:
			s.pending.drop(sigINT)
			s.dieOfSignal(sigINT)
		}
		return
	}
	s.reportKilled(pid, n, core, text)
}

// commandText1 returns the text of the simple command that runs, as jobs
// prints it.
func (s *Shell) commandText1() string {
	if s.curSimple == nil {
		return ""
	}
	return commandString(s.curSimple.String())
}

// childAttr returns what a child of the shell gets: the directory of the
// shell, the environment env, the descriptors files and the action of each
// signal (childSignals). A child whose umask or limits differ from those of
// hail starts through a copy of hail, which sets them (D6).
func (s *Shell) childAttr(env []string, files []*os.File) *proc.Attr {
	ignore, dfl := s.childSignals()
	attr := &proc.Attr{Dir: s.dir, Env: env, Files: files, Ignore: ignore, Default: dfl}
	if hostWindows {
		attr.Dir = s.fam.msys.NativeBackslash(s.dir)
	}
	if s.self == "" {
		return attr
	}
	// proc decides whether a child needs the starter for the signals of
	// Ignore and Default, or for an argv[0] that os/exec drops on FreeBSD.
	attr.Starter = s.self
	if s.umask != s.procUmask {
		attr.SetUmask, attr.Umask, attr.Starter = true, uint32(s.umask.Perm()), s.self
	}
	for _, opt := range slices.Sorted(maps.Keys(s.limits)) {
		r, ok := findResource(opt)
		if !ok || r.num < 0 {
			continue
		}
		l := s.limits[opt]
		attr.Limits = append(attr.Limits, proc.Limit{Resource: r.num, Soft: l.soft, Hard: l.hard})
		attr.Starter = s.self
	}
	return attr
}

// childSignals returns the signals that a program of s starts with
// ignored (childIgnores), and those that it starts with their default
// action though the process of hail can ignore them, such as SIGTTIN and
// SIGTTOU in an interactive shell with job control.
func (s *Shell) childSignals() (ignore, dfl []syscall.Signal) {
	for _, e := range signalTable() {
		n := e.num
		if n == sigKILL || n == sigSTOP {
			continue
		}
		switch {
		case s.childIgnores(n):
			ignore = append(ignore, syscall.Signal(n))
		case s.fam.hub.procIgnores(n):
			dfl = append(dfl, syscall.Signal(n))
		}
	}
	return ignore, dfl
}

// childIgnores reports whether a program of s starts with the signal n
// ignored, as bash starts it. It ignores each signal that trap ignores,
// and the signals that stop a process in a substitution with job control.
// A command of trap gives n its default action in the program. In a job
// of & without job control, the program ignores SIGINT and SIGQUIT, until
// trap resets them (freeSignal). An interactive shell that started with n
// ignored, where trap can change n (softEntrySignal), starts the program
// with n ignored, as reset_terminating_signals of bash does, but for the
// signals of job control and for exec, and for a subshell where trap
// changed n (sigFreed).
func (s *Shell) childIgnores(n int) bool {
	t := s.traps[n]
	switch {
	case stopSignal(n) && s.opts.on("monitor") && (s.substDepth > 0 || s.job != nil && s.job.kind == jobProcSubst):
		return true
	case t != nil && t.action == "":
		return true
	case t != nil && !t.inherited:
		return false
	case s.inIntJob(n):
		return s.sigFreed&sigBit(n) == 0
	case !s.fam.hub.softIgnored(n), stopSignal(n):
		return false
	case !s.termsReset:
		return !s.execing
	}
	return s.sigFreed&sigBit(n) == 0
}

// startFailed handles a child that did not start. A file that is not in a
// format that the system runs is a script, and runs in a new shell, as in
// bash. An error names shown, the path of the file that the shell tried
// to run, as shell_execve of bash does.
func (s *Shell) startFailed(path, shown string, args []string, err error) int {
	switch {
	case errors.Is(err, syscall.ENOEXEC):
		return s.runScriptFile(path, args)
	}
	s.startErr = true
	switch {
	case errors.Is(err, proc.ErrNotSupported):
		// bash says "cannot execute" when the system does not run a file
		// that it found, and returns 126.
		s.errorf("%s: cannot execute: this build of hail cannot start a process", args[0])
		return 126
	case errors.Is(err, syscall.ENOENT):
		// The file exists, so its interpreter does not. bash reports it
		// with sys_error, which names no line.
		if interp, ok := s.interpreter(path); ok {
			// bash reports it with sys_error, which names no line.
			s.sysErrorf("%s: %s: bad interpreter: No such file or directory", shown, interp)
			return 126
		}
		s.errorf("%s: %s", shown, errText(err))
		return 127
	}
	s.errorf("%s: %s", shown, errText(err))
	return 126
}

// interpreter returns the interpreter that the #! line of the file at path
// names.
func (s *Shell) interpreter(path string) (string, bool) {
	data, err := s.readFile(path)
	if err != nil {
		return "", false
	}
	interp, _, ok := vfs.Shebang(data, s.fam.win)
	return interp, ok
}

// readFile reads the file at path, which is absolute or relative to the
// directory of the shell.
func (s *Shell) readFile(path string) ([]byte, error) {
	fsys, name, err := s.resolve(path)
	if err != nil {
		return nil, err
	}
	return fs.ReadFile(fsys, name)
}

// runScriptFile runs the file at path as a script of the shell, in a new
// shell that gets the exported variables, as bash does with a file that the
// system cannot run. The new shell runs on the goroutine of its caller, on
// a copy of the table of descriptors (D6).
func (s *Shell) runScriptFile(path string, args []string) int {
	if s.canSubshell() != nil {
		return 1
	}
	data, err := s.readFile(path)
	if err != nil {
		s.errorf("%s: %s", args[0], errText(err))
		return 126
	}
	if i := bytes.IndexByte(data, 0); i >= 0 && !bytes.Contains(data[:i], []byte("\n")) {
		s.errorf("%s: cannot execute binary file: Exec format error", args[0])
		return 126
	}
	if proc.SetID() && s.self != "" && proc.CanStart {
		// In a shell with -p and other effective IDs, bash starts again for the
		// script without -p. It gives up the effective IDs, and takes nothing
		// of the user from the environment (D56). Only a process of its own can
		// do that.
		return s.start(s.self, append([]string{"bash", path}, args[1:]...))
	}
	shlvl, _ := s.vars.get("SHLVL")
	bash, _ := s.vars.get("BASH")
	version, _ := s.vars.get("HAIL_VERSION")
	child := New(Config{
		Name:      args[0],
		Args:      args[1:],
		Env:       append(s.environ(), "SHLVL="+shlvl),
		Dir:       s.dir,
		Namespace: s.ns,
		Umask:     s.umask,
		Path:      bash,
		Version:   version,
		Pid:       s.pid,
	})
	if v := child.vars.lookup("SHLVL"); v != nil {
		v.value = shlvl
	}
	child.files.releaseAll()
	child.files = s.files.clone()
	child.subshellDepth = s.subshellDepth + 1
	// The new shell starts with the signals that s ignores ignored, and
	// trap cannot change them, as in a new bash that is not interactive.
	for n, t := range s.traps {
		if n > 0 && n < trapDebug && t != nil && t.action == "" {
			if child.traps == nil {
				child.traps = make(map[int]*trap)
			}
			child.traps[n] = &trap{action: "", fixed: true}
		}
	}
	// The new shell counts against the limits of subshells of s.
	child.fam, child.pids, child.job, child.self, child.procUmask = s.fam, s.pids, s.job, s.self, s.procUmask
	// The new shell runs the applets of s, with the options of a new
	// shell that is not interactive.
	child.shareApplets(s)
	child.ImportOptions()
	defer child.close()
	if v, ok := child.vars.get("BASH_ENV"); ok && v != "" && !child.opts.on("posix") && !child.opts.on("privileged") {
		// bash reads the file of BASH_ENV again for the script.
		if file, err := child.ExpandString(v); err == nil && file != "" && child.SourceFile(file) {
			return child.Finish()
		}
	}
	return child.RunString(string(data))
}
