package uuencode

import (
	"fmt"
	"strings"

	"github.com/xo/hail/applet"
	"github.com/xo/ox"
)

// option is one option of a program of GNU sharutils, which reads its
// arguments with AutoOpts.
type option struct {
	short byte
	long  string
	// arg names the argument of an option that takes one, such as
	// "FILE", and is "" for an option that takes none.
	arg string
	// desc says what the option does, in the help of hail (D53).
	desc string
}

// The options that both programs take, after their own.
var (
	optHelp     = option{short: 'h', long: "help"}
	optMoreHelp = option{short: '!', long: "more-help"}
	optVersion  = option{short: 'v', long: "version"}
	optNoLoad   = option{long: "no-load-opts"}
)

// program describes the command line of one program.
type program struct {
	// name is the name of the program in its messages.
	name string
	// title and synopsis are the two lines of usage that a usage error
	// writes.
	title, synopsis string
	// helpText is the line of the help of hail (D53).
	helpText string
	// operands names the operands in the help.
	operands string
	opts     []option
}

// usage writes the lines of usage that follow an error, as AutoOpts writes
// them, and returns the result with the status status.
func (p *program) usage(inv *applet.Invocation, status int) applet.Result {
	fmt.Fprintf(inv.Stderr, "%s\n%s\nTry '%s --help' for more information.\n", p.title, p.synopsis, p.name)
	return applet.Exit(status)
}

// parsed holds the options that a command line gave, by their long names,
// with their arguments.
type parsed map[string]string

// parse reads the arguments of inv as AutoOpts reads them for p: options
// up to the first operand, short options in clusters, and long options and
// their abbreviations of two letters or more. It writes the help and the
// version of hail, and every error as AutoOpts writes it. ok is false when
// the program must return res at once.
func (p *program) parse(inv *applet.Invocation) (opts parsed, operands []string, res applet.Result, ok bool) {
	path := progPath(inv)
	all := append(append([]option(nil), p.opts...), optHelp, optMoreHelp, optVersion, optNoLoad)
	opts = make(parsed)
	set := func(o option, value string) (applet.Result, bool) {
		switch o.long {
		case optHelp.long, optMoreHelp.long:
			h := *inv
			h.Args = []string{inv.Args[0], "--help"}
			_, res, _ := h.Parse(p.spec())
			return res, false
		case optVersion.long:
			inv.WriteVersion()
			return applet.Exit(0), false
		case optNoLoad.long:
			return applet.Result{}, true
		}
		if _, dup := opts[o.long]; dup {
			fmt.Fprintf(inv.Stderr, "%s error:  only one %s option allowed\n", p.name, o.long)
			return p.usage(inv, 1), false
		}
		opts[o.long] = value
		return applet.Result{}, true
	}
	args := inv.Args[1:]
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "--":
			return opts, args[i+1:], applet.Result{}, true
		case len(a) < 2 || a[0] != '-':
			return opts, args[i:], applet.Result{}, true
		case strings.HasPrefix(a, "--"):
			name, value, hasValue := strings.Cut(a[2:], "=")
			if len(name) < 2 {
				fmt.Fprintf(inv.Stderr, "%s: invalid option name: %s\n", p.name, name)
				return nil, nil, p.usage(inv, 1), false
			}
			o, found := findLong(all, name)
			switch {
			case !found:
				fmt.Fprintf(inv.Stderr, "%s: illegal option -- %s\n", path, name)
				return nil, nil, p.usage(inv, 1), false
			case o.long == optVersion.long:
				// --version=MODE picks the text of the version. hail
				// writes its own text for every MODE.
			case hasValue && o.arg == "":
				fmt.Fprintf(inv.Stderr, "%s: The '%s' option cannot have an argument.\n", path, o.long)
				return nil, nil, p.usage(inv, 1), false
			case o.arg != "" && !hasValue:
				if i+1 >= len(args) {
					fmt.Fprintf(inv.Stderr, "%s: The '%s' option requires an argument.\n", path, o.long)
					return nil, nil, p.usage(inv, 1), false
				}
				i++
				value = args[i]
			}
			if res, ok := set(o, value); !ok {
				return nil, nil, res, false
			}
		default:
			for j := 1; j < len(a); j++ {
				o, found := findShort(all, a[j])
				if !found {
					fmt.Fprintf(inv.Stderr, "%s: illegal option -- %c\n", path, a[j])
					return nil, nil, p.usage(inv, 1), false
				}
				value := ""
				if o.arg != "" {
					switch {
					case j+1 < len(a):
						value = a[j+1:]
					case i+1 < len(args):
						i++
						value = args[i]
					default:
						fmt.Fprintf(inv.Stderr, "%s: The '%s' option requires an argument.\n", path, o.long)
						return nil, nil, p.usage(inv, 1), false
					}
					j = len(a)
				}
				if o.long == optVersion.long {
					// -v takes an optional MODE in the same word.
					j = len(a)
				}
				if res, ok := set(o, value); !ok {
					return nil, nil, res, false
				}
			}
		}
	}
	return opts, nil, applet.Result{}, true
}

// spec returns the command line of p for the help of hail.
func (p *program) spec() applet.Spec {
	flags := ox.Flags()
	for _, o := range p.opts {
		var opts []ox.Option
		if o.short != 0 {
			opts = append(opts, ox.Short(string(o.short)))
		}
		if o.arg != "" {
			flags = flags.String(o.long, o.desc, append(opts, ox.Spec(o.arg))...)
			continue
		}
		flags = flags.Bool(o.long, o.desc, opts...)
	}
	return applet.Spec{Usage: p.helpText, Operands: p.operands, Flags: flags, HelpShort: "h", VersionShort: "v"}
}

// findLong finds the option whose long name is name, or starts with name
// and is the only one that does.
func findLong(opts []option, name string) (option, bool) {
	var match option
	n := 0
	for _, o := range opts {
		if o.long == name {
			return o, true
		}
		if strings.HasPrefix(o.long, name) {
			match = o
			n++
		}
	}
	return match, n == 1
}

// findShort finds the option whose short name is c.
func findShort(opts []option, c byte) (option, bool) {
	for _, o := range opts {
		if o.short != 0 && o.short == c {
			return o, true
		}
	}
	return option{}, false
}

// progPath returns the path of the program, as AutoOpts names it in its
// errors: the name that ran it when the name holds a slash, and otherwise
// the file that PATH finds for the name.
func progPath(inv *applet.Invocation) string {
	name := inv.Name()
	if strings.Contains(name, "/") {
		return name
	}
	if p, err := inv.LookPath(name); err == nil {
		return p
	}
	return name
}
