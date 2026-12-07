// Package getopt is the applet getopt, which follows getopt of util-linux
// (D47, D51). It reads the options of a shell script as getopt_long of
// glibc reads them, and writes them in a form that the shell reads back
// with eval.
package getopt

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"strings"

	"github.com/xo/hail/applet"
	"github.com/xo/ox"
)

// Getopt is the applet getopt.
var Getopt = &applet.Command{Name: "getopt", Run: run}

// The status of an error in the options of getopt itself, and the status
// of -T.
const (
	statusUsage = 2
	statusTest  = 4
)

// options holds the options of getopt.
type options struct {
	alternative bool
	longs       []longOpt
	name        string
	optstring   string
	optSet      bool
	quiet       bool
	quietOutput bool
	shell       string
	quote       bool
	keepUnknown bool
}

// ownLongs are the long options of getopt itself, in the order in which
// util-linux lists them in the message of an ambiguous option.
func ownLongs() []longOpt {
	return []longOpt{
		{"alternative", 0}, {"help", 0}, {"longoptions", 1}, {"name", 1},
		{"options", 1}, {"quiet", 0}, {"quiet-output", 0}, {"shell", 1},
		{"test", 0}, {"unquoted", 0}, {"unknown", 0}, {"version", 0},
	}
}

// helpSpec is the spec that writes --help and --version.
func helpSpec() applet.Spec {
	return applet.Spec{
		Usage:        "read the options of a shell script and write them so that the shell can read them back",
		Operands:     "[--] OPTSTRING PARAMETERS, or -o OPTSTRING [OPTION]... [--] PARAMETERS",
		HelpShort:    "h",
		VersionShort: "V",
		Flags: ox.Flags().
			Bool("alternative", "take long options that start with a single -", ox.Short("a")).
			String("longoptions", "the long options to take, split by commas", ox.Short("l"), ox.Spec("LONGOPTS")).
			String("name", "the name in the messages of errors", ox.Short("n"), ox.Spec("NAME")).
			String("options", "the short options to take", ox.Short("o"), ox.Spec("OPTSTRING")).
			Bool("quiet", "write no message for an error in the parameters", ox.Short("q")).
			Bool("quiet-output", "write no output, only the status", ox.Short("Q")).
			String("shell", "quote for the shell SHELL: sh, bash, csh or tcsh", ox.Short("s"), ox.Spec("SHELL")).
			Bool("test", "exit with the status 4, to show that this is the getopt of util-linux", ox.Short("T")).
			Bool("unquoted", "write the output without quotes", ox.Short("u")).
			Bool("unknown", "keep unknown options in the output, and imply -q", ox.Short("U")),
	}
}

// run runs getopt.
func run(ctx context.Context, inv *applet.Invocation) applet.Result {
	name := inv.Name()
	usage := func(format string, a ...any) applet.Result {
		_, _ = fmt.Fprintf(inv.Stderr, "%s: %s\n", name, fmt.Sprintf(format, a...))
		_, _ = fmt.Fprintf(inv.Stderr, "Try '%s --help' for more information.\n", inv.ShortName())
		return applet.Exit(statusUsage)
	}
	args := inv.Args
	if len(args) < 2 {
		return usage("missing optstring argument")
	}
	_, posix := inv.Env.Lookup("POSIXLY_CORRECT")
	_, compatible := inv.Env.Lookup("GETOPT_COMPATIBLE")
	o := &options{name: name, quote: true, shell: "bash"}
	var params []string
	if compatible || args[1] == "" || args[1][0] != '-' {
		// The old form: the first argument is the short options, with no
		// sign of order, and the output has no quotes.
		o.quote = false
		o.optstring = strings.TrimLeft(args[1], "+-")
		params = append([]string{name}, args[2:]...)
	} else {
		var msg string
		own := newParser(append([]string(nil), args...), "+ao:l:n:qQs:TuUhV", ownLongs(), false, func(format string, a ...any) {
			msg = fmt.Sprintf(format, a...)
		})
		for {
			c := own.next()
			if c == codeEnd {
				break
			}
			if c >= codeLong {
				c = int(ownShort(c - codeLong))
			}
			switch c {
			case 'a':
				o.alternative = true
			case 'l':
				o.longs = append(o.longs, parseLongs(own.optarg)...)
			case 'n':
				o.name = own.optarg
			case 'o':
				o.optstring, o.optSet = own.optarg, true
			case 'q':
				o.quiet = true
			case 'Q':
				o.quietOutput = true
			case 's':
				switch own.optarg {
				case "sh", "bash", "csh", "tcsh":
					o.shell = own.optarg
				default:
					return usage("unknown shell after -s or --shell argument")
				}
			case 'T':
				return applet.Exit(statusTest)
			case 'u':
				o.quote = false
			case 'U':
				o.keepUnknown, o.quiet = true, true
			case 'h':
				return help(inv, "--help")
			case 'V':
				return help(inv, "--version")
			default:
				return usage("%s", msg)
			}
		}
		rest := own.args[own.optind:]
		if !o.optSet {
			if len(rest) == 0 {
				return usage("missing optstring argument")
			}
			o.optstring, rest = rest[0], rest[1:]
		}
		params = append([]string{o.name}, rest...)
	}
	if posix {
		// util-linux then stops at the first operand, and with -U it drops
		// the unknown options.
		o.optstring = "+" + o.optstring
		o.keepUnknown = false
	}
	return o.parse(ctx, inv, params)
}

