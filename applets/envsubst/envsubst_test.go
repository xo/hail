package envsubst

import (
	"slices"
	"testing"

	"github.com/xo/hail/applet/applettest"
)

// TestGolden runs the cases of envsubst and compares the answers with
// envsubst of GNU gettext-runtime.
func TestGolden(t *testing.T) {
	applettest.Golden(t, Envsubst)
}

// TestNames checks the names that a shell format refers to.
func TestNames(t *testing.T) {
	tests := []struct {
		format string
		want   []string
	}{
		{"", nil},
		{"$A", []string{"A"}},
		{"${A}$B", []string{"A", "B"}},
		{"$A$A", []string{"A", "A"}},
		{"${A $B", []string{"B"}},
		{"$1 $_x9 ${}", []string{"_x9"}},
		{"$$A", []string{"A"}},
		{"${A:-x}", nil},
	}
	for _, test := range tests {
		if got := Names(test.format); !slices.Equal(got, test.want) {
			t.Errorf("Names(%q) = %q, want %q", test.format, got, test.want)
		}
	}
}
