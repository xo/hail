package interp

// This file follows src/shell.rs and src/shell/ of brush-core: the state of
// a shell.

import (
	"cmp"
	"io"
	"io/fs"
	"maps"
	"os"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/syntax"
	"github.com/xo/hail/vfs"
)

// BashVersion is the value of $BASH_VERSION: the release of bash that hail
// follows, in the form that bash gives it (D9, D11).
const BashVersion = "5.3.20(1)-release"

// Config is what a new shell starts with.
type Config struct {
	// Name is $0. It is also the name at the start of each error message,
	// as "bash" is in "bash: line 1: x: command not found".
	Name string
	// ShellName is the name that the shell started under, the first word
	// of its command line, which \s of a prompt gives. It stays the same
	// when Name is a script or the name that -c gives. An empty ShellName
	// is Name.
	ShellName string
	// Args are the positional parameters, from $1 on.
	Args []string
	// Env is the environment, as "name=value" strings. Each one becomes an
	// exported variable.
	Env []string
	// Dir is the working directory. It must be absolute. The shell keeps it
	// as a field, and never calls os.Chdir (D7).
	Dir string
	// Stdin, Stdout and Stderr are descriptors 0, 1 and 2. A nil one is
	// closed. An *os.File goes to a child as it is. The shell does not
	// close them.
	Stdin  io.Reader
	Stdout io.Writer
	Stderr io.Writer
	// Files are more descriptors of the shell, by number, such as the
	// descriptors that hail got from its parent. The shell owns them, and
	// closes each one when no descriptor of the shell refers to it.
	Files map[int]*InheritedFile
	// Namespace gives the files of the shell. A nil Namespace is vfs.OS().
	Namespace vfs.Namespace
	// Umask is the umask of the shell, which it applies to each file that
	// it creates (D7). It is also the umask of the process of hail, which
	// a child gets when the shell has the same umask.
	Umask fs.FileMode
	// Path is $BASH, the path of the hail binary.
	Path string
	// Self is the path of the hail binary that starts a child that needs a
	// umask or a limit of its own, as a starter (D6). Its main function
	// calls proc.RunStarter first. With an empty Self, such a child gets
	// the umask and the limits of hail.
	Self string
	// Version is $HAIL_VERSION, the version of hail.
	Version string
	// Pid is $$. A zero Pid is the process ID of hail.
	Pid int
	// CommandString is true when the program comes from -c. It puts "-c"
	// in the messages of syntax errors, as bash does.
	CommandString bool
	// ExecutionString is the program of -c, which BASH_EXECUTION_STRING
	// holds when CommandString is true.
	ExecutionString string
	// Script is true when the program is a script file, named by Name.
	// The script is then the frame "main" at the bottom of the call stack,
	// as in FUNCNAME and BASH_SOURCE.
	Script bool
	// LogoutFile is the file that a login shell runs when exit, logout or
	// the end of the input at a prompt ends it, as bash runs
	// ~/.bash_logout. A "~/" at its start stands for $HOME. An empty
	// LogoutFile runs no file.
	LogoutFile string
	// Restricted is true when the shell starts restricted, by -r or under
	// the name rbash (D39). It takes no function from the environment, and
	// shopt restricted_shell is on. Shell.Restrict turns the restrictions
	// on, which a caller does after the startup files, as bash does.
	Restricted bool
	// Privileged is true when the shell does not trust its environment: it
	// starts with -p, or its real and effective IDs differed when it started
	// (D56). It takes no function from the environment, and no option from
	// SHELLOPTS and BASHOPTS, as bash does.
	Privileged bool
	// BashHelp is true when help and --help of a builtin give the texts of
	// GNU bash, in a build with the tag gnubash that holds them (D38). Any
	// other shell gives the short texts of hail.
	BashHelp bool
	// Terms is the part Terms of the host that the applets get, such as the
	// terminal that a host page gives in the browser build. nil gives the
	// applets the terminals of the system.
	Terms applet.Terminals
	// Users is the part Users of the host that the applets get. When its
	// IDs differ from those of the process, as for the user that a host
	// page gives (W136), they are the IDs of the shell too: $UID, $EUID,
	// $GROUPS, \u and \$ of a prompt, ~ and the tests -O and -G. nil gives
	// the users of the system.
	Users applet.Users
	// System is the part System of the host that the applets get, such as
	// the system that a host page makes up (W140). Its name of the host
	// is $HOSTNAME and \h of a prompt too. nil gives the system of the
	// process.
	System applet.System
	// Applets returns the applet of this build that a name runs, or nil.
	// nil runs no applet. When it is set, shopt has the options
	// applet_fallback and applet_process, and a file that the search finds
	// runs its applet in the process of the shell when it is Binary (D48).
	Applets func(name string) *applet.Command
	// AsHail is true for a shell that runs under the name hail, and false
	// under bash, sh and rbash. With Applets, it starts the shell with
	// applet_fallback on, so that an applet runs for a name that PATH does
	// not find, and shopt lists the options that only hail has (D76). It also
	// keeps the history in the state directory, and not in ~/.bash_history
	// (D116).
	AsHail bool
	// Binary is the binary of hail, which the main function opens at
	// start-up. The shell holds it open, so that no other file takes its
	// identity (D56). nil runs every file that the search finds as a
	// program.
	Binary fs.File
}

