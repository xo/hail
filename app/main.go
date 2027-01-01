package app

// This file follows src/entry.rs and src/args.rs of brush-shell: the command
// line of bash, read through ox. A hook of each option records it, so that
// the options of set and shopt apply in the order of the command line, and
// "+" turns an option off, as in bash (W27). ox reads each word that starts
// with "+" as options, takes the value of a letter only from the next word,
// and lets a lone -o, +o, -O or +O end the command line, as bash does (ox's
// D53).

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/interp"
	"github.com/xo/hail/proc"
	"github.com/xo/hail/repl"
	"github.com/xo/hail/vfs"
	"github.com/xo/ox"
	"github.com/xo/ox/otx"
)

// letterFlags are the options of set that the command line takes as
// letters, with the name that ox and set -o know each one by. A letter with
// "-" turns its option on, and with "+" turns it off, as in bash.
var letterFlags = []struct {
	name   string
	letter string
}{
	{"allexport", "a"}, {"notify", "b"}, {"errexit", "e"}, {"noglob", "f"},
	{"hashall", "h"}, {"keyword", "k"}, {"monitor", "m"}, {"noexec", "n"},
	{"privileged", "p"}, {"onecmd", "t"}, {"nounset", "u"}, {"verbose", "v"},
	{"xtrace", "x"}, {"braceexpand", "B"}, {"noclobber", "C"},
	{"errtrace", "E"}, {"histexpand", "H"}, {"physical", "P"},
	{"functrace", "T"},
}

// cmdline is what the command line says. The hooks of ox fill it in the
// order of the command line, so that a later option wins over an earlier
// one, as in bash.
type cmdline struct {
	// command, stdin and login are -c, -s and -l. bash takes each of them
	// with "+" too, and gives it the same meaning.
	command, stdin, login bool
	// interactive is -i. +i turns it off again.
	interactive bool
	// restricted is -r. +r after -r is an error, as in bash.
	restricted bool
	// dump is -D, or +D, which bash takes as -D. It holds the form that the
	// command line gave.
	dump string
	// asHail is true under the name hail, and false under bash, sh and
	// rbash (D76).
	asHail bool
	// options holds the options of set and shopt, in the order of the
	// command line.
	options []cmdOption
	// errexit is whether errexit is on at this point of the command line.
	// While it is on, bash ends with status 1 and no usage when an option is
	// wrong.
	errexit bool
	// noediting is --noediting.
	noediting bool
	// monitor is "on" or "off" when the command line of an interactive
	// shell gives -m or +m, and empty otherwise.
	monitor string
	// listing holds what a lone -o, +o, -O or +O lists, which bash prints
	// while it reads its command line.
	listing strings.Builder
}

// cmdOption is an option of set or of shopt that the command line turns on
// or off.
type cmdOption struct {
	name  string
	on    bool
	shopt bool
}

// set records the option of set -o name, turned on or off.
func (cl *cmdline) set(name string, on bool) {
	cl.options = append(cl.options, cmdOption{name: name, on: on})
	if name == "errexit" {
		cl.errexit = on
	}
}

// privileged reports whether the command line leaves the option privileged
// on, as -p does.
func (cl *cmdline) privileged() bool {
	on := false
	for _, o := range cl.options {
		if o.name == "privileged" && !o.shopt {
			on = o.on
		}
	}
	return on
}

// listOptions adds to the listing the options of set -o, or of shopt with
// shopt, as bash lists them for a lone -o or -O, or as commands for a lone
// +o or +O. bash lists them while it reads its command line: the options of
// set -o as the command line set them so far, and the options of shopt as
// a shell starts, because bash applies -O and +O after the command line.
// The option history is off then, and emacs is on unless --noediting came
// before.
func (cl *cmdline) listOptions(shopt, commands bool) {
	if shopt {
		cl.listing.WriteString(interp.ListShopts(interp.ShoptNames(hasApplets() && cl.asHail), commands, func(name string) bool {
			return name == "applet_fallback" && cl.asHail || interp.OptionDefault(name, true)
		}))
		return
	}
	on := make(map[string]bool)
	mode := "emacs"
	if cl.noediting {
		mode = ""
	}
	for _, o := range cl.options {
		switch {
		case o.shopt:
			// bash applies it after the command line.
		case o.name == "emacs" || o.name == "vi":
			// One editing mode is on at a time. Turning off the mode that
			// is on turns off the editing of lines.
			if o.on {
				mode = o.name
			} else if mode == o.name {
				mode = ""
			}
		default:
			on[o.name] = o.on
		}
	}
	cl.listing.WriteString(interp.ListOptions(false, commands, func(name string) bool {
		switch name {
		case "emacs", "vi":
			return mode == name
		case "history":
			return false
		}
		if v, ok := on[name]; ok {
			return v
		}
		return interp.OptionDefault(name, false)
	}))
}

