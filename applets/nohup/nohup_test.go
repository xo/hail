package nohup

import (
	"bytes"
	"context"
	"io"
	"io/fs"
	"slices"
	"strings"
	"syscall"
	"testing"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applet/applettest"
	"github.com/xo/hail/applets/cat"
	"github.com/xo/hail/applets/internal/wrap"
	"github.com/xo/hail/applets/printf"
	"github.com/xo/hail/applets/truefalse"
	"github.com/xo/hail/vfs"
)

// programs are the programs that the cases of nohup run.
var programs = applettest.Programs{
	"true": truefalse.True, "false": truefalse.False, "printf": printf.Printf, "cat": cat.Cat,
}

// TestGolden runs the cases of nohup and compares the answers with GNU
// nohup.
func TestGolden(t *testing.T) {
	applettest.GoldenRunner(t, Nohup, "nohup", programs)
}

// recorder is a runner whose program writes "out" to its standard output
// and "err" to its standard error, and keeps its attributes and its
// standard input.
type recorder struct {
	attr  applet.ProcAttr
	stdin io.Reader
}

func (r *recorder) Run(ctx context.Context, inv *applet.Invocation, argv []string) (applet.Result, error) {
	return r.RunAttr(ctx, inv, argv, applet.ProcAttr{})
}

func (r *recorder) RunAttr(_ context.Context, inv *applet.Invocation, _ []string, attr applet.ProcAttr) (applet.Result, error) {
	r.attr, r.stdin = attr, inv.Stdin
	_, _ = io.WriteString(inv.Stdout, "out\n")
	_, _ = io.WriteString(inv.Stderr, "err\n")
	return applet.Exit(0), nil
}

// TestTerminals fakes a terminal on each set of the standard descriptors,
// and expects what GNU nohup 9.12 did with a pseudo-terminal on the same
// ones.
func TestTerminals(t *testing.T) {
	const appending = "nohup: appending output to 'nohup.out'\n"
	tests := []struct {
		name    string
		ttys    [3]bool
		home    string
		dirOut  bool
		stdout  string
		stderr  string
		outFile string
		status  int
	}{
		{"none", [3]bool{}, "", false, "out\n", "err\n", "", 0},
		{"all", [3]bool{true, true, true}, "", false, "", "nohup: ignoring input and appending output to 'nohup.out'\n", "out\nerr\n", 0},
		{"input", [3]bool{true, false, false}, "", false, "out\n", "nohup: ignoring input\nerr\n", "", 0},
		{"output", [3]bool{false, true, false}, "", false, "", appending + "err\n", "out\n", 0},
		{"error", [3]bool{false, false, true}, "", false, "out\nerr\n", "nohup: redirecting standard error to standard output\n", "", 0},
		{"input and error", [3]bool{true, false, true}, "", false, "out\nerr\n", "nohup: ignoring input and redirecting standard error to standard output\n", "", 0},
		{"output and error", [3]bool{false, true, true}, "", false, "", appending, "out\nerr\n", 0},
		{"home", [3]bool{false, true, false}, "/h", true, "",
			"nohup: failed to open 'nohup.out': Is a directory\nnohup: appending output to '/h/nohup.out'\nerr\n", "", 0},
		{"no home", [3]bool{false, true, false}, "", true, "",
			"nohup: failed to open 'nohup.out': Is a directory\n", "", 125},
		{"missing home", [3]bool{false, true, false}, "/none", true, "",
			"nohup: failed to open 'nohup.out': Is a directory\nnohup: failed to open '/none/nohup.out': No such file or directory\n", "", 125},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			mem := vfs.NewMem()
			for _, d := range []string{"w", "dev", "h"} {
				if err := mem.Mkdir(d, 0o755); err != nil {
					t.Fatal(err)
				}
			}
			if test.dirOut {
				if err := mem.Mkdir("w/nohup.out", 0o755); err != nil {
					t.Fatal(err)
				}
			}
			if f, err := mem.OpenFile("dev/null", vfs.O_WRONLY|vfs.O_CREATE, 0o666); err != nil {
				t.Fatal(err)
			} else {
				_ = f.Close()
			}
			var stdout, stderr bytes.Buffer
			env := applet.Environ{"LC_ALL=C"}
			if test.home != "" {
				env = append(env, "HOME="+test.home)
			}
			rec := &recorder{}
			inv := &applet.Invocation{
				Args: []string{"nohup", "prog"}, Stdin: strings.NewReader(""),
				Stdout: &stdout, Stderr: &stderr, FS: mem, Dir: "/w", Env: env,
				Umask: 0o077, Runner: rec, Applet: "nohup", Direct: true,
			}
			res := run(context.Background(), inv, func(fd int) bool { return test.ttys[fd] })
			if res.Status != test.status || stdout.String() != test.stdout || stderr.String() != test.stderr {
				t.Errorf("got %d, %q, %q; want %d, %q, %q", res.Status, stdout.String(), stderr.String(), test.status, test.stdout, test.stderr)
			}
			if test.status != 0 {
				return
			}
			if !slices.Equal(rec.attr.Ignore, []syscall.Signal{wrap.SIGHUP}) || !rec.attr.Replace {
				t.Errorf("attributes %+v", rec.attr)
			}
			if _, ok := rec.stdin.(*strings.Reader); ok == test.ttys[0] {
				t.Errorf("the input is %T", rec.stdin)
			}
			out := "w/nohup.out"
			if test.home != "" {
				out = "h/nohup.out"
			}
			b, err := mem.ReadFile(out)
			if test.ttys[1] {
				want := test.outFile
				if test.home != "" {
					want = "out\n"
				}
				fi, _ := fs.Stat(mem, out)
				if err != nil || string(b) != want || fi.Mode().Perm() != 0o600 {
					t.Errorf("%s holds %q, %v, mode %v", out, b, err, fi.Mode())
				}
			} else if err == nil {
				t.Errorf("%s was made", out)
			}
		})
	}
}

// TestNoRunner expects the status 126 where the build cannot run a
// program.
func TestNoRunner(t *testing.T) {
	var out bytes.Buffer
	inv := &applet.Invocation{Args: []string{"nohup", "x"}, Stdout: &out, Stderr: &out, Env: applet.Environ{"LC_ALL=C"}}
	res := run(context.Background(), inv, func(int) bool { return false })
	if res.Status != 126 || out.String() != "nohup: failed to run command 'x': This build cannot run a program\n" {
		t.Errorf("got %d, %q", res.Status, out.String())
	}
}