// Shell is the state of a shell, and runs its commands.
//
// A subshell runs on a copy of the state, made by subshell (D6). The copy
// holds the variables, the functions, the options, the positional
// parameters, the directory and the table of file descriptors.
type Shell struct {
	name string
	// shellName is Config.ShellName.
	shellName string
	params    []string
	vars      *varStore
	funcs     map[string]*function
	opts      options
	// paramsSet counts the times that set gave new positional parameters,
	// for a file of . with arguments, which keeps them, as in bash.
	paramsSet int
	// status is $?.
	status int
	// underscore is $_, the last argument of the last simple command.
	underscore string
	pid        int
	// bgPid is $!, or 0 when no job ran in the background.
	bgPid int
	// coprocs holds the jobs of the coprocesses whose variables are set
	// (reapCoprocs).
	coprocs []*job
	// keepFds holds the descriptors that redirections with {name} opened
	// for the command that runs, which stay open after it (keepFdVars).
	keepFds []int
	// busyRoot is true in the subshell of a job of & or of a process
	// substitution, which jobBusy counts while it runs shell code.
	busyRoot bool
	// startErr is true after a program failed to start, for exec with
	// shopt execfail.
	startErr bool

	// errLine is the line of the trap ERR after a redirection of a
	// compound command fails (noteErrLine).
	errLine int

	dir   string
	umask fs.FileMode
	// procUmask is the umask of the process of hail, and self the path of
	// a starter (Config.Self).
	procUmask fs.FileMode
	self      string
	files     *fdTable
	ns        vfs.Namespace
	// commandString is true for a shell that runs the program of -c.
	commandString bool
	// source is the name of the file that . runs, for error messages, or
	// "" for the program of the shell.
	source string

	// line is the line of the command that runs, for error messages.
	// lineBase is added to each line of the tree, because the shell parses
	// its input one command at a time.
	line, lineBase int
	// loopDepth counts the loops around the command that runs, for break
	// and continue. funcDepth counts the functions, for return.
	loopDepth, funcDepth, sourceDepth int
	// funcLine is the line where the body of the function that runs
	// starts, function_line_number of bash (adjustLine).
	funcLine int
	// subshellDepth is $BASH_SUBSHELL.
	subshellDepth int
	// logoutFile is Config.LogoutFile. loggedOut is true once the shell
	// ran it, so that it runs once.
	logoutFile string
	loggedOut  bool
	// applets is Config.Applets, and binary the binary of hail. With
	// appletCopies, every applet runs as a copy of hail (D48).
	applets      func(name string) *applet.Command
	binary       *hailBinary
	appletCopies bool
	// fallbackDefault is the state of applet_fallback in a new shell.
	fallbackDefault bool
	// bashHelp is Config.BashHelp.
	bashHelp bool
	// asHail is Config.AsHail.
	asHail bool
	// noErrExit counts the contexts where set -e does not apply, such as
	// the condition of if.
	noErrExit int
	// stageSimple is the simple command that a stage of a pipeline runs,
	// or nil. Its status goes to the shell of the pipeline, which checks
	// it for set -e.
	stageSimple *syntax.SimpleCommand
	// exitFrames is the call stack for the trap EXIT after set -e or set
	// -u ended the shell in a function, or nil (errorExit). exitStack is
	// true while the trap runs with it, and it holds a function.
	exitFrames []frame
	exitStack  bool
	// callRedirected is true while a command with redirections runs, for
	// the function that it calls.
	callRedirected bool
	// exitTrapDepth is the depth of subshells plus 1 of the shell whose
	// trap EXIT runs, or 0.
	exitTrapDepth int
	// errexitOff counts the runs of eval and . where set -e does not apply,
	// as in if eval ..., where bash turns exit_immediately_on_error off.
	errexitOff int
	// stdPath is true while command -p runs a command, which then comes
	// from the default PATH (lookPathIn).
	stdPath bool
	// jobPipeline is the pipeline of more commands that a job of & runs,
	// or nil. Its status goes to the job, which does not check it for set
	// -e.
	jobPipeline *syntax.Pipeline
	// timeSubshell is set while time runs a pipeline that is one subshell,
	// which then reports its own times (runSubshell). posix is true for
	// time -p.
	timeSubshell *subshellTime
	// savedOpts holds the options that local - saved in the function that
	// runs, or nil.
	savedOpts *options
	// frames is the call stack, outermost first.
	frames []frame
	// src is the text of the program that runs, which the locations of its
	// tree point into.
	src string

	// random is the generator of $RANDOM. started and secondsBase give
	// $SECONDS.
	random      randState
	started     time.Time
	secondsBase int64
	// zone is the time zone of $TZ, as it was last read.
	zone zoneCache
	// numbers holds the signs of the locale of numbers, as they were last
	// read.
	numbers numberState
	// bashPid is $BASHPID. pids makes it up for a subshell, which has no
	// process of its own (D6).
	bashPid int
	pids    *newPids

	// traps holds the traps by number (trap.go). running holds the traps
	// that run now, and hidden the traps that the function that runs does
	// not inherit. trapStatus is $? before the trap that runs, which exit
	// with no number takes. trapDepth counts the traps that run, and
	// trapTag names the innermost one in a syntax error (trapTag).
	traps   map[int]*trap
	running map[int]bool
	hidden  map[int]*trap
	// sigFreed and termsReset give the action of a signal in a program
	// that s starts, where the trap of s does not decide it (childIgnores).
	// sigFreed holds a bit for each signal that such a program starts with
	// its default action, though bash would start it ignored: bit n-1 is
	// the signal n. termsReset is true in a subshell, but not in a command
	// substitution, as reset_terminating_signals of bash runs there.
	sigFreed   uint64
	termsReset bool
	// execing is true while exec starts its program.
	execing bool
	// intReset is true in a shell that started with SIGINT ignored, after
	// trap - INT, unless it is the shell at the top and interactive. The
	// trap still ignores SIGINT, but SIGINT ends the shell, as bash then puts
	// its handler on it.
	intReset bool
	// intFreed is true in a job that ignores SIGINT, after a trap command
	// that does not ignore SIGINT, and in the subshells of the job. SIGINT
	// without a trap then ends the subshell, as bash does since the patch 5
	// of 5.3.
	intFreed   bool
	trapStatus *int
	trapDepth  int
	trapTag    string
	// trapNest is the depth of functions and sourced files at the start of
	// the trap that runs. trapDebug is true while it is the trap DEBUG
	// (trapSavedStatus), and trapAtExit while it is the trap EXIT
	// (bareExitStatus).
	trapNest   int
	trapDebug  bool
	trapAtExit bool
	// pending holds the signals that reached the process that the shell
	// runs in: the shell at the top, or a subshell (signals.go).
	pending *sigQueue
	// trapResult is the status that the last action of a trap ended with.
	trapResult int
	// debugDone is true in a stage of a pipeline whose trap DEBUG the
	// shell ran before the stage started.
	debugDone bool
	// getopt is where getopts stands in a word of bundled options.
	getopt getoptState
	// disabled holds the builtins that enable -n turned off.
	disabled map[string]bool
	// loaded holds the loadable builtins that enable -f turned on.
	loaded map[string]bool
	// zRecords is true when the shell records the working directory for
	// the builtin z before each prompt (EnableZ).
	zRecords bool
	// aliases holds the aliases, and hash the paths of commands that the
	// shell remembers, with the number of times each one ran.
	aliases map[string]string
	hash    map[string]*hashEntry
	// quietRead is true in the subshell of a command substitution that
	// reads its commands again, which set -v does not show.
	quietRead bool
	// dirStack holds the directories that pushd saved, the newest first.
	// The working directory is the top of the stack, and is not in it.
	dirStack []string
	// limits holds the limits that ulimit set, by option.
	limits map[byte]rlimit
	// plainBuiltin is true while command or builtin runs a builtin, which
	// then has none of the properties of a special builtin.
	plainBuiltin bool
	// stageCommand is true when the next simple command is the command of
	// a stage of a pipeline or of a job, which bash runs in a process of
	// its own (runStage).
	stageCommand bool
	// declStatus is the special status of bash that the declaration
	// builtin that runs returns, such as 260 for EX_BADASSIGN, or 0. A
	// process of its own ends with it, modulo 256.
	declStatus int
	// fatal is the kind of error of the builtin that runs that ends a shell
	// in POSIX mode, as markFatal records it.
	fatal int
	// evalDepth counts the calls of eval that run, for the messages of
	// syntax errors.
	evalDepth int
	// substParse is true while the shell parses the command of a command
	// substitution that it expands, and that it did not read with the
	// script. Its syntax errors name "command substitution".
	substParse bool
	// inPrompt is true while the shell expands a prompt, where bash makes
	// no long jump: a syntax error in a command substitution leaves it
	// empty, and the expansion goes on.
	inPrompt bool

	// fam is shared by every copy of the shell (job.go). jobs holds the
	// jobs that this shell started, and job is the job that this shell
	// runs in, or nil.
	fam  *family
	jobs *jobTable
	job  *job
	// parentJobs is the table of jobs of the shell that started a
	// subshell, which jobs lists.
	parentJobs *jobTable
	// startArgs are the positional parameters that the shell started
	// with, the bottom of BASH_ARGV.
	startArgs []string
	// argvInit is true once BASH_ARGV holds the arguments of the shell
	// (markRead).
	argvInit bool
	// dump is set when the shell prints the strings of $"..." of its
	// program, and runs nothing (DumpStrings).
	dump *dumpMode
	// savedPosix holds the options of shopt that savePosixOptions saved,
	// or nil.
	savedPosix map[string]bool
	// envOpts holds the values of SHELLOPTS and BASHOPTS that the
	// environment gave, by name, for ImportOptions.
	envOpts map[string]string
	// ignoreOff is true when GLOBIGNORE has its value from the environment, or
	// got it while the shell was privileged. As in bash, that value then
	// changes nothing, even after set +p.
	ignoreOff bool
	// readLazy holds the names of lazyArrays that a script read.
	readLazy map[string]bool
	// cmdTemp is the scope of the assignments before the simple command
	// that runs, or nil.
	cmdTemp *scope
	// cmdName is the first word of the simple command that runs, as
	// this_command_name of bash. Some errors start with it.
	cmdName string
	// prevCmdName is cmdName as it was before the simple command that
	// runs took its name (prevCmdPrefix).
	prevCmdName string
	// curSimple is the simple command that runs, and curPipeline the
	// pipeline, for the text of a job.
	curSimple   *syntax.SimpleCommand
	curPipeline *syntax.Pipeline
	// argRefs records the arguments of the simple command that runs that
	// were written as references to elements, as in a[$k] (see
	// arrayRefArgs).
	argRefs arrayRefArgs
	// argv0 is $0 after an assignment to BASH_ARGV0, when argv0Set is
	// true. The messages of the shell still start with its name.
	argv0    string
	argv0Set bool
	// arithCmd is "((" or "let" while that command evaluates its
	// expression, for the messages of Warn.
	arithCmd string
	// procScope holds the process substitutions in the words of the
	// command that runs, which close when it ends (procsubst_word.go).
	procScope *procScope
	// breakLoops is true after a job of the foreground stopped: the loops
	// around the command end, as in bash.
	breakLoops bool
	// stdinRedir is stdin_redir of bash: true after a compound command
	// with a redirection of the standard input started, so that a job of &
	// in it reads that input and not /dev/null (redir_compat.go). An input
	// pipe to a stage of a pipeline sets it too.
	stdinRedir bool
	// substs counts the command substitutions that ran, so that a command
	// with no name takes the status of the last one. substDepth counts the
	// command substitutions around the shell.
	substs, substDepth int
	// onTop is the shell at the top when s is a subshell that runs on the
	// goroutine of that shell, as ( list ) and $( list ) of it do, and nil
	// otherwise. The waits of s then act on a signal that ends the shell
	// at the top (onTopShell).
	onTop *Shell

	// hist is the history (history.go). comp holds the specifications of
	// complete (complete.go), and keys the key bindings of bind (bind.go).
	hist *history
	comp *completions
	keys *keymaps
	// cmdNumber is the number of the command that an interactive shell
	// reads next, as \# of a prompt gives it (interactive.go).
	cmdNumber int
	// inter is the state of an interactive shell between commands, and
	// lineEditor reads a line with its editor, for read -e and -i
	// (interactive.go).
	inter      *interactiveState
	lineEditor func(prompt, text string) (string, error)
}