// letter returns the hook of an option that is a letter, such as -e or +e,
// or a long option that takes no value, such as --posix. The hook calls f
// with true for "-" and false for "+". ox reads the "=" of -e=1 as a letter
// of its own, as bash does, and refuses it. ox refuses a long option with a
// value after "=", such as --posix=1, before the hook runs (ox's D54).
func letter(f func(on bool) error) func(*ox.Context, string) error {
	return func(ctx *ox.Context, _ string) error {
		return f(!ctx.IsPlus())
	}
}

// optionNameError is the error of -o or +o with a name that set -o does not
// know.
type optionNameError struct {
	name string
}

// Error satisfies the error interface.
func (e *optionNameError) Error() string {
	return e.name + ": invalid option name"
}

// errUnrestrict is the error of +r after -r. bash does not turn off the
// restrictions of a shell once they are on.
var errUnrestrict = errors.New("a restricted shell stays restricted")

// dropIDs sets the effective IDs of the process to its real IDs, when they
// differ. When it cannot, it ends the process with a message that starts with
// name. bash prints the error and goes on.
func dropIDs(name string) {
	if !proc.SetID() {
		return
	}
	if err := proc.DropIDs(); err != nil {
		fmt.Fprintf(os.Stderr, "%s: %v\n", name, err)
		os.Exit(1)
	}
}

