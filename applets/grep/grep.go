// Package grep is the applets grep, egrep and fgrep, which follow GNU grep
// 3.12 (D47, D51).
//
// grep matches basic (-G), extended (-E) and fixed (-F) patterns with the
// engine of W93. It has no Perl patterns: -P fails as a GNU grep built with
// --disable-perl-regexp fails. egrep and fgrep warn that they are
// obsolescent and run grep -E and grep -F, as the scripts of GNU grep do.
package grep

import (
	"context"
	"io"
	"strconv"
	"strings"

	"github.com/xo/ox"

	"github.com/xo/hail/applet"
)

// Grep is the applet grep.
var Grep = &applet.Command{Name: "grep", Run: run}

// Egrep is the applet egrep.
var Egrep = &applet.Command{Name: "egrep", Run: func(ctx context.Context, inv *applet.Invocation) applet.Result {
	return obsolete(ctx, inv, "-E")
}}

// Fgrep is the applet fgrep.
var Fgrep = &applet.Command{Name: "fgrep", Run: func(ctx context.Context, inv *applet.Invocation) applet.Result {
	return obsolete(ctx, inv, "-F")
}}

// The statuses of grep.
const (
	statusMatch   = 0
	statusNoMatch = 1
	statusTrouble = 2
)

// obsolete warns that egrep or fgrep is obsolescent, and runs grep with the
// flag flag, under the name grep.
func obsolete(ctx context.Context, inv *applet.Invocation, flag string) applet.Result {
	name := inv.ShortName()
	_, _ = io.WriteString(inv.Stderr, name+": warning: "+name+" is obsolescent; using grep "+flag+"\n")
	sub := *inv
	sub.Args = append([]string{"grep", flag}, inv.Args[1:]...)
	return run(ctx, &sub)
}

// The values of options.binaryFiles.
const (
	binaryBinary = iota
	binaryText
	binaryWithoutMatch
)

// The values of options.list.
const (
	listNone = iota
	listMatching
	listNonMatching
)

// rule is one --include or --exclude.
type rule struct {
	glob    string
	include bool
}

// options holds the flags of grep.
type options struct {
	matcher     byte
	patterns    []string
	hasPatterns bool
	icase       bool
	word, line  bool
	nullData    bool
	noMessages  bool
	invert      bool
	maxCount    int64
	byteOffset  bool
	lineNumber  bool
	// filename is 1 for -H, -1 for -h, and 0 when neither was given.
	filename    int
	label       string
	only, quiet bool
	binaryFiles int
	// directories is "read", "skip" or "recurse".
	directories string
	// devices is "read", "skip", or "" when not given.
	devices     string
	deref       bool
	rules       []rule
	excludeDirs []string
	list        int
	count       bool
	initialTab  bool
	null        bool
	lineBuf     bool
	// before and after are -1 when not given. context is the value of -C
	// and -NUM, which sets those not given.
	before, after, context int
	// grouped is true when any of them is given, even as 0. Then groups
	// of lines that do not touch get a separator.
	grouped    bool
	groupSep   string
	noGroupSep bool
	color      string
}

// valueShorts are the short flags that take a value.
const valueShorts = "efmABCdDX"

// valueLongs are the long flags that take a value that is not optional.
var valueLongs = []string{"regexp", "file", "max-count", "after-context", "before-context", "context",
	"directories", "devices", "label", "include", "exclude", "exclude-from", "exclude-dir",
	"group-separator", "binary-files"}

// allLongs are the names of every long flag, to resolve abbreviations.
var allLongs = append([]string{"extended-regexp", "fixed-strings", "basic-regexp", "perl-regexp",
	"ignore-case", "no-ignore-case", "word-regexp", "line-regexp", "null-data", "no-messages",
	"invert-match", "version", "help", "byte-offset", "line-number", "line-buffered", "with-filename",
	"no-filename", "only-matching", "quiet", "silent", "text", "recursive", "dereference-recursive",
	"files-without-match", "files-with-matches", "count", "initial-tab", "null", "no-group-separator",
	"color", "colour", "binary"}, valueLongs...)

