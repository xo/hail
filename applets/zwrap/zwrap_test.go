package zwrap

import (
	"bytes"
	"compress/gzip"
	"context"
	"fmt"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applet/applettest"
	"github.com/xo/hail/vfs"
)

// TestGolden checks the answers of the applets against the recorded answers
// of the references.
func TestGolden(t *testing.T) {
	for _, cmd := range []*applet.Command{
		Zgrep, Zegrep, Zfgrep, Zcmp, Zdiff, Zless, Zmore, Zforce, Znew,
		Bzgrep, Bzcmp, Bzdiff, Bzless, Bzmore,
		Xzgrep, Xzegrep, Xzfgrep, Xzcmp, Xzdiff, Xzless, Xzmore,
	} {
		t.Run(cmd.Name, func(t *testing.T) { applettest.Golden(t, cmd) })
	}
}

// file is a file of a case.
type file struct{ path, data string }

// answerOf runs cmd with the arguments args in a folder with the files.
func answerOf(t *testing.T, cmd *applet.Command, args []string, files ...file) *applettest.Answer {
	t.Helper()
	c := &applettest.Case{Name: "case", Args: args}
	for _, f := range files {
		c.Files = append(c.Files, applettest.File{Path: f.path, Data: f.data})
	}
	a, err := applettest.Run(cmd, c)
	if err != nil {
		t.Fatal(err)
	}
	return a
}

// pack returns data in the format of gzip.
func pack(t *testing.T, data string) string {
	t.Helper()
	var b bytes.Buffer
	w := gzip.NewWriter(&b)
	if _, err := io.WriteString(w, data); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return b.String()
}

// zText and zPacked hold the same text, plain and as compress writes it.
const (
	zText   = "one\ntwo\n"
	zPacked = "\x1f\x9d\x90\x6f\xdc\x94\x51\x40\xe7\xce\x1b\x05"
)

// TestVersion runs each applet with --version.
func TestVersion(t *testing.T) {
	for _, tt := range []struct {
		cmd  *applet.Command
		want string
	}{
		{Zgrep, "zgrep (gzip) 1.15"}, {Zegrep, "zgrep (gzip) 1.15"}, {Zcmp, "zcmp (gzip) 1.15"}, {Zdiff, "zdiff (gzip) 1.15"},
		{Zless, "zless (gzip) 1.15"}, {Zmore, "zmore (gzip) 1.15"}, {Zforce, "zforce (gzip) 1.15"}, {Znew, "znew (gzip) 1.15"},
		{Xzgrep, "xzgrep (XZ Utils) 5.8.5"}, {Xzdiff, "xzdiff (XZ Utils) 5.8.5"}, {Xzless, "xzless (XZ Utils) 5.8.5"}, {Xzmore, "xzmore (XZ Utils) 5.8.5"},
		{Bzgrep, "bzgrep (bzip2) 1.0.8"}, {Bzdiff, "bzdiff (bzip2) 1.0.8"}, {Bzless, "bzless (bzip2) 1.0.8"},
	} {
		a := answerOf(t, tt.cmd, []string{tt.cmd.Name, "--version"})
		if line, _, _ := strings.Cut(a.Stdout, "\n"); line != tt.want || a.Status != 0 {
			t.Errorf("%s --version: %q, status %d, want %q", tt.cmd.Name, line, a.Status, tt.want)
		}
		if a := answerOf(t, tt.cmd, []string{tt.cmd.Name, "--help"}); !strings.Contains(a.Stdout, "\n  "+strings.Replace(tt.cmd.Name, "zegrep", "zgrep", 1)+" [OPTION]... ") || a.Status != 0 {
			t.Errorf("%s --help: %q, status %d", tt.cmd.Name, a.Stdout, a.Status)
		}
	}
}