// run runs hail with the command line, the environment and the files of
// the host h, and returns its exit status.
func run(h *host) int {
	handleSIGPIPE()
	argv := h.args
	name := "hail"
	if len(argv) > 0 {
		name = argv[0]
	}
	cl, ctx, args, err := parseArgs(argv)
	if err != nil {
		_, _ = io.WriteString(h.stdout, cl.listing.String())
		return badOption(h.stderr, name, argv, cl, err)
	}
	// Without -p, a shell whose real and effective IDs differ gives up the
	// effective ones before it reads anything, as bash does (D56).
	privileged := cl.privileged()
	if h.setID && !privileged {
		dropIDs(name)
	}
	if h.signals {
		// The directory is that of the process, and not of a host page.
		vfs.HoldDir()
	}
	switch {
	case otx.Bool(ctx, "version"):
		fmt.Fprintf(h.stdout, "hail, version %s\nCompatible with GNU bash, version %s\n", version(), interp.BashVersion)
		return 0
	case otx.Bool(ctx, "help"):
		_, _ = io.WriteString(h.stdout, helpText(name))
		return 0
	case otx.Bool(ctx, "list-styles"):
		for _, s := range repl.StyleNames() {
			fmt.Fprintln(h.stdout, s)
		}
		return 0
	case otx.String(ctx, "preview-style") != "":
		return previewStyle(h, name, otx.String(ctx, "preview-style"))
	}
	// bash reads its long options before the others, so --version and
	// --help win over a lone -o.
	_, _ = io.WriteString(h.stdout, cl.listing.String())
	// bash checks the names of -O and +O after it reads every option, and
	// before it reads the script.
	for _, o := range cl.options {
		if o.shopt && !interp.IsShopt(o.name, hasApplets()) {
			fmt.Fprintf(h.stderr, "%s: line 0: %s: invalid shell option name\n", name, o.name)
			return 2
		}
	}
	cfg := interp.Config{
		Name:      name,
		ShellName: name,
		Env:       h.env,
		Stdin:     h.stdin,
		Stdout:    h.stdout,
		Stderr:    h.stderr,
		Files:     h.files,
		Namespace: h.ns,
		Umask:     h.umask,
		Version:   version(),
		Path:      name,
		Applets:   withShells(shellApplets()),
		Terms:     h.terms,
		Users:     h.users,
		System:    h.system,
	}
	// -r and the name rbash start a restricted shell. The restrictions
	// start after the startup files, as in bash (D39).
	restricted := cl.restricted || restrictedName(name)
	cfg.Restricted = restricted
	cfg.Privileged = privileged || h.setID
	if shellName(name) != "" {
		// Under the names bash and sh, a login shell runs ~/.bash_logout as
		// it ends, as bash does under both names (D19).
		cfg.LogoutFile = "~/.bash_logout"
		// help gives the texts of GNU bash, in a build that holds them
		// (D38).
		cfg.BashHelp = true
	}
	if h.exe != "" {
		cfg.Path, cfg.Self = h.exe, h.exe
	}
	cfg.AsHail = cl.asHail
	if cfg.Applets != nil {
		cfg.Binary = h.openBinary()
	}
	if cfg.Dir, err = workingDir(h); err != nil {
		fmt.Fprintf(h.stderr, "%s: error retrieving current directory: %v\n", name, err)
		return 1
	}
	cfg.Path = bashPath(h.ns, name, cfg.Dir, h.getenv("PATH"), cfg.Path)
	program, status := chooseProgram(h, cl, &cfg, args)
	if status != 0 {
		return status
	}
	if otx.Bool(ctx, "pretty-print") && !cl.command && (program != nil || !cl.interactive && !isTerminal(h.stdin)) {
		// bash ignores the option in an interactive shell, and runs the
		// program of -c.
		if program == nil {
			program = h.stdin
		}
		return prettyPrint(h, cfg.Name, program)
	}
	st := &startup{
		h:     h,
		ctx:   ctx,
		name:  name,
		shell: shellName(name),
		login: strings.HasPrefix(name, "-") || cl.login,
		skip:  h.setID,
		// bash is interactive with -i, or when it reads commands from
		// standard input and both standard input and standard error are
		// terminals. A terminal that the host gives is one too.
		interactive: cl.interactive ||
			program == nil && (h.term != nil || isTerminal(h.stdin) && isTerminal(h.stderr)),
	}
	sh := interp.New(cfg)
	st.sh = sh
	if h.started != nil {
		h.started(sh)
	}
	if st.shell == "sh" {
		// Under the name sh, hail acts as bash does under it (D19).
		_ = sh.SetOption("posix", true)
	}
	setOptions(sh, cl, st.interactive)
	if po := otx.Bool(ctx, "dump-po-strings"); po || cl.dump != "" {
		// -D, +D and --dump-po-strings print the strings of $"..." and
		// run nothing, as in bash.
		input := name
		switch {
		case cl.command:
			input = "-c"
		case program != nil:
			input = cfg.Name
		}
		_ = sh.SetOption("noexec", true)
		sh.DumpStrings(po, input)
	}
	if st.login {
		_ = sh.Shopt("login_shell", true)
	}
	// The shell receives the signals of other processes, and an
	// interactive one takes its terminal for job control, before the
	// startup files run, as in bash. bash turns job control on in an
	// interactive shell even with +m on its command line
	// (initialize_job_control of jobs.c).
	if h.signals {
		sh.HandleSignals()
	}
	if st.interactive || cl.monitor == "on" {
		if f, ok := jobTerminal(h, cl); ok {
			sh.SetTerminal(f)
		}
	}
	if program == nil {
		sh.SetStdinMode(true)
	}
	if st.run() {
		return sh.Finish()
	}
	if restricted || sh.Restricted() {
		sh.Restrict()
	}
	if !st.interactive {
		if program == nil {
			return sh.RunStdin()
		}
		return sh.Run(program)
	}
	sh.LoadHistory()
	if program == nil {
		return repl.Run(sh, st.replConfig())
	}
	return sh.Run(program)
}