// digitContext turns each run of digits in a cluster of short flags into
// --context=NUM, as GNU grep reads -NUM: "-1n2" is -C1 -n -C2, and the
// digits of two words do not join.
func digitContext(args []string) []string {
	out := make([]string, 0, len(args))
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "--":
			return append(out, args[i:]...)
		case strings.HasPrefix(a, "--"):
			out = append(out, a)
			if !strings.Contains(a, "=") && takesValue(a[2:]) && i+1 < len(args) {
				i++
				out = append(out, args[i])
			}
			continue
		case len(a) < 2 || a[0] != '-':
			out = append(out, a)
			continue
		}
		var cluster strings.Builder
		flush := func() {
			if cluster.Len() > 0 {
				out = append(out, "-"+cluster.String())
				cluster.Reset()
			}
		}
		skip := false
		for j := 1; j < len(a); j++ {
			c := a[j]
			if c >= '0' && c <= '9' {
				flush()
				k := j
				for k < len(a) && a[k] >= '0' && a[k] <= '9' {
					k++
				}
				out = append(out, "--context="+a[j:k])
				j = k - 1
				continue
			}
			cluster.WriteByte(c)
			if strings.IndexByte(valueShorts, c) >= 0 {
				if j+1 < len(a) {
					cluster.WriteString(a[j+1:])
				} else {
					skip = true
				}
				break
			}
		}
		flush()
		if skip && i+1 < len(args) {
			i++
			out = append(out, args[i])
		}
	}
	return out
}

// takesValue reports whether the long flag name, or the flag that it
// abbreviates, takes a value that is not optional.
func takesValue(name string) bool {
	var found []string
	for _, l := range allLongs {
		if l == name {
			found = []string{l}
			break
		}
		if strings.HasPrefix(l, name) {
			found = append(found, l)
		}
	}
	if len(found) != 1 {
		return false
	}
	for _, l := range valueLongs {
		if l == found[0] {
			return true
		}
	}
	return false
}

