package regex

import (
	"math/rand"
	"strings"
	"testing"
)

// TestMatchTexts checks that Match and MatchBytes, which compare the
// branches of an expression with a text directly, agree with Find.
func TestMatchTexts(t *testing.T) {
	rng := rand.New(rand.NewSource(1))
	parts := []string{"a", "A", "b", "B", "k", "K", "\n", "é", "\u212a", "\xff"}
	for _, test := range []struct {
		exprs []string
		ok    bool
	}{
		{[]string{"^a"}, true},
		{[]string{"a$"}, true},
		{[]string{"^$"}, true},
		{[]string{"^"}, true},
		{[]string{"$"}, true},
		{[]string{"^ab|^k|^$"}, true},
		{[]string{"a|b"}, true},
		{[]string{"ab|^k|ba$|^bk$"}, true},
		{[]string{"(^ab|(k)|b$)"}, true},
		{[]string{"^a", "kb", "ba$|^b"}, true},
		{[]string{"^Ab|K$|"}, true},
		{[]string{"()|^a"}, true},
		{[]string{"^(ab|k)"}, false},
		{[]string{"a^b|k"}, false},
		{[]string{"^a|b*"}, false},
		{[]string{"^a|é"}, false},
		{[]string{`(^a|b)\1`}, false},
	} {
		for _, flags := range []Flags{0, ICase, UTF8, ICase | UTF8} {
			re, err := CompileAll(test.exprs, flags|Extended)
			if err != nil {
				t.Fatal(err)
			}
			if got := re.texts != nil; got != test.ok {
				t.Fatalf("%q with flags %d: texts matcher %t, want %t", test.exprs, flags, got, test.ok)
			}
			for range 500 {
				var b strings.Builder
				for n := rng.Intn(5); n > 0; n-- {
					b.WriteString(parts[rng.Intn(len(parts))])
				}
				s := b.String()
				want := known(re.Find(s)) != nil
				if got := known(re.Match(s)); got != want {
					t.Errorf("%q with flags %d in %q: Match gives %v, Find %v", test.exprs, flags, s, got, want)
				}
				if got := known(re.MatchBytes([]byte(s))); got != want {
					t.Errorf("%q with flags %d in %q: MatchBytes gives %v, Find %v", test.exprs, flags, s, got, want)
				}
			}
		}
	}
	for _, flags := range []Flags{Line, Anchored, Word, NewlineAnchor} {
		re, err := Compile("^a|b$", flags|Extended)
		if err != nil {
			t.Fatal(err)
		}
		if re.texts != nil {
			t.Errorf("flags %d: a texts matcher", flags)
		}
	}
}
