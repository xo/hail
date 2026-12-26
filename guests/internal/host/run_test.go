//go:build !tinygo && !js && !wasip1

package host

import (
	"bytes"
	"testing"

	"github.com/xo/hail/applet"
)

// TestRefuse checks that a guest runs only as a process of its own.
func TestRefuse(t *testing.T) {
	var stderr bytes.Buffer
	inv := &applet.Invocation{Args: []string{"/usr/bin/perl"}, Stderr: &stderr}
	res, refused := Refuse(inv)
	if want := "perl: runs only as a process of its own\n"; !refused || res.Status != 126 || stderr.String() != want {
		t.Errorf("Refuse = %d, %v, message %q, want 126, true and %q", res.Status, refused, stderr.String(), want)
	}
	stderr.Reset()
	inv.Whole = true
	if _, refused := Refuse(inv); refused || stderr.Len() > 0 {
		t.Errorf("Refuse = %v, message %q, want false and none", refused, stderr.String())
	}
}

// TestExecutable checks the path that runs a guest again.
func TestExecutable(t *testing.T) {
	for _, test := range []struct {
		name   string
		args   []string
		direct bool
		want   string
	}{
		{"absolute", []string{"/usr/bin/perl", "-e", "1"}, true, "/usr/bin/perl"},
		{"relative", []string{"bin/perl"}, true, "/work/bin/perl"},
		{"option of hail", []string{"/usr/bin/perl"}, false, ""},
		{"no arguments", nil, true, ""},
	} {
		t.Run(test.name, func(t *testing.T) {
			inv := &applet.Invocation{Args: test.args, Direct: test.direct, Dir: "/work"}
			if got := Executable(inv); got != test.want {
				t.Errorf("Executable = %q, want %q", got, test.want)
			}
		})
	}
}
