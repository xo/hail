package regex

import (
	"errors"
	"regexp"
	"strings"
	"sync"
	"unicode/utf8"
)

// ErrLimit is the error of a search that took more steps than
// [Options.MaxSteps]. It says nothing about whether the text holds a match.
var ErrLimit = errors.New("the search passed its limit of steps")

// DefaultMaxSteps is the limit of a search whose Options give none. A
// search takes it in about 0.4 seconds on a computer of 2026.
const DefaultMaxSteps = maxSteps

// Options change one search with [Regexp.Search].
type Options struct {
	// NotBOL says that the start of the text is not the start of a line,
	// as REG_NOTBOL does, for a search that goes on inside a line. Then ^
	// does not match there. With the flag NewlineAnchor, ^ still matches
	// after a newline. The operator \` matches at the start in any case.
	NotBOL bool
	// NotEOL says that the end of the text is not the end of a line, as
	// REG_NOTEOL does. Then $ does not match there. The operator \' matches
	// at the end in any case.
	NotEOL bool
	// MaxSteps is the most steps that the backtracking matcher takes for
	// the whole search. Zero means DefaultMaxSteps, and a negative number
	// means no limit. An expression that needs no backtracking matches in
	// linear time, and counts no steps.
	MaxSteps int
}

// Search returns the leftmost longest match in s, as [Regexp.Find] does,
// with the options opt. It returns nil and no error when s holds no match,
// and ErrLimit when it stopped before it knew. A back reference can make a
// search take time that doubles with each character, so a program that
// takes an expression from a user calls Search and not Find.
func (re *Regexp) Search(s string, opt Options) ([]int, error) {
	if re.none {
		return nil, nil
	}
	if r := re.linear(opt); r != nil && (re.flags&UTF8 == 0 || utf8.ValidString(s)) {
		m := findAllRegexp(r, s, 1, re.flags&UTF8 != 0)
		if m == nil {
			return nil, nil
		}
		return m[0], nil
	}
	b := budget{left: opt.MaxSteps, whole: true}
	switch {
	case opt.MaxSteps == 0:
		b.left = DefaultMaxSteps
	case opt.MaxSteps < 0:
		b.none = true
	}
	t := newText(s, re.flags&UTF8 != 0)
	t.notBOL, t.notEOL = opt.NotBOL, opt.NotEOL
	m := re.search(t, 0, &b)
	if b.passed {
		return nil, ErrLimit
	}
	if m == nil {
		return nil, nil
	}
	return t.offsets(m), nil
}

// budget counts the steps of the backtracking matcher.
type budget struct {
	// left is the number of steps that are left.
	left int
	// none is true for a search with no limit.
	none bool
	// whole is true when the limit is one for the whole search, and false
	// when each start of a match gets maxSteps of its own.
	whole bool
	// passed is true after a run took more steps than it had.
	passed bool
}

// lineEnds holds the expressions of the package regexp in which ^ does not
// match at the start of the text, $ does not match at its end, or both. Each
// one is made on the first search that needs it.
type lineEnds struct {
	once [4]sync.Once
	re   [4]*regexp.Regexp
}

// linear returns the expression of the package regexp that matches as re
// does with the options opt, or nil when only the backtracking matcher can.
func (re *Regexp) linear(opt Options) *regexp.Regexp {
	bol, eol := opt.NotBOL && re.hasBOL, opt.NotEOL && re.hasEOL
	if re.re == nil || !bol && !eol {
		return re.re
	}
	if re.flags&NewlineAnchor != 0 {
		// The package regexp cannot match a ^ after a newline only.
		return nil
	}
	k := 0
	if bol {
		k |= 1
	}
	if eol {
		k |= 2
	}
	re.ends.once[k].Do(func() {
		var b strings.Builder
		b.WriteString(prefix(re.flags))
		re.translate(&b, re.root, bol, eol)
		if r, err := regexp.Compile(b.String()); err == nil {
			r.Longest()
			re.ends.re[k] = r
		}
	})
	return re.ends.re[k]
}

// holds reports whether the expression n holds the operator o.
func holds(n *node, o op) bool {
	if n.op == o {
		return true
	}
	for _, s := range n.subs {
		if holds(s, o) {
			return true
		}
	}
	return false
}
