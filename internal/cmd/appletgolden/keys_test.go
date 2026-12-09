// The test starts sh through os/exec on a pseudo-terminal, which the
// recorder opens on Linux only.

//go:build linux && !tinygo

package main

import (
	"os/exec"
	"testing"

	"github.com/xo/hail/applet/applettest"
)

// TestKeys records cases that read keys from the terminal: the keys
// arrive one read at a time, and the end of the keys hangs up the
// terminal, so that a program that waits for more keys ends.
func TestKeys(t *testing.T) {
	if _, err := exec.LookPath("sh"); err != nil {
		t.Skip(err)
	}
	tests := []struct {
		name string
		term applettest.Terminal
		want string
	}{
		{
			name: "one key at a time",
			// stty reads the settings of the terminal on its standard
			// input, so the script reads from its standard error.
			term: applettest.Terminal{Stdout: true, Stderr: true, Keys: []string{"ab", "c\n", "q"}},
			want: "[ab][c\n][q]",
		},
		{
			name: "the end of the keys",
			term: applettest.Terminal{Stdin: true, Stdout: true, Stderr: true, Keys: []string{"x\n"}},
			want: "got x\n",
		},
	}
	scripts := map[string]string{
		"one key at a time":   `exec 0<&2; stty raw -echo; for i in 1 2 3; do printf '['; dd bs=16 count=1 2>/dev/null; printf ']'; done`,
		"the end of the keys": `read a; echo "got $a"; read b; echo "end $b"`,
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			c := &applettest.Case{
				Name:     test.name,
				Args:     []string{"sh", "-c", scripts[test.name]},
				Terminal: &test.term,
			}
			a, err := runCase(c)
			if err != nil {
				t.Fatal(err)
			}
			if a.Stdout != test.want {
				t.Errorf("stdout = %q, want %q", a.Stdout, test.want)
			}
		})
	}
}
