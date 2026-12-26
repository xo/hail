package fuzzy

import (
	"fmt"
	"math/rand/v2"
	"strings"
	"testing"
	"time"

	"github.com/xo/hail/guests/tmux/internal/key/reftest"
	"github.com/xo/hail/guests/tmux/internal/oracletest"
)

// style reads the styles that the tests use. The real one is in another package.
func style(s string, align Align) Align {
	before := align
	for _, word := range strings.FieldsFunc(s, func(r rune) bool { return strings.ContainsRune(" ,\n", r) }) {
		switch strings.ToLower(word) {
		case "align=left", "noalign":
			align = Left
		case "align=centre":
			align = Centre
		case "align=right":
			align = Right
		case "align=absolute-centre":
			align = AbsoluteCentre
		case "bold", "fg=red", "default", "nobold":
		default:
			return before
		}
	}
	return align
}

func show(r Result, ok bool) string {
	if !ok {
		return "none"
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%d ", r.Score)
	for _, c := range r.Columns {
		if c {
			b.WriteByte('1')
		} else {
			b.WriteByte('0')
		}
	}
	return b.String()
}

func TestMatch(t *testing.T) {
	t.Parallel()
	m := Matcher{Style: style}
	for _, test := range []struct {
		pattern, text string
		columns       int
		want          string
	}{
		{"", "abc", 3, "0 000"},
		{" | ", "abc", 3, "0 000"},
		{"a", "abc", 0, "none"},
		{"ac", "abc", 4, "11 1010"},
		{"AC", "abc", 4, "none"},
		{"z", "abc", 4, "none"},
		{"'bc", "abc", 3, "1011 011"},
		{"^ab", "abc", 3, "1224 110"},
		{"bc$", "abc", 3, "1111 011"},
		{"!z", "abc", 3, "0 000"},
		{"!a", "abc", 3, "none"},
		{"z | b", "abc", 3, "0 010"},
		{"世", "a世b", 4, "0 0110"},
		{"b", "a#[align=right]b", 5, "0 00001"},
		{"#", "a##b", 5, "0 01000"},
	} {
		if got := show(m.Match(test.pattern, test.text, test.columns)); got != test.want {
			t.Errorf("%q in %q: expected %s, got: %s", test.pattern, test.text, test.want, got)
		}
	}
}

func TestOptions(t *testing.T) {
	t.Parallel()
	const text = "#[align=right]éb"
	if got, want := show(Matcher{}.Match("b", text, 5)), "0 01000"; got != want {
		t.Errorf("expected %s without a style, got: %s", want, got)
	}
	m := Matcher{Width: func(rune) int { return 2 }}
	if got, want := show(m.Match("é", text, 5)), "12 11000"; got != want {
		t.Errorf("expected %s with a wide character, got: %s", want, got)
	}
}

func TestALongMatchStops(t *testing.T) {
	t.Parallel()
	start := time.Now()
	text := strings.Repeat("a", 200000)
	if _, ok := (Matcher{}).Match("'"+strings.Repeat("a", 100000)+"b", text, 80); ok {
		t.Error("expected no match")
	}
	if d := time.Since(start); d > 5*time.Second {
		t.Errorf("expected the match to stop, but it took %v", d)
	}
}

func TestMatchAgreesWithC(t *testing.T) {
	t.Parallel()
	bin := reftest.Build(t, "fuzzy")
	r := rand.New(rand.NewPCG(1, 2))
	texts := []string{"a", "a", "b", "b", "c", "A", "B", "ab", "abc", " ", "-", "_", "/", ".", ":", "é", "É", "世", "界", "\u0301", "😀", "🇩",
		"#", "##", "###", "#[", "##[", "]", "}", "\x01", "\x7f", "\xff", "\xe4\xb8", "\xc3", "!", "$", "^", "'", "|",
		"#[align=left]", "#[align=centre]", "#[align=right]", "#[align=absolute-centre]", "#[noalign]", "#[bold]", "#[]", "##[align=right]", "###[align=right]",
		"#[align=right,bogus]", "#[bold align=right]", "#[ALIGN=Centre]", "#[fg=red,align=centre]", "#[align=up]", "#[#{x]}align=right]", "#[#]]", "#[#}]", "#[}]"}
	patterns := []string{"a", "a", "b", "b", "c", "A", "ab", "bc", " ", " ", "|", "!", "'", "^", "$", "é", "世", "\u0301", "😀", "#", "[", "-", "_", "/", "\xff", "\xe4\xb8", "\x01"}
	join := func(from []string, n int) string {
		var b strings.Builder
		for range n {
			b.WriteString(from[r.IntN(len(from))])
		}
		return b.String()
	}
	type question struct {
		pattern, text string
		columns       int
	}
	all := make([]question, 100000)
	lines := make([]string, len(all))
	for i := range all {
		q := question{join(patterns, r.IntN(7)), join(texts, r.IntN(20)), r.IntN(30)}
		all[i] = q
		lines[i] = fmt.Sprintf("fuzzy %d %s %s", q.columns, oracletest.Hex(q.pattern), oracletest.Hex(q.text))
	}
	m := Matcher{Style: style}
	bad, matches := 0, 0
	for i, want := range oracletest.Ask(t, bin, nil, lines) {
		if want != "none" {
			matches++
		}
		q := all[i]
		if got := show(m.Match(q.pattern, q.text, q.columns)); got != want {
			if bad++; bad <= 20 {
				t.Errorf("%q in %q, %d columns: expected %s, got: %s", q.pattern, q.text, q.columns, want, got)
			}
		}
	}
	t.Logf("%d of %d differ, and %d match", bad, len(all), matches)
}