// InheritedFile is a descriptor that the shell gets from its caller.
type InheritedFile struct {
	// File is the open file.
	File *os.File
	// Read and Write give the access of the file.
	Read, Write bool
}

// function is a function of the shell.
type function struct {
	def *syntax.FunctionDefinition
	// lineBase and source are the lineBase and the source of the shell
	// where the function was defined. src is the text of the program that
	// defined it.
	lineBase int
	source   string
	src      string
	// file is the file of the function, as source_file of bash names it,
	// for BASH_SOURCE and declare -F with shopt extdebug.
	file string
	// exported, readonly and trace are the attributes of declare -fx,
	// -fr and -ft.
	exported, readonly, trace bool
}

// line returns the line where the function was defined.
func (fn *function) line() int {
	if loc, ok := fn.def.Location(); ok {
		return fn.lineBase + loc.Start.Line
	}
	return fn.lineBase
}

// attrs returns the letters of the attributes of the function, after the
// f, as declare -F prints them.
func (fn *function) attrs() string {
	a := "f"
	if fn.readonly {
		a += "r"
	}
	if fn.trace {
		a += "t"
	}
	if fn.exported {
		a += "x"
	}
	return a
}

// New returns a shell for the configuration.
func New(cfg Config) *Shell {
	s := &Shell{
		name:          cfg.Name,
		shellName:     cfg.ShellName,
		params:        append([]string(nil), cfg.Args...),
		vars:          newVarStore(),
		funcs:         make(map[string]*function),
		opts:          newOptions(),
		pid:           cfg.Pid,
		dir:           cfg.Dir,
		umask:         cfg.Umask,
		procUmask:     cfg.Umask,
		self:          cfg.Self,
		fam:           &family{win: hostWindows, fifo: !devFdNamesAll(), terms: cfg.Terms, users: cfg.Users, system: cfg.System},
		jobs:          newJobTable(),
		files:         newFdTable(),
		traps:         make(map[int]*trap),
		disabled:      make(map[string]bool),
		aliases:       make(map[string]string),
		hash:          make(map[string]*hashEntry),
		ns:            cfg.Namespace,
		commandString: cfg.CommandString,
		asHail:        cfg.AsHail,
		hist:          newHistory(),
		comp:          newCompletions(),
		keys:          newKeymaps(),
		cmdNumber:     1,
		inter:         &interactiveState{},
	}
	if s.ns == nil {
		s.ns = vfs.OS()
	}
	if s.fam.win {
		// The shell names its directory as Git Bash does, as in /c/x,
		// and mounts /tmp on the temporary folder of its environment
		// (D36).
		s.fam.msys = vfs.MSYS{Root: vfs.InstallRoot(), Mounts: vfs.MountsFor(envLookup(cfg.Env))}
		s.dir = s.fam.msys.Shell(s.dir)
		if cfg.Namespace == nil && runtime.GOOS == "windows" {
			s.ns = msysNamespace{ns: s.ns, m: s.fam.msys}
		}
	}
	if s.pid == 0 {
		s.pid = os.Getpid()
	}
	s.opts.command = cfg.CommandString
	s.setStdio(cfg.Stdin, cfg.Stdout, cfg.Stderr)
	for fd, f := range cfg.Files {
		s.files.set(fd, fileOf(f.File, f.Read, f.Write))
	}
	s.bashPid, s.pids = s.pid, &newPids{}
	s.pending = newSigQueue(s.pid)
	s.fam.top = s.pending
	s.fam.ctl.out = cfg.Stderr
	s.logoutFile, s.bashHelp = cfg.LogoutFile, cfg.BashHelp
	s.initApplets(cfg)
	s.opts.shopt["restricted_shell"] = cfg.Restricted
	s.ignoreOff = true
	s.initVars(cfg)
	s.initDynamicVars()
	s.initArrays(cfg.Script)
	return s
}

