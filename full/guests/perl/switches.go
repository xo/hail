//go:build !tinygo && !js && !wasip1 && !386 && !arm && !mips && !mipsle

package perl

import (
	"fmt"
	"strconv"
	"strings"

	goperl "github.com/goccy/go-perl"
)

// action is what a command line of perl asks for besides a program.
type action int

// The values of action.
const (
	// actionRun runs the program.
	actionRun action = iota
	// actionHelp prints the usage, for -h.
	actionHelp
	// actionVersion prints the version, for -v.
	actionVersion
)

// command is one parsed command line of perl.
type command struct {
	prog   goperl.Program
	action action
	// search looks for the program file on PATH, for -S.
	search bool
	// defines takes the switches after the program into variables, for -s.
	defines bool

	// rs is the input record separator that -l copies: "\n" when rsSet is
	// false, and none when slurp is true.
	rs    string
	rsSet bool
	slurp bool
}

// switchError is a command line that perl refuses. perl prints its text with
// a period.
type switchError struct {
	msg string
}

func (e *switchError) Error() string {
	return e.msg
}

// errSwitch returns the error of a command line that perl refuses.
func errSwitch(format string, args ...any) error {
	return &switchError{msg: fmt.Sprintf(format, args...)}
}

// parseSwitches reads the command line args of perl, without the name of
// the program, as perlrun describes it. Switches of one letter can share a
// word. A switch with a value, such as -e, -I or -M, takes the rest of the
// word, or the next word where perl takes it. -i, -F, -l and -0 take the
// rest of the word only. getenv reads the environment, for PERL5OPT.
func parseSwitches(args []string, getenv func(string) string) (*command, error) {
	c := &command{}
	c.prog.CommandLine = append([]string(nil), args...)
	i := 0
words:
	for ; i < len(args); i++ {
		a := args[i]
		if len(a) < 2 || a[0] != '-' {
			break
		}
		s := a[1:]
		for s != "" {
			ch := s[0]
			switch ch {
			case 'e', 'E':
				code := s[1:]
				if code == "" {
					if i+1 >= len(args) {
						return nil, errSwitch("No code specified for -%c", ch)
					}
					i++
					code = args[i]
				}
				if ch == 'E' {
					c.prog.Features = true
				}
				c.prog.Code = append(c.prog.Code, code)
				s = ""
			case 'I':
				dir := s[1:]
				if dir == "" && i+1 < len(args) {
					i++
					dir = args[i]
				}
				if dir == "" {
					return nil, errSwitch("No directory specified for -I")
				}
				c.prog.Inc = append(c.prog.Inc, dir)
				s = ""
			case 'M', 'm':
				mod := s[1:]
				if mod == "" {
					if i+1 >= len(args) {
						return nil, errSwitch("Missing argument to -%c", ch)
					}
					i++
					mod = args[i]
				}
				if err := c.use(ch, mod); err != nil {
					return nil, err
				}
				s = ""
			case 'x':
				c.prog.Extract = true
				c.prog.ExtractDir = s[1:]
				s = ""
			case 'S':
				c.search = true
				s = s[1:]
			case 't':
				if c.prog.Taint == goperl.TaintOff {
					c.prog.Taint = goperl.TaintWarn
				}
				s = s[1:]
			case 'T':
				c.prog.Taint = goperl.TaintOn
				s = s[1:]
			case '-':
				switch s[1:] {
				case "":
					i++
					break words
				case "help":
					c.action = actionHelp
					return c, nil
				case "version":
					c.action = actionVersion
					return c, nil
				}
				return nil, unrecognized(s)
			default:
				rest, err := c.one(s)
				if err != nil {
					return nil, err
				}
				if c.action != actionRun {
					return c, nil
				}
				s = rest
			}
		}
	}
	if err := c.perl5opt(getenv("PERL5OPT")); err != nil {
		return nil, err
	}
	rest := args[i:]
	switch {
	case c.prog.Code != nil:
	case len(rest) == 0:
		c.prog.Stdin = true
	case rest[0] == "-":
		c.prog.Stdin = true
		rest = rest[1:]
	default:
		c.prog.File, rest = rest[0], rest[1:]
	}
	if c.defines {
		rest = c.takeDefines(rest)
	}
	c.prog.Args = append([]string{}, rest...)
	return c, nil
}

// unrecognized returns the error of an unknown switch s, without its dash.
func unrecognized(s string) error {
	return errSwitch("Unrecognized switch: -%s  (-h will show valid options)", s)
}

