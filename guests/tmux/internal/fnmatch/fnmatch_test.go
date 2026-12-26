package fnmatch

import (
	"fmt"
	"math/rand/v2"
	"strings"
	"testing"
	"time"

	"github.com/xo/hail/guests/tmux/internal/oracletest"
	"github.com/xo/hail/pattern"
)

type sample struct {
	pattern, text string
	fold, want    bool
}

var samples = []sample{
	{"", "", false, true}, {"", "a", false, false}, {"*", "", false, true}, {"*", "a/b.c", false, true},
	{"xterm*", "xterm-256color", false, true}, {"screen*", "xterm", false, false}, {"?", "é", false, true},
	{"??", "é", false, true}, {"???", "é", false, false}, {"a*b*c", "aXbYbZc", false, true}, {"[a-c]x", "bx", false, true},
	{"[!a-c]x", "bx", false, false}, {"[^a-c]x", "dx", false, true}, {"[]a]", "]", false, true},
	{"[", "[", false, true}, {"[a", "[a", false, true}, {"a[", "a[", false, true}, {`\*`, "*", false, true},
	{`\*`, "a", false, false}, {`a\`, `a\`, false, false}, {`[\]]`, "]", false, true}, {"[a-]", "-", false, true},
	{"[[:digit:]]*", "7up", false, true}, {"[[:nope:]]", "n", false, false}, {"[[.a.]]", "a", false, true},
	{"[[=a=]]", "a", false, true}, {"ABC", "abc", true, true}, {"ABC", "abc", false, false},
	{"[A-Z]", "q", true, true}, {"É", "é", true, true}, {"\xff*", "\xffa", false, true},
}

func TestMatch(t *testing.T) {
	t.Parallel()
	for _, s := range samples {
		if got := Match(s.pattern, s.text, s.fold); got != s.want {
			t.Errorf("%q on %q, fold %v: expected %v, got: %v", s.pattern, s.text, s.fold, s.want, got)
		}
	}
}

// TestThePatternsOfBashDiffer holds the reason for this package: glibc and bash
// give another answer to these. When the module pattern of hail changes and the
// test fails, look again whether tmux can use it.
func TestThePatternsOfBashDiffer(t *testing.T) {
	t.Parallel()
	for _, s := range []sample{
		{"??", "é", false, true}, {`\`, `\`, false, false}, {"[[:nope:]a]", "a", false, false},
		{"[[=b=]]", "B", true, false}, {"[[:alpha:]]", "²", false, true},
	} {
		mode := pattern.UTF8
		if s.fold {
			mode |= pattern.NoCase
		}
		if got := Match(s.pattern, s.text, s.fold); got != s.want {
			t.Errorf("%q on %q: expected %v, got: %v", s.pattern, s.text, s.want, got)
		}
		if got := pattern.Match(s.pattern, s.text, mode); got == s.want {
			t.Errorf("%q on %q: the module pattern now gives %v too", s.pattern, s.text, got)
		}
	}
}

func TestManyStarsAreFast(t *testing.T) {
	t.Parallel()
	start := time.Now()
	if Match(strings.Repeat("*a", 50)+"b", strings.Repeat("a", 10000), false) {
		t.Error("expected no match")
	}
	if d := time.Since(start); d > 5*time.Second {
		t.Errorf("expected a fast answer, got: %v", d)
	}
}

func TestMatchAgreesWithTheCLibrary(t *testing.T) {
	t.Parallel()
	bin := oracletest.Build(t, "libc")
	r := rand.New(rand.NewPCG(3, 4))
	parts := []string{"a", "b", "B", "c", "-", "*", "*", "?", "[", "]", "[a-c]", "[!b]", "[^b]", "[]a]", "[a-", "[b-B]", `\`, `\*`,
		`[\]b]`, "[[:alpha:]]", "[[:digit:]-]", "[[:upper:]x]", "[[:nope:]a]", "[[.a.]-c]", "[[=b=]]", "[[.ab.]]", "[[=B=]]", "[:a]", "é", "[à-ü]", ".", "/", "!", "1"}
	letters := []string{"a", "b", "B", "c", "-", "*", "[", "]", `\`, "é", "É", ".", "/", "!", "1", ":", "x", "^", "="}
	join := func(from []string, n int) string {
		var s strings.Builder
		for range n {
			s.WriteString(from[r.IntN(len(from))])
		}
		return s.String()
	}
	all := append([]sample(nil), samples...)
	for range 200000 {
		all = append(all, sample{pattern: join(parts, r.IntN(5)), text: join(letters, r.IntN(5)), fold: r.IntN(4) == 0})
	}
	lines := make([]string, len(all))
	for i, s := range all {
		fold := 0
		if s.fold {
			fold = 1
		}
		lines[i] = fmt.Sprintf("fnmatch %d %s %s", fold, oracletest.Hex(s.pattern), oracletest.Hex(s.text))
	}
	bad := 0
	for i, a := range oracletest.Ask(t, bin, nil, lines) {
		s := all[i]
		if got := Match(s.pattern, s.text, s.fold); got != (a == "1") {
			if bad++; bad <= 25 {
				t.Errorf("%q on %q, fold %v: expected %v, got: %v", s.pattern, s.text, s.fold, !got, got)
			}
		}
	}
	if bad > 0 {
		t.Errorf("%d of %d differ", bad, len(all))
	}
}
