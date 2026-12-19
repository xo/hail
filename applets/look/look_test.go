package look

import (
	"bufio"
	"strings"
	"testing"

	"github.com/xo/hail/applet/applettest"
)

// TestGolden runs the cases of look and compares the answers with look of
// util-linux.
func TestGolden(t *testing.T) {
	applettest.Golden(t, Look)
}

// TestLook checks the search on files of many sizes, against a scan of
// each line.
func TestLook(t *testing.T) {
	for n := range 40 {
		var lines []string
		for i := range n {
			lines = append(lines, string(rune('a'+i%26))+strings.Repeat("x", i/26))
		}
		data := strings.Join(lines, "\n") + "\n"
		for _, key := range []string{"a", "b", "m", "z", "ax", "bx", "zz", "0"} {
			var want strings.Builder
			for _, l := range lines {
				if strings.HasPrefix(l, key) {
					want.WriteString(l + "\n")
				}
			}
			if want.Len() > 0 && !sorted(lines) {
				continue
			}
			var got strings.Builder
			out := bufio.NewWriter(&got)
			l := &looker{key: key, buf: []byte(data)}
			found := l.look(out)
			out.Flush()
			if sorted(lines) && got.String() != want.String() {
				t.Errorf("n %d key %q: got %q, want %q", n, key, got.String(), want.String())
			}
			if found != (got.Len() > 0) {
				t.Errorf("n %d key %q: found %v with output %q", n, key, found, got.String())
			}
		}
	}
}

// sorted reports whether the lines are in the order of their bytes.
func sorted(lines []string) bool {
	for i := 1; i < len(lines); i++ {
		if lines[i-1] > lines[i] {
			return false
		}
	}
	return true
}
