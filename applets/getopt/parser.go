package getopt

import (
	"strings"
)

// The orders in which a parser takes options and operands.
const (
	// permute moves the operands to the end, as getopt_long of glibc does by
	// default.
	permute = iota
	// requireOrder stops at the first operand, for a leading '+' or for
	// POSIXLY_CORRECT.
	requireOrder
	// returnInOrder returns each operand as the code 1, for a leading '-'.
	returnInOrder
)

// The codes that next returns, besides the byte of a short option.
const (
	// codeEnd ends the options.
	codeEnd = -1
	// codeOperand is an operand in the order returnInOrder.
	codeOperand = 1
	// codeLong is added to the index of a long option.
	codeLong = 1 << 16
	// codeFallback asks next to read a word of a single '-' as short
	// options, after it matched no long option.
	codeFallback = -2
)

// longOpt is a long option: its name, and whether it takes no argument (0),
// a required one (1) or an optional one (2).
type longOpt struct {
	name   string
	hasArg int
}

// parser reads options as getopt_long and getopt_long_only of glibc read
// them, with the same messages. It permutes args as glibc permutes argv.
type parser struct {
	args       []string
	optstring  string
	longs      []longOpt
	longOnly   bool
	ordering   int
	printError bool
	// errorf writes a message of an error.
	errorf func(format string, a ...any)

	optind      int
	optarg      string
	nextchar    string
	firstNonopt int
	lastNonopt  int
}

// newParser returns a parser of args, in which args[0] is the name of the
// program, for the short options optstring and the long options longs. The
// first character of optstring picks the order as glibc does, and a ':'
// after it turns off the messages. posix is the value of POSIXLY_CORRECT
// being set. errorf is nil when the messages are off.
func newParser(args []string, optstring string, longs []longOpt, posix bool, errorf func(string, ...any)) *parser {
	p := &parser{args: args, longs: longs, optind: 1, firstNonopt: 1, lastNonopt: 1, errorf: errorf}
	switch {
	case strings.HasPrefix(optstring, "-"):
		p.ordering, optstring = returnInOrder, optstring[1:]
	case strings.HasPrefix(optstring, "+"):
		p.ordering, optstring = requireOrder, optstring[1:]
	case posix:
		p.ordering = requireOrder
	}
	p.optstring = optstring
	p.printError = errorf != nil && !strings.HasPrefix(optstring, ":")
	return p
}

// errorText writes a message, if the messages are on.
func (p *parser) errorText(format string, a ...any) {
	if p.printError {
		p.errorf(format, a...)
	}
}

// nonOption reports whether s is an operand: a word that does not start
// with '-', or a lone "-".
func nonOption(s string) bool {
	return len(s) < 2 || s[0] != '-'
}

// exchange swaps the operands that it skipped, args[firstNonopt:lastNonopt],
// with the options after them, args[lastNonopt:optind].
func (p *parser) exchange() {
	nonopts := append([]string(nil), p.args[p.firstNonopt:p.lastNonopt]...)
	opts := append([]string(nil), p.args[p.lastNonopt:p.optind]...)
	n := copy(p.args[p.firstNonopt:], opts)
	copy(p.args[p.firstNonopt+n:], nonopts)
	p.firstNonopt += p.optind - p.lastNonopt
	p.lastNonopt = p.optind
}

