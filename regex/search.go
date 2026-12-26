package regex

import (
	"errors"
	"math"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"unicode/utf8"
)

// ErrLimit is the error of a search that took more steps than its limit. It
// says nothing about whether the text holds a match. Only an expression with
// a back reference has a limit.
var ErrLimit = errors.New("the regular expression takes too many steps")

// DefaultMaxSteps is the limit of a search that is given none. A step takes
// from 3 to 25 nanoseconds on a computer of 2026. The limit counts work and
// not time, so that a search gives the same answer on every computer.
const DefaultMaxSteps = 1_000_000_000

// defaultLimit is the limit of SetDefaultLimit, or 0.
var defaultLimit atomic.Int64

// SetDefaultLimit changes DefaultMaxSteps for the whole program, and returns
// the limit before. Zero sets it back. A test calls it to see what a program
// does at the limit, without a search that takes long.
func SetDefaultLimit(steps int) (old int) {
	return int(defaultLimit.Swap(int64(steps)))
}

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
	// MaxSteps is the most steps that a search with a back reference takes.
	// Zero means the limit of [Regexp.Limit], or DefaultMaxSteps when that is
	// not set, and a negative number means no limit. An
	// expression with no back reference counts no steps.
	MaxSteps int
}

// Search returns the leftmost longest match in s, as [Regexp.Find] does,
// with the options opt. It returns nil and no error when s holds no match,
// and ErrLimit when it stopped before it knew.
func (re *Regexp) Search(s string, opt Options) ([]int, error) {
	if re.none || lacks(re, s) {
		return nil, nil
	}
	if r := re.linear(opt); r != nil && (re.flags&UTF8 == 0 || utf8.ValidString(s)) {
		m := findAllRegexp(r, s, 1, re.flags&UTF8 != 0)
		if m == nil {
			return nil, nil
		}
		return m[0], nil
	}
	t := newText(s, re.flags&UTF8 != 0)
	t.notBOL, t.notEOL = opt.NotBOL, opt.NotEOL
	m, err := re.newScan(t).find(0, opt.MaxSteps)
	if m == nil {
		return nil, err
	}
	return t.offsets(m), nil
}

// budget counts the steps of the matcher of back references.
type budget struct {
	// left is the number of steps that are left.
	left int
	// none is true for a search with no limit.
	none bool
}

// passed reports whether the search took more steps than it had.
func (b *budget) passed() bool {
	return b.left < 0
}

// more gives a search with no limit more steps, and reports whether it did.
func (b *budget) more() bool {
	if b.none {
		b.left = math.MaxInt32
	}
	return b.none
}

// newBudget returns the budget for the limit steps, as [Options.MaxSteps]
// gives it.
func (re *Regexp) newBudget(steps int) *budget {
	if steps == 0 {
		steps = re.limit
	}
	if steps == 0 {
		steps = int(defaultLimit.Load())
	}
	switch {
	case steps == 0:
		return &budget{left: DefaultMaxSteps}
	case steps < 0:
		return &budget{left: math.MaxInt32, none: true}
	}
	return &budget{left: steps}
}

// scan searches one text with the matchers of this package, for an
// expression or a text that the package regexp does not take. It keeps what
// it learns for the next search in the same text.
type scan struct {
	re *Regexp
	t  *text
	// back is the matcher of an expression with a back reference, or nil.
	// v and slots are for any other expression.
	back  *backMatcher
	v     visits
	slots []int
	// any is true for a search that asks only whether there is a match. It
	// gives some match, and not the longest one.
	any bool
}

// matches reports whether the text holds a match.
func (sc *scan) matches() (bool, error) {
	sc.any = true
	if sc.back != nil {
		sc.back.any = true
	}
	m, err := sc.find(0, 0)
	return m != nil, err
}

// newScan returns a scan of t.
func (re *Regexp) newScan(t *text) *scan {
	if re.back != nil {
		return &scan{re: re, t: t, back: newBackMatcher(re.back, t)}
	}
	loops := 0
	for i := range re.prog {
		if re.prog[i].op == iProgress {
			loops = max(loops, re.prog[i].n+1)
		}
	}
	return &scan{re: re, t: t, v: visits{nprog: len(re.prog)}, slots: make([]int, 2*(re.ngroups+1)+loops)}
}

// maxVisits is the size of a record of visits, in words of 4 bytes, after
// which a search starts a new one at its next start.
const maxVisits = 1 << 22

// find returns the leftmost longest match at pos or after it, and the groups
// as indices of characters, or nil. It takes at most the given number of
// steps, as [Options.MaxSteps] says.
func (sc *scan) find(pos, steps int) ([]int, error) {
	re, n := sc.re, len(sc.t.runes)
	b := re.newBudget(steps)
	anchored := re.flags&(Anchored|Line) != 0 || re.back != nil && re.back.anchored
	if re.back == nil {
		sc.v.reset(pos)
	}
	for start := pos; start <= n; start++ {
		if start > 0 && anchored {
			// The expression matches only at the start of the text.
			break
		}
		if !sc.starts(start) {
			continue
		}
		if re.back != nil {
			m := sc.back.findAt(start, b)
			if b.passed() {
				return nil, ErrLimit
			}
			if m != nil {
				return m, nil
			}
			continue
		}
		// A run that found no match leads to none from any instruction and
		// place that it tried, so the next run does not try those again.
		if m := sc.run(start); m != nil {
			return m, nil
		}
		if sc.v.used > maxVisits {
			sc.v.reset(start + 1)
		}
	}
	return nil, nil
}

// findAt returns the longest match that starts at start, or nil.
func (sc *scan) findAt(start int) ([]int, error) {
	if !sc.starts(start) {
		return nil, nil
	}
	if sc.back == nil {
		sc.v.reset(start)
		return sc.run(start), nil
	}
	b := sc.re.newBudget(0)
	m := sc.back.findAt(start, b)
	if b.passed() {
		return nil, ErrLimit
	}
	return m, nil
}

// run returns the longest match that starts at start, or nil, for an
// expression with no back reference.
func (sc *scan) run(start int) []int {
	for i := range sc.slots {
		sc.slots[i] = -1
	}
	return sc.re.run(sc.t, start, sc.slots, 2*(sc.re.ngroups+1), &sc.v, sc.any)
}

// starts reports whether a match can start with the character at start.
func (sc *scan) starts(start int) bool {
	set := sc.re.starts
	if set == nil {
		return true
	}
	// The set holds all bytes from 0x80 up, or none of them.
	return start < len(sc.t.runes) && set[min(sc.t.runes[start], utf8.RuneSelf)]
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
