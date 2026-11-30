package interp

// This file follows src/regex.rs of brush-core: the regular expressions of
// =~ in [[ ]].
//
// bash compiles the right side of =~ with regcomp of the C library, as an
// extended regular expression (ERE) of POSIX. hail turns the expression
// into the syntax of the package regexp of Go and matches leftmost longest,
// as POSIX does (docs/DESIGN.md). The translation reports the faults that
// the GNU C library reports, with its messages. The package regexp has no back
// references, so an expression with \1 to \9 fails with a message of hail.

import (
	"regexp"
	"strings"
	"unicode/utf8"
)

// regexError is the error of an expression that does not compile. msg is
// the text that the C library gives, such as "Unmatched ( or \(".
type regexError struct {
	msg string
}

// Error returns the message.
func (e *regexError) Error() string {
	return e.msg
}

// errBackReference is the error of an expression with a back reference.
var errBackReference = &regexError{msg: "back references are not supported by hail"}

// posixClasses are the names of the character classes of POSIX.
var posixClasses = map[string]bool{
	"alnum": true, "alpha": true, "blank": true, "cntrl": true, "digit": true,
	"graph": true, "lower": true, "print": true, "punct": true, "space": true,
	"upper": true, "xdigit": true,
}

// utf8Classes holds, for each class of POSIX, the classes of Unicode that
// it adds in a UTF-8 locale, as inRuneClass of the package pattern decides
// for the characters that are not ASCII. A digit and a hex digit are ASCII
// only, as in glibc.
var utf8Classes = map[string]string{
	"alnum": `\p{L}\p{Nl}\p{Nd}`,
	"alpha": `\p{L}\p{Nl}`,
	"blank": `\x{1680}\x{2000}-\x{2006}\x{2008}-\x{200a}\x{205f}\x{3000}`,
	"cntrl": `\p{Cc}\x{2028}\x{2029}`,
	"graph": `\p{L}\p{M}\p{N}\p{P}\p{S}`,
	"lower": `\p{Ll}`,
	"print": `\p{L}\p{M}\p{N}\p{P}\p{S}\p{Zs}`,
	"punct": `\p{M}\p{Nl}\p{No}\p{P}\p{S}`,
	"space": `\x{85}\x{1680}\x{2000}-\x{2006}\x{2008}-\x{200a}\x{2028}\x{2029}\x{205f}\x{3000}`,
	"upper": `\p{Lu}`,
}

// compileRegex compiles the extended regular expression re. With nocase,
// a letter matches in either case, as shopt nocasematch asks. A "." matches
// a new line, and "^" and "$" match only at the ends of the text, as in
// regcomp without REG_NEWLINE. With utf8, a class such as [:alpha:] also
// holds the letters that are not ASCII, as in a UTF-8 locale.
func compileRegex(re string, nocase, utf8 bool) (*regexp.Regexp, error) {
	text, err := translateRegex(re, utf8)
	if err != nil {
		return nil, err
	}
	flags := "(?s)"
	if nocase {
		flags = "(?si)"
	}
	r, err := regexp.Compile(flags + text)
	if err != nil {
		return nil, &regexError{msg: "Invalid regular expression"}
	}
	r.Longest()
	return r, nil
}

// regexTranslator turns an ERE into the syntax of Go.
type regexTranslator struct {
	src string
	i   int
	out strings.Builder
	// atom is the offset in out of the last atom, or -1 when no atom can
	// take a repetition operator here, as at the start of the expression,
	// after "(" and after "|".
	atom int
	// repeated is true when the last atom already has a repetition
	// operator. A second one applies to the atom and its operator, as
	// a** does in the C library.
	repeated bool
	// groups holds the offset in out of each "(" that is open.
	groups []int
	// utf8 is true in a UTF-8 locale.
	utf8 bool
}

