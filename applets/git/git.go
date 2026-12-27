//go:build !tinygo && !js && !wasip1

// Package git is the applet git, a thin command line over the library
// go-git (D124). It is for a computer that has no git: it fetches the source
// of a project, checks out the version that somebody wants, and answers the
// questions that a build asks. It has no command that go-git cannot do. Such
// a command gives an error with a status that is not 0.
//
// The applet reaches files through vfs, the network through the parts of
// the host, and ssh through the runner. It runs no hook, no filter and no
// other program that a repository or its configuration names.
package git

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"regexp"
	"slices"
	"strings"
	"sync/atomic"
	"syscall"
	"time"

	gogit "github.com/go-git/go-git/v6"
	"github.com/go-git/go-git/v6/config"
	"github.com/go-git/go-git/v6/plumbing/transport"
	"github.com/go-git/go-git/v6/storage/memory"
	"github.com/go-git/go-git/v6/x/plugin"
	"github.com/xo/ox"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/sshrun"
)

// Git is the applet git.
var Git = &applet.Command{Name: "git", Run: run}

// version is the release of Git whose commands the applet has at most. It
// is the first one with switch and restore. A script that asks for 2.25 or
// later wants sparse-checkout, which the applet does not have.
const version = "2.23.0"

// library is the release of go-git in go.mod. A test compares the two.
const library = "v6.0.0-beta.2"

// The statuses of git.
const (
	statusFatal = 128
	statusUsage = 129
)

// command is one command of git.
type command struct {
	name  string
	usage string
	run   func(g *git, args []string) error
}

// commands returns the commands in the order of the help.
func commands() []command {
	return []command{
		{"clone", "copy a repository into a new folder", (*git).clone},
		{"init", "make an empty repository", (*git).init},
		{"checkout", "go to a branch, a tag or a commit, or restore files", (*git).checkout},
		{"switch", "go to a branch", (*git).switchTo},
		{"restore", "restore files of the work tree", (*git).restore},
		{"reset", "move the branch, and with --hard the files too", (*git).reset},
		{"clean", "remove files that are not tracked", (*git).cleanTree},
		{"fetch", "get commits from another repository", (*git).fetch},
		{"pull", "fetch, and go forward to the new commit", (*git).pull},
		{"push", "send commits to another repository", (*git).push},
		{"submodule", "get the submodules, or list them", (*git).submodule},
		{"sparse-checkout", "say that every file is checked out", (*git).sparseCheckout},
		{"shortlog", "list the commits of each person", (*git).shortlog},
		{"remote", "list or change the remote repositories", (*git).remote},
		{"ls-remote", "list the references of a remote repository", (*git).lsRemote},
		{"status", "list the files that changed", (*git).status},
		{"log", "list the commits", (*git).log},
		{"rev-list", "list the names of the commits, or count them", (*git).revList},
		{"show", "show a commit, a tag, a tree or a file", (*git).show},
		{"diff", "show what changed", (*git).diff},
		{"branch", "list, make or delete branches", (*git).branch},
		{"tag", "list, make or delete tags", (*git).tag},
		{"ls-files", "list the tracked files", (*git).lsFiles},
		{"rev-parse", "print the name of a commit, or a fact of the repository", (*git).revParse},
		{"describe", "name a commit by the nearest tag before it", (*git).describe},
		{"merge-base", "print the newest commit that two commits have in common", (*git).mergeBase},
		{"archive", "write the files of a commit as a tar or a zip file", (*git).archive},
		{"cat-file", "print an object, or a fact of it", (*git).catFile},
		{"for-each-ref", "print a line for each reference, in a format", (*git).forEachRef},
		{"show-ref", "list the references", (*git).showRef},
		{"update-ref", "set or remove a reference", (*git).updateRef},
		{"diff-index", "compare a commit with the files", (*git).diffIndex},
		{"diff-files", "compare the next commit with the files", (*git).diffFiles},
		{"diff-tree", "show the files that a commit changed", (*git).diffTree},
		{"update-index", "name the tracked files that changed", (*git).updateIndex},
		{"ls-tree", "list the files of a commit", (*git).lsTree},
		{"hash-object", "print the name that a file has as an object", (*git).hashObject},
		{"check-attr", "print the attributes of files", (*git).checkAttr},
		{"symbolic-ref", "print or set the branch that HEAD names", (*git).symbolicRef},
		{"config", "print or change the configuration", (*git).config},
		{"add", "take the content of files for the next commit", (*git).add},
		{"commit", "make a commit", (*git).commit},
		{"rm", "remove tracked files", (*git).rm},
		{"mv", "rename a tracked file", (*git).mv},
	}
}

