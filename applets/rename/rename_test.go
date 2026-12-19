package rename

import (
	"testing"

	"github.com/xo/hail/applet/applettest"
)

// TestGolden runs the cases of rename and compares the answers with rename
// of util-linux.
func TestGolden(t *testing.T) {
	applettest.Golden(t, Rename)
}

// TestReplace checks the replacement in a name.
func TestReplace(t *testing.T) {
	tests := []struct {
		from, to, name string
		all, last      bool
		want           string
		ok             bool
	}{
		{"a", "X", "banana", false, false, "bXnana", true},
		{"a", "X", "banana", false, true, "bananX", true},
		{"a", "X", "banana", true, false, "bXnXnX", true},
		{"aa", "X", "aaaa", true, false, "XX", true},
		{"", "-", "ab", true, false, "-a-b-", true},
		{"", "p", "ab", false, false, "pab", true},
		{"d", "X", "d/d", false, false, "d/X", true},
		{"d/", "X/", "d/d", false, false, "X/d", true},
		{"dir", "top", "dir//", false, false, "top", true},
		{"z", "y", "a", false, false, "a", false},
		{"a", "a", "a", false, false, "a", false},
	}
	for _, tt := range tests {
		r := &renamer{from: tt.from, to: tt.to, all: tt.all, last: tt.last}
		_, got, ok := r.replace(tt.name)
		if got != tt.want || ok != tt.ok {
			t.Errorf("replace %q %q in %q = %q %v, want %q %v", tt.from, tt.to, tt.name, got, ok, tt.want, tt.ok)
		}
	}
}
