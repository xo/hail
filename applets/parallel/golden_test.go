package parallel_test

import (
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applet/applettest"
	"github.com/xo/hail/applets/internal/moreutils/moretest"
	"github.com/xo/hail/applets/parallel"
)

// TestGolden runs the cases of parallel and compares the answers with GNU
// parallel. The jobs run in the shell of hail.
func TestGolden(t *testing.T) {
	golden(t, parallel.Parallel, "parallel")
}

// golden runs the cases of the file name with the applet cmd.
func golden(t *testing.T, cmd *applet.Command, name string) {
	t.Helper()
	const root = "../.."
	cases, err := applettest.ReadCases(root, name)
	if err != nil {
		t.Fatal(err)
	}
	goldens, err := applettest.ReadGoldens(root, name)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range cases.Cases {
		t.Run(c.Name, func(t *testing.T) {
			i := slices.IndexFunc(goldens.Cases, func(a applettest.Answer) bool { return a.Name == c.Name })
			if i < 0 {
				t.Fatalf("no answer: record the answers with go run ./internal/cmd/appletgolden %s", name)
			}
			if c.Skip != "" {
				t.Skip(c.Skip)
			}
			if why := c.SkipOS[runtime.GOOS]; why != "" {
				t.Skip(why)
			}
			got, err := applettest.RunWith(cmd, &c, moretest.Runner{})
			if err != nil {
				t.Fatal(err)
			}
			want := goldens.Cases[i]
			want.Stderr = withoutCrash(want.Stderr)
			applettest.Compare(t, &c, got, &want)
		})
	}
}

// withoutCrash removes the lines that glibc writes. GNU parallel starts each
// job of --pipe through a small program in perl, and the perl 5.44 of the
// recorder ends with an error of the memory there, after it passed all data.
func withoutCrash(s string) string {
	var b strings.Builder
	for line := range strings.Lines(s) {
		if line != "free(): invalid pointer\n" && line != "double free or corruption (out)\n" {
			b.WriteString(line)
		}
	}
	return b.String()
}

// TestGoldenSem runs the cases of sem.
func TestGoldenSem(t *testing.T) {
	golden(t, parallel.Sem, "sem")
}

// TestUsage gives options that are wrong or that hail does not have. No
// golden file holds these answers, because the reference then writes its
// help, which is under the GPL.
func TestUsage(t *testing.T) {
	for _, tt := range []struct {
		args []string
		want string
	}{
		{[]string{"--nosuch", "echo", ":::", "1"}, "parallel: Unknown option: nosuch\nTry 'parallel --help' for more information.\n"},
		{[]string{"-S", "host", "echo", ":::", "1"}, "hail runs jobs on this computer only"},
		{[]string{"--tmux", "echo", ":::", "1"}, "parallel: Error: hail does not have the option --tmux: start hail tmux and run parallel in it\n"},
	} {
		res, out, errs := moretest.Run(t.Context(), parallel.Parallel, moretest.Tree(t), tt.args...)
		if res.Status != 255 || out != "" || !strings.Contains(errs, tt.want) {
			t.Errorf("parallel %q = %d, %q, %q, want 255 with %q", tt.args, res.Status, out, errs, tt.want)
		}
	}
}
