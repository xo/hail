package interp

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"runtime"
	"strings"
	"syscall"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/proc"
)

// initApplets sets up the applets of the shell from cfg. The options
// applet_fallback and applet_process exist only in a build that holds an
// applet. applet_fallback starts on under the name hail, and in a
// build that cannot start a process. SetInteractive turns
// applet_process on (D48, D76).
func (s *Shell) initApplets(cfg Config) {
	s.applets = cfg.Applets
	if s.applets == nil {
		return
	}
	s.opts.applets, s.opts.listHail = true, cfg.AsHail
	s.fallbackDefault = cfg.AsHail || !proc.CanStart
	s.opts.shopt["applet_fallback"] = s.fallbackDefault
	s.binary = newHailBinary(cfg.Binary)
	s.appletCopies = appletCopies(s.ns)
}

// shareApplets gives the new shell s the applets of the shell p, with the
// options of a new shell that is not interactive.
func (s *Shell) shareApplets(p *Shell) {
	s.applets, s.binary, s.appletCopies, s.fallbackDefault = p.applets, p.binary, p.appletCopies, p.fallbackDefault
	s.asHail = p.asHail
	if s.applets != nil {
		s.opts.applets, s.opts.listHail = true, p.opts.listHail
		s.opts.shopt["applet_fallback"] = s.fallbackDefault
	}
}

// appletFallback reports whether an applet runs for a name that PATH does
// not find: applet_fallback is on, and the shell is not restricted. PATH is
// the list of the programs that a restricted shell can run (D39, D76). A
// build that cannot start a process has only its applets.
func (s *Shell) appletFallback() bool {
	return s.opts.shopt["applet_fallback"] && (!s.opts.restricted || !proc.CanStart)
}

// appletFirst returns the applet that runs for the command name in place of a
// program on PATH, or nil. hailapplets asks for it (D118). A restricted shell
// runs only what PATH holds, and an applet that the build cannot run leaves
// the name to PATH.
func (s *Shell) appletFirst(name string) *applet.Command {
	if !s.appletsFirst() {
		return nil
	}
	return firstApplet(s.finder(), name)
}

// appletsFirst reports whether hailapplets is on and counts.
func (s *Shell) appletsFirst() bool {
	return s.opts.shopt["hailapplets"] && (!s.opts.restricted || !proc.CanStart)
}

// firstApplet returns the applet of f that the name runs before the search of
// PATH, or nil.
func firstApplet(f *appletFinder, name string) *applet.Command {
	if cmd := f.forName(name); cmd != nil && !cmd.Lacking {
		return cmd
	}
	return nil
}

// runNoFile runs the applet cmd for the command args, whose name the search
// of PATH did not find, as applet_fallback asks, or whose name PATH does not
// decide, as hailapplets asks. The applet runs in the
// shell, or as a copy of hail with the name of the applet (D48).
func (s *Shell) runNoFile(cmd *applet.Command, args []string) error {
	if s.appletInShellAs(cmd.Name) {
		s.status = s.runApplet(cmd, args)
		return nil
	}
	return s.runFile(s.self, copyArgs(runtime.GOOS, s.self, cmd.Name, args))
}

// copyArgs returns the arguments of the program self, a copy of hail that runs the
// applet name for the command args. The name of the applet is enough on every
// system but OpenBSD. A program there finds its own file by the name that started
// it (ownexe.Path), and tmux starts its server from that file.
func copyArgs(goos, self, name string, args []string) []string {
	if goos != "openbsd" {
		return args
	}
	return append([]string{self, appletOption + name}, args[1:]...)
}

// wrapperRunner returns the runner of the programs of the wrappers of the
// shell, such as env, xargs and find -exec.
func (s *Shell) wrapperRunner() applet.Runner {
	pr := &applet.ProcessRunner{Starter: s.self, Umask: s.procUmask, State: s.programState()}
	if s.applets == nil {
		if !proc.CanStart {
			return nil
		}
		return pr
	}
	return &appletRunner{
		proc:     pr,
		finder:   s.finder(),
		inShell:  s.appletInShell(),
		fallback: s.appletFallback(),
		first:    s.appletsFirst(),
		self:     s.self,
	}
}

// programState returns what a program of an applet gets from the shell
// besides the invocation. It is what childAttr and startEnv give a program
// that the shell starts itself.
func (s *Shell) programState() applet.ProgramState {
	attr := s.childAttr(nil, nil)
	return applet.ProgramState{
		Limits:  attr.Limits,
		Ignore:  attr.Ignore,
		Default: attr.Default,
		Group:   int(s.pending.pgid.Load()),
		NoStop:  s.job == nil && s.jobControl(),
	}
}

