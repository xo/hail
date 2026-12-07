package nproc

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applet/applettest"
)

// TestGolden runs the cases of nproc and compares the answers with GNU
// nproc. The cases cover what is the same on every host.
func TestGolden(t *testing.T) {
	applettest.Golden(t, Nproc)
}

// TestCounts holds what GNU nproc 9.12 printed on a host with 32
// processors, in place of the 8 usable and 16 installed here.
func TestCounts(t *testing.T) {
	sys := &applet.FixedSystem{Usable: 8, Installed: 16}
	tests := []struct {
		env  []string
		args []string
		want string
	}{
		{nil, nil, "8\n"},
		{nil, []string{"--all"}, "16\n"},
		{nil, []string{"--ignore=3"}, "5\n"},
		{nil, []string{"--ignore= 3"}, "5\n"},
		{nil, []string{"--ignore=+3"}, "5\n"},
		{nil, []string{"--ignore=100"}, "1\n"},
		{nil, []string{"--ignore=99999999999999999999"}, "1\n"},
		{nil, []string{"--all", "--ignore=2"}, "14\n"},
		{[]string{"OMP_NUM_THREADS=3"}, nil, "3\n"},
		{[]string{"OMP_NUM_THREADS=30"}, nil, "30\n"},
		{[]string{"OMP_NUM_THREADS= 3 ,4"}, nil, "3\n"},
		{[]string{"OMP_NUM_THREADS=3x"}, nil, "8\n"},
		{[]string{"OMP_NUM_THREADS=+3"}, nil, "8\n"},
		{[]string{"OMP_NUM_THREADS=0"}, nil, "8\n"},
		{[]string{"OMP_NUM_THREADS=99999999999999999999"}, nil, "18446744073709551615\n"},
		{[]string{"OMP_NUM_THREADS=3"}, []string{"--all"}, "16\n"},
		{[]string{"OMP_THREAD_LIMIT=2"}, nil, "2\n"},
		{[]string{"OMP_THREAD_LIMIT=0"}, nil, "8\n"},
		{[]string{"OMP_NUM_THREADS=30", "OMP_THREAD_LIMIT=12"}, nil, "12\n"},
	}
	for _, tc := range tests {
		var out bytes.Buffer
		inv := &applet.Invocation{
			Args: append([]string{"nproc"}, tc.args...), Stdin: strings.NewReader(""),
			Stdout: &out, Stderr: &out, Env: applet.Environ(tc.env),
			Host: applet.Host{System: sys}, Applet: "nproc",
		}
		Nproc.Run(context.Background(), inv)
		if out.String() != tc.want {
			t.Errorf("%q %q: got %q, want %q", tc.env, tc.args, out.String(), tc.want)
		}
	}
}