// translateRegex returns the ERE re in the syntax of Go. utf8 is true in a
// UTF-8 locale.
func translateRegex(re string, utf8 bool) (string, error) {
	t := &regexTranslator{src: re, atom: -1, utf8: utf8}
	for t.i < len(re) {
		if err := t.next(); err != nil {
			return "", err
		}
	}
	if len(t.groups) > 0 {
		return "", &regexError{msg: `Unmatched ( or \(`}
	}
	return t.out.String(), nil
}

// startAtom records that an atom starts at the end of the output.
func (t *regexTranslator) startAtom() {
	t.atom, t.repeated = t.out.Len(), false
}

// next translates the next element of the expression.
func (t *regexTranslator) next() error {
	c := t.src[t.i]
	switch c {
	case '(':
		t.i++
		t.groups = append(t.groups, t.out.Len())
		t.out.WriteByte('(')
		t.atom = -1
	case ')':
		t.i++
		if len(t.groups) == 0 {
			// An unmatched ")" matches itself, as in the C library.
			t.startAtom()
			t.out.WriteString(`\)`)
			return nil
		}
		// The group is the atom that a repetition operator applies to.
		t.out.WriteByte(')')
		t.atom, t.repeated = t.groups[len(t.groups)-1], false
		t.groups = t.groups[:len(t.groups)-1]
	case '|':
		t.i++
		t.out.WriteByte('|')
		t.atom = -1
	case '*', '+', '?':
		t.i++
		return t.repeat(string(c))
	case '{':
		end, ok := t.interval()
		if !ok {
			return &regexError{msg: `Unmatched \{`}
		}
		if t.atom < 0 {
			return &regexError{msg: "Invalid preceding regular expression"}
		}
		body := t.src[t.i+1 : end]
		t.i = end + 1
		lo, hi, comma := strings.Cut(body, ",")
		if lo == "" {
			lo = "0"
		}
		if comma && hi != "" && atoiSmall(hi) < atoiSmall(lo) {
			return &regexError{msg: `Invalid content of \{\}`}
		}
		if comma {
			return t.repeat("{" + lo + "," + hi + "}")
		}
		return t.repeat("{" + lo + "}")
	case '[':
		t.startAtom()
		return t.bracket()
	case '\\':
		if t.i+1 >= len(t.src) {
			return &regexError{msg: "Trailing backslash"}
		}
		e := t.src[t.i+1]
		t.i += 2
		switch {
		case e >= '1' && e <= '9':
			return errBackReference
		case e == '<' || e == '>':
			t.out.WriteString(`\b`)
			t.atom = -1
		case e == '`':
			t.out.WriteString(`\A`)
			t.atom = -1
		case e == '\'':
			t.out.WriteString(`\z`)
			t.atom = -1
		case strings.IndexByte("wWsS", e) >= 0:
			t.startAtom()
			t.out.WriteByte('\\')
			t.out.WriteByte(e)
		case e == 'b' || e == 'B':
			t.out.WriteByte('\\')
			t.out.WriteByte(e)
			t.atom = -1
		default:
			// The escaped character can take more than one byte.
			r, n := runeAt(t.src, t.i-1)
			t.i += n - 1
			t.startAtom()
			t.out.WriteString(literalChar(r))
		}
	case '^', '$':
		t.i++
		t.out.WriteByte(c)
		t.atom = -1
	case '.':
		t.i++
		t.startAtom()
		t.out.WriteByte('.')
	default:
		r, n := runeAt(t.src, t.i)
		t.i += n
		t.startAtom()
		t.out.WriteString(literalChar(r))
	}
	return nil
}

// runeAt returns the character at the offset i of s and its length in
// bytes. A byte that does not start a character of UTF-8 is
// utf8.RuneError, one byte long.
func runeAt(s string, i int) (rune, int) {
	return utf8.DecodeRuneInString(s[i:])
}

// literalChar returns the character r as an atom of Go that matches only
// r. The package regexp reads a byte that is not UTF-8 as U+FFFD.
func literalChar(r rune) string {
	if r == utf8.RuneError {
		return `\x{fffd}`
	}
	return regexp.QuoteMeta(string(r))
}

