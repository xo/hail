package split

import (
	"context"
	"fmt"
	"io"
	"strings"
	"syscall"
	"testing"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applet/applettest"
)

// TestGolden runs the cases of split and compares the answers with GNU
// split.
func TestGolden(t *testing.T) {
	applettest.Golden(t, Split)
}

// runCase runs split on the case c, with the runner runner, and fails the test
// t on an error of the run.
func runCase(t *testing.T, c *applettest.Case, runner applet.Runner) *applettest.Answer {
	t.Helper()
	got, err := applettest.RunWith(Split, c, runner)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

// fileData returns the data of each file of the answer a, by path.
func fileData(a *applettest.Answer) map[string]string {
	m := make(map[string]string)
	for _, f := range a.Files {
		m[f.Path] = f.Data
	}
	return m
}

// fakeShell is a shell for --filter: it writes $FILE, a colon and its
// standard input, and exits with the status in $STATUS.
var fakeShell = &applet.Command{Name: "sh", Run: func(_ context.Context, inv *applet.Invocation) applet.Result {
	if len(inv.Args) != 3 || inv.Args[1] != "-c" {
		return applet.Exit(2)
	}
	buf, _ := io.ReadAll(inv.Stdin)
	fmt.Fprintf(inv.Stdout, "%s:%s", inv.Env.Get("FILE"), buf)
	if inv.Env.Get("STATUS") == "kill" {
		return applet.Killed(syscall.SIGKILL)
	}
	if inv.Env.Get("STATUS") != "" {
		return applet.Exit(3)
	}
	return applet.Exit(0)
}}

// TestFilter runs --filter through a runner, as GNU split runs the shell.
func TestFilter(t *testing.T) {
	progs := applettest.Programs{"sh": fakeShell}
	c := &applettest.Case{
		Name:  "filter",
		Args:  []string{"split", "-l", "1", "--verbose", "--filter=x", "f"},
		Env:   []string{"SHELL=sh"},
		Files: []applettest.File{{Path: "f", Data: "1\n2\n"}},
	}
	got := runCase(t, c, progs)
	if want := "executing with FILE=xaa\nxaa:1\nexecuting with FILE=xab\nxab:2\n"; got.Stdout != want || got.Status != 0 {
		t.Errorf("stdout = %q, status %d, want %q", got.Stdout, got.Status, want)
	}
	if _, ok := fileData(got)["xaa"]; ok {
		t.Errorf("a filter made the file xaa")
	}
	c.Env = append(c.Env, "STATUS=1")
	got = runCase(t, c, progs)
	if want := "split: with FILE=xaa, exit 3 from command: x\n"; got.Stderr != want || got.Status != 3 {
		t.Errorf("stderr = %q, status %d, want %q and 3", got.Stderr, got.Status, want)
	}
	c.Env[1] = "STATUS=kill"
	got = runCase(t, c, progs)
	if want := "split: with FILE=xaa, signal KILL from command: x\n"; got.Stderr != want || got.Status != 137 {
		t.Errorf("stderr = %q, status %d, want %q and 137", got.Stderr, got.Status, want)
	}
	c.Env = []string{"SHELL=nosh"}
	got = runCase(t, c, progs)
	if want := "split: failed to run command: \"nosh -c x\": No such file or directory\n"; got.Stderr != want || got.Status != 1 {
		t.Errorf("stderr = %q, status %d, want %q and 1", got.Stderr, got.Status, want)
	}
}

// TestFewBytes cuts an input of fewer bytes than chunks into chunks of
// lines. GNU split 9.12 makes files without end there.
func TestFewBytes(t *testing.T) {
	c := &applettest.Case{
		Name:  "few",
		Args:  []string{"split", "-n", "l/4", "f"},
		Files: []applettest.File{{Path: "f", Data: "a\n"}},
	}
	got := fileData(runCase(t, c, nil))
	want := map[string]string{"f": "a\n", "xaa": "a\n", "xab": "", "xac": "", "xad": ""}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("files = %v, want %v", got, want)
	}
	c.Args = []string{"split", "-e", "-n", "l/4", "f"}
	got = fileData(runCase(t, c, nil))
	want = map[string]string{"f": "a\n", "xaa": "a\n"}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("with -e, files = %v, want %v", got, want)
	}
}

// TestNames checks the names past "yz" and a name with a tab.
func TestNames(t *testing.T) {
	var b strings.Builder
	for i := range 680 {
		fmt.Fprintf(&b, "%d\n", i)
	}
	c := &applettest.Case{Name: "names", Args: []string{"split", "-l", "1"}, Stdin: b.String()}
	got := fileData(runCase(t, c, nil))
	for name, want := range map[string]string{"xyz": "649\n", "xzaaa": "650\n", "xzaad": "653\n"} {
		if got[name] != want {
			t.Errorf("%s = %q, want %q", name, got[name], want)
		}
	}
	c = &applettest.Case{Name: "tab", Args: []string{"split", "--verbose", "-", "t\tb"}, Stdin: "a\n"}
	if a := runCase(t, c, nil); a.Stdout != "creating file 't'$'\\t''baa'\n" {
		t.Errorf("stdout = %q", a.Stdout)
	}
}

// TestSpool cuts a stream too large for memory into chunks, through a
// temporary file under TMPDIR, and removes the file.
func TestSpool(t *testing.T) {
	data := strings.Repeat("0123456789abcde\n", (spoolMemory+4096)/16)
	c := &applettest.Case{
		Name:  "spool",
		Args:  []string{"split", "-n", "l/2"},
		Env:   []string{"TMPDIR=/w/tmp"},
		Stdin: data,
		Files: []applettest.File{{Path: "tmp", Dir: true}},
	}
	a := runCase(t, c, nil)
	got := fileData(a)
	if a.Status != 0 || got["xaa"]+got["xab"] != data || len(got["xaa"]) != len(data)/2 {
		t.Errorf("status %d, stderr %q, sizes %d and %d", a.Status, a.Stderr, len(got["xaa"]), len(got["xab"]))
	}
	for _, f := range a.Files {
		if strings.HasPrefix(f.Path, "tmp/") {
			t.Errorf("the temporary file %s is left", f.Path)
		}
	}
}