// one applies the switch at the start of s, one that can share a word with
// another, and returns the rest of the word.
func (c *command) one(s string) (string, error) {
	switch ch := s[0]; ch {
	case 'n':
		c.loop(goperl.LoopRead)
	case 'p':
		c.loop(goperl.LoopPrint)
	case 'a':
		c.prog.AutoSplit = true
		c.loop(goperl.LoopRead)
	case 'F':
		// -F takes the rest of the word as its pattern, and implies -a
		// and -n.
		pattern := s[1:]
		c.prog.SplitPattern = &pattern
		c.prog.AutoSplit = true
		c.loop(goperl.LoopRead)
		return "", nil
	case 'i':
		// -i takes the rest of the word as the suffix of the backup.
		suffix := s[1:]
		c.prog.InPlace = &suffix
		return "", nil
	case 'l':
		return c.lineEnd(s[1:]), nil
	case '0':
		return c.separator(s[1:])
	case 'g':
		c.slurp = true
		c.prog.Slurp = true
		c.prog.RecordSeparator = nil
	case 'c':
		c.prog.SyntaxOnly = true
	case 's':
		c.defines = true
	case 'w':
		if c.prog.Warnings == goperl.WarningsDefault {
			c.prog.Warnings = goperl.WarningsOn
		}
	case 'W':
		c.prog.Warnings = goperl.WarningsAll
	case 'X':
		c.prog.Warnings = goperl.WarningsNone
	case 'U':
		c.prog.Unsafe = true
	case 'f':
		// No sitecustomize.pl runs anyway.
	case 'C':
		return c.unicode(s[1:])
	case 'h', '?':
		c.action = actionHelp
		return "", nil
	case 'v':
		c.action = actionVersion
		return "", nil
	default:
		return "", unrecognized(s[:1])
	}
	return s[1:], nil
}

// loop turns on the loop of input. -p wins over -n.
func (c *command) loop(mode goperl.LoopMode) {
	if mode > c.prog.Loop {
		c.prog.Loop = mode
	}
}

// lineEnd is -l. s follows the l. An octal number sets $\, and without one
// $\ is the input record separator as it stands.
func (c *command) lineEnd(s string) string {
	n := 0
	limit := 3
	if s != "" && s[0] == '0' {
		limit = 4
	}
	for n < len(s) && n < limit && '0' <= s[n] && s[n] <= '7' {
		n++
	}
	var end string
	switch {
	case n > 0:
		v, _ := strconv.ParseUint(s[:n], 8, 32)
		end = string([]byte{byte(v)})
	case c.slurp:
		end = ""
	case c.rsSet && c.rs == "":
		end = "\n\n"
	case c.rsSet:
		end = c.rs
	default:
		end = "\n"
	}
	c.prog.LineEnd = &end
	return s[n:]
}

// separator is -0. s follows the 0. An octal number of up to three digits,
// or x and a hexadecimal number, gives the character of $/. 00 reads
// paragraphs, and a value over 0377 reads the whole input.
func (c *command) separator(s string) (string, error) {
	if len(s) > 1 && (s[0] == 'x' || s[0] == 'X') {
		n := 1
		for n < len(s) && strings.IndexByte("0123456789abcdefABCDEF", s[n]) >= 0 {
			n++
		}
		v, err := strconv.ParseUint(s[1:n], 16, 32)
		if err != nil || v > 0x10ffff || (v >= 0xd800 && v <= 0xdfff) {
			return "", errSwitch("-0x%s is not a character", s[1:n])
		}
		c.setSeparator(string(rune(v)))
		return s[n:], nil
	}
	n := 0
	for n < len(s) && n < 3 && '0' <= s[n] && s[n] <= '7' {
		n++
	}
	v := uint64(0)
	if n > 0 {
		v, _ = strconv.ParseUint(s[:n], 8, 32)
	}
	switch {
	case v > 0o377:
		c.slurp = true
		c.prog.Slurp = true
		c.prog.RecordSeparator = nil
	case v == 0 && n > 0:
		c.setSeparator("")
	default:
		c.setSeparator(string([]byte{byte(v)}))
	}
	return s[n:], nil
}

// setSeparator sets $/ to rs.
func (c *command) setSeparator(rs string) {
	c.rs, c.rsSet, c.slurp = rs, true, false
	c.prog.Slurp = false
	c.prog.RecordSeparator = &rs
}

// unicodeLetters maps the letters of -C to the bits of ${^UNICODE}.
var unicodeLetters = map[byte]uint32{
	'I': goperl.UnicodeStdin,
	'O': goperl.UnicodeStdout,
	'E': goperl.UnicodeStderr,
	'S': goperl.UnicodeStdin | goperl.UnicodeStdout | goperl.UnicodeStderr,
	'i': goperl.UnicodeIn,
	'o': goperl.UnicodeOut,
	'D': goperl.UnicodeIn | goperl.UnicodeOut,
	'A': goperl.UnicodeArgv,
	'L': goperl.UnicodeLocale,
	'a': goperl.UnicodeUTF8CacheAssert,
}

