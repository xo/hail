package less

import (
	"strconv"
	"strings"
)

// options holds the options of less.
type options struct {
	// quitAtEOF is 1 for -e and 2 for -E.
	quitAtEOF     int
	quitOneScreen bool
	// hilite is 0 to mark every match, 1 for -g and 2 for -G.
	hilite int
	// ignoreCase is 1 for -i and 2 for -I.
	ignoreCase    int
	noLineNumbers bool
	lineNumbers   bool
	numWidth      int
	// raw is 0, 'r' or 'R'.
	raw         byte
	squeeze     bool
	chop        bool
	noInit      bool
	noKeypad    bool
	tilde       bool
	clearScreen bool
	// quiet is 1 for -q and 2 for -Q.
	quiet int
	tabs  []int
	// window is the count of rows of f and b, from -z, or 0.
	window int
	// shift is the count of columns of a horizontal move, from -#, or 0
	// for half the screen.
	shift int
	// jumpTarget is the row of the target line, from 1.
	jumpTarget int
	// prompt is 0, 'm' or 'M'.
	prompt     byte
	quitOnIntr bool
	dumb       bool
	// commands holds the commands of +cmd and -p, in order.
	commands []string
	// files holds the operands.
	files []string
	// help and version say that --help or --version came.
	help, version bool
}

// defaults returns the options before the variable LESS and the arguments.
func defaults() *options {
	return &options{tilde: true, numWidth: 7, jumpTarget: 1, tabs: []int{8}}
}

// kind is the kind of the value of an option.
type kind int

const (
	// kindFlag takes no value.
	kindFlag kind = iota
	// kindNumber takes a number.
	kindNumber
	// kindString takes a string.
	kindString
)

// opt is one option of less: a letter, with the long names of its letter.
type opt struct {
	letter byte
	names  []string
	kind   kind
	// set sets the option, from its value v for an option with a value.
	// reset puts back the default, for -+.
	set   func(o *options, v string) error
	reset func(o *options)
	// help says what the option does, in the words of hail.
	help string
	// spec names the value in the help.
	spec string
}

// flag returns an option without a value that set sets.
func flag(letter byte, names []string, help string, set, reset func(o *options)) opt {
	return opt{letter: letter, names: names, help: help,
		set:   func(o *options, _ string) error { set(o); return nil },
		reset: reset}
}

// ignored returns an option without a value that less takes and does not
// act on.
func ignored(letter byte, names []string, help string) opt {
	nop := func(*options) {}
	return flag(letter, names, help, nop, nop)
}

// number returns an option that takes a number.
func number(letter byte, names []string, help string, set func(o *options, n int), reset func(o *options)) opt {
	return opt{letter: letter, names: names, kind: kindNumber, help: help, spec: "N", reset: reset,
		set: func(o *options, v string) error {
			n, err := strconv.Atoi(v)
			if err != nil {
				return err
			}
			set(o, n)
			return nil
		}}
}

// str returns an option that takes a string.
func str(letter byte, names []string, help, spec string, set func(o *options, v string) error) opt {
	return opt{letter: letter, names: names, kind: kindString, help: help, spec: spec, set: set,
		reset: func(*options) {}}
}

