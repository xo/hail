package argmatch

import "testing"

// TestMatch checks exact words, abbreviations, words with the same value,
// and an abbreviation of three words.
func TestMatch(t *testing.T) {
	words := []string{"never", "no", "none", "always", "auto"}
	values := []int{0, 0, 0, 1, 2}
	tests := []struct {
		arg  string
		vals []int
		exp  int
	}{
		{"never", values, 0},
		{"al", values, 3},
		{"n", values, 0},
		{"a", values, -2},
		{"x", values, -1},
		{"n", nil, -2},
		{"no", nil, 1},
	}
	for _, test := range tests {
		if got := Match(test.arg, words, test.vals); got != test.exp {
			t.Errorf("Match(%q) = %d, expected %d", test.arg, got, test.exp)
		}
	}
	// Three words that differ, all with the prefix: the third one must not
	// read values at -2.
	if got := Match("a", []string{"ab", "ac", "ad"}, []int{0, 1, 2}); got != -2 {
		t.Errorf("Match(a) = %d, expected -2", got)
	}
}
