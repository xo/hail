package regex

import (
	"math/rand"
	"reflect"
	"strings"
	"testing"
	"time"
)

// TestFindIn checks that FindIn on a part of a text gives what Find gives
// on that part as a text of its own.
func TestFindIn(t *testing.T) {
	exprs := []struct {
		expr  string
		flags Flags
	}{
		{`ab*`, 0},
		{`\(a\)\1`, 0},
		{`^b`, 0},
		{`b$`, 0},
		{`\<b`, 0},
		{`b\>`, 0},
		{`\bx`, 0},
		{`(a|ab)(c|bcd)?`, Extended},
		{`[^a]+`, Extended},
		{`.`, 0},
		{`.`, UTF8},
		{`[[:alpha:]]+`, UTF8},
		{`\(.\)\1`, UTF8},
		{`a`, Word},
		{`ab`, Line},
		{`A|B`, Extended | ICase},
		{`a*`, Anchored},
		{`b\|ab`, Anchored},
		{`\(a\)\1`, Anchored},
		{`.b`, Anchored | UTF8},
		{`x`, 0},
		{`é`, UTF8},
		{`^b`, NewlineAnchor},
		{`b$`, NewlineAnchor},
		{`^\(b\)\1$`, NewlineAnchor},
		{`^.`, NewlineAnchor | UTF8},
	}
	chars := []string{"a", "b", "c", "d", "x", " ", "A", "\xe9", "é", "\xff", "\n"}
	rng := rand.New(rand.NewSource(1))
	for _, e := range exprs {
		re, err := Compile(e.expr, e.flags)
		if err != nil {
			t.Fatalf("%q: %v", e.expr, err)
		}
		for range 300 {
			var b strings.Builder
			for n := rng.Intn(10); n > 0; n-- {
				b.WriteString(chars[rng.Intn(len(chars))])
			}
			s := b.String()
			in := re.Prepare(s)
			for range 5 {
				start := rng.Intn(len(s) + 1)
				end := start + rng.Intn(len(s)-start+1)
				want := shift(known(re.Find(s[start:end])), start)
				if got := known(re.FindIn(in, start, end)); !reflect.DeepEqual(got, want) {
					t.Errorf("%q in %q[%d:%d]: got %v, want %v", e.expr, s, start, end, got, want)
				}
			}
		}
	}
}

// TestFindInTime checks that an anchored search at each place of a long
// text, from the end back, takes time that grows with the length of the
// text, and not with its square. A search takes less than a second, and about
// 1.2 seconds on a busy runner of CI. With the square it takes minutes, so the
// limit is far from both.
func TestFindInTime(t *testing.T) {
	const limit = 15 * time.Second
	texts := map[string]string{
		"ascii":  strings.Repeat("a", 1<<20),
		"latin1": strings.Repeat("\xe9", 1<<20),
	}
	for _, expr := range []string{`x`, `\(x\)\1`, `\<x`} {
		for _, flags := range []Flags{Anchored, Anchored | UTF8} {
			re, err := Compile(expr, flags)
			if err != nil {
				t.Fatal(err)
			}
			for name, s := range texts {
				begin := time.Now()
				in := re.Prepare(s)
				for p := len(s) - 1; p >= 0; p-- {
					if m := known(re.FindIn(in, p, len(s))); m != nil {
						t.Fatalf("%q on %s: match %v", expr, name, m)
					}
					if p%1024 == 0 && time.Since(begin) > limit {
						t.Fatalf("%q, flags %d, on %s: took more than %v for %d of %d places", expr, flags, name, limit, len(s)-p, len(s))
					}
				}
			}
		}
	}
}

// TestFindInOutside checks that FindIn finds no match in a part that ends
// before it starts or that is not inside the text, and does not panic.
func TestFindInOutside(t *testing.T) {
	for _, expr := range []string{`\(\)`, `a*`, `x`} {
		re, err := Compile(expr, 0)
		if err != nil {
			t.Fatal(err)
		}
		in := re.Prepare("ab cd")
		for _, p := range [][2]int{{6, 5}, {3, 2}, {-1, 2}, {2, 9}} {
			if m := known(re.FindIn(in, p[0], p[1])); m != nil {
				t.Errorf("%q: FindIn(%d, %d) = %v, want nil", expr, p[0], p[1], m)
			}
		}
		if m := known(re.FindIn(in, 5, 5)); expr != `x` && m == nil {
			t.Errorf("%q: FindIn(5, 5) found no empty match at the end", expr)
		}
	}
}

