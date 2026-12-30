// Package parallel holds the applets parallel and sem, which follow GNU
// parallel. parallel runs a command line for each of its arguments, and
// several of them at once. sem runs a command line when a counter allows it.
//
// The applet follows the manuals of GNU parallel and the answers of the
// program, and not its source. GNU parallel is a script in Perl, and the
// replacement strings in its options are code of Perl. The package reads the
// part of Perl that such code needs, in lex.go and expr.go, and gives
// anything else to a perl, in perl.go.
//
// One loop, in run.go, holds the state of all jobs. Every step that can wait
// is in a task of its own: a job with its output, and the reader of the
// arguments. So a signal acts at once, whatever parallel waits for.
package parallel

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"strconv"
	"strings"

	"github.com/xo/hail/applet"
	"github.com/xo/ox"
)

// Parallel is the applet parallel.
var Parallel = &applet.Command{Name: "parallel", Run: func(ctx context.Context, inv *applet.Invocation) applet.Result {
	return start(ctx, inv, false)
}}

// Sem is the applet sem.
var Sem = &applet.Command{Name: "sem", Run: func(ctx context.Context, inv *applet.Invocation) applet.Result {
	return start(ctx, inv, true)
}}

// statusError is the exit status of parallel after an error of its own.
const statusError = 255

// follows is the release of GNU parallel that the package follows.
const follows = 20261122

// start runs parallel, or sem.
func start(ctx context.Context, inv *applet.Invocation, sem bool) applet.Result {
	o, operands, err := readOptions(inv, inv.Args[1:])
	var ue *usageError
	switch {
	case errors.As(err, &ue):
		return inv.Usage(statusError, "%s", ue.text)
	case err != nil:
		inv.Errorf("Error: %s", err)
		return applet.Exit(statusError)
	}
	o.sem = o.sem || sem || o.wait || o.foreground || o.background
	if res, ok := inform(inv, o); ok {
		return res
	}
	p := &run{ctx: ctx, inv: inv, o: o, out: newPrinter(inv, o)}
	if o.sem {
		return p.semaphore(operands)
	}
	return p.main(operands)
}

// main runs the jobs.
func (p *run) main(operands []string) applet.Result {
	if err := p.setup(operands); err != nil {
		p.clean()
		var ue *usageError
		if errors.As(err, &ue) {
			return p.inv.Usage(statusError, "%s", ue.text)
		}
		p.message("Error: %s", err)
		return applet.Exit(statusError)
	}
	return p.loop()
}

// inform writes what an option asks for that runs no job.
func inform(inv *applet.Invocation, o *options) (applet.Result, bool) {
	var err error
	switch {
	case o.help:
		return help(inv), true
	case o.version:
		inv.WriteVersion()
	case o.citation:
	case o.minVersionSet:
		want, perr := strconv.Atoi(o.minVersion)
		if perr != nil {
			return inv.Usage(statusError, "the value %q of --minversion is not a version", o.minVersion), true
		}
		if _, err = fmt.Fprintln(inv.Stdout, follows); err == nil && want > follows {
			return applet.Exit(statusError), true
		}
	case o.showCPUs != "":
		_, err = fmt.Fprintln(inv.Stdout, cpuCount(inv, o.showCPUs))
	case o.maxLengthAllowed:
		_, err = fmt.Fprintln(inv.Stdout, longestLine())
	case o.showLimits:
		_, err = fmt.Fprintf(inv.Stdout, "Longest command line: %d\nLongest command line that parallel fills: %d\n\n"+
			"parallel now reads its arguments and runs the jobs.\n", longestLine(), fullLine())
		if err == nil {
			return applet.Result{}, false
		}
	default:
		return applet.Result{}, false
	}
	if err != nil {
		return inv.WriteError(err), true
	}
	return applet.Exit(0), true
}