// git is one run of git.
type git struct {
	ctx context.Context
	inv *applet.Invocation
	// out is the standard output, and err the standard error. Neither
	// sends a control character to a terminal.
	out *bufio.Writer
	err io.Writer
	// gitDir and workTree are the folders of --git-dir and --work-tree, or
	// of the environment.
	gitDir, workTree string
	// skipNew leaves out a file that is not tracked when a command looks for
	// changes in a submodule.
	skipNew bool
	// literal is true when a path of the command line is no pattern.
	literal bool
	// params holds the settings of -c.
	params []setting
	// settings holds the configuration without the one of the repository.
	settings []setting
	// net holds the connections to other repositories, or is nil.
	net *network
	// made is what a clone made that did not end yet. The one that takes
	// it out removes it, and cleaning is true while the clone does so.
	made     atomic.Pointer[madeDir]
	cleaning atomic.Bool
}

// grace is how long a run that is stopped waits for its last step.
const grace = 3 * time.Second

// stopped waits a moment for the end of the task, and reports whether it
// ended.
func (g *git) stopped(task *applet.Task) bool {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	wait := applet.Go(func() { _ = g.inv.Sleep(ctx, grace) })
	select {
	case <-task.Done():
		return true
	case <-wait.Done():
		return false
	}
}

// stop is an error that ends the run with a status. msg can be empty.
type stop struct {
	status int
	msg    string
}

func (s *stop) Error() string { return s.msg }

// fatalf returns an error that ends the run with the status 128.
func fatalf(format string, args ...any) error {
	return &stop{statusFatal, "fatal: " + fmt.Sprintf(format, args...)}
}

// errorf returns an error that ends the run with the status 1.
func errorf(format string, args ...any) error {
	return &stop{1, "error: " + fmt.Sprintf(format, args...)}
}

// usagef returns an error of the command line.
func usagef(format string, args ...any) error {
	return &stop{statusUsage, "error: " + fmt.Sprintf(format, args...)}
}

// emptyConfig gives go-git an empty configuration in place of the files of
// the user and of the system, which it would read without vfs.
type emptyConfig struct{}

func (emptyConfig) Load(config.Scope) (config.ConfigStorer, error) { return memory.NewStorage(), nil }

func run(ctx context.Context, inv *applet.Invocation) applet.Result {
	// a later run in one process finds the registry closed, with the same
	// loader in it
	_ = plugin.Register(plugin.ConfigLoader(), func() plugin.ConfigSource { return emptyConfig{} })

	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	sigs, unwatch := inv.WatchSignals(syscall.SIGINT, syscall.SIGTERM, syscall.Signal(1))
	defer unwatch()
	done := make(chan struct{})
	defer close(done)
	if sigs != nil {
		applet.Go(func() {
			select {
			case s := <-sigs:
				sig, _ := s.(syscall.Signal)
				cancel(&applet.SignalCause{Signal: sig})
			case <-done:
			}
		})
	}

	shared := sshrun.Share(inv)
	g := &git{ctx: ctx, inv: shared, err: shared.Stderr}
	var out io.Writer = shared.Stdout
	if inv.IsTerminal(1) {
		out = &cleaner{w: out}
	}
	if inv.IsTerminal(2) {
		g.err = &cleaner{w: g.err}
	}
	g.out = bufio.NewWriterSize(out, 32<<10)
	var err error
	task := applet.Go(func() { err = g.main(inv.Args[1:]) })
	select {
	case <-task.Done():
	case <-ctx.Done():
		// each step on a file and on the network ends now, but a step that
		// only computes does not see the context
		if !g.stopped(task) {
			if m := g.made.Swap(nil); m != nil {
				m.undo(g.inv)
			}
			if !g.cleaning.Load() {
				return applet.Canceled(ctx)
			}
		}
	}
	var fault *applet.PanicError
	if perr := task.Wait(); errors.As(perr, &fault) {
		return applet.Panicked(inv.Stderr, inv.Name(), fault)
	}
	if g.net != nil {
		g.net.close()
	}
	if werr := g.out.Flush(); err == nil && werr != nil {
		if ctx.Err() != nil {
			return applet.Canceled(ctx)
		}
		return inv.WriteError(werr)
	}
	if ctx.Err() != nil {
		return applet.Canceled(ctx)
	}
	return applet.Exit(g.report(err))
}

// report writes the message of err, and returns the status for it.
func (g *git) report(err error) int {
	if err == nil {
		return 0
	}
	var s *stop
	if !errors.As(err, &s) {
		s = &stop{statusFatal, "fatal: " + explain(err)}
	}
	if s.msg != "" {
		fmt.Fprintln(g.err, redact(s.msg))
	}
	return s.status
}

