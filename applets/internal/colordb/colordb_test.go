package colordb

import "testing"

func TestTermColors(t *testing.T) {
	tests := []struct {
		term string
		want bool
	}{
		{"xterm", true},
		{"xterm-256color", true},
		{"linux", true},
		{"screen.xterm", true},
		{"dumb", false},
		{"", false},
		{"none", false},
	}
	for _, test := range tests {
		if got := TermColors(test.term); got != test.want {
			t.Errorf("TermColors(%q) = %v, want %v", test.term, got, test.want)
		}
	}
}
