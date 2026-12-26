package client

import "testing"

func TestTerminalName(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		vars         []string
		system, want string
	}{
		{nil, "windows", "xterm-256color"},
		{[]string{"TERM="}, "windows", "xterm-256color"},
		{[]string{"TERM=vt100"}, "windows", "vt100"},
		{nil, "linux", ""},
		{[]string{"TERM=screen"}, "linux", "screen"},
	} {
		if got := terminalName(test.vars, test.system); got != test.want {
			t.Errorf("%q on %s: expected %q, got: %q", test.vars, test.system, test.want, got)
		}
	}
}