// setStdio puts the standard descriptors in the table.
func (s *Shell) setStdio(stdin io.Reader, stdout, stderr io.Writer) {
	if stdin != nil {
		f, _ := stdin.(*os.File)
		if hostWindows && f != nil && isTerminal(f) {
			// The console ends a line with CR LF, and read must give a line
			// as it does from /dev/tty (W329).
			stdin = vfs.NewTTY(f, nil)
		}
		s.files.set(0, newOpenFile(stdin, nil, f, nil))
	}
	for fd, w := range []io.Writer{1: stdout, 2: stderr} {
		if w == nil {
			continue
		}
		f, ok := w.(*os.File)
		if !ok {
			// Goroutines of pipelines and of copies to a child can write at
			// once, so a writer that is not a file takes a lock.
			w = &lockedWriter{w: w}
		}
		s.files.set(fd, newOpenFile(nil, w, f, nil))
	}
}

// lockedWriter is a writer that takes a lock for each write.
type lockedWriter struct {
	mu sync.Mutex
	w  io.Writer
}

// Write writes p to the writer under the lock.
func (l *lockedWriter) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.w.Write(p)
}

// initVars sets the variables that bash sets when it starts.
func (s *Shell) initVars(cfg Config) {
	for _, kv := range cfg.Env {
		// A restricted or privileged shell takes no function from the
		// environment, as bash does. The children still get the variable.
		if name, value, ok := strings.Cut(kv, "="); ok && !cfg.Restricted && !cfg.Privileged && s.importFunc(name, value) {
			continue
		}
		name, value, ok := splitAssignmentPlain(kv)
		switch {
		case !ok && strings.Contains(kv, "="):
			// No shell variable can hold a name such as v[0], or the
			// ProgramFiles(x86) of Windows. The children still get it, as
			// in bash.
			s.fam.passEnv = append(s.fam.passEnv, kv)
			continue
		case !ok:
			continue
		}
		if s.fam.win {
			// Windows names it Path. The shell reads PATH, as bash on
			// Windows does.
			name = msysName(name)
			// Git Bash converts PATH, HOME and a few more as it starts
			// (D36, msys.go).
			value = msysImport(s.fam.msys, s.dir, name, value)
		}
		if (name == "SHELLOPTS" || name == "BASHOPTS") && !cfg.Restricted && !cfg.Privileged {
			// bash takes the options that they name as it starts. A
			// restricted or privileged shell takes none.
			if s.envOpts == nil {
				s.envOpts = make(map[string]string)
			}
			s.envOpts[name] = value
		}
		v, _ := s.vars.set(name, value)
		v.exported = true
	}
	if s.fam.win {
		s.setVar("BASH", s.fam.msys.Shell(cfg.Path))
	} else {
		s.setVar("BASH", cfg.Path)
	}
	s.localeStarted()
	// bash starts in the POSIX mode with either in its environment. With
	// POSIX_PEDANTIC only, it sets POSIXLY_CORRECT to y.
	if _, ok := s.vars.get("POSIXLY_CORRECT"); ok {
		s.posixVarChanged()
	} else if _, ok := s.vars.get("POSIX_PEDANTIC"); ok {
		_ = s.SetOption("posix", true)
	}
	// $_ starts as the name that the shell started under, unless the
	// environment gives _, as in bash.
	if v, ok := s.vars.get("_"); ok {
		s.underscore = v
	} else {
		s.underscore = cmp.Or(cfg.ShellName, cfg.Name)
		s.vars.set("_", s.underscore)
	}
	if cfg.CommandString {
		s.setVar("BASH_EXECUTION_STRING", cfg.ExecutionString)
	}
	s.setVar("BASH_VERSION", BashVersion)
	s.setVar("HAIL_VERSION", cfg.Version)
	s.setVar("IFS", " \t\n")
	s.setVar("OPTIND", "1")
	s.setVar("OPTERR", "1")
	// The prompts from the environment win, as in bash.
	for _, p := range [][2]string{{"PS2", "> "}, {"PS4", "+ "}} {
		if _, ok := s.vars.get(p[0]); !ok {
			s.setVar(p[0], p[1])
		}
	}
	if ids, ok := s.ids(); ok && ids.EUID == 0 {
		// A shell of root takes no PS4 from the environment, as in bash,
		// because a command substitution in it runs for each line of set -x.
		s.setVar("PS4", "+ ")
	}
	s.setVar("PPID", strconv.Itoa(os.Getppid()))
	if _, ok := s.vars.get("PATH"); !ok {
		s.setVar("PATH", "/usr/local/bin:/usr/local/sbin:/usr/bin:/usr/sbin:/bin:/sbin:.")
	}
	pwd := s.vars.declare("PWD")
	pwd.value, pwd.set, pwd.exported = s.dir, true, true
	if v := s.vars.lookup("OLDPWD"); v == nil || !v.set || !s.isDir(v.value) {
		// When the environment gives OLDPWD no directory, bash makes it
		// an exported variable with no value, as set_pwd does.
		old := s.vars.declare("OLDPWD")
		old.value, old.set, old.exported = "", false, true
	}
	level := 0
	if v, ok := s.vars.get("SHLVL"); ok {
		level, _ = strconv.Atoi(v)
	}
	shlvl := s.vars.declare("SHLVL")
	shlvl.value, shlvl.set, shlvl.exported = strconv.Itoa(level+1), true, true
}