// explain returns the text of an error of go-git or of the system.
func explain(err error) string {
	switch {
	case errors.Is(err, errReftable):
		return errReftable.Error()
	case errors.Is(err, transport.ErrAuthenticationRequired):
		return "the server asks for a login: put it in ~/.netrc, or name a program that prints it in GIT_ASKPASS"
	case errors.Is(err, transport.ErrAuthorizationFailed):
		return "the server refused the login"
	case errors.Is(err, transport.ErrRepositoryNotFound):
		return "repository not found"
	case errors.Is(err, gogit.ErrGitModulesSymlink):
		return "the file .gitmodules is a symbolic link, which is not safe"
	}
	return err.Error()
}

// secret matches the part of a URL between the scheme and the host that can
// hold a password.
var secret = regexp.MustCompile(`([A-Za-z][A-Za-z0-9+.-]*)://([^/?#\s'"]*)@`)

// redact hides the login of each URL in s. The user of ssh is not a secret,
// but the one of HTTP can be a token.
func redact(s string) string {
	return secret.ReplaceAllStringFunc(s, func(m string) string {
		sm := secret.FindStringSubmatch(m)
		scheme, user := sm[1], sm[2]
		name, _, hasPass := strings.Cut(user, ":")
		switch {
		case strings.HasPrefix(strings.ToLower(scheme), "http"):
			return scheme + "://<redacted>@"
		case hasPass:
			return scheme + "://" + name + ":<redacted>@"
		}
		return m
	})
}

// main reads the options before the command, and runs the command.
func (g *git) main(args []string) error {
	g.gitDir, g.workTree = g.inv.Env.Get("GIT_DIR"), g.inv.Env.Get("GIT_WORK_TREE")
	for len(args) > 0 && strings.HasPrefix(args[0], "-") {
		arg := args[0]
		args = args[1:]
		// value returns the value of the option name, after "=" or in the
		// next argument.
		value := func(name string) (string, bool, error) {
			if v, ok := strings.CutPrefix(arg, name+"="); ok {
				return v, true, nil
			}
			if arg != name {
				return "", false, nil
			}
			if len(args) == 0 {
				return "", false, usagef("no value for the option %s", name)
			}
			v := args[0]
			args = args[1:]
			return v, true, nil
		}
		switch arg {
		case "--version", "-v":
			return g.printVersion(args)
		case "--help", "-h":
			return g.help()
		case "--no-pager", "-P", "--no-optional-locks", "--no-advice", "--no-replace-objects":
			continue
		case "--literal-pathspecs":
			g.literal = true
			continue
		case "-C":
			if len(args) == 0 {
				return usagef("no folder for the option -C")
			}
			if err := g.enter(args[0]); err != nil {
				return err
			}
			args = args[1:]
			continue
		case "-c":
			if len(args) == 0 {
				return usagef("no setting for the option -c")
			}
			s, err := parseParam(args[0])
			if err != nil {
				return err
			}
			g.params = append(g.params, s)
			args = args[1:]
			continue
		}
		if v, ok, err := value("--git-dir"); ok || err != nil {
			if err != nil {
				return err
			}
			g.gitDir = v
			continue
		}
		if v, ok, err := value("--work-tree"); ok || err != nil {
			if err != nil {
				return err
			}
			g.workTree = v
			continue
		}
		return usagef("unknown option of git: %s", arg)
	}
	if len(args) == 0 {
		if err := g.help(); err != nil {
			return err
		}
		return &stop{status: 1}
	}
	name, rest := args[0], args[1:]
	switch name {
	case "version":
		return g.printVersion(rest)
	case "help":
		return g.help()
	}
	for _, c := range commands() {
		if c.name != name {
			continue
		}
		if err := g.loadSettings(); err != nil {
			return err
		}
		return c.run(g, rest)
	}
	if why, ok := missing[name]; ok {
		return &stop{1, fmt.Sprintf("git: hail has no 'git %s': %s", name, why)}
	}
	if err := g.loadSettings(); err == nil {
		if v, ok := g.lookup(nil, "alias."+name); ok {
			return &stop{1, fmt.Sprintf("git: '%s' is an alias of the configuration, and git of hail knows none. It stands for '%s'.", name, v)}
		}
	}
	return &stop{1, fmt.Sprintf("git: '%s' is not a command of the git of hail. See 'git --help'.", name)}
}

