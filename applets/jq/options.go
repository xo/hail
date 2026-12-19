package jq

import (
	"encoding/json"
	"fmt"
	"io"
	"strconv"
	"strings"
	"unicode"

	"github.com/xo/hail/applet"
	"github.com/xo/ox"
)

// options holds what the command line asks for. It follows main.c of jq
// 1.8.2, which reads the arguments with a loop of its own and not with
// getopt.
type options struct {
	program  string
	hasProg  bool
	files    []string
	fromFile bool

	nullInput bool
	rawInput  bool
	slurp     bool
	stream    bool
	seq       bool

	rawOutput  bool
	rawNoLF    bool
	rawOutput0 bool
	ascii      bool
	sorted     bool
	color      bool
	noColor    bool
	unbuffered bool
	exitStatus bool

	// pretty, tab and indent are the flags of the printer of jq: pretty
	// output with tabs, or with indent spaces for each level.
	pretty bool
	tab    bool
	indent int

	// libPaths holds the folders of -L, or nil for the default list.
	libPaths []string
	// named holds the variables of --arg, --argjson, --slurpfile and
	// --rawfile, in their order. The first of two with one name wins.
	named      []namedArg
	positional []any
}

// namedArg is one variable of the command line.
type namedArg struct {
	name  string
	value any
}

// usageError is a usage error, which jq writes with two lines that point to
// --help, and the status 2.
type usageError struct {
	msg string
}

func (e *usageError) Error() string {
	return e.msg
}

// stop ends the parse with a result, after --help or --version, or after
// an error that jq ends on at once.
type stop struct {
	res applet.Result
}

func (e *stop) Error() string {
	return "stop"
}

// parse reads the arguments args of jq, without the name of the program.
func (j *jq) parse(args []string) (*options, error) {
	o := &options{pretty: true, indent: 2}
	var asStrings, asJSON, done bool
	for i := 0; i < len(args); i++ {
		a := args[i]
		if done || !optish(a) {
			switch {
			case !o.hasProg:
				o.program, o.hasProg = a, true
			case asStrings:
				o.positional = append(o.positional, a)
			case asJSON:
				v, err := parseJSONText(a)
				if err != nil {
					return nil, &usageError{"invalid JSON text passed to --jsonargs"}
				}
				o.positional = append(o.positional, v)
			default:
				o.files = append(o.files, a)
			}
			continue
		}
		if a == "--" {
			done = true
			continue
		}
		short := a[1] != '-'
		text := a[2:]
		if short {
			text = a[1:]
		}
		// next returns the argument after the flag, or false at the end.
		need := func(n int) bool {
			return i+n < len(args)
		}
		for text != "" {
			var c byte
			if short {
				c = text[0]
			}
			// is reads the flag with the short name s and the long name
			// long, as isoption of jq does.
			is := func(s byte, long string) bool {
				if short {
					if s != 0 && c == s {
						text = text[1:]
						return true
					}
					return false
				}
				if text == long {
					text = ""
					return true
				}
				return false
			}
			switch {
			case is('s', "slurp"):
				o.slurp = true
			case is('r', "raw-output"):
				o.rawOutput = true
			case is(0, "raw-output0"):
				o.rawOutput, o.rawNoLF, o.rawOutput0 = true, true, true
			case is('j', "join-output"):
				o.rawOutput, o.rawNoLF = true, true
			case is('c', "compact-output"):
				o.pretty, o.tab, o.indent = false, false, 0
			case is('C', "color-output"):
				o.color = true
			case is('M', "monochrome-output"):
				o.noColor = true
			case is('a', "ascii-output"):
				o.ascii = true
			case is(0, "unbuffered"):
				o.unbuffered = true
			case is('S', "sort-keys"):
				o.sorted = true
			case is('R', "raw-input"):
				o.rawInput = true
			case is('n', "null-input"):
				o.nullInput = true
			case is('f', "from-file"):
				o.fromFile = true
			case is('L', "library-path"):
				if o.libPaths == nil {
					o.libPaths = []string{}
				}
				switch {
				case text != "":
					// -Lname
					o.libPaths = append(o.libPaths, j.inv.Abs(text))
					text = ""
				case !need(1):
					_, _ = io.WriteString(j.inv.Stderr, "-L takes a parameter: (e.g. -L /search/path or -L/search/path)\n")
					return nil, &usageError{}
				default:
					o.libPaths = append(o.libPaths, j.inv.Abs(args[i+1]))
					i++
				}
			case is('b', "binary"):
				// jq opens its streams in binary mode on Windows, and the
				// applet always writes bytes.
			case is(0, "tab"):
				o.pretty, o.tab, o.indent = true, true, 0
			case is(0, "indent"):
				if !need(1) {
					return nil, &usageError{"--indent takes one parameter"}
				}
				n, ok := parseIndent(args[i+1])
				if !ok {
					return nil, &usageError{"--indent takes a number between -1 and 7"}
				}
				// jq 1.8 writes each value on lines of its own for
				// --indent 0, with no indent.
				o.pretty, o.tab, o.indent = true, n < 0, max(n, 0)
				i++
			case is(0, "seq"):
				o.seq = true
			case is(0, "stream"), is(0, "stream-errors"):
				o.stream = true
			case is('e', "exit-status"):
				o.exitStatus = true
			case is(0, "args"):
				asStrings, asJSON = true, false
			case is(0, "jsonargs"):
				asStrings, asJSON = false, true
			case is(0, "arg"):
				if !need(2) {
					return nil, &usageError{"--arg takes two parameters (e.g. --arg varname value)"}
				}
				o.addNamed(args[i+1], args[i+2])
				i += 2
			case is(0, "argjson"):
				if !need(2) {
					return nil, &usageError{"--argjson takes two parameters (e.g. --argjson varname text)"}
				}
				if !o.hasNamed(args[i+1]) {
					v, err := parseJSONText(args[i+2])
					if err != nil {
						return nil, &usageError{"invalid JSON text passed to --argjson"}
					}
					o.addNamed(args[i+1], v)
				}
				i += 2
			case is(0, "rawfile"), is(0, "slurpfile"):
				which := "slurpfile"
				if a == "--rawfile" {
					which = "rawfile"
				}
				if !need(2) {
					return nil, &usageError{fmt.Sprintf("--%s takes two parameters (e.g. --%s varname filename)", which, which)}
				}
				name, file := args[i+1], args[i+2]
				if !o.hasNamed(name) {
					v, msg := j.loadFile(file, which == "rawfile")
					if msg != "" {
						fmt.Fprintf(j.inv.Stderr, "jq: Bad JSON in --%s %s %s: %s\n", which, name, file, msg)
						return nil, &stop{applet.Exit(statusSystem)}
					}
					o.addNamed(name, v)
				}
				i += 2
			case is('h', "help"):
				help(j.inv)
				return nil, &stop{applet.Exit(0)}
			case is('V', "version"):
				j.inv.WriteVersion()
				return nil, &stop{applet.Exit(0)}
			default:
				if short {
					return nil, &usageError{fmt.Sprintf("Unknown option -%c", c)}
				}
				return nil, &usageError{"Unknown option --" + text}
			}
		}
	}
	return o, nil
}

