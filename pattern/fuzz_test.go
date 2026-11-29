package pattern

import "testing"

// FuzzMatch checks that no pattern panics or hangs, and that a quoted text
// matches itself.
func FuzzMatch(f *testing.F) {
	for _, tt := range matchTests {
		f.Add(tt.pat, tt.s)
	}
	f.Add("@(@(@(@(@(@(@(@(a", "aaaaaaaa")
	f.Add("!(*(a|b)+(c))", "abcabcabc")
	f.Fuzz(func(t *testing.T, pat, s string) {
		if len(pat) > 64 || len(s) > 64 {
			return
		}
		for _, mode := range []Mode{0, ExtGlob, ExtGlob | NoCase} {
			p := Compile(pat, mode)
			p.Match(s)
			p.MatchPrefix(s, true)
			p.MatchSuffix(s, false)
			p.Find(s, 0)
			HasMeta(pat, mode)
			if !Compile(Quote(s), mode).Match(s) {
				t.Fatalf("Quote(%q) does not match itself", s)
			}
		}
	})
}
