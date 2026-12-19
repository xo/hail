package column

import (
	"slices"
	"testing"

	"github.com/xo/hail/applet/applettest"
)

// TestGolden runs the cases of column and compares the answers with column
// of util-linux.
func TestGolden(t *testing.T) {
	applettest.Golden(t, Column)
}

// TestWrapText checks the parts of a wrapped cell.
func TestWrapText(t *testing.T) {
	tests := []struct {
		s    string
		w    int
		want []string
	}{
		{"abcdef", 2, []string{"ab", "cd", "ef"}},
		{"abcde", 2, []string{"ab", "cd", "e"}},
		{"中文字", 3, []string{"中", "文", "字"}},
		{"中文", 1, []string{"中", "文"}},
		{"", 3, []string{""}},
	}
	for _, tt := range tests {
		if got := wrapText(tt.s, tt.w); !slices.Equal(got, tt.want) {
			t.Errorf("wrapText(%q, %d) = %q, want %q", tt.s, tt.w, got, tt.want)
		}
	}
}

// TestTruncate checks the start of a cut cell.
func TestTruncate(t *testing.T) {
	tests := []struct {
		s    string
		w    int
		want string
	}{
		{"abcdef", 3, "abc"},
		{"ab", 3, "ab"},
		{"中文", 3, "中"},
		{"中文", 1, ""},
	}
	for _, tt := range tests {
		if got := truncate(tt.s, tt.w); got != tt.want {
			t.Errorf("truncate(%q, %d) = %q, want %q", tt.s, tt.w, got, tt.want)
		}
	}
}