// optish reports whether the argument a is a flag, as isoptish of jq
// tells: "--" and a word that starts with "-" and a letter.
func optish(a string) bool {
	if len(a) < 2 || a[0] != '-' {
		return false
	}
	return a[1] == '-' || a[1] < 0x80 && unicode.IsLetter(rune(a[1]))
}

// parseIndent reads the number of --indent, as strtol of jq reads it,
// and reports whether it is a number from -1 to 7.
func parseIndent(s string) (int, bool) {
	if s == "" || s[0] == ' ' || s[0] == '\t' || s[0] == '\n' || s[0] == '\v' || s[0] == '\f' || s[0] == '\r' {
		return 0, false
	}
	n, err := strconv.Atoi(strings.TrimPrefix(s, "+"))
	if err != nil || n < -1 || n > 7 {
		return 0, false
	}
	return n, true
}

// hasNamed reports whether o has a variable name.
func (o *options) hasNamed(name string) bool {
	for _, n := range o.named {
		if n.name == name {
			return true
		}
	}
	return false
}

// addNamed adds the variable name, unless o has it already.
func (o *options) addNamed(name string, v any) {
	if !o.hasNamed(name) {
		o.named = append(o.named, namedArg{name, v})
	}
}

// parseJSONText reads one JSON text s, as jv_parse of jq reads it: a
// value with nothing after it but white space.
func parseJSONText(s string) (any, error) {
	dec := json.NewDecoder(strings.NewReader(s))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return nil, err
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, fmt.Errorf("unexpected text after the value")
	}
	return v, nil
}

// spec returns the flags of jq, for the help.
func spec() applet.Spec {
	return applet.Spec{
		Usage:    "run the jq program FILTER on JSON texts, from each FILE or the standard input",
		Operands: "FILTER [FILE]...",
		Flags: ox.Flags().
			Bool("null-input", "run the filter once, on null, and read no input", ox.Short("n")).
			Bool("raw-input", "read each line as a string, and not as JSON", ox.Short("R")).
			Bool("slurp", "read every input into one array, and run the filter on it", ox.Short("s")).
			Bool("compact-output", "write each value on one line", ox.Short("c")).
			Bool("raw-output", "write a string without quotes and escapes", ox.Short("r")).
			Bool("raw-output0", "as -r, with a NUL after each value").
			Bool("join-output", "as -r, with no newline after each value", ox.Short("j")).
			Bool("ascii-output", "write each character outside ASCII as an escape", ox.Short("a")).
			Bool("sort-keys", "write the keys of each object in order", ox.Short("S")).
			Bool("color-output", "write in color", ox.Short("C")).
			Bool("monochrome-output", "write without color", ox.Short("M")).
			Bool("tab", "indent with a tab for each level").
			Var("indent", "indent with N spaces for each level, at most 7", ox.Spec("N")).
			Bool("unbuffered", "write each value at once").
			Bool("stream", "read each input as events of paths and leaves").
			Bool("stream-errors", "as --stream").
			Bool("seq", "write a record separator before each value, and read one between texts").
			Bool("from-file", "read the filter from the file FILTER", ox.Short("f")).
			Var("library-path", "find modules in DIR", ox.Short("L"), ox.Spec("DIR")).
			Var("arg", "set $NAME to the string VALUE", ox.Spec("NAME VALUE")).
			Var("argjson", "set $NAME to the JSON text TEXT", ox.Spec("NAME TEXT")).
			Var("slurpfile", "set $NAME to an array of the JSON texts in FILE", ox.Spec("NAME FILE")).
			Var("rawfile", "set $NAME to the text of FILE", ox.Spec("NAME FILE")).
			Bool("args", "take each operand after the filter as a string in $ARGS.positional").
			Bool("jsonargs", "take each operand after the filter as a JSON text in $ARGS.positional").
			Bool("exit-status", "exit with 1 when the last value is false or null, and 4 with no value", ox.Short("e")),
		HelpShort:    "h",
		VersionShort: "V",
	}
}

// help writes the help to the standard output.
func help(inv *applet.Invocation) {
	c := *inv
	c.Args = []string{inv.Args[0], "--help"}
	c.Parse(spec())
}
