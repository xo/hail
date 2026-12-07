package find

import (
	"testing"

	"github.com/xo/hail/pattern"
)

// TestGlobMatcher checks that the short path for a pattern of plain
// characters and "*" gives the answers of pattern.Match.
func TestGlobMatcher(t *testing.T) {
	pats := []string{"", "*", "**", "a", "*7*", "a*", "*a", "a*b", "a*b*c", "*ab*ab*", "x*x", ".*", "*.go", "\xff*", "é*"}
	texts := []string{"", "a", "7", "ab", "a7b", "abab", "aab", "abcab", "x", "xx", "xax", ".hidden", "main.go", "\xffz", "é", "éa", "\xe9", "abxbc"}
	for _, mode := range []pattern.Mode{0, pattern.UTF8} {
		for _, p := range pats {
			m := globMatcher(p, mode)
			for _, s := range texts {
				if got, want := m(s), pattern.Match(p, s, mode); got != want {
					t.Errorf("mode %d: %q on %q = %v, want %v", mode, p, s, got, want)
				}
			}
		}
	}
}