// splitAssignmentPlain splits "name=value" of an environment.
func splitAssignmentPlain(kv string) (string, string, bool) {
	for i := 0; i < len(kv); i++ {
		if kv[i] == '=' {
			return kv[:i], kv[i+1:], i > 0 && validName(kv[:i])
		}
	}
	return "", "", false
}

// setVar sets a variable that the shell itself sets, and ignores the error
// of a readonly variable.
func (s *Shell) setVar(name, value string) {
	v, err := s.vars.set(name, value)
	if err == nil && s.opts.on("allexport") {
		v.exported = true
	}
}

// Status returns $?, the status of the last command.
func (s *Shell) Status() int {
	return s.status
}

// Param returns the value of a variable or a special parameter, for
// expansion. It implements [expand.Env].
func (s *Shell) Param(name string) (string, bool) {
	switch name {
	case "?":
		return strconv.Itoa(s.status), true
	case "#":
		return strconv.Itoa(len(s.params)), true
	case "$":
		return strconv.Itoa(s.pid), true
	case "!":
		if s.bgPid == 0 {
			return "", false
		}
		return strconv.Itoa(s.bgPid), true
	case "-":
		return s.opts.flags(), true
	case "0":
		if s.argv0Set {
			return s.argv0, true
		}
		return s.name, true
	case "BASH_SUBSHELL":
		return strconv.Itoa(s.subshellDepth), true
	case "LINENO":
		return strconv.Itoa(s.line), true
	case "_":
		if v := s.vars.lookup("_"); v != nil && v.readonly {
			return v.value, v.set
		}
		return s.underscore, true
	case "SHELLOPTS":
		return s.opts.shellopts(), true
	case "BASHOPTS":
		return s.opts.bashopts(), true
	}
	return s.getVar(name)
}