// parseFlags reads the flags of grep. ok is false when grep must return res
// at once.
func parseFlags(inv *applet.Invocation, o *options) (operands []string, res applet.Result, ok bool) {
	stop := func(format string, args ...any) error {
		inv.Errorf(format, args...)
		return &applet.Stop{Status: statusTrouble}
	}
	setMatcher := func(m byte) func(*ox.Context) error {
		return func(*ox.Context) error {
			if o.matcher != 0 && o.matcher != m {
				return stop("conflicting matchers specified")
			}
			o.matcher = m
			return nil
		}
	}
	contextNum := func(dst *int) func(*ox.Context, string) error {
		return func(_ *ox.Context, s string) error {
			n, ok := number(s)
			if !ok || n > 1<<31-1 {
				return stop("%s: invalid context length argument", s)
			}
			*dst = int(n)
			return nil
		}
	}
	addPatterns := func(_ *ox.Context, s string) error {
		o.patterns = append(o.patterns, strings.Split(s, "\n")...)
		o.hasPatterns = true
		return nil
	}
	readPatterns := func(_ *ox.Context, s string) error {
		data, err := readAll(inv, s)
		if err != nil {
			inv.Errorf("%s: %s", s, applet.ErrorText(err))
			return &applet.Stop{Status: statusTrouble}
		}
		if data != "" {
			o.patterns = append(o.patterns, strings.Split(strings.TrimSuffix(data, "\n"), "\n")...)
		}
		o.hasPatterns = true
		return nil
	}
	excludeFrom := func(_ *ox.Context, s string) error {
		data, err := readAll(inv, s)
		if err != nil {
			inv.Errorf("%s: %s", s, applet.ErrorText(err))
			return &applet.Stop{Status: statusTrouble}
		}
		for _, g := range strings.Split(data, "\n") {
			if g = strings.TrimRight(g, " \t\r\v\f"); g != "" {
				o.rules = append(o.rules, rule{glob: g})
			}
		}
		return nil
	}
	choice := func(dst *string, name string, values ...string) func(*ox.Context, string) error {
		return func(_ *ox.Context, s string) error {
			for _, v := range values {
				if v == s {
					*dst = v
					return nil
				}
			}
			var b strings.Builder
			for _, v := range values {
				b.WriteString("\n  - " + inv.Quote(v))
			}
			inv.Errorf("invalid argument %s for %s\nValid arguments are:%s", inv.Quote(s), inv.Quote("--"+name), b.String())
			return &applet.Stop{Status: statusNoMatch, Usage: true}
		}
	}
	sub := *inv
	sub.Args = append(inv.Args[:1:1], digitContext(inv.Args[1:])...)
	operands, res, ok = sub.Parse(applet.Spec{
		Usage:    "print the lines of files that match patterns",
		Operands: "PATTERNS [FILE]...",
		Status:   statusTrouble,
		Synopsis: "Usage: grep [OPTION]... PATTERNS [FILE]...",
		Flags: ox.Flags().
			Hook("extended-regexp", "read PATTERNS as extended regular expressions", setMatcher('E'), ox.Short("E")).
			Hook("fixed-strings", "read PATTERNS as strings", setMatcher('F'), ox.Short("F")).
			Hook("basic-regexp", "read PATTERNS as basic regular expressions", setMatcher('G'), ox.Short("G")).
			Hook("perl-regexp", "read PATTERNS as Perl regular expressions (not built)", setMatcher('P'), ox.Short("P")).
			Var("X", "use the matcher MATCHER", ox.HookT, ox.Default(func(c *ox.Context, s string) error {
				m, ok := map[string]byte{"grep": 'G', "egrep": 'E', "fgrep": 'F', "perl": 'P'}[s]
				if !ok {
					return stop("invalid matcher %s", s)
				}
				return setMatcher(m)(c)
			}), ox.Short("X"), ox.ShortOnly(), ox.Spec("MATCHER")).
			Var("regexp", "use PATTERNS to match", ox.HookT, ox.Default(addPatterns), ox.Short("e"), ox.Spec("PATTERNS")).
			Var("file", "read the patterns from FILE", ox.HookT, ox.Default(readPatterns), ox.Short("f"), ox.Spec("FILE")).
			Hook("ignore-case", "match a letter in either case", func(*ox.Context) error { o.icase = true; return nil }, ox.Short("i")).
			Hook("y", "same as -i", func(*ox.Context) error { o.icase = true; return nil }, ox.Short("y"), ox.ShortOnly()).
			Hook("no-ignore-case", "match letters in their case, the default", func(*ox.Context) error { o.icase = false; return nil }).
			Bool("word-regexp", "match only whole words", ox.Short("w"), ox.Bind(&o.word)).
			Bool("line-regexp", "match only whole lines", ox.Short("x"), ox.Bind(&o.line)).
			Bool("null-data", "read and write lines that end with NUL, not a newline", ox.Short("z"), ox.Bind(&o.nullData)).
			Bool("no-messages", "write no message about files that cannot be read", ox.Short("s"), ox.Bind(&o.noMessages)).
			Bool("invert-match", "select the lines that do not match", ox.Short("v"), ox.Bind(&o.invert)).
			Var("max-count", "stop after NUM selected lines", ox.HookT, ox.Default(func(_ *ox.Context, s string) error {
				n, ok := signedNumber(s)
				if !ok {
					return stop("invalid max count")
				}
				o.maxCount = n
				return nil
			}), ox.Short("m"), ox.Spec("NUM")).
			Bool("byte-offset", "write the byte offset of each line", ox.Short("b"), ox.Bind(&o.byteOffset)).
			Bool("line-number", "write the number of each line", ox.Short("n"), ox.Bind(&o.lineNumber)).
			Bool("line-buffered", "flush the output after each line", ox.Bind(&o.lineBuf)).
			Hook("with-filename", "write the name of the file with each line", func(*ox.Context) error { o.filename = 1; return nil }, ox.Short("H")).
			Hook("no-filename", "write no name of a file", func(*ox.Context) error { o.filename = -1; return nil }, ox.Short("h")).
			String("label", "name the standard input LABEL", ox.Spec("LABEL"), ox.Bind(&o.label)).
			Bool("only-matching", "write only the parts of lines that match", ox.Short("o"), ox.Bind(&o.only)).
			Bool("quiet", "write nothing, and stop at the first match", ox.Short("q"), ox.Bind(&o.quiet)).
			Bool("silent", "same as --quiet", ox.Bind(&o.quiet)).
			Var("binary-files", "read a binary file as TYPE: binary, text or without-match", ox.HookT, ox.Default(func(_ *ox.Context, s string) error {
				switch s {
				case "binary":
					o.binaryFiles = binaryBinary
				case "text":
					o.binaryFiles = binaryText
				case "without-match":
					o.binaryFiles = binaryWithoutMatch
				default:
					return stop("unknown binary-files type")
				}
				return nil
			}), ox.Spec("TYPE")).
			Hook("text", "same as --binary-files=text", func(*ox.Context) error { o.binaryFiles = binaryText; return nil }, ox.Short("a")).
			Hook("I", "same as --binary-files=without-match", func(*ox.Context) error { o.binaryFiles = binaryWithoutMatch; return nil }, ox.Short("I"), ox.ShortOnly()).
			Var("directories", "read, skip or recurse into a directory", ox.HookT, ox.Default(choice(&o.directories, "directories", "read", "recurse", "skip")), ox.Short("d"), ox.Spec("ACTION")).
			Var("devices", "read or skip a device, a FIFO or a socket", ox.HookT, ox.Default(func(_ *ox.Context, s string) error {
				if s != "read" && s != "skip" {
					return stop("unknown devices method")
				}
				o.devices = s
				return nil
			}), ox.Short("D"), ox.Spec("ACTION")).
			Hook("recursive", "search the files under each directory", func(*ox.Context) error { o.directories, o.deref = "recurse", false; return nil }, ox.Short("r")).
			Hook("dereference-recursive", "same as -r, and follow every symbolic link", func(*ox.Context) error { o.directories, o.deref = "recurse", true; return nil }, ox.Short("R")).
			Var("include", "search only the files whose names match GLOB", ox.HookT, ox.Default(func(_ *ox.Context, s string) error {
				o.rules = append(o.rules, rule{glob: s, include: true})
				return nil
			}), ox.Spec("GLOB")).
			Var("exclude", "skip the files whose names match GLOB", ox.HookT, ox.Default(func(_ *ox.Context, s string) error {
				o.rules = append(o.rules, rule{glob: s})
				return nil
			}), ox.Spec("GLOB")).
			Var("exclude-from", "skip the files whose names match a glob in FILE", ox.HookT, ox.Default(excludeFrom), ox.Spec("FILE")).
			Array("exclude-dir", "skip the directories whose names match GLOB", ox.Spec("GLOB"), ox.Bind(&o.excludeDirs)).
			Hook("files-without-match", "write only the names of files with no selected line", func(*ox.Context) error { o.list = listNonMatching; return nil }, ox.Short("L")).
			Hook("files-with-matches", "write only the names of files with a selected line", func(*ox.Context) error { o.list = listMatching; return nil }, ox.Short("l")).
			Bool("count", "write only the number of selected lines of each file", ox.Short("c"), ox.Bind(&o.count)).
			Bool("initial-tab", "line up the lines with a tab after the prefix", ox.Short("T"), ox.Bind(&o.initialTab)).
			Bool("null", "write NUL after the name of each file", ox.Short("Z"), ox.Bind(&o.null)).
			Var("before-context", "write NUM lines before each selected line", ox.HookT, ox.Default(contextNum(&o.before)), ox.Short("B"), ox.Spec("NUM")).
			Var("after-context", "write NUM lines after each selected line", ox.HookT, ox.Default(contextNum(&o.after)), ox.Short("A"), ox.Spec("NUM")).
			Var("context", "write NUM lines around each selected line, also as -NUM", ox.HookT, ox.Default(contextNum(&o.context)), ox.Short("C"), ox.Spec("NUM")).
			Var("group-separator", "write SEP between groups of context", ox.HookT, ox.Default(func(_ *ox.Context, s string) error {
				o.groupSep, o.noGroupSep = s, false
				return nil
			}), ox.Spec("SEP")).
			Hook("no-group-separator", "write no separator between groups of context", func(*ox.Context) error { o.noGroupSep = true; return nil }).
			Hook("color", "color the output: never, always or auto", colorHook(o), ox.OptionalValue("WHEN")).
			Hook("colour", "same as --color", colorHook(o), ox.OptionalValue("WHEN")).
			Bool("binary", "no effect, for MS-DOS and Windows", ox.Short("U")),
	})
	return operands, res, ok
}

