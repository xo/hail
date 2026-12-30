package diff3

import (
	"context"
	"io"
	"io/fs"
	"strings"
	"testing"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applet/applettest"
)

// TestGolden runs the cases of diff3 and compares the answers with GNU diff3.
func TestGolden(t *testing.T) {
	applettest.Golden(t, Diff3)
}

// program is a runner whose programs write out and end with res, or fail with
// err.
type program struct {
	out  string
	res  applet.Result
	err  error
	argv [][]string
}

func (p *program) Run(_ context.Context, inv *applet.Invocation, argv []string) (applet.Result, error) {
	p.argv = append(p.argv, argv)
	if p.err != nil {
		return applet.Result{}, p.err
	}
	_, err := io.WriteString(inv.Stdout, p.out)
	return p.res, err
}

// run3 runs diff3 with the arguments args in a folder with the files a, o and
// b, and returns the output, the messages and the status.
func run3(t *testing.T, runner applet.Runner, stdin string, files map[string]string, args ...string) (string, string, int) {
	t.Helper()
	c := &applettest.Case{Args: append([]string{"diff3"}, args...), Stdin: stdin, NoTree: true}
	for name, data := range files {
		c.Files = append(c.Files, applettest.File{Path: name, Data: data})
	}
	got, err := applettest.RunWith(Diff3, c, runner)
	if err != nil {
		t.Fatal(err)
	}
	return got.Stdout, got.Stderr, got.Status
}

// TestMergeStdin merges changes into the standard input, which GNU diff3
// cannot do.
func TestMergeStdin(t *testing.T) {
	files := map[string]string{"o": "1\n2\n3\n", "b": "1\n2\n3\n4\n"}
	out, msg, status := run3(t, nil, "0\n1\n2\n3\n", files, "-m", "-", "o", "b")
	if want := "0\n1\n2\n3\n4\n"; out != want || msg != "" || status != 0 {
		t.Errorf("got %q, %q and status %d, want %q", out, msg, status, want)
	}
}

// TestOverlapDots makes sure that the command s of -E changes only the lines
// that the script adds.
func TestOverlapDots(t *testing.T) {
	files := map[string]string{"a": "1\nmine\n.x\n.y\n.z\n", "o": "1\n2\n2b\n.x\n.y\n.z\n", "b": "1\n.dot\n.x\n.y\n.z\n"}
	out, _, status := run3(t, nil, "", files, "-E", "a", "o", "b")
	want := "2a\n=======\n..dot\n>>>>>>> b\n.\n4s/^\\.//\n1a\n<<<<<<< a\n.\n"
	if out != want || status != 1 {
		t.Errorf("got %q and status %d, want %q", out, status, want)
	}
}

// TestProgram runs --diff-program with programs that answer in different
// ways, as GNU diff3 took them on 2026-12-28.
func TestProgram(t *testing.T) {
	tests := []struct {
		name string
		p    program
		out  string
		msg  string
	}{
		{"no change", program{res: applet.Exit(1)}, "", ""},
		{"a status", program{res: applet.Exit(3)}, "", "subsidiary program 'p' failed (exit status 3)"},
		{"a signal", program{res: applet.Killed(9)}, "", "subsidiary program 'p' failed"},
		{"not found", program{err: fs.ErrNotExist}, "", "subsidiary program 'p' not found"},
		{"status 127", program{res: applet.Exit(127)}, "", "subsidiary program 'p' not found"},
		{"cannot run", program{err: fs.ErrPermission}, "", "subsidiary program 'p' could not be invoked"},
		{"another text", program{out: "x\n"}, "", "diff failed: x"},
		{"no lines", program{out: "1c1\n"}, "", "invalid diff format; incorrect leading line chars"},
		{"no separator", program{out: "1c1\n< a\n"}, "", "invalid diff format; invalid change separator"},
		{"no newline", program{out: "1c1\n< a"}, "", "invalid diff format; incomplete last line"},
		{"a huge range", program{out: "1,99999999d1\n< a\n"}, "", "invalid diff format; incorrect leading line chars"},
		{"a huge number", program{out: "99999999999999999999d1\n"}, "", "diff failed: 99999999999999999999d1"},
		{"hunks that do not fit", program{out: "5a9\n> b\n1a2\n> c\n"}, "", errMismatch.msg},
		{"a change", program{out: "2c2\n< a\n---\n> b\n"}, "====3\n1:2c\n2:2c\n  a\n3:2c\n  b\n", ""},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			out, msg, status := run3(t, &test.p, "", nil, "--diff-program=p", "a", "o", "b")
			want, wantStatus := "", 0
			if test.msg != "" {
				want, wantStatus = "diff3: "+test.msg+"\n", 2
			}
			if out != test.out || msg != want || status != wantStatus {
				t.Errorf("got %q, %q and status %d, want %q, %q and status %d", out, msg, status, test.out, want, wantStatus)
			}
		})
	}
	p := &program{}
	run3(t, p, "", nil, "-a", "--strip-trailing-cr", "--diff-program=p", "a", "o", "b")
	if len(p.argv) != 2 || strings.Join(p.argv[0], " ") != "p -a --strip-trailing-cr --horizon-lines=100 ---no-directory -- o b" {
		t.Errorf("the program got %q", p.argv)
	}
}

// FuzzParseDiff makes sure that no output of a program makes diff3 fail or
// take much memory.
func FuzzParseDiff(f *testing.F) {
	f.Add([]byte("1c1\n< a\n---\n> b\n"), []byte("3a4,5\n> x\n> y\n"))
	f.Add([]byte("1,2d0\n< a\n< b\n\\ No newline at end of file\n"), []byte("0a1\n> x\n"))
	f.Fuzz(func(t *testing.T, x, y []byte) {
		a, _, err := parseDiff(x, false)
		if err != nil {
			return
		}
		b, _, err := parseDiff(y, false)
		if err != nil {
			return
		}
		changes, err := join(mine, old, yours, a, b)
		if err != nil {
			return
		}
		for _, c := range changes {
			for i := range c.spans {
				if c.spans[i].len() != len(c.text[i]) {
					t.Fatalf("file %d has the lines %v and %d texts", i, c.spans[i], len(c.text[i]))
				}
			}
		}
	})
}