// TestFlagsAfterFiles gives flags after the pattern, which the scripts take
// too where the variable POSIXLY_CORRECT is not set. bash sets it when it
// runs as sh, so the recorded answers cannot show it.
func TestFlagsAfterFiles(t *testing.T) {
	z := pack(t, zText)
	for _, tt := range []struct {
		cmd  *applet.Command
		args []string
		want string
	}{
		{Zgrep, []string{"zgrep", "one", "a.gz", "-c"}, "1\n"},
		{Zgrep, []string{"zgrep", "one", "a.gz", "a", "-h"}, "one\none\n"},
		{Zgrep, []string{"zgrep", "one", "--", "--a.gz"}, "one\n"},
		{Xzgrep, []string{"xzgrep", "one", "a.gz", "-c"}, "1\n"},
	} {
		a := answerOf(t, tt.cmd, tt.args, file{"a.gz", z}, file{"a", zText}, file{"--a.gz", z})
		if a.Stdout != tt.want || a.Status != 0 || a.Stderr != "" {
			t.Errorf("%q: %q, %q, status %d, want %q", tt.args, a.Stdout, a.Stderr, a.Status, tt.want)
		}
	}
}

// TestZnew compresses .Z files again. The golden cases cannot hold the
// compressed bytes (D63).
func TestZnew(t *testing.T) {
	for _, flags := range [][]string{nil, {"-t"}, {"-9"}, {"-t", "-v9"}, {"-K"}} {
		args := append(append([]string{"znew"}, flags...), "a.Z")
		a := answerOf(t, Znew, args, file{"a.Z", zPacked})
		if a.Status != 0 || a.Stdout != "" || len(a.Files) != 1 || a.Files[0].Path != "a.gz" {
			t.Errorf("%q: %+v", args, a)
			continue
		}
		r, err := gzip.NewReader(strings.NewReader(a.Files[0].Data))
		if err != nil {
			t.Fatal(err)
		}
		if b, err := io.ReadAll(r); err != nil || string(b) != zText {
			t.Errorf("%q: %q, %v", args, b, err)
		}
	}
}

// TestBzdiff compares files that the script bzdiff cannot, because it splits
// names at spaces, and files whose message in the script names a temporary
// file.
func TestBzdiff(t *testing.T) {
	const (
		two   = "\x42\x5a\x68\x39\x31\x41\x59\x26\x53\x59\xa7\x14\x2b\x77\x00\x00\x02\xc1\x80\x00\x10\x02\x01\x84\x80\x20\x00\x21\x80\x0c\x02\x38\xf5\x1b\x8b\xb9\x22\x9c\x28\x48\x53\x8a\x15\xbb\x80"
		three = "\x42\x5a\x68\x39\x31\x41\x59\x26\x53\x59\x16\xd6\x19\xab\x00\x00\x03\xc1\x80\x00\x10\x02\x41\x94\x00\x20\x00\x31\x0c\x01\x0d\x31\xa8\xb5\xd0\xa2\xf1\x77\x24\x53\x85\x09\x01\x6d\x61\x9a\xb0"
	)
	files := []file{{"x y.bz2", two}, {"b.bz2", three}, {"x y", "one\ntwo\n"}}
	for _, tt := range []struct {
		args   []string
		stdout string
		status int
	}{
		{[]string{"bzcmp", "x y.bz2"}, "", 0},
		{[]string{"bzcmp", "x y.bz2", "x y"}, "", 0},
		{[]string{"bzcmp", "x y.bz2", "b.bz2"}, "- /dev/fd/5 differ: char 6, line 2\n", 1},
	} {
		a := answerOf(t, Bzcmp, tt.args, files...)
		if a.Stdout != tt.stdout || a.Status != tt.status || a.Stderr != "" {
			t.Errorf("%q: %q, %q, status %d, want %q, %d", tt.args, a.Stdout, a.Stderr, a.Status, tt.stdout, tt.status)
		}
	}
}