// missing says why the applet does not have a command of Git that people
// and scripts often run.
var missing = map[string]string{
	"merge":       "the library go-git cannot merge two histories",
	"rebase":      "the library go-git cannot rebase",
	"stash":       "the library go-git cannot stash changes",
	"cherry-pick": "the library go-git cannot apply a commit",
	"revert":      "the library go-git cannot apply a commit",
	"apply":       "the library go-git cannot apply a patch. The command patch can",
	"am":          "the library go-git cannot apply a patch",
	"worktree":    "it works in one work tree only",
	"lfs":         "it does not get the files of LFS",
	"difftool":    "it starts no other program. Use 'git diff'",
	"mergetool":   "it cannot merge",
	"bisect":      "it has no search for a commit",
	"gc":          "it does not pack a repository again",
}

// enter goes to the folder dir, as -C does.
func (g *git) enter(dir string) error {
	if dir == "" {
		return nil
	}
	fi, err := g.inv.Stat(dir)
	if err == nil && !fi.IsDir() {
		err = syscall.ENOTDIR
	}
	if err != nil {
		return fatalf("cannot change to '%s': %s", dir, applet.ErrorText(err))
	}
	p, err := g.inv.PhysicalPath(dir, true)
	if err != nil {
		return fatalf("cannot change to '%s': %s", dir, applet.ErrorText(err))
	}
	g.inv.Dir = p
	return nil
}

// printVersion writes the line of --version. A script reads the third word.
func (g *git) printVersion(args []string) error {
	fmt.Fprintf(g.out, "git version %s (hail %s, go-git %s)\n", version, applet.Version(), library)
	for _, a := range args {
		if a != "--build-options" {
			return usagef("unknown option of git --version: %s", a)
		}
		fmt.Fprintf(g.out, "default-hash: sha1\ndefault-ref-format: files\n")
	}
	return nil
}

func (g *git) help() error {
	fmt.Fprintf(g.out, "Usage: git [-C DIR] [-c NAME=VALUE] [--git-dir=DIR] [--work-tree=DIR] COMMAND [ARG]...\n\n"+
		"The git of hail fetches the source of a project and checks it out. It is a\n"+
		"small part of Git, made with the library go-git.\n\nCommands:\n")
	for _, c := range commands() {
		fmt.Fprintf(g.out, "  %-12s  %s\n", c.name, c.usage)
	}
	fmt.Fprintf(g.out, "\n'git COMMAND --help' shows the options of a command.\n")
	return nil
}

// options reads the options of the command name. It returns the operands
// before "--" and the ones after it. dashes is true when "--" is there.
func (g *git) options(name, usage, operands string, args []string, flags *ox.FlagSet) (before, after []string, dashes bool, err error) {
	for i, a := range args {
		if a == "--" {
			args, after, dashes = args[:i], args[i+1:], true
			break
		}
	}
	inv := *g.inv
	inv.Args = append([]string{"git " + name}, args...)
	inv.Stdout, inv.Stderr = g.out, g.err
	// after --end-of-options, each argument is a revision or a name. go
	// build writes it.
	var plain []string
	if i := slices.Index(inv.Args, "--end-of-options"); i > 0 {
		plain, inv.Args = inv.Args[i+1:], inv.Args[:i:i]
	}
	before, res, ok := inv.Parse(applet.Spec{Usage: usage, Operands: operands, Flags: flags, Status: statusUsage})
	if !ok {
		return nil, nil, false, &stop{status: res.Status}
	}
	return append(before, plain...), after, dashes, nil
}

// notef writes a line to the standard error.
func (g *git) notef(format string, args ...any) {
	fmt.Fprintln(g.err, redact(fmt.Sprintf(format, args...)))
}

// cleaner writes a text to a terminal, with each control character but the
// newline and the tab as an escape (D82).
type cleaner struct {
	w io.Writer
	// lead is true when the last write ended in the first byte of a
	// character that can be a control character of two bytes.
	lead bool
}

func (c *cleaner) Write(p []byte) (int, error) {
	b := make([]byte, 0, len(p)+8)
	for _, ch := range p {
		if c.lead {
			c.lead = false
			if ch >= 0x80 && ch < 0xa0 {
				b = fmt.Appendf(b, `\302\%03o`, ch)
				continue
			}
			b = append(b, 0xc2)
		}
		switch {
		case ch == 0xc2:
			c.lead = true
		case ch == '\n' || ch == '\t' || ch >= ' ' && ch != 0x7f:
			b = append(b, ch)
		default:
			b = fmt.Appendf(b, `\%03o`, ch)
		}
	}
	if _, err := c.w.Write(b); err != nil {
		return 0, err
	}
	return len(p), nil
}

// Fd gives the descriptor of the file, for a check of the terminal.
func (c *cleaner) Fd() uintptr {
	if f, ok := c.w.(*os.File); ok {
		return f.Fd()
	}
	return ^uintptr(0)
}