// repeat writes the repetition operator op after the last atom.
func (t *regexTranslator) repeat(op string) error {
	if t.atom < 0 {
		return &regexError{msg: "Invalid preceding regular expression"}
	}
	if t.repeated {
		// Go refuses a second operator. Put the atom and its operator in
		// a group of their own.
		s := t.out.String()
		t.out.Reset()
		t.out.WriteString(s[:t.atom] + "(?:" + s[t.atom:] + ")")
	}
	t.out.WriteString(op)
	t.repeated = true
	return nil
}

// interval returns the offset of the "}" of the interval that starts at
// the "{" at t.i, and false when the text there is not an interval.
func (t *regexTranslator) interval() (int, bool) {
	end := strings.IndexByte(t.src[t.i:], '}')
	if end < 0 {
		return 0, false
	}
	end += t.i
	body := t.src[t.i+1 : end]
	lo, hi, comma := strings.Cut(body, ",")
	if !digits(lo) || comma && !digits(hi) || !comma && lo == "" {
		return 0, false
	}
	return end, true
}

// digits reports whether s is empty or holds only decimal digits.
func digits(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

// atoiSmall returns the value of the decimal digits s, up to a limit
// above any count of repetitions.
func atoiSmall(s string) int {
	n := 0
	for i := 0; i < len(s); i++ {
		n = min(n*10+int(s[i]-'0'), 1<<20)
	}
	return n
}

// bracket translates the bracket expression at t.i. In POSIX, a backslash
// in a bracket expression is an ordinary character, and a "]" first in the
// list is a member.
func (t *regexTranslator) bracket() error {
	unmatched := &regexError{msg: "Unmatched [, [^, [:, [., or [="}
	i := t.i + 1
	t.out.WriteByte('[')
	if i < len(t.src) && t.src[i] == '^' {
		t.out.WriteByte('^')
		i++
	}
	first := true
	prev := rune(-1)
	for {
		if i >= len(t.src) {
			return unmatched
		}
		c, size := runeAt(t.src, i)
		if c == ']' && !first {
			t.out.WriteByte(']')
			t.i = i + 1
			return nil
		}
		first = false
		if c == '[' && i+1 < len(t.src) && strings.IndexByte(":.=", t.src[i+1]) >= 0 {
			kind := t.src[i+1]
			end := strings.Index(t.src[i+2:], string(kind)+"]")
			if end < 0 {
				return unmatched
			}
			name := t.src[i+2 : i+2+end]
			i += end + 4
			if kind == ':' {
				if !posixClasses[name] {
					return &regexError{msg: "Invalid character class name"}
				}
				t.out.WriteString("[:" + name + ":]")
				if t.utf8 {
					t.out.WriteString(utf8Classes[name])
				}
				prev = -1
				continue
			}
			// The C library takes one byte here, even in a UTF-8 locale.
			if len(name) != 1 {
				return &regexError{msg: "Invalid collation character"}
			}
			c, _ = runeAt(name, 0)
			t.out.WriteString(bracketChar(c))
			prev = c
			continue
		}
		if c == '-' && prev >= 0 && i+1 < len(t.src) && t.src[i+1] != ']' {
			hi, n := runeAt(t.src, i+1)
			if hi < prev {
				return &regexError{msg: "Invalid range end"}
			}
			t.out.WriteByte('-')
			t.out.WriteString(bracketChar(hi))
			i += 1 + n
			prev = -1
			continue
		}
		t.out.WriteString(bracketChar(c))
		prev = c
		i += size
	}
}

// bracketChar returns the character c as a member of a class of Go.
func bracketChar(c rune) string {
	switch c {
	case '\\', '[', ']', '^', '-':
		return `\` + string(c)
	case utf8.RuneError:
		return `\x{fffd}`
	}
	return string(c)
}
