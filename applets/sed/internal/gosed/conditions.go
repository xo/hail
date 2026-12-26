package gosed

import (
	"strings"
	"unicode/utf8"

	"github.com/xo/hail/regex"
)

// conditions are what I'm calling the '1,10' in
// commands ike '1,10 d'.  They are the line numbers,
// regexps, and '$' that you can use to control when
// commands execute.

type condition interface {
	isMet(svm *vm) bool
}

// rangeEnd is a condition that ends a range as a line number does in GNU
// sed. The range checks it from the line from, which starts the range, on,
// and not from the line after it. end is true when the range ends at this
// line. past is true when the range ended before this line, which is then
// not in the range: N can read past the line that ends a range.
type rangeEnd interface {
	endsRange(svm *vm, from int) (end, past bool)
}

// -----------------------------------------------------
type numbercond int // for matching line number conditions

func (n numbercond) isMet(svm *vm) bool {
	return svm.lineno == int(n)
}

// endsRange ends a range at the line n, or at once when the range starts
// at or after the line n. A line after n is past the range.
func (n numbercond) endsRange(svm *vm, from int) (end, past bool) {
	return svm.lineno >= int(n), svm.lineno > int(n) && svm.lineno != from
}

// -----------------------------------------------------
// modcond is the end ADDR,~N of a range in GNU sed: the line that starts
// the range and the lines after it, up to the next line whose number is a
// multiple of N. It is never met alone.
type modcond int

func (n modcond) isMet(svm *vm) bool {
	return false
}

// endsRange ends a range at the first multiple of N after its first line,
// as GNU sed does: a range that starts at a multiple of N goes on to the
// next one. An N of 0 ends the range at once. As with +N, the line after
// a line that N read past is still in the range.
func (n modcond) endsRange(svm *vm, from int) (end, past bool) {
	if n <= 0 {
		return true, false
	}
	return svm.lineno >= from-from%int(n)+int(n), false
}

// -----------------------------------------------------
// pluscond is the end ADDR,+N of a range in GNU sed: the line that starts
// the range and the N lines after it. It is never met alone.
type pluscond int

func (n pluscond) isMet(svm *vm) bool {
	return false
}

// endsRange ends a range N lines after its first line. When N read past
// that line, GNU sed ends the range at the line after it, which is still
// in the range.
func (n pluscond) endsRange(svm *vm, from int) (end, past bool) {
	return svm.lineno >= from+int(n), false
}

// -----------------------------------------------------
// stepcond is the address FIRST~STEP of GNU sed: the line FIRST and every
// STEP lines after it. A STEP of 0 gives the line FIRST alone.
type stepcond struct {
	first, step int
}

func (c stepcond) isMet(svm *vm) bool {
	if c.step <= 0 {
		return svm.lineno == c.first
	}
	return svm.lineno >= c.first && (svm.lineno-c.first)%c.step == 0
}

// endsRange ends a range at the first line, from the line that starts the
// range on, that c matches. A STEP of 0 ends it as the line FIRST does.
func (c stepcond) endsRange(svm *vm, from int) (end, past bool) {
	if c.step <= 0 {
		return numbercond(c.first).endsRange(svm, from)
	}
	return c.isMet(svm), false
}

// -----------------------------------------------------
type eofcond struct{} // for matching the condition '$'

func (_ eofcond) isMet(svm *vm) bool {
	return svm.lastl
}

// -----------------------------------------------------
type regexpcond struct {
	re *regex.Regexp // for matching regexp conditions, or nil for the last one used
}

func (r *regexpcond) isMet(svm *vm) (answer bool) {
	re := svm.e.current(svm.e.use(r.re))
	if re == nil {
		svm.fault = svm.e.noRegex()
		return false
	}
	answer, err := re.Match(svm.pat)
	if err != nil {
		svm.fault = err
	}
	return answer
}

// alwayscond is an address that every line matches: a first address +0
// or ~0, or the address of a ! without one. text is the address as GNU
// sed prints it.
type alwayscond struct {
	text string
}

func (alwayscond) isMet(svm *vm) bool {
	return true
}

// newRECondition returns the address /RE/, or \cREc, of the token tok.
func newRECondition(e *Engine, tok *token) (*regexpcond, error) {
	s, flags, delim := tok.args[0], tok.args[1], tok.letter
	re, err := e.compile(s, delim, flags, tok.ext, tok.mode)
	if err != nil {
		return nil, &ScriptError{Off: tok.at, Text: err.Error()}
	}
	if re != nil && (tok.ext != e.ext || tok.mode != e.mode) {
		if e.addrs == nil {
			e.addrs = make(map[*regex.Regexp]*addrExpr)
		}
		e.addrs[re] = &addrExpr{s: s, delim: delim, flags: flags}
	}
	return &regexpcond{re}, nil
}