// help writes the help.
func help(inv *applet.Invocation) applet.Result {
	flags := ox.Flags()
	for _, opt := range optionList() {
		if opt.help == "" || opt.names[0] == "help" || opt.names[0] == "version" {
			continue
		}
		var long, short []string
		for _, n := range opt.names {
			if len(n) > 1 {
				long = append(long, n)
			} else {
				short = append(short, n)
			}
		}
		var opts []ox.Option
		text := opt.help
		if a := strings.IndexByte(text, '`'); a >= 0 {
			name, rest, _ := strings.Cut(text[a+1:], "`")
			text = text[:a] + name + rest
			opts = append(opts, ox.Spec(name))
		}
		if len(short) > 0 {
			opts = append(opts, ox.Short(short[0]))
		}
		name := strings.Join(short, "")
		if len(long) > 0 {
			name = long[0]
			opts = append(opts, ox.Aliases(long[1:]...))
		} else {
			opts = append(opts, ox.ShortOnly())
		}
		if opt.kind == takesNone {
			flags = flags.Bool(name, text, opts...)
		} else {
			flags = flags.String(name, text, opts...)
		}
	}
	child := *inv
	child.Args = []string{inv.Args[0], "--help"}
	usage, operands := "run a command line for each argument, several at once", "[COMMAND [ARG]...] [::: ARG...] [:::: FILE...]"
	if strings.HasSuffix(inv.Args[0], "sem") {
		usage, operands = "run a command line when a counter of all runs allows it", "[COMMAND [ARG]...]"
	}
	_, res, _ := child.Parse(applet.Spec{Usage: usage, Operands: operands, Flags: flags, HelpShort: "h", VersionShort: "V"})
	return res
}

// readOptions reads the options from the files, from the variable PARALLEL
// and from args.
func readOptions(inv *applet.Invocation, args []string) (*options, []string, error) {
	table := newOptionTable()
	args, script := cutScript(args)
	first := newOptions()
	operands, err := table.parse(first, args)
	if err != nil {
		return nil, nil, err
	}
	o := newOptions()
	var prefix []string
	if !first.plain {
		texts, err := profileTexts(inv, first.profiles)
		if err != nil {
			return nil, nil, err
		}
		for _, text := range texts {
			words := splitWords(text)
			for len(words) > 0 {
				// A word that is no option goes before the command.
				rest, err := table.parse(o, words)
				if err != nil {
					return nil, nil, err
				}
				if words = rest; len(words) > 0 {
					prefix = append(prefix, words[0])
					words = words[1:]
				}
			}
		}
	}
	if _, err := table.parse(o, args); err != nil {
		return nil, nil, err
	}
	if script != "" {
		o.argFiles = append(o.argFiles, script)
		o.skipFirst = true
	}
	return o, append(prefix, operands...), nil
}

// cutScript takes the name of the script out of args, when the first line of
// a script started parallel with --shebang. The kernel of Linux gives the
// options of that line as one argument, and the name of the script after it.
// With env -S, the options are arguments of their own, and the name is the
// last one.
func cutScript(args []string) (rest []string, script string) {
	if len(args) < 2 {
		return args, ""
	}
	f := splitWords(args[0])
	switch {
	case len(f) == 0 || f[0] != "--shebang" && f[0] != "--hashbang":
		return args, ""
	case len(f) > 1:
		return append(f, args[2:]...), args[1]
	}
	return args[:len(args)-1], args[len(args)-1]
}

// profileTexts returns the texts that hold options, in their order: the
// configuration of the system and of the user, or the profiles, and then the
// variable PARALLEL.
func profileTexts(inv *applet.Invocation, profiles []string) ([]string, error) {
	var texts []string
	home := parallelHome(inv)
	if len(profiles) == 0 {
		for _, name := range []string{"/etc/parallel/config", home + "/config"} {
			text, err := readWhole(inv, name)
			switch {
			case errors.Is(err, fs.ErrNotExist):
				continue
			case err != nil:
				return nil, err
			}
			texts = append(texts, text)
		}
	}
	for _, name := range profiles {
		if !strings.HasPrefix(name, "/") && !strings.HasPrefix(name, "./") && !strings.HasPrefix(name, "../") {
			name = home + "/" + name
		}
		text, err := readWhole(inv, name)
		if errors.Is(err, fs.ErrNotExist) {
			inv.Errorf("Warning: The profile %s does not exist.", inv.Quote(name))
			continue
		}
		if err != nil {
			return nil, err
		}
		texts = append(texts, text)
	}
	return append(texts, inv.Env.Get("PARALLEL")), nil
}
