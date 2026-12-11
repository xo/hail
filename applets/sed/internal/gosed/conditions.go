package gosed

import (
	"fmt"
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
	return re != nil && re.Match(svm.pat)
}

// newRECondition returns the address /RE/, or \cREc for the delimiter
// delim.
func newRECondition(e *Engine, s, flags string, delim rune, loc *location) (*regexpcond, error) {
	re, err := e.compile(s, delim, flags, loc.line)
	if err != nil {
		err = fmt.Errorf("Regexp Error: %s %v", err.Error(), loc)
	}
	if re != nil && loc.line <= e.basicLines {
		if e.basicAddrs == nil {
			e.basicAddrs = make(map[*regex.Regexp]*basicAddr)
		}
		e.basicAddrs[re] = &basicAddr{s: s, delim: delim, flags: flags}
	}
	return &regexpcond{re}, err
}

// basicAddr is an address that is a basic expression when the others are
// extended ones.
type basicAddr struct {
	s, flags string
	delim    rune
	// ext is the expression compiled again as an extended one, or nil
	// before an empty expression of s uses the address.
	ext *regex.Regexp
}

// current returns the expression that re stands for: the extended one
// that replaced it, if any, or re.
func (e *Engine) current(re *regex.Regexp) *regex.Regexp {
	if a := e.basicAddrs[re]; a != nil && a.ext != nil {
		return a.ext
	}
	return re
}

// withGroups returns the expression that an empty expression of s uses
// for the last expression used, re. GNU sed compiles an address without
// its groups, and compiles it again when s needs them, with the flag -E
// as it is at the end of the options. So an address that was a basic
// expression becomes an extended one, for s and for the address itself.
func (e *Engine) withGroups(re *regex.Regexp) (*regex.Regexp, error) {
	a := e.basicAddrs[re]
	if a == nil {
		return re, nil
	}
	if a.ext == nil {
		ext, err := e.compile(a.s, a.delim, a.flags, e.basicLines+1)
		if err != nil {
			return nil, err
		}
		a.ext = ext
	}
	return a.ext, nil
}

// compile compiles the expression s of an address or of s, which the
// delimiter delim ends, with the flags I and M in flags. line is the line
// of the program where s is. It returns nil for an empty expression,
// which stands for the last expression used.
func (e *Engine) compile(s string, delim rune, flags string, line int) (*regex.Regexp, error) {
	if s == "" {
		return nil, nil
	}
	f := e.flags
	if line <= e.basicLines {
		f &^= regex.Extended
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