// unicode is -C. s follows the C: a number, letters, or nothing for SDL.
func (c *command) unicode(s string) (string, error) {
	var flags uint32
	n := 0
	switch {
	case s == "":
		flags = unicodeLetters['S'] | unicodeLetters['D'] | unicodeLetters['L']
	case '0' <= s[0] && s[0] <= '9':
		for n < len(s) && '0' <= s[n] && s[n] <= '9' {
			n++
		}
		v, err := strconv.ParseUint(s[:n], 10, 32)
		if err != nil || v > 0x1ff {
			return "", errSwitch("Invalid number '%s' for -C option", s)
		}
		flags = uint32(v)
	default:
		for ; n < len(s); n++ {
			bit, ok := unicodeLetters[s[n]]
			if !ok {
				return "", errSwitch("Unknown Unicode option letter '%c'", s[n])
			}
			flags |= bit
		}
	}
	c.prog.Unicode = &flags
	return s[n:], nil
}

// use is -M and -m with the text s: a statement use, or no for a name that
// starts with a dash, compiled before the program. -MName=a,b imports a and
// b, and -mName imports nothing.
func (c *command) use(sw byte, s string) error {
	verb := "use "
	if strings.HasPrefix(s, "-") {
		verb, s = "no ", s[1:]
	}
	n := 0
	for n < len(s) && (s[n] == '_' || s[n] == ':' || '0' <= s[n] && s[n] <= '9' ||
		'a' <= s[n] && s[n] <= 'z' || 'A' <= s[n] && s[n] <= 'Z') {
		n++
	}
	if n == 0 {
		return errSwitch("Module name required with -%c option", sw)
	}
	name := s[:n]
	if strings.Contains(strings.ReplaceAll(name, "::", ""), ":") {
		return errSwitch("Invalid module name %s with -%c option: contains single ':'", name, sw)
	}
	var stmt string
	switch {
	case n < len(s) && s[n] == '=':
		// NUL delimits the list, so that the list can hold any other
		// character.
		stmt = verb + name + " split(/,/,q\x00" + s[n+1:] + "\x00)"
	case sw == 'm' && n < len(s):
		return errSwitch("Can't use '%c' after -mname", s[n])
	case sw == 'm':
		stmt = verb + name + " ()"
	default:
		stmt = verb + s
	}
	c.prog.Preamble = append(c.prog.Preamble, stmt)
	return nil
}

// perl5opt applies the switches of PERL5OPT, which perl reads after its
// command line. perl takes only -C, -D, -I, -M, -U, -d, -m, -t, -w and -W
// there, and ignores the variable under -T.
func (c *command) perl5opt(opt string) error {
	if c.prog.Taint == goperl.TaintOn {
		return nil
	}
	for _, word := range strings.Fields(opt) {
		word = strings.TrimPrefix(word, "-")
		if word == "" {
			continue
		}
		switch word[0] {
		case 'I':
			if word[1:] == "" {
				return errSwitch("No directory specified for -I")
			}
			c.prog.Inc = append(c.prog.Inc, word[1:])
		case 'M', 'm':
			if word[1:] == "" {
				return errSwitch("Missing argument to -%c", word[0])
			}
			if err := c.use(word[0], word[1:]); err != nil {
				return err
			}
		case 't':
			if c.prog.Taint == goperl.TaintOff {
				c.prog.Taint = goperl.TaintWarn
			}
		case 'T':
			c.prog.Taint = goperl.TaintOn
		case 'C', 'U', 'w', 'W':
			for s := word; s != ""; {
				rest, err := c.one(s)
				if err != nil {
					return err
				}
				s = rest
			}
		default:
			return errSwitch("Illegal switch in PERL5OPT: -%c", word[0])
		}
	}
	return nil
}

// takeDefines takes the switches -name and -name=value that lead args, for
// -s, and returns the rest. -- ends them.
func (c *command) takeDefines(args []string) []string {
	for len(args) > 0 && len(args[0]) > 1 && args[0][0] == '-' {
		a := args[0]
		args = args[1:]
		if a == "--" {
			break
		}
		if name, value, ok := strings.Cut(a[1:], "="); ok {
			c.prog.Defines = append(c.prog.Defines, goperl.Define{Name: name, Value: &value})
		} else {
			c.prog.Defines = append(c.prog.Defines, goperl.Define{Name: a[1:]})
		}
	}
	return args
}