// Positional returns the positional parameters. It implements
// [expand.Env].
func (s *Shell) Positional() []string {
	return s.params
}

// subshell returns a copy of the state for a subshell (D6). The copy shares
// the open files of s, and holds a reference to each one. The caller calls
// close on the copy when the subshell ends.
func (s *Shell) subshell() *Shell {
	c := *s
	c.params = append([]string(nil), s.params...)
	c.vars = s.vars.clone()
	c.disabled = maps.Clone(s.disabled)
	c.loaded = maps.Clone(s.loaded)
	c.aliases = maps.Clone(s.aliases)
	c.hash = make(map[string]*hashEntry, len(s.hash))
	for k, v := range s.hash {
		e := *v
		c.hash[k] = &e
	}
	c.dirStack = slices.Clone(s.dirStack)
	c.stageCommand = false
	c.limits = maps.Clone(s.limits)
	c.funcs = make(map[string]*function, len(s.funcs))
	for k, v := range s.funcs {
		c.funcs[k] = v
	}
	c.opts = s.opts.clone()
	c.files = s.files.clone()
	// A subshell does not get the descriptors of a coprocess, as in bash.
	for fd := range c.files.private {
		c.files.close(fd)
	}
	c.frames = slices.Clone(s.frames)
	c.subshellDepth++
	c.procScope = nil
	c.random.reseed = true
	c.traps, c.hidden = s.cloneTraps()
	c.sigFreed = s.subshellFreed()
	c.termsReset = true
	c.execing = false
	c.intReset = false
	// A trap does not run while it runs, in the subshells of its action
	// too, as in bash.
	c.running = maps.Clone(s.running)
	c.debugDone = false
	// The caller that runs the subshell on its own goroutine sets onTop.
	c.onTop = nil
	c.bashPid = s.pids.next()
	c.pending = newSigQueue(c.bashPid)
	c.pending.pgid.Store(s.pending.pgid.Load())
	s.fam.register(c.pending)
	c.jobs = newJobTable()
	c.coprocs = nil
	// jobs in a subshell lists the jobs of the shell that started it.
	c.parentJobs = s.jobs
	if len(s.jobs.snapshot()) == 0 {
		c.parentJobs = s.parentJobs
	}
	c.hist = s.hist.forSubshell()
	c.comp = s.comp.clone()
	c.keys = s.keys.clone()
	// A subshell starts outside any loop, as in bash.
	c.loopDepth = 0
	c.keepFds = nil
	c.timeSubshell = nil
	c.busyRoot = false
	return &c
}

// close drops the descriptors of a subshell, and forgets its process.
func (s *Shell) close() {
	s.files.releaseAll()
	if !s.isTop() {
		s.fam.unregister(s.pending)
	}
}

// setPid gives the subshell s the process ID pid, as the process of a
// keeper gives one to a job.
func (s *Shell) setPid(pid int) {
	s.fam.unregister(s.pending)
	s.bashPid, s.pending.pid = pid, pid
	s.fam.register(s.pending)
}