// jobTerminal returns the terminal that the shell takes for job control:
// its standard error, as in bash. With -i and a standard error that is no
// terminal, bash opens /dev/tty instead, its controlling terminal, and so
// does hail. The shell keeps that file open while it runs.
func jobTerminal(h *host, cl *cmdline) (*os.File, bool) {
	f, ok := h.stderr.(*os.File)
	if !cl.interactive || ok && interp.IsTerminal(f) {
		return f, ok
	}
	if fsys, name, err := h.ns.Resolve("/dev/tty"); err == nil {
		if tty, err := vfs.OpenFile(fsys, name, os.O_RDWR, 0); err == nil {
			if t, isFile := tty.(*os.File); isFile && interp.IsTerminal(t) {
				return t, true
			}
			_ = tty.Close()
		}
	}
	return f, ok
}

// parseArgs reads the command line argv with ox. The options end at the
// first argument that is not an option, as in bash. A word that starts with
// "+" holds options too, and turns them off, as in bash (W27). A letter
// that takes a value, such as o, takes the next word, even when more
// letters follow it, as in -oe errexit. A lone -o, +o, -O or +O at the end
// lists the options. It returns what the command line says, the context
// that holds the long options, and the arguments after the options. After
// an error, the command line holds what ox read before the error.
func parseArgs(argv []string) (*cmdline, context.Context, []string, error) {
	// Under the name hail, an applet runs for a name that PATH does not
	// find. Under bash, sh and rbash, hail finds the programs that bash
	// finds, and lists the options that bash lists (D76).
	cl := &cmdline{asHail: shellName(argv[0]) == ""}
	var ctx context.Context
	var args []string
	err := ox.RunError(context.Background(), append(commandOptions(cl, argv),
		ox.Args(argv[1:]...),
		ox.Exec(func(c context.Context, a []string) error {
			ctx, args = c, a
			return nil
		}),
	)...)
	// A lone "-" ends the options, as "--" does.
	if len(args) > 0 && args[0] == "-" {
		args = args[1:]
	}
	return cl, ctx, args, err
}

// commandOptions returns the options of ox that define the command line of
// hail, run under the name argv[0], with hooks that fill cl.
func commandOptions(cl *cmdline, argv []string) []ox.Option {
	// bash takes -c, -s, -l and -D with "+" too, and gives each one the
	// meaning that it has with "-".
	always := func(p *bool) func(bool) error {
		return func(bool) error {
			*p = true
			return nil
		}
	}
	flags := ox.Flags().
		Hook("command", "read commands from the first argument", letter(always(&cl.command)), ox.Short("c"), ox.AllowPlus()).
		Hook("interactive", "run an interactive shell", letter(func(on bool) error {
			cl.interactive = on
			return nil
		}), ox.Short("i"), ox.AllowPlus()).
		Hook("login", "run a login shell", letter(always(&cl.login)), ox.Short("l"), ox.AllowPlus()).
		Hook("restricted", "run a restricted shell", letter(func(on bool) error {
			if !on && cl.restricted {
				return errUnrestrict
			}
			cl.restricted = cl.restricted || on
			return nil
		}), ox.Short("r"), ox.AllowPlus()).
		Hook("stdin", "read commands from standard input", letter(always(&cl.stdin)), ox.Short("s"), ox.AllowPlus()).
		Hook("dump-strings", "print the strings to translate", letter(func(on bool) error {
			switch {
			case cl.dump != "":
			case on:
				cl.dump = "-D"
			default:
				cl.dump = "+D"
			}
			return nil
		}), ox.Short("D"), ox.AllowPlus()).
		Var("option", "turn an option of set -o on or off", ox.HookT, ox.Default(func(ctx *ox.Context, name string) error {
			if ctx.NoValue() {
				cl.listOptions(false, ctx.IsPlus())
				return nil
			}
			// bash checks the name at once, before the options after it.
			if !interp.IsOption(name) {
				return &optionNameError{name: name}
			}
			cl.set(name, !ctx.IsPlus())
			return nil
		}), ox.Short("o"), ox.AllowPlus(), ox.OptionalAtEnd(), ox.Spec("NAME")).
		Var("shopt", "turn an option of shopt on or off", ox.HookT, ox.Default(func(ctx *ox.Context, name string) {
			if ctx.NoValue() {
				cl.listOptions(true, ctx.IsPlus())
				return
			}
			cl.options = append(cl.options, cmdOption{name: name, on: !ctx.IsPlus(), shopt: true})
		}), ox.Short("O"), ox.AllowPlus(), ox.OptionalAtEnd(), ox.Spec("NAME")).
		Bool("norc", "read no startup file of an interactive shell").
		Bool("noprofile", "read no startup file of a login shell").
		String("rcfile", "the startup file of an interactive shell").
		String("init-file", "the startup file of an interactive shell").
		Hook("noediting", "do not edit lines", letter(func(bool) error {
			cl.noediting = true
			return nil
		})).
		Hook("posix", "follow POSIX", letter(func(bool) error {
			cl.set("posix", true)
			return nil
		})).
		Bool("debugger", "run the debugger profile").
		Bool("debug", "run the debugger profile").
		Bool("pretty-print", "print the program instead of running it").
		Bool("dump-po-strings", "print the strings to translate").
		Bool("help", "print help").
		Bool("version", "print the version")
	for _, f := range letterFlags {
		flags = flags.Hook(f.name, "turn the option "+f.name+" on or off", letter(func(on bool) error {
			cl.set(f.name, on)
			return nil
		}), ox.Short(f.letter), ox.AllowPlus())
	}
	if len(argv) > 0 && shellName(argv[0]) == "" {
		// Under the name bash or sh, hail takes the options of bash only,
		// and refuses these as bash does (D19).
		flags = flags.
			Bool("list-styles", "list the styles of the colors").
			String("preview-style", "show bash in a style, by name or file", ox.Spec("STYLE"))
	}
	return []ox.Option{
		ox.Usage(commandName(argv), "a bash compatible shell"),
		ox.StopAtArg(),
		ox.PlusWords(),
		ox.LetterClusters(),
		ox.BashLongFlags(),
		flags,
	}
}