// table returns the options of less, in the order of the help of less.
func table() []opt {
	noReset := func(*options) {}
	return []opt{
		{letter: '?', names: []string{"help"}, help: "show this help and exit",
			set: func(o *options, _ string) error { o.help = true; return nil }, reset: noReset},
		ignored('a', []string{"search-skip-screen"}, "start a search after the screen"),
		ignored('A', []string{"SEARCH-SKIP-SCREEN"}, "start every search after the target line"),
		number('b', []string{"buffers"}, "use N kilobytes of buffers", func(*options, int) {}, noReset),
		ignored('B', []string{"auto-buffers"}, "do not keep every line of a pipe"),
		flag('c', []string{"clear-screen"}, "draw a new screen from the top", func(o *options) { o.clearScreen = true }, func(o *options) { o.clearScreen = false }),
		flag('d', []string{"dumb"}, "do not complain of a dumb terminal", func(o *options) { o.dumb = true }, func(o *options) { o.dumb = false }),
		str('D', []string{"color"}, "set the colors of the screen", "COLOR", func(*options, string) error { return nil }),
		flag('e', []string{"quit-at-eof"}, "end at the second end of the file", func(o *options) { o.quitAtEOF = 1 }, func(o *options) { o.quitAtEOF = 0 }),
		flag('E', []string{"QUIT-AT-EOF"}, "end at the first end of the file", func(o *options) { o.quitAtEOF = 2 }, func(o *options) { o.quitAtEOF = 0 }),
		ignored('f', []string{"force"}, "open files that are not regular files"),
		flag('F', []string{"quit-if-one-screen"}, "end when the file fits on the first screen", func(o *options) { o.quitOneScreen = true }, func(o *options) { o.quitOneScreen = false }),
		flag('g', []string{"hilite-search"}, "mark only the match of the last search", func(o *options) { o.hilite = 1 }, func(o *options) { o.hilite = 0 }),
		flag('G', []string{"HILITE-SEARCH"}, "mark no match of a search", func(o *options) { o.hilite = 2 }, func(o *options) { o.hilite = 0 }),
		number('h', []string{"max-back-scroll"}, "scroll back at most N lines", func(*options, int) {}, noReset),
		flag('i', []string{"ignore-case"}, "ignore case in a search with no capital letter", func(o *options) { o.ignoreCase = 1 }, func(o *options) { o.ignoreCase = 0 }),
		flag('I', []string{"IGNORE-CASE"}, "ignore case in every search", func(o *options) { o.ignoreCase = 2 }, func(o *options) { o.ignoreCase = 0 }),
		number('j', []string{"jump-target"}, "put the target line on row N", func(o *options, n int) { o.jumpTarget = n }, func(o *options) { o.jumpTarget = 1 }),
		ignored('J', []string{"status-column"}, "show a column of status"),
		str('k', []string{"lesskey-file"}, "read no lesskey file: hail does not read them", "FILE", func(*options, string) error { return nil }),
		flag('K', []string{"quit-on-intr"}, "end on Ctrl-C", func(o *options) { o.quitOnIntr = true }, func(o *options) { o.quitOnIntr = false }),
		ignored('L', []string{"no-lessopen"}, "run no input preprocessor: hail never runs one"),
		flag('m', []string{"long-prompt"}, "show the percent in the prompt", func(o *options) { o.prompt = 'm' }, func(o *options) { o.prompt = 0 }),
		flag('M', []string{"LONG-PROMPT"}, "show the lines and the percent in the prompt", func(o *options) { o.prompt = 'M' }, func(o *options) { o.prompt = 0 }),
		flag('n', []string{"line-numbers"}, "count no lines for the prompts", func(o *options) { o.noLineNumbers = true }, func(o *options) { o.noLineNumbers = false }),
		flag('N', []string{"LINE-NUMBERS"}, "show the number of each line", func(o *options) { o.lineNumbers = true }, func(o *options) { o.lineNumbers = false }),
		str('o', []string{"log-file"}, "write no log file: hail does not write one", "FILE", func(*options, string) error { return nil }),
		str('O', []string{"LOG-FILE"}, "write no log file: hail does not write one", "FILE", func(*options, string) error { return nil }),
		str('p', []string{"pattern"}, "start at the first match of PATTERN", "PATTERN", func(o *options, v string) error {
			o.commands = append(o.commands, "/"+v)
			return nil
		}),
		str('P', []string{"prompt"}, "take a prompt, which hail does not show", "PROMPT", func(*options, string) error { return nil }),
		flag('q', []string{"quiet", "silent"}, "ring no bell at either end of the file", func(o *options) { o.quiet = 1 }, func(o *options) { o.quiet = 0 }),
		flag('Q', []string{"QUIET", "SILENT"}, "never ring the bell", func(o *options) { o.quiet = 2 }, func(o *options) { o.quiet = 0 }),
		flag('r', []string{"raw-control-chars"}, "write control characters as they are", func(o *options) { o.raw = 'r' }, func(o *options) { o.raw = 0 }),
		flag('R', []string{"RAW-CONTROL-CHARS"}, "write the sequences of colors as they are", func(o *options) { o.raw = 'R' }, func(o *options) { o.raw = 0 }),
		flag('s', []string{"squeeze-blank-lines"}, "show blank lines in a row as one", func(o *options) { o.squeeze = true }, func(o *options) { o.squeeze = false }),
		flag('S', []string{"chop-long-lines"}, "cut long lines in place of wrapping them", func(o *options) { o.chop = true }, func(o *options) { o.chop = false }),
		str('t', []string{"tag"}, "find no tag: hail does not read tags files", "TAG", func(*options, string) error { return nil }),
		str('T', []string{"tag-file"}, "read no tags file", "FILE", func(*options, string) error { return nil }),
		ignored('u', []string{"underline-special"}, "show backspaces and carriage returns as they are"),
		ignored('U', []string{"UNDERLINE-SPECIAL"}, "show backspaces, tabs and carriage returns as control characters"),
		{letter: 'V', names: []string{"version"}, help: "show the version and exit",
			set: func(o *options, _ string) error { o.version = true; return nil }, reset: noReset},
		ignored('w', []string{"hilite-unread"}, "mark the first new line of a screen"),
		ignored('W', []string{"HILITE-UNREAD"}, "mark the first new line of each move"),
		str('x', []string{"tabs"}, "put the tab stops at N, or at each N,...", "N[,...]", func(o *options, v string) error {
			var tabs []int
			for _, f := range strings.Split(v, ",") {
				n, err := strconv.Atoi(f)
				if err != nil || n <= 0 {
					return nil
				}
				tabs = append(tabs, n)
			}
			o.tabs = tabs
			return nil
		}),
		flag('X', []string{"no-init"}, "do not clear the screen at the start and the end", func(o *options) { o.noInit = true }, func(o *options) { o.noInit = false }),
		number('y', []string{"max-forw-scroll"}, "scroll forward at most N lines", func(*options, int) {}, noReset),
		number('z', []string{"window"}, "move N rows with f and b", func(o *options, n int) { o.window = n }, func(o *options) { o.window = 0 }),
		str('"', []string{"quotes"}, "set the quotes of file names", "CHARS", func(*options, string) error { return nil }),
		flag('~', []string{"tilde"}, "show no tildes after the end of the file", func(o *options) { o.tilde = false }, func(o *options) { o.tilde = true }),
		number('#', []string{"shift"}, "move N columns with the right and left keys", func(o *options, n int) { o.shift = max(n, 0) }, func(o *options) { o.shift = 0 }),
		flag(0, []string{"no-keypad"}, "do not turn on the keypad", func(o *options) { o.noKeypad = true }, func(o *options) { o.noKeypad = false }),
		number(0, []string{"line-num-width"}, "show line numbers in N columns", func(o *options, n int) { o.numWidth = min(max(n, 1), 30) }, func(o *options) { o.numWidth = 7 }),
		ignored(0, []string{"mouse"}, "take the mouse, which hail ignores"),
		number(0, []string{"wheel-lines"}, "scroll N lines with the wheel, which hail ignores", func(*options, int) {}, noReset),
		ignored(0, []string{"use-color"}, "use colors, which hail ignores"),
		ignored(0, []string{"redraw-on-quit"}, "draw the last screen again at the end"),
		ignored(0, []string{"follow-name"}, "follow the name of the file with F"),
		ignored(0, []string{"incsearch"}, "search as each character of the pattern comes"),
		ignored(0, []string{"no-vbell"}, "do not flash the screen"),
	}
}

