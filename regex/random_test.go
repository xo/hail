package regex

import (
	"math/rand"
	"os"
	"strconv"
	"strings"
	"testing"
)

// randomExpr writes random extended expressions, most of them with a back
// reference.
type randomExpr struct {
	rng *rand.Rand
	// closed holds the groups that a back reference can name, and groups
	// is the number of groups so far.
	closed []int
	groups int
	// anchors is false for an expression with no ^ and no $ in a group,
	// where glibc gives other answers (W254).
	anchors bool
	b       strings.Builder
}

// newRandomExpr returns a random expression.
func newRandomExpr(rng *rand.Rand, anchors bool) string {
	e := &randomExpr{rng: rng, anchors: anchors}
	if rng.Intn(8) == 0 {
		e.b.WriteByte('^')
	}
	e.alt(3)
	if len(e.closed) > 0 && rng.Intn(3) > 0 {
		e.b.WriteString(`\` + strconv.Itoa(e.closed[rng.Intn(len(e.closed))]))
	}
	if rng.Intn(8) == 0 {
		e.b.WriteByte('$')
	}
	return e.b.String()
}

// alt writes one or more branches.
func (e *randomExpr) alt(depth int) {
	e.concat(depth)
	for e.rng.Intn(4) == 0 {
		e.b.WriteByte('|')
		e.concat(depth)
	}
}

// concat writes some expressions in a row.
func (e *randomExpr) concat(depth int) {
	for range 1 + e.rng.Intn(3) {
		e.repeat(depth)
	}
}

// repeat writes an expression, with a repetition or without one.
func (e *randomExpr) repeat(depth int) {
	if !e.atom(depth) {
		return
	}
	switch e.rng.Intn(12) {
	case 0, 1:
		e.b.WriteByte('*')
	case 2, 3:
		e.b.WriteByte('+')
	case 4:
		e.b.WriteByte('?')
	case 5:
		low := e.rng.Intn(3)
		e.b.WriteString("{" + strconv.Itoa(low) + "," + strconv.Itoa(low+e.rng.Intn(3)) + "}")
	case 6:
		e.b.WriteString("{" + strconv.Itoa(e.rng.Intn(3)) + ",}")
	}
}

// atom writes one expression, and reports whether a repetition can follow.
func (e *randomExpr) atom(depth int) bool {
	k := e.rng.Intn(20)
	switch {
	case k < 6 && depth > 0:
		e.groups++
		n := e.groups
		e.b.WriteByte('(')
		if e.rng.Intn(20) > 0 {
			e.alt(depth - 1)
		}
		e.b.WriteByte(')')
		if n <= 9 {
			e.closed = append(e.closed, n)
		}
	case k < 10 && len(e.closed) > 0:
		e.b.WriteString(`\` + strconv.Itoa(e.closed[e.rng.Intn(len(e.closed))]))
	case k == 10:
		e.b.WriteByte('.')
	case k == 11:
		e.b.WriteString([]string{"[ab]", "[^a]", "[[:alpha:]]", "[a-b]", "[[:upper:]]"}[e.rng.Intn(5)])
	case k == 12 && e.anchors:
		e.b.WriteString([]string{"^", "$", `\<`, `\>`, `\b`, `\B`}[e.rng.Intn(6)])
		return false
	default:
		e.b.WriteString([]string{"a", "a", "b", "b", "c", "A", "é"}[e.rng.Intn(7)])
	}
	return true
}

// randomText returns a random text of a few different characters.
func randomText(rng *rand.Rand, size int) string {
	parts := []string{"a", "a", "a", "b", "b", "c", "A", "é", " ", "\n", "\xff"}
	parts = parts[:2+rng.Intn(len(parts)-1)]
	var b strings.Builder
	for n := rng.Intn(size + 1); n > 0; n-- {
		part := parts[rng.Intn(len(parts))]
		if rng.Intn(4) == 0 {
			part = strings.Repeat(part, 1+rng.Intn(4))
		}
		b.WriteString(part)
	}
	return b.String()
}

// randomFlags returns the flags for a random expression.
func randomFlags(rng *rand.Rand) Flags {
	flags := Extended
	for _, f := range []struct {
		flag Flags
		in   int
	}{{UTF8, 2}, {ICase, 4}, {Word, 10}, {Line, 10}, {Anchored, 10}, {NewlineAnchor, 5}, {NotNewline, 10}} {
		if rng.Intn(f.in) == 0 {
			flags |= f.flag
		}
	}
	return flags
}

// TestRandom compares the matcher with the reference on random expressions.
// REGEX_RANDOM gives another number of them, and REGEX_SEED another start.
func TestRandom(t *testing.T) {
	count, seed := 5000, 1
	if n, err := strconv.Atoi(os.Getenv("REGEX_RANDOM")); err == nil {
		count = n
	}
	if n, err := strconv.Atoi(os.Getenv("REGEX_SEED")); err == nil {
		seed = n
	}
	rng := rand.New(rand.NewSource(int64(seed)))
	compared, given := 0, 0
	for i := 0; i < count && !t.Failed(); i++ {
		expr, flags := newRandomExpr(rng, true), randomFlags(rng)
		re, err := Compile(expr, flags)
		if err != nil {
			continue
		}
		for range 4 {
			s := randomText(rng, 14)
			opt := Options{NotBOL: rng.Intn(4) == 0, NotEOL: rng.Intn(4) == 0}
			for _, d := range []depth{quick, deep, small} {
				if sameMatch(t, re, expr, s, opt, d) {
					compared++
				} else {
					given++
				}
			}
		}
	}
	t.Logf("compared %d searches, and the reference gave up on %d", compared, given)
	if compared < count {
		t.Errorf("compared %d searches of %d expressions", compared, count)
	}
}

// FuzzMatchers compares the matcher with the reference.
func FuzzMatchers(f *testing.F) {
	f.Add(`(x+x+)+\1y`, "xxxxxxxxxxy", uint(Extended|UTF8), uint(deep))
	f.Add(`(a*)*\1`, "aaaaaaaa", uint(Extended), uint(deep))
	f.Add(`^(.*)\n\1$`, "foo\nfoo", uint(Extended|ICase), uint(quick))
	f.Add(`\(a\|b\)*\1`, "abab", uint(NewlineAnchor), uint(small))
	f.Add(`((a|b)?\2){1,3}\1`, "aabbaabb", uint(Extended|Word), uint(deep))
	f.Fuzz(func(t *testing.T, expr, s string, flags, d uint) {
		if len(expr) > 40 || len(s) > 40 {
			return
		}
		re, err := Compile(expr, Flags(flags))
		if err != nil || len(re.prog) > 2000 || re.back != nil && len(re.back.prog) > 2000 {
			return
		}
		sameMatch(t, re, expr, s, Options{}, depth(d%3))
	})
}