// next returns the next option: the byte of a short option, codeLong plus
// the index of a long option, '?' or ':' for an error, codeOperand for an
// operand in the order returnInOrder, or codeEnd. optarg holds the argument.
func (p *parser) next() int {
	p.optarg = ""
	n := len(p.args)
	if p.nextchar == "" {
		p.lastNonopt = min(p.lastNonopt, p.optind)
		p.firstNonopt = min(p.firstNonopt, p.optind)
		if p.ordering == permute {
			if p.firstNonopt != p.lastNonopt && p.lastNonopt != p.optind {
				p.exchange()
			} else if p.lastNonopt != p.optind {
				p.firstNonopt = p.optind
			}
			for p.optind < n && nonOption(p.args[p.optind]) {
				p.optind++
			}
			p.lastNonopt = p.optind
		}
		if p.optind != n && p.args[p.optind] == "--" {
			p.optind++
			if p.firstNonopt != p.lastNonopt && p.lastNonopt != p.optind {
				p.exchange()
			} else if p.firstNonopt == p.lastNonopt {
				p.firstNonopt = p.optind
			}
			p.lastNonopt, p.optind = n, n
		}
		if p.optind == n {
			if p.firstNonopt != p.lastNonopt {
				p.optind = p.firstNonopt
			}
			return codeEnd
		}
		word := p.args[p.optind]
		if nonOption(word) {
			if p.ordering == requireOrder {
				return codeEnd
			}
			p.optarg = word
			p.optind++
			return codeOperand
		}
		if word[1] == '-' {
			p.nextchar = word[2:]
			return p.long("--")
		}
		if p.longOnly && (len(word) > 2 || strings.IndexByte(p.optstring, word[1]) < 0) {
			p.nextchar = word[1:]
			if c := p.long("-"); c != codeFallback {
				return c
			}
		}
		p.nextchar = word[1:]
	}
	c := p.nextchar[0]
	p.nextchar = p.nextchar[1:]
	i := strings.IndexByte(p.optstring, c)
	if p.nextchar == "" {
		p.optind++
	}
	if i < 0 || c == ':' || c == ';' {
		p.errorText("invalid option -- '%c'", c)
		return '?'
	}
	spec := p.optstring[i+1:]
	switch {
	case strings.HasPrefix(spec, "::"):
		if p.nextchar != "" {
			p.optarg = p.nextchar
			p.optind++
		}
		p.nextchar = ""
	case strings.HasPrefix(spec, ":"):
		switch {
		case p.nextchar != "":
			p.optarg = p.nextchar
			p.optind++
		case p.optind == n:
			p.errorText("option requires an argument -- '%c'", c)
			p.nextchar = ""
			return p.missing()
		default:
			p.optarg = p.args[p.optind]
			p.optind++
		}
		p.nextchar = ""
	}
	return int(c)
}

// missing returns the code of a missing argument: ':' when optstring
// starts with ':', and '?' otherwise.
func (p *parser) missing() int {
	if strings.HasPrefix(p.optstring, ":") {
		return ':'
	}
	return '?'
}

// long reads the long option in nextchar, which follows prefix in its
// word.
func (p *parser) long(prefix string) int {
	name, value, hasValue := strings.Cut(p.nextchar, "=")
	found := -1
	for i, o := range p.longs {
		if o.name == name {
			found = i
			break
		}
	}
	if found < 0 {
		var matches []int
		for i, o := range p.longs {
			if strings.HasPrefix(o.name, name) {
				matches = append(matches, i)
			}
		}
		if len(matches) > 1 {
			if p.printError {
				var b strings.Builder
				for _, i := range matches {
					b.WriteString(" '" + prefix + p.longs[i].name + "'")
				}
				p.errorf("option '%s%s' is ambiguous; possibilities:%s", prefix, p.nextchar, b.String())
			}
			p.nextchar = ""
			p.optind++
			return '?'
		}
		if len(matches) == 1 {
			found = matches[0]
		}
	}
	if found < 0 {
		if !p.longOnly || p.args[p.optind][1] == '-' || strings.IndexByte(p.optstring, p.nextchar[0]) < 0 {
			p.errorText("unrecognized option '%s%s'", prefix, p.nextchar)
			p.nextchar = ""
			p.optind++
			return '?'
		}
		return codeFallback
	}
	o := p.longs[found]
	p.optind++
	p.nextchar = ""
	switch {
	case hasValue && o.hasArg == 0:
		p.errorText("option '%s%s' doesn't allow an argument", prefix, o.name)
		return '?'
	case hasValue:
		p.optarg = value
	case o.hasArg == 1:
		if p.optind >= len(p.args) {
			p.errorText("option '%s%s' requires an argument", prefix, o.name)
			return p.missing()
		}
		p.optarg = p.args[p.optind]
		p.optind++
	}
	return codeLong + found
}