// previewStyle writes the style that value names, by name or by the path
// of a style file, with a sample of bash in its colors, to the standard
// output of h, and returns the exit status. NO_COLOR and TERM=dumb take the
// colors off, as they do on the line.
func previewStyle(h *host, name, value string) int {
	dir, err := workingDir(h)
	if err != nil {
		fmt.Fprintf(h.stderr, "%s: error retrieving current directory: %v\n", name, err)
		return 1
	}
	style, err := repl.LoadStyle(value, func(path string) ([]byte, error) {
		return readScript(h.ns, dir, path)
	})
	if err != nil {
		fmt.Fprintf(h.stderr, "%s: --preview-style: %v\n", name, err)
		return 1
	}
	color := h.getenv("NO_COLOR") == "" && h.getenv("TERM") != "dumb"
	if err := repl.Preview(h.stdout, style, nil, color); err != nil {
		fmt.Fprintf(h.stderr, "%s: --preview-style: %v\n", name, err)
		return 1
	}
	return 0
}

// chooseProgram finds where the program comes from, and sets $0 and the
// positional parameters in cfg, as bash does. With -c, the program is the
// first argument, and the next ones are $0 and the parameters. With -s or
// no argument, the program comes from standard input, and chooseProgram
// returns a nil reader. Otherwise, the first argument names a script. The
// status is not 0 when hail must end with it.
func chooseProgram(h *host, cl *cmdline, cfg *interp.Config, args []string) (io.Reader, int) {
	switch {
	case cl.command:
		if len(args) == 0 {
			fmt.Fprintf(h.stderr, "%s: -c: option requires an argument\n", cfg.Name)
			if cl.errexit {
				// bash ends at once with status 1 after -e.
				return nil, 1
			}
			return nil, 2
		}
		cfg.CommandString, cfg.ExecutionString = true, args[0]
		if len(args) > 1 {
			cfg.Name, cfg.Args = args[1], args[2:]
		}
		return strings.NewReader(args[0]), 0
	case cl.stdin || len(args) == 0:
		cfg.Args = args
		return nil, 0
	}
	data, status := openScript(h, cfg.Name, cfg.Dir, h.getenv("PATH"), args[0])
	if status != 0 {
		if cl.errexit && data == nil {
			// bash reports a script that it cannot open with
			// report_error, which ends a shell with -e with status 1.
			// A binary file is not such an error.
			return nil, 1
		}
		return nil, status
	}
	if binaryScript(data) {
		fmt.Fprintf(h.stderr, "%s: %s: cannot execute binary file\n", args[0], args[0])
		return nil, 126
	}
	cfg.Name, cfg.Args, cfg.Script = args[0], args[1:], true
	return strings.NewReader(string(data)), 0
}