// numberName returns how the message of a bad number names the option o.
// A number in the next argument names the option with its long name, and
// a number in the same argument names it by its letter only.
func numberName(o *opt, sameArg bool) string {
	switch {
	case o.letter == 0:
		return "--" + o.names[0]
	case sameArg || o.letter == '#':
		return "-" + string(o.letter)
	}
	return "-" + string(o.letter) + " (--" + o.names[0] + ")"
}

// parser reads the options of less from the variable LESS and from the
// arguments.
type parser struct {
	o    *options
	opts []opt
	// warn writes a message to the standard error.
	warn func(format string, args ...any)
	// fatal holds the status of an error that ends less at once, or -1.
	fatal int
}

// find returns the option of the letter c, or nil.
func (ps *parser) find(c byte) *opt {
	for i := range ps.opts {
		if ps.opts[i].letter == c && c != 0 {
			return &ps.opts[i]
		}
	}
	return nil
}

// findLong returns the option of the long name name, which can be a
// prefix of the name. It writes the message of less and returns nil for a
// name that no option has or that more than one option starts with.
func (ps *parser) findLong(name string) (*opt, bool) {
	var exact, matches []*opt
	lower := strings.ToLower(name)
	for i := range ps.opts {
		o := &ps.opts[i]
		for _, n := range o.names {
			switch {
			case n == name:
				return o, true
			case strings.ToLower(n) == lower:
				exact = append(exact, o)
			case strings.HasPrefix(strings.ToLower(n), lower):
				matches = append(matches, o)
			}
		}
	}
	if len(exact) > 0 {
		matches = exact
	}
	switch {
	case len(matches) == 0:
		ps.warn("There is no --%s option (\"less --help\" for help)", name)
		return nil, false
	case len(matches) == 1:
		return matches[0], true
	}
	// A name that starts both the name of a letter and the name of its
	// capital, such as quit-at for -e and -E, takes the one of its case.
	a, b := matches[0], matches[1]
	if len(matches) == 2 && a.letter != 0 && b.letter != 0 && strings.EqualFold(string(a.letter), string(b.letter)) {
		upper := name[0] >= 'A' && name[0] <= 'Z'
		if (a.letter >= 'A' && a.letter <= 'Z') == upper {
			return a, true
		}
		return b, true
	}
	ps.warn("--%s is an ambiguous abbreviation (\"less --help\" for help)", name)
	return nil, false
}

