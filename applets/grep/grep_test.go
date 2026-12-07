package grep

import (
	"reflect"
	"testing"

	"github.com/xo/hail/applet/applettest"
)

// TestGolden runs the cases of grep and compares the answers with GNU grep.
func TestGolden(t *testing.T) {
	applettest.Golden(t, Grep)
}

// TestObsolete runs the cases of egrep and fgrep.
func TestObsolete(t *testing.T) {
	applettest.Golden(t, Egrep)
	applettest.Golden(t, Fgrep)
}

// TestDigitContext checks how the digits of -NUM become --context.
func TestDigitContext(t *testing.T) {
	for _, tt := range []struct {
		in, want []string
	}{
		{[]string{"-12", "x"}, []string{"--context=12", "x"}},
		{[]string{"-1n2"}, []string{"--context=1", "-n", "--context=2"}},
		{[]string{"-e1", "-e", "-2"}, []string{"-e1", "-e", "-2"}},
		{[]string{"-A", "3", "-5"}, []string{"-A", "3", "--context=5"}},
		{[]string{"--regexp", "-1", "--", "-2"}, []string{"--regexp", "-1", "--", "-2"}},
		{[]string{"--reg", "-1"}, []string{"--reg", "-1"}},
		{[]string{"-n3v"}, []string{"-n", "--context=3", "-v"}},
	} {
		if got := digitContext(tt.in); !reflect.DeepEqual(got, tt.want) {
			t.Errorf("digitContext(%q) = %q, want %q", tt.in, got, tt.want)
		}
	}
}