// ownShort returns the short name of the long option of getopt at index i.
func ownShort(i int) byte {
	return "ahlnoqQsTuUV"[i]
}

// help writes the help or the version through the framework.
func help(inv *applet.Invocation, flag string) applet.Result {
	saved := inv.Args
	inv.Args = []string{inv.Name(), flag}
	defer func() { inv.Args = saved }()
	_, res, _ := inv.Parse(helpSpec())
	return res
}

// parseLongs reads the long options of -l: names split by commas or white
// space, each with "::" for an optional argument or ':' for a required one.
func parseLongs(s string) []longOpt {
	var longs []longOpt
	for _, f := range strings.FieldsFunc(s, func(r rune) bool {
		return r == ',' || r == ' ' || r == '\t' || r == '\n'
	}) {
		o := longOpt{name: f}
		switch {
		case strings.HasSuffix(f, "::"):
			o = longOpt{f[:len(f)-2], 2}
		case strings.HasSuffix(f, ":"):
			o = longOpt{f[:len(f)-1], 1}
		}
		longs = append(longs, o)
	}
	return longs
}

// parse reads the parameters params, in which params[0] is the name for
// the messages, and writes them in order.
func (o *options) parse(ctx context.Context, inv *applet.Invocation, params []string) applet.Result {
	var errorf func(string, ...any)
	if !o.quiet {
		errorf = func(format string, a ...any) {
			_, _ = fmt.Fprintf(inv.Stderr, "%s: %s\n", params[0], fmt.Sprintf(format, a...))
		}
	}
	p := newParser(params, o.optstring, o.longs, false, errorf)
	p.longOnly = o.alternative
	var w io.Writer = io.Discard
	out := bufio.NewWriter(inv.Stdout)
	if !o.quietOutput {
		w = out
	}
	failed := false
	for {
		if err := ctx.Err(); err != nil {
			return applet.Canceled(ctx)
		}
		c := p.next()
		if c == codeEnd {
			break
		}
		switch {
		case c == '?' || c == ':':
			failed = true
			if o.keepUnknown {
				// util-linux writes the word before optind, which inside a
				// group of short options is the word before the group, and
				// the next word when it is not an option.
				_, _ = io.WriteString(w, " "+o.quoted(p.args[p.optind-1]))
				if p.optind < len(p.args) && !strings.HasPrefix(p.args[p.optind], "-") {
					_, _ = io.WriteString(w, " "+o.quoted(p.args[p.optind]))
					p.optind++
				}
			}
		case c == codeOperand:
			_, _ = io.WriteString(w, " "+o.quoted(p.optarg))
		case c >= codeLong:
			l := p.longs[c-codeLong]
			_, _ = io.WriteString(w, " --"+l.name)
			if l.hasArg != 0 {
				_, _ = io.WriteString(w, " "+o.quoted(p.optarg))
			}
		default:
			_, _ = io.WriteString(w, " -"+string(rune(c)))
			if i := strings.IndexByte(p.optstring, byte(c)); i >= 0 && strings.HasPrefix(p.optstring[i+1:], ":") {
				_, _ = io.WriteString(w, " "+o.quoted(p.optarg))
			}
		}
	}
	_, _ = io.WriteString(w, " --")
	for _, s := range p.args[p.optind:] {
		_, _ = io.WriteString(w, " "+o.quoted(s))
	}
	_, _ = io.WriteString(w, "\n")
	if err := out.Flush(); err != nil {
		return inv.WriteError(err)
	}
	if failed {
		return applet.Exit(1)
	}
	return applet.Exit(0)
}

// quoted quotes s for the shell, as util-linux quotes it: in single quotes,
// with a single quote written as quote, backslash, quote, quote. For csh
// and tcsh it also escapes '!' and white space outside the quotes, and
// writes a newline as \n.
func (o *options) quoted(s string) string {
	if !o.quote {
		return s
	}
	csh := o.shell == "csh" || o.shell == "tcsh"
	var b strings.Builder
	b.WriteByte('\'')
	for i := 0; i < len(s); i++ {
		switch c := s[i]; {
		case c == '\'':
			b.WriteString(`'\''`)
		case csh && c == '!':
			b.WriteString(`'\!'`)
		case csh && c == '\n':
			b.WriteString(`\n`)
		case csh && (c == ' ' || c == '\t' || c == '\v' || c == '\f' || c == '\r'):
			b.WriteString(`'\`)
			b.WriteByte(c)
			b.WriteByte('\'')
		default:
			b.WriteByte(c)
		}
	}
	b.WriteByte('\'')
	return b.String()
}
