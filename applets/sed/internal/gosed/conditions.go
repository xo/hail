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

// -----------------------------------------------------
type numbercond int // for matching line number conditions

func (n numbercond) isMet(svm *vm) bool {
	return svm.lineno == int(n)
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
