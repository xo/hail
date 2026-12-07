package nice

import (
	"bytes"
	"context"
	"errors"
	"testing"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applet/applettest"
	"github.com/xo/hail/applets/cat"
	"github.com/xo/hail/applets/internal/wrap/wraptest"
	"github.com/xo/hail/applets/printf"
	"github.com/xo/hail/applets/truefalse"
)

// runner runs the programs of the cases as a user that is not root.
var runner = wraptest.User{Programs: applettest.Programs{
	"true": truefalse.True, "false": truefalse.False, "printf": printf.Printf, "cat": cat.Cat,
}}

// TestGolden runs the cases of nice and compares the answers with GNU nice.
func TestGolden(t *testing.T) {
	applettest.GoldenRunner(t, Nice, "nice", runner)
}

// prio is a part Priority with one niceness.
type prio int

func (p prio) Priority(which, who int) (int, error) {
	if which != applet.PrioProcess || who != 0 {
		return 0, errors.ErrUnsupported
	}
	return int(p), nil
}

func (p prio) SetPriority(int, int, int) error {
	return errors.ErrUnsupported
}

// TestNiceness prints the niceness from a fake host.
func TestNiceness(t *testing.T) {
	for _, test := range []struct {
		host   applet.Host
		out    string
		status int
	}{
		{applet.Host{Priority: prio(-7)}, "-7\n", 0},
		{applet.Host{}, "nice: cannot get niceness: Unsupported operation\n", 125},
	} {
		var out bytes.Buffer
		inv := &applet.Invocation{Args: []string{"nice"}, Stdout: &out, Stderr: &out, Env: applet.Environ{"LC_ALL=C"}, Host: test.host}
		if res := Nice.Run(context.Background(), inv); res.Status != test.status || out.String() != test.out {
			t.Errorf("got %d, %q; want %d, %q", res.Status, out.String(), test.status, test.out)
		}
	}
}

// TestOldForms rewrites the old forms of an adjustment up to the first
// operand.
func TestOldForms(t *testing.T) {
	for _, test := range []struct{ in, want []string }{
		{[]string{"nice", "-5", "x", "-3"}, []string{"nice", "-n5", "x", "-3"}},
		{[]string{"nice", "--5", "-+2", "x"}, []string{"nice", "-n-5", "-n+2", "x"}},
		{[]string{"nice", "-n", "-5", "-3"}, []string{"nice", "-n", "-5", "-n3"}},
		{[]string{"nice", "--adj", "-5", "-3"}, []string{"nice", "--adj", "-5", "-n3"}},
		{[]string{"nice", "--", "-5"}, []string{"nice", "--", "-5"}},
	} {
		if got := oldForms(test.in); !equal(got, test.want) {
			t.Errorf("%q: got %q, want %q", test.in, got, test.want)
		}
	}
}

// equal reports whether a and b hold the same strings.
func equal(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