// noRegex returns the error of an empty expression when no expression
// was used before. GNU sed finds it as it runs, and names the end of the
// program.
func (e *Engine) noRegex() error {
	return &ScriptError{Off: e.end, End: true, Text: "no previous regular expression"}
}

// addrExpr is an address that GNU sed compiles again for an empty
// expression of s, with the flag -E and the mode at the end of the
// options.
type addrExpr struct {
	s, flags string
	delim    rune
	// again is the expression compiled again, or nil before an empty
	// expression of s uses the address.
	again *regex.Regexp
}

// current returns the expression that re stands for: the one compiled
// again that replaced it, if any, or re.
func (e *Engine) current(re *regex.Regexp) *regex.Regexp {
	if a := e.addrs[re]; a != nil && a.again != nil {
		return a.again
	}
	return re
}

// withGroups returns the expression that an empty expression of s uses
// for the last expression used, re. GNU sed compiles an address without
// its groups, and compiles it again when s needs them, with the flag -E
// and the mode as they are at the end of the options. So an address that
// was a basic expression becomes an extended one, for s and for the
// address itself.
func (e *Engine) withGroups(re *regex.Regexp) (*regex.Regexp, error) {
	a := e.addrs[re]
	if a == nil {
		return re, nil
	}
	if a.again == nil {
		again, err := e.compile(a.s, a.delim, a.flags, e.ext, e.mode)
		if err != nil {
			return nil, err
		}
		a.again = again
	}
	return a.again, nil
}

// compile compiles the expression s of an address or of s, which the
// delimiter delim ends, with the flags I and M in flags. ext is true for
// an extended expression, and mode is the mode of GNU sed. It returns nil
// for an empty expression, which stands for the last expression used.
func (e *Engine) compile(s string, delim rune, flags string, ext bool, mode int) (*regex.Regexp, error) {
	if s == "" {
		return nil, nil
	}
	f := e.flags
	if ext {
		f |= regex.Extended
	}
	// the syntax bits that GNU sed gives to glibc in each mode
	switch mode {
	case modeExtended:
		f |= regex.ParenError
	case modeCorrect:
		f |= regex.ParenOrdinary
	case modeBasic:
		f |= regex.ParenOrdinary | regex.NoGNUOps | regex.LimitedOps | regex.InvalidDup
	}
	for _, c := range flags {
		switch c {
		case 'I', 'i':
			f |= regex.ICase
		case 'M', 'm':
			// a . or a bracket that starts with ^ does not match a
			// newline, and GNU sed anchors at a newline only when it
			// ends the lines
			f |= regex.NotNewline
			if e.delim == '\n' {
				f |= regex.NewlineAnchor
			}
		}
	}
	return regex.Compile(sedExpr(s, delim), f)
}

// use returns the expression to match for re, and notes it as the last
// expression used. It returns the last expression used for nil, or nil
// when there is none.
func (e *Engine) use(re *regex.Regexp) *regex.Regexp {
	if re == nil {
		return e.lastRE
	}
	e.lastRE = re
	return re
}

// sedExpr turns the escapes of sed in the expression s, which the
// delimiter delim ended, into what the package regex reads, as GNU sed
// does before it compiles s. A backslash before the delimiter gives the
// delimiter, and the escapes of characters, such as \n, \t, \o101,
// \d065, \x41 and \cA, give those characters, which keep
// their meaning in the expression, as in GNU sed. Every other backslash
// stays with the character after it. In a bracket a backslash before the
// delimiter stays, and a class such as [:alpha:] stays as it is.
func sedExpr(s string, delim rune) string {
	var b strings.Builder
	// bracket is true inside a bracket. start is true before the first
	// character of the set, and caret is true after its ^.
	var bracket, start, caret bool
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case bracket && c == '^' && start && !caret:
			caret = true
			b.WriteByte(c)
			continue
		case bracket && c == ']' && !start:
			bracket = false
		case bracket && c == '[' && i+1 < len(s) && strings.IndexByte(":.=", s[i+1]) >= 0:
			end := strings.Index(s[i+2:], s[i+1:i+2]+"]")
			if end < 0 {
				b.WriteString(s[i:])
				return b.String()
			}
			b.WriteString(s[i : i+end+4])
			i += end + 3
			start = false
			continue
		case !bracket && c == '[':
			bracket, start, caret = true, true, false
			b.WriteByte(c)
			continue
		case c == '\\' && i+1 < len(s):
			next, size := utf8.DecodeRuneInString(s[i+1:])
			if next == delim && !bracket {
				b.WriteString(s[i+1 : i+1+size])
				i += size
				start = false
				continue
			}
			if v, n := escapeValue(s[i+1:]); n > 0 {
				b.WriteByte(v)
				i += n
				start = false
				continue
			}
			if !bracket {
				b.WriteString(s[i : i+1+size])
				i += size
				continue
			}
		}
		b.WriteByte(c)
		start = false
	}
	return b.String()
}
