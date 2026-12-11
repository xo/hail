package gosed

import (
	"fmt"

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
// sed. The range checks it from the line that starts the range on, and
// not from the line after it.
type rangeEnd interface {
	endsRange(svm *vm) bool
}

// -----------------------------------------------------
type numbercond int // for matching line number conditions

func (n numbercond) isMet(svm *vm) bool {
	return svm.lineno == int(n)
}

// endsRange ends a range at the line n, or at once when the range starts
// at or after the line n.
func (n numbercond) endsRange(svm *vm) bool {
	return svm.lineno >= int(n)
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
func (c stepcond) endsRange(svm *vm) bool {
	if c.step <= 0 {
		return numbercond(c.first).endsRange(svm)
	}
	return c.isMet(svm)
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
	re := svm.e.use(r.re)
	return re != nil && re.Match(svm.pat)
}

func newRECondition(e *Engine, s, flags string, loc *location) (*regexpcond, error) {
	re, err := e.compile(s, '/', flags)
	if err != nil {
		err = fmt.Errorf("Regexp Error: %s %v", err.Error(), loc)
	}
	return &regexpcond{re}, err
}

// compile compiles the expression s of an address or of s, which the
// delimiter delim ends, with the flags I and M in flags. It returns nil for
// an empty expression, which stands for the last expression used.
func (e *Engine) compile(s string, delim rune, flags string) (*regex.Regexp, error) {
	if s == "" {
		return nil, nil
	}
	f := e.flags
	for _, c := range flags {
		switch c {
		case 'I', 'i':
			f |= regex.ICase
		case 'M', 'm':
			f |= regex.NewlineAnchor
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

// sedExpr turns the escapes of sed in the expression s into what the
// package regex reads, as GNU sed does before it compiles s. A backslash
// before the delimiter delim gives the delimiter. \n gives a newline, and
// \a, \f, \r, \t and \v give their control characters. Every other
// backslash stays with the character after it.
func sedExpr(s string, delim rune) string {
	out := make([]rune, 0, len(s))
	rs := []rune(s)
	for i := 0; i < len(rs); i++ {
		c := rs[i]
		if c != '\\' || i+1 == len(rs) {
			out = append(out, c)
			continue
		}
		i++
		switch next := rs[i]; {
		case next == delim && delim != '\n':
			out = append(out, next)
		case next == 'n' || next == 'a' || next == 'f' || next == 'r' || next == 't' || next == 'v':
			out = append(out, unescape(next))
		default:
			out = append(out, '\\', next)
		}
	}
	return string(out)
}