// TestMatchAt checks that MatchAt gives the same match through the
// package regexp as through the backtracking matcher, and that each match
// starts at its start and ends at the end or before it.
func TestMatchAt(t *testing.T) {
	exprs := []struct {
		expr  string
		flags Flags
	}{
		{`ab*`, 0},
		{`^b`, NewlineAnchor},
		{`b$`, NewlineAnchor},
		{`\bx`, 0},
		{`\Bx`, 0},
		{`\(a\|b\)+x?`, EmacsSyntax | NewlineAnchor},
		{`^a+\|x$`, EmacsSyntax | NewlineAnchor},
		{`.b`, EmacsSyntax},
		{`a*`, 0},
		{`(a|ab)(c|bcd)?`, Extended},
		{`.`, UTF8},
		{`^.`, NewlineAnchor | UTF8},
		{`A|B`, Extended | ICase},
	}
	chars := []string{"a", "b", "c", "x", " ", "A", "\xe9", "é", "\n"}
	rng := rand.New(rand.NewSource(1))
	for _, e := range exprs {
		re, err := Compile(e.expr, e.flags)
		if err != nil {
			t.Fatalf("%q: %v", e.expr, err)
		}
		if re.re == nil {
			t.Fatalf("%q: no expression of the package regexp", e.expr)
		}
		for range 300 {
			var b strings.Builder
			for n := rng.Intn(10); n > 0; n-- {
				b.WriteString(chars[rng.Intn(len(chars))])
			}
			s := b.String()
			fast := re.Prepare(s)
			slow := re.Prepare(s)
			slow.at = &atState{re: re}
			for range 5 {
				start := rng.Intn(len(s) + 1)
				end := start + rng.Intn(len(s)-start+1)
				got, want := known(re.MatchAt(fast, start, end)), known(re.MatchAt(slow, start, end))
				if !reflect.DeepEqual(got, want) {
					t.Errorf("%q in %q at %d to %d: got %v, want %v", e.expr, s, start, end, got, want)
				}
				if got != nil && (got[0] != start || got[1] > end) {
					t.Errorf("%q in %q at %d to %d: match %v", e.expr, s, start, end, got)
				}
			}
		}
	}
}

// TestStartBytes checks that each match that is not empty starts with a
// byte of StartBytes.
func TestStartBytes(t *testing.T) {
	exprs := []struct {
		expr  string
		flags Flags
		ok    bool
	}{
		{`ab*`, 0, true},
		{`a*b`, 0, true},
		{`a*`, 0, false},
		{`\(a\)\1`, 0, true},
		{`\(a*\)\1b`, 0, false},
		{`x\|^ab`, NewlineAnchor, true},
		{`[0-9][0-9]*`, 0, true},
		{`[^a]`, 0, false},
		{`.`, 0, false},
		{`A`, ICase, true},
		{`é`, UTF8, true},
		{`[[:digit:]]+`, Extended, true},
		{`a+`, EmacsSyntax, true},
	}
	chars := []string{"a", "b", "x", "A", "1", "\xe9", "é", "\n"}
	rng := rand.New(rand.NewSource(1))
	for _, e := range exprs {
		re, err := Compile(e.expr, e.flags)
		if err != nil {
			t.Fatalf("%q: %v", e.expr, err)
		}
		set, ok := re.StartBytes()
		if ok != e.ok {
			t.Fatalf("%q: ok %t, want %t", e.expr, ok, e.ok)
		}
		if !ok {
			continue
		}
		for range 300 {
			var b strings.Builder
			for n := rng.Intn(10); n > 0; n-- {
				b.WriteString(chars[rng.Intn(len(chars))])
			}
			s := b.String()
			in := re.Prepare(s)
			for p := range len(s) {
				if m := known(re.MatchAt(in, p, len(s))); m != nil && m[1] > p && !set[s[p]] {
					t.Errorf("%q in %q at %d: match %v starts with a byte outside the set", e.expr, s, p, m)
				}
			}
		}
	}
}

// TestEmacsSyntax checks how the syntax of Emacs reads an expression, as
// GNU tac reads it, on the answers of GNU tac 9.12.
func TestEmacsSyntax(t *testing.T) {
	cases := []struct {
		expr, text string
		want       []int
	}{
		{`a+`, "aa", []int{0, 2}},
		{`a?b`, "ab", []int{0, 2}},
		{`a\+`, "a+", []int{0, 2}},
		{`a\?`, "a?", []int{0, 2}},
		{`a\{2\}`, "a{2}", []int{0, 4}},
		{`+a`, "+a", []int{0, 2}},
		{`\(?a\)`, "?a", []int{0, 2, 0, 2}},
		{`a\|+b`, "+b", []int{0, 2}},
		{`[[:digit:]]`, "d]", []int{0, 2}},
		{`[[:foo:]]`, "f]", []int{0, 2}},
		{`[b-a]`, "a", nil},
		{`a.b`, "a\nb", nil},
		{`a\(b\)+`, "abb", []int{0, 3, 2, 3}},
	}
	for _, c := range cases {
		re, err := Compile(c.expr, EmacsSyntax)
		if err != nil {
			t.Errorf("%q: %v", c.expr, err)
			continue
		}
		if got := known(re.MatchAt(re.Prepare(c.text), 0, len(c.text))); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%q on %q: got %v, want %v", c.expr, c.text, got, c.want)
		}
	}
	for expr, msg := range map[string]string{
		`[`:   "Invalid regular expression",
		`[a`:  "Unmatched [, [^, [:, [., or [=",
		`\(`:  "Unmatched ( or \\(",
		`a\{`: "",
	} {
		_, err := Compile(expr, EmacsSyntax)
		got := ""
		if err != nil {
			got = err.Error()
		}
		if got != msg {
			t.Errorf("%q: got error %q, want %q", expr, got, msg)
		}
	}
}