// appletRunner runs the program of a wrapper that runs in the shell. It
// finds the program as a file on PATH, as the GNU wrapper does, and never
// as a function, an alias or a builtin of the shell (D56). When that file
// is hail under the name of an applet, the applet runs in the shell, as
// the shell runs it (D48). A program that needs an attribute of a process,
// such as the priority of nice or the session of setsid, starts as a
// process, which is a copy of hail when its file is hail.
//
// The runner holds what it needs from the shell when the wrapper starts,
// so that a wrapper such as xargs -P can run programs from many
// goroutines.
type appletRunner struct {
	proc   *applet.ProcessRunner
	finder *appletFinder
	// inShell is true when an applet runs in the shell, and not as a copy
	// of hail. fallback is applet_fallback, first is hailapplets, and self
	// the path of hail.
	inShell  bool
	fallback bool
	first    bool
	self     string
}

// Run runs the program argv[0] with the arguments argv.
func (r *appletRunner) Run(ctx context.Context, inv *applet.Invocation, argv []string) (applet.Result, error) {
	if len(argv) > 0 {
		if cmd, found := r.applet(inv, argv[0]); cmd != nil {
			switch {
			case r.inShell && !(r.proc != nil && proc.CanStart && r.self != "" && applet.Known(cmd.Name).Process):
				// A guest runs as a copy of hail where one can start
				// (D52).
				return runHere(ctx, cmd, inv, argv, r), nil
			case !found:
				// No file runs the applet. A copy of hail does.
				return r.proc.Run(ctx, inv, append([]string{r.self, appletOption + cmd.Name}, argv[1:]...))
			}
		}
	}
	return r.proc.Run(ctx, inv, argv)
}

// RunAttr runs the program argv[0] with the arguments argv and the
// attributes attr. An applet runs in the shell only for a wrapper that
// sets no attribute. Any other program starts as a process.
func (r *appletRunner) RunAttr(ctx context.Context, inv *applet.Invocation, argv []string, attr applet.ProcAttr) (applet.Result, error) {
	if plainAttr(&attr) {
		return r.Run(ctx, inv, argv)
	}
	return r.proc.RunAttr(ctx, inv, argv, attr)
}

// RunUsage runs the program as a process, and gives its resources, as time
// needs them.
func (r *appletRunner) RunUsage(ctx context.Context, inv *applet.Invocation, argv []string) (applet.Result, proc.Usage, error) {
	return r.proc.RunUsage(ctx, inv, argv)
}

// appletOption is the option of hail that runs an applet by its name, as
// in hail --applet=cp.
const appletOption = "--applet="

// applet returns the applet that the program name runs, or nil when the
// program is not an applet that the shell runs. found is false when no
// file runs the applet: applet_fallback runs it for a name that no file has,
// and hailapplets for any name.
func (r *appletRunner) applet(inv *applet.Invocation, name string) (cmd *applet.Command, found bool) {
	if r.first {
		if cmd := firstApplet(r.finder, name); cmd != nil {
			return cmd, false
		}
	}
	path, err := inv.LookPath(name)
	if err != nil {
		if r.fallback && errors.Is(err, fs.ErrNotExist) && !strings.Contains(name, "/") {
			return r.finder.forName(name), false
		}
		return nil, false
	}
	path = inv.Abs(path)
	fsys, rel, err := inv.Resolve(path)
	if err != nil {
		return nil, false
	}
	return r.finder.forFile(path, fsys, rel), true
}

// plainAttr reports whether attr gives the program no attribute of a
// process. The signals of timeout are such an attribute: an applet in the
// shell cannot end in the middle of a read until W83.
func plainAttr(attr *applet.ProcAttr) bool {
	return !attr.NewGroup && !attr.Setsid && !attr.Replace && !attr.Ctty && !attr.Fork && !attr.Detach &&
		attr.Arg0 == "" && len(attr.Ignore) == 0 && len(attr.Default) == 0 && attr.Signals == nil &&
		!attr.Settings.Changes() && attr.Namespaces == nil
}

// runHere runs the applet cmd with the arguments argv in the shell, with
// what inv gives a program: its files, its directory, its environment and
// its umask. A panic in the applet gives one line and the end by SIGABRT,
// as the shell gives it (D49).
func runHere(ctx context.Context, cmd *applet.Command, inv *applet.Invocation, argv []string, r applet.Runner) (res applet.Result) {
	child := &applet.Invocation{
		Args:        argv,
		Stdin:       inv.Stdin,
		Stdout:      inv.Stdout,
		Stderr:      inv.Stderr,
		Descriptors: inv.Descriptors,
		FS:          inv.FS,
		Dir:         inv.Dir,
		Env:         inv.Env,
		Umask:       inv.Umask,
		Host:        inv.Host,
		Runner:      r,
		PipeIgnored: inv.PipeIgnored,
		Applet:      cmd.Name,
		Direct:      true,
		Self:        inv.SelfOf(cmd.Name),
	}
	defer func() {
		if v := recover(); v != nil {
			if inv.Stderr != nil {
				fmt.Fprintf(inv.Stderr, "%s: panic: %v\n", argv[0], v)
			}
			res = applet.Killed(syscall.Signal(6))
		}
	}()
	return cmd.Run(ctx, child)
}