// leadingNumber returns the number at the start of s, with its sign, and
// the rest of s.
func leadingNumber(s string) (string, string, bool) {
	i := 0
	if i < len(s) && (s[i] == '-' || s[i] == '+') {
		i++
	}
	j := i
	for j < len(s) && s[j] >= '0' && s[j] <= '9' {
		j++
	}
	if j == i {
		return "", s, false
	}
	return s[:j], s[j:], true
}

// parseArgs reads the arguments args, and returns false when less must end
// at once.
func (ps *parser) parseArgs(args []string) bool {
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "--":
			ps.o.files = append(ps.o.files, args[i+1:]...)
			return true
		case strings.HasPrefix(a, "--") && len(a) > 2:
			if !ps.long(a[2:], args, &i) {
				return false
			}
		case strings.HasPrefix(a, "+") && len(a) > 1:
			ps.o.commands = append(ps.o.commands, a[1:])
		case strings.HasPrefix(a, "-") && len(a) > 1:
			if !ps.letters(a[1:], args, &i) {
				return false
			}
		default:
			ps.o.files = append(ps.o.files, a)
		}
	}
	return true
}

// parseEnv reads the variable LESS, whose options can lack their -.
func (ps *parser) parseEnv(v string) bool {
	words := strings.Fields(v)
	for i := 0; i < len(words); i++ {
		w := words[i]
		switch {
		case w == "--":
		case strings.HasPrefix(w, "--"):
			if !ps.long(w[2:], words, &i) {
				return false
			}
		case strings.HasPrefix(w, "+"):
			ps.o.commands = append(ps.o.commands, w[1:])
		default:
			if !ps.letters(strings.TrimPrefix(w, "-"), words, &i) {
				return false
			}
		}
	}
	return true
}

// value returns the value of an option: the rest of the argument, or the
// next argument.
func value(rest string, args []string, i *int) (string, bool) {
	if rest != "" {
		return rest, true
	}
	if *i+1 < len(args) {
		*i++
		return args[*i], true
	}
	return "", false
}

// letters reads the letters s of one argument.
func (ps *parser) letters(s string, args []string, i *int) bool {
	for len(s) > 0 {
		c := s[0]
		s = s[1:]
		if c == '+' {
			// -+X puts back the default of X.
			if s == "" {
				return true
			}
			if o := ps.find(s[0]); o != nil {
				o.reset(ps.o)
				if o.kind != kindFlag {
					return true
				}
			} else {
				ps.warn("There is no -%c option (\"less --help\" for help)", s[0])
			}
			s = s[1:]
			continue
		}
		if c >= '0' && c <= '9' {
			// -N is -zN.
			s = string(c) + s
			c = 'z'
		}
		o := ps.find(c)
		if o == nil {
			ps.warn("There is no -%c option (\"less --help\" for help)", c)
			continue
		}
		switch o.kind {
		case kindFlag:
			_ = o.set(ps.o, "")
		case kindNumber:
			// A bad number in the same argument ends less, and one in the
			// next argument is skipped, as less does.
			sameArg := s != ""
			if !sameArg {
				s, _ = value("", args, i)
			}
			num, rest, ok := leadingNumber(s)
			if !ok {
				ps.warn("Number is required after %s", numberName(o, sameArg))
				if sameArg {
					ps.fatal = 0
					return false
				}
				return true
			}
			_ = o.set(ps.o, num)
			s = rest
			if !sameArg {
				s = ""
			}
		case kindString:
			v, ok := value(s, args, i)
			if !ok {
				ps.warn("Value is required after -%c (--%s)", c, o.names[0])
				ps.fatal = 1
				return false
			}
			_ = o.set(ps.o, v)
			s = ""
		}
	}
	return true
}

