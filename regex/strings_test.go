package regex

import (
	"math/rand"
	"strings"
	"testing"
)

// TestMatchStrings checks that Match and MatchBytes, which find a list of
// strings with the automaton of Aho and Corasick, agree with Find. The
// lists hold strings that are prefixes and suffixes of each other, and
// an empty string.
func TestMatchStrings(t *testing.T) {
	rng := rand.New(rand.NewSource(1))
	parts := []string{"a", "A", "b", "B", "k", "K", "\xff"}
	lists := [][]string{
		{"ab", "b"},
		{"abab", "ba", "bb"},
		{"aab", "ab", "b", "kk"},
		{"Ab", "BA"},
		{"a", ""},
		{"abba", "bab", "aaa", "kab", "bk"},
	}
	for _, list := range lists {
		for _, flags := range []Flags{Fixed, Fixed | ICase, Fixed | UTF8, Fixed | ICase | UTF8, Extended} {
			re, err := CompileAll(list, flags)
			if err != nil {
				t.Fatal(err)
			}
			if re.strs == nil {
				t.Fatalf("%q with flags %d: no strings matcher", list, flags)
			}
			for range 500 {
				var b strings.Builder
				for n := rng.Intn(10); n > 0; n-- {
					b.WriteString(parts[rng.Intn(len(parts))])
				}
				s := b.String()
				want := known(re.Find(s)) != nil
				if got := known(re.Match(s)); got != want {
					t.Errorf("%q with flags %d in %q: Match gives %v, Find %v", list, flags, s, got, want)
				}
				if got := known(re.MatchBytes([]byte(s))); got != want {
					t.Errorf("%q with flags %d in %q: MatchBytes gives %v, Find %v", list, flags, s, got, want)
				}
			}
		}
	}
}

// TestMatchWord checks that Match and MatchBytes, which find a string with
// the flag Word without a matcher, agree with Find.
func TestMatchWord(t *testing.T) {
	rng := rand.New(rand.NewSource(1))
	parts := []string{"a", "A", "b", "_", "1", " ", "-", "é", "\xff"}
	for _, expr := range []string{"a", "ab", "aa", "a b", "-a", "A_"} {
		for _, flags := range []Flags{Word, Word | ICase, Word | UTF8, Word | ICase | UTF8, Word | Fixed} {
			re, err := Compile(expr, flags)
			if err != nil {
				t.Fatal(err)
			}
			if !re.isWordLit {
				t.Fatalf("%q with flags %d: not read as a string", expr, flags)
			}
			for range 500 {
				var b strings.Builder
				for n := rng.Intn(10); n > 0; n-- {
					b.WriteString(parts[rng.Intn(len(parts))])
				}
				s := b.String()
				want := known(re.Find(s)) != nil
				if got := known(re.Match(s)); got != want {
					t.Errorf("%q with flags %d in %q: Match gives %v, Find %v", expr, flags, s, got, want)
				}
				if got := known(re.MatchBytes([]byte(s))); got != want {
					t.Errorf("%q with flags %d in %q: MatchBytes gives %v, Find %v", expr, flags, s, got, want)
				}
			}
		}
	}
}