// TestLongFile runs the wrappers on a file that no pipe holds as a whole.
func TestLongFile(t *testing.T) {
	var b strings.Builder
	for i := range 60000 {
		fmt.Fprintln(&b, "line", i)
	}
	text := b.String()
	files := []file{{"a.gz", pack(t, text)}, {"b.gz", pack(t, "x\n"+text)}, {"c.gz", pack(t, text+"x\n")}, {"a", text}}
	for _, tt := range []struct {
		cmd    *applet.Command
		args   []string
		stdout string
		status int
	}{
		{Zgrep, []string{"zgrep", "-c", "line", "a.gz"}, "60000\n", 0},
		{Zgrep, []string{"zgrep", "-m1", "line", "a.gz"}, "line 0\n", 0},
		{Zgrep, []string{"zgrep", "-q", "line", "a.gz"}, "", 0},
		{Zcmp, []string{"zcmp", "a.gz"}, "", 0},
		{Zcmp, []string{"zcmp", "a.gz", "a.gz"}, "", 0},
		// gzip ends by SIGPIPE, and the script reports that as trouble.
		{Zcmp, []string{"zcmp", "a.gz", "b.gz"}, "/dev/fd/5 - differ: char 1, line 1\n", 2},
		{Xzcmp, []string{"xzcmp", "a.gz", "b.gz"}, "/dev/fd/5 - differ: char 1, line 1\n", 1},
		{Zdiff, []string{"zdiff", "a.gz", "c.gz"}, "60000a60001\n> x\n", 1},
		{Zless, []string{"zless", "a.gz"}, text, 0},
		{Zmore, []string{"zmore", "a.gz"}, text, 0},
	} {
		a := answerOf(t, tt.cmd, tt.args, files...)
		if a.Stdout != tt.stdout || a.Status != tt.status || a.Stderr != "" {
			t.Errorf("%q: %.80q, %q, status %d, want %.80q, %d", tt.args, a.Stdout, a.Stderr, a.Status, tt.stdout, tt.status)
		}
	}
}

// TestNoDecompressor reads a file that needs a program that is not there.
func TestNoDecompressor(t *testing.T) {
	a := answerOf(t, Xzgrep, []string{"xzgrep", "x", "a.lzo"}, file{"a.lzo", "x\n"})
	if a.Status < 2 || !strings.Contains(a.Stderr, "lzop") {
		t.Errorf("status %d, %q", a.Status, a.Stderr)
	}
}

// TestPrefixer writes lines in parts.
func TestPrefixer(t *testing.T) {
	var out bytes.Buffer
	p := &prefixer{out: &out, prefix: "f:"}
	for _, s := range []string{"a", "b\nc", "\n", "\nd"} {
		if _, err := io.WriteString(p, s); err != nil {
			t.Fatal(err)
		}
	}
	if want := "f:ab\nf:c\nf:\nf:d"; out.String() != want {
		t.Errorf("got %q, want %q", &out, want)
	}
}

// TestKeys answers the question of xzmore before the second file with one
// key of a terminal.
func TestKeys(t *testing.T) {
	const wait = 30 * time.Second
	for _, tt := range []struct {
		key  string
		want int
	}{{"q", 1}, {"e", 1}, {"s", 1}, {"x", 2}} {
		mem := vfs.NewMem()
		if err := mem.Mkdir("w", 0o755); err != nil {
			t.Fatal(err)
		}
		if err := applettest.MakeTree(mem, "w", []applettest.File{{Path: "a", Data: "one\n"}}, 0o022); err != nil {
			t.Fatal(err)
		}
		tty := applettest.NewConsole(applet.WinSize{Rows: 20, Cols: 60})
		inv := &applet.Invocation{
			Args:   []string{"xzmore", "a", "a"},
			Stdin:  tty,
			Stdout: tty,
			Stderr: tty,
			FS:     applettest.System(mem),
			Dir:    applettest.Dir,
			Env:    applet.Environ([]string{"LC_ALL=C", "TERM=xterm"}),
			Host:   applet.SystemHost(),
			Applet: "xzmore",
		}
		inv.Host.Terms = tty.Terms
		done := make(chan applet.Result, 1)
		go func() { done <- Xzmore.Run(context.Background(), inv) }()
		if err := tty.WaitOutput("(Next file: a)", wait); err != nil {
			t.Fatal(err)
		}
		tty.Type(tt.key)
		select {
		case res := <-done:
			if n := strings.Count(tty.Output(), "------> a <------"); res.Status != 0 || n != tt.want {
				t.Errorf("key %s: status %d, %d files, want %d", tt.key, res.Status, n, tt.want)
			}
		case <-time.After(wait):
			t.Fatalf("key %s: xzmore did not end", tt.key)
		}
	}
}