// colorHook returns the hook of --color.
func colorHook(o *options) func(*ox.Context, string) error {
	return func(_ *ox.Context, s string) error {
		switch s {
		case "", "auto", "tty", "if-tty":
			o.color = "auto"
		case "always", "yes", "force":
			o.color = "always"
		case "never", "no", "none":
			o.color = "never"
		default:
			return &applet.Stop{Status: statusTrouble, Usage: true}
		}
		return nil
	}
}

// number reads a count of decimal digits.
func number(s string) (int64, bool) {
	if s == "" || strings.Trim(s, "0123456789") != "" {
		return 0, false
	}
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil {
		return 1<<63 - 1, true
	}
	return n, true
}

// signedNumber reads a count with an optional sign. A negative count has
// no limit.
func signedNumber(s string) (int64, bool) {
	t := strings.TrimSpace(s)
	neg := strings.HasPrefix(t, "-")
	t = strings.TrimPrefix(strings.TrimPrefix(t, "-"), "+")
	n, ok := number(t)
	if !ok {
		return 0, false
	}
	if neg {
		return -1, true
	}
	return n, true
}

// readAll reads the file name, or the standard input for "-".
func readAll(inv *applet.Invocation, name string) (string, error) {
	if name == "-" {
		b, err := io.ReadAll(inv.Stdin)
		return string(b), err
	}
	f, err := inv.Open(name)
	if err != nil {
		return "", err
	}
	defer f.Close()
	b, err := io.ReadAll(f)
	return string(b), err
}