// underEmacs reports whether an interactive bash in the environment of sh
// does not edit its lines, because it runs in a buffer of Emacs that edits
// them: with TERM=emacs, or with TERM=dumb and INSIDE_EMACS set, or EMACS
// set to t or to a text that names term.
func underEmacs(sh *interp.Shell) bool {
	term, _ := sh.Param("TERM")
	if term == "emacs" {
		return true
	}
	inEmacs := false
	if _, ok := sh.Param("INSIDE_EMACS"); ok {
		inEmacs = true
	} else if emacs, ok := sh.Param("EMACS"); ok {
		inEmacs = emacs == "t" || strings.Contains(emacs, " (term:")
	}
	return inEmacs && term == "dumb"
}

// setOptions applies the options of set and shopt that the command line
// gives, in its order. parseArgs and run checked each name.
func setOptions(sh *interp.Shell, cl *cmdline, interactive bool) {
	sh.SetInteractive(interactive)
	if interactive && !cl.noediting && !underEmacs(sh) {
		// An interactive bash edits its lines in emacs mode, unless the
		// command line or a startup file says otherwise.
		_ = sh.SetOption("emacs", true)
	}
	for _, o := range cl.options {
		switch {
		case o.shopt:
			_ = sh.Shopt(o.name, o.on)
		case o.name == "monitor":
			// The shell turns job control on when it takes its terminal:
			// an interactive one unless +m turns it off, and any other
			// with -m.
			cl.monitor = "off"
			if o.on {
				cl.monitor = "on"
			}
		default:
			_ = sh.SetOption(o.name, o.on)
		}
	}
	// bash applies the options of its command line first, and then the
	// options that SHELLOPTS and BASHOPTS of the environment name.
	sh.ImportOptions()
}

// badOption prints the error of a command line argv that ox did not take on
// stderr, as bash prints it, and returns the exit status: 2, or 1 when
// errexit was on, as bash ends at once then. cl holds what ox read before
// the error.
func badOption(stderr io.Writer, name string, argv []string, cl *cmdline, err error) int {
	var nameErr *optionNameError
	if errors.As(err, &nameErr) {
		// bash reports a name of -o as the builtin set does.
		fmt.Fprintf(stderr, "%s: line 0: %s: %s: invalid option name\n", name, name, nameErr.name)
		return 2
	}
	msg := err.Error()
	flag, _, _ := strings.Cut(msg, ":")
	word, afterShort := longWord(argv, flag)
	switch {
	case afterShort && errors.Is(err, ox.ErrUnknownFlag):
		// bash reads a long option only before the first short option or
		// plus form. After it, bash reads "--" as letters, and refuses the
		// first "-" as an option (ox's D54).
		msg = "--: invalid option"
	case word != "" && errors.Is(err, ox.ErrInvalidValue):
		// bash names the whole word of a long option with a value after
		// "=", such as --norc=1.
		msg = word + ": invalid option"
	case errors.Is(err, ox.ErrUnknownFlag), errors.Is(err, errUnrestrict):
		// ox names a letter that it does not take with its sign, such as
		// +z, or -= for the "=" of -e=1, as bash names it.
		msg = flag + ": invalid option"
	case errors.Is(err, ox.ErrMissingArgument):
		msg = flag + ": option requires an argument"
	}
	fmt.Fprintf(stderr, "%s: %s\n", name, msg)
	if cl.errexit {
		// bash ends at once after -e, without its usage.
		return 1
	}
	_, _ = io.WriteString(stderr, usageText(name))
	return 2
}

