package vercmp

import "testing"

// TestCompare checks orders that GNU ls -v gave on 2026-12-06.
func TestCompare(t *testing.T) {
	order := []string{".", "..", ".a", "a", "a1", "a2", "a10", "a10.tar.gz", "a11", "b~", "b", "b1"}
	for i := 0; i+1 < len(order); i++ {
		if c := Compare([]byte(order[i]), []byte(order[i+1])); c >= 0 {
			t.Errorf("Compare(%q, %q) = %d, want < 0", order[i], order[i+1], c)
		}
		if c := Compare([]byte(order[i+1]), []byte(order[i])); c <= 0 {
			t.Errorf("Compare(%q, %q) = %d, want > 0", order[i+1], order[i], c)
		}
	}
}