// long reads the long option name, with a value after = or in the next
// argument.
func (ps *parser) long(name string, args []string, i *int) bool {
	key, val, hasVal := strings.Cut(name, "=")
	o, ok := ps.findLong(key)
	if !ok {
		return true
	}
	switch o.kind {
	case kindFlag:
		if hasVal {
			ps.warn("The --%s option should not be followed by =", name)
			return true
		}
		_ = o.set(ps.o, "")
	case kindNumber:
		v := val
		if !hasVal {
			v, _ = value("", args, i)
		}
		num, _, ok := leadingNumber(v)
		if !ok && !hasVal {
			ps.warn("Number is required after %s", numberName(o, false))
			return true
		}
		if !ok {
			what := key + "=" + v
			if o.letter == '#' {
				what = "-#"
			}
			ps.warn("Number is required after %s", what)
			ps.fatal = 0
			return false
		}
		_ = o.set(ps.o, num)
	case kindString:
		v := val
		if !hasVal {
			var ok bool
			if v, ok = value("", args, i); !ok {
				ps.warn("Value is required after --%s", key)
				ps.fatal = 1
				return false
			}
		}
		_ = o.set(ps.o, v)
	}
	return true
}

// A triple is an option of two letters with three values, as less has
// them: off, on with the small letter, and on with the capital.
type triple struct {
	// get and set read and change the value: 0 for off, 1 for the small
	// letter and 2 for the capital.
	get func(o *options) int
	set func(o *options, v int)
	// texts holds the message of each value.
	texts [3]string
}

// triples returns the triple of the letter c, or false.
func triples(c byte) (triple, bool) {
	lower := c | 0x20
	switch lower {
	case 'n':
		return triple{
			get: func(o *options) int {
				switch {
				case o.lineNumbers:
					return 2
				case o.noLineNumbers:
					return 0
				}
				return 1
			},
			set:   func(o *options, v int) { o.noLineNumbers, o.lineNumbers = v == 0, v == 2 },
			texts: [3]string{"Don't use line numbers", "Use line numbers", "Constantly display line numbers"},
		}, true
	case 'i':
		return triple{
			get:   func(o *options) int { return o.ignoreCase },
			set:   func(o *options, v int) { o.ignoreCase = v },
			texts: [3]string{"Case is significant in searches", "Ignore case in searches", "Ignore case in searches and in patterns"},
		}, true
	case 'r':
		return triple{
			get: func(o *options) int {
				switch o.raw {
				case 'r':
					return 1
				case 'R':
					return 2
				}
				return 0
			},
			set:   func(o *options, v int) { o.raw = [3]byte{0, 'r', 'R'}[v] },
			texts: [3]string{"Display control characters as ^X", "Display control characters directly (not recommended)", "Display ANSI sequences directly, other control characters as ^X"},
		}, true
	case 'g':
		// hilite is 0 for all matches, the capital, and 2 for none.
		return triple{
			get:   func(o *options) int { return [3]int{2, 1, 0}[o.hilite] },
			set:   func(o *options, v int) { o.hilite = [3]int{2, 1, 0}[v] },
			texts: [3]string{"Don't highlight search matches", "Highlight matches for previous search only", "Highlight all matches for previous search pattern"},
		}, true
	case 'e':
		return triple{
			get:   func(o *options) int { return o.quitAtEOF },
			set:   func(o *options, v int) { o.quitAtEOF = v },
			texts: [3]string{"Don't quit at end-of-file", "Quit at end-of-file", "Quit immediately at end-of-file"},
		}, true
	case 'q':
		return triple{
			get:   func(o *options) int { return o.quiet },
			set:   func(o *options, v int) { o.quiet = v },
			texts: [3]string{"Ring the bell for errors AND at eof/bof", "Ring the bell for errors but not at eof/bof", "Never ring the bell"},
		}, true
	}
	return triple{}, false
}

// describe returns the message of the commands - and _ for the option of
// the letter c, or "" for an option that they do not change.
func describe(o *options, c byte) string {
	if t, ok := triples(c); ok {
		return t.texts[t.get(o)]
	}
	switch c {
	case 'S':
		if o.chop {
			return "Chop long lines"
		}
		return "Fold long lines"
	case 's':
		if o.squeeze {
			return "Squeeze multiple blank lines"
		}
		return "Display all blank lines"
	}
	return ""
}

// toggle changes the option of the letter c as the command - does. The
// small letter of a triple turns it on with the small letter, or off when
// it is on so. The capital does the same with the capital.
func toggle(o *options, c byte) {
	if t, ok := triples(c); ok {
		v, on := t.get(o), 2
		if c == c|0x20 {
			on = 1
		}
		if v == on {
			v = 0
		} else {
			v = on
		}
		t.set(o, v)
		return
	}
	switch c {
	case 'S':
		o.chop = !o.chop
	case 's':
		o.squeeze = !o.squeeze
	}
}