// longWord finds the long option flag, such as "--norc", in the command line
// argv, before the options end. It returns the word that holds it, such as
// "--norc=1", and whether a short option or a plus form comes before it. It
// returns "" when flag is not a long option of argv.
func longWord(argv []string, flag string) (string, bool) {
	if !strings.HasPrefix(flag, "--") {
		return "", false
	}
	short := false
	for _, w := range argv[min(1, len(argv)):] {
		switch {
		case w == "--":
			return "", false
		case w == flag || strings.HasPrefix(w, flag+"="):
			return w, short
		case len(w) > 1 && (w[0] == '+' || w[0] == '-' && w[1] != '-'):
			short = true
		}
	}
	return "", false
}

// workingDir returns the working directory: $PWD when it names the same
// directory as the one that the system gives, as in bash, and the one of
// the system otherwise. A host that names a directory gives that one, and
// under WASI, $PWD is the directory when it names one (pwd_wasi.go).
func workingDir(h *host) (string, error) {
	if h.dir != "" {
		return h.dir, nil
	}
	pwd := h.getenv("PWD")
	ns := h.ns
	if pwdIsDir && pwd != "" && vfs.IsAbs(pwd) {
		if info, err := statPath(ns, pwd); err == nil && info.IsDir() {
			return pwd, nil
		}
	}
	wd, err := getwd()
	if err != nil {
		return "", err
	}
	if pwd == "" || !vfs.IsAbs(pwd) || pwd == wd {
		return wd, nil
	}
	a, err1 := statPath(ns, pwd)
	b, err2 := statPath(ns, wd)
	if err1 == nil && err2 == nil && sameFile(a, b) {
		return pwd, nil
	}
	return wd, nil
}

// statPath returns the information of the file at the absolute path p.
func statPath(ns vfs.Namespace, p string) (fs.FileInfo, error) {
	fsys, name, err := ns.Resolve(p)
	if err != nil {
		return nil, err
	}
	return fs.Stat(fsys, name)
}

// binaryScript reports whether a script is a binary file, as
// check_binary_file of bash does: its first 80 bytes hold a NUL before the
// first new line.
func binaryScript(data []byte) bool {
	for _, c := range data[:min(len(data), 80)] {
		switch c {
		case '\n':
			return false
		case 0:
			return true
		}
	}
	return false
}

// readScript reads the script file at path from ns. path is absolute or
// relative to dir.
func readScript(ns vfs.Namespace, dir, path string) ([]byte, error) {
	fsys, name, err := ns.Resolve(vfs.Abs(dir, path))
	if err != nil {
		return nil, err
	}
	return fs.ReadFile(fsys, name)
}

// bashPath returns $BASH: the path that started hail, as bash finds its
// own path from its name in get_bash_name, so that "$BASH" starts hail
// under the same name, such as bash through a link. A name with a slash is
// made absolute against dir, and a name without one is looked up in path.
// exe is the path of the binary, which wins when the name leads to another
// file, or to no file.
func bashPath(ns vfs.Namespace, name, dir, path, exe string) string {
	name = strings.TrimPrefix(name, "-")
	if name == "" || exe == "" {
		return exe
	}
	want, err := statPath(ns, exe)
	if err != nil {
		return exe
	}
	same := func(p string) bool {
		info, err := statPath(ns, p)
		return err == nil && sameFile(info, want)
	}
	if slashed := filepath.ToSlash(name); strings.ContainsRune(slashed, '/') {
		p := vfs.Abs(dir, name)
		if strings.HasPrefix(slashed, "./") {
			// bash puts $PWD in place of the dot.
			p = strings.TrimSuffix(dir, "/") + name[1:]
		}
		if same(p) {
			return p
		}
		return exe
	}
	for _, d := range filepath.SplitList(path) {
		if d == "" {
			d = "."
		}
		if p := vfs.Abs(dir, filepath.Join(d, name)); same(p) {
			return p
		}
	}
	return exe
}

// version returns the version of hail, from the information of the build.
func version() string {
	return applet.Version()
}
