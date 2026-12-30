package col

import (
	"bytes"
	"io"
	"os/exec"
	"runtime"
	"strings"
	"testing"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applet/applettest"
)

// TestGolden runs the cases of col and compares the answers with col of
// util-linux.
func TestGolden(t *testing.T) {
	applettest.Golden(t, Col)
}

// call runs col on the text in.
func call(t testing.TB, in io.Reader, stdout io.Writer, env string, args ...string) (stderr string, status int) {
	t.Helper()
	var errs bytes.Buffer
	res := Col.Run(t.Context(), &applet.Invocation{
		Args: append([]string{"col"}, args...), Applet: "col", Env: applet.Environ{"LC_ALL=" + env},
		Stdin: in, Stdout: stdout, Stderr: &errs, Dir: "/",
	})
	return errs.String(), res.Status
}

// TestDifferences checks the inputs where hail does not do what the reference
// does.
func TestDifferences(t *testing.T) {
	for _, tt := range []struct {
		name, in, want string
		args           []string
	}{
		// The reference loses this text.
		{name: "an end in the first column of the first line", in: "a\b", want: "a\n"},
		{name: "the same after a carriage return", in: "abc\r", want: "abc\n"},
		// The reference loses the end of the line.
		{name: "a wide character over a narrow one with -b", in: "漢\r xyz\n", args: []string{"-b"}, want: " xyz\n"},
		// The manual says 128 lines, and the reference keeps 32.
		{
			name: "the lines in memory", in: strings.Repeat("a\n", 100) + strings.Repeat("\x1b\a", 100) + " b\n",
			want: "ab\n" + strings.Repeat("a\n", 99),
		},
	} {
		var out strings.Builder
		stderr, status := call(t, strings.NewReader(tt.in), &out, "C.UTF-8", tt.args...)
		if got := out.String(); got != tt.want || stderr != "" || status != 0 {
			t.Errorf("%s: %q = %d, %q, %q, want %q", tt.name, tt.in, status, got, stderr, tt.want)
		}
	}
}

// repeat is an input of n bytes that repeats text.
type repeat struct {
	text   string
	n, pos int64
}

func (r *repeat) Read(p []byte) (int, error) {
	if r.pos >= r.n {
		return 0, io.EOF
	}
	n := 0
	for n < len(p) && r.pos < r.n {
		off := int(r.pos % int64(len(r.text)))
		k := copy(p[n:min(len(p), n+int(r.n-r.pos))], r.text[off:])
		n += k
		r.pos += int64(k)
	}
	return n, nil
}

// peak is the most memory that the collector left.
type peak struct{ most uint64 }

// look notes the memory that is in use.
func (p *peak) look() {
	runtime.GC()
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	p.most = max(p.most, m.HeapAlloc)
}

// watched is an input that looks at the memory after each step bytes.
type watched struct {
	io.Reader
	p    *peak
	n    int64
	step int64
}

func (w *watched) Read(b []byte) (int, error) {
	n, err := w.Reader.Read(b)
	if w.n += int64(n); w.n >= w.step {
		w.n = 0
		w.p.look()
	}
	return n, err
}

// TestEndless reads much more than col can keep. Its memory has a bound.
func TestEndless(t *testing.T) {
	const size = 6 << 20
	for _, tt := range []struct{ name, text string }{
		{"one line", "abc def "},
		{"one column", "a\b"},
		{"bold text", "a\ba"},
		{"escapes", "\x1bz\x1b"},
		{"lines", "abc def\n"},
		{"back and forth", "abc\ndef\x1b\a\n"},
		{"combining marks", "a\u0301\u0302\u0303"},
		{"spaces", "    "},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var p peak
			in := &watched{Reader: &repeat{text: tt.text, n: size}, p: &p, step: 1 << 20}
			if stderr, status := call(t, in, io.Discard, "C.UTF-8"); status != 0 && stderr == "" {
				t.Errorf("status %d without a message", status)
			}
			if p.most > 64<<20 {
				t.Errorf("col used %d MB of memory for %d MB of input", p.most>>20, size>>20)
			}
		})
	}
}

// TestReadError gives a message for an input that fails.
func TestReadError(t *testing.T) {
	in := io.MultiReader(strings.NewReader("a\nb"), errReader{})
	var out strings.Builder
	stderr, status := call(t, in, &out, "C")
	if status != 1 || !strings.HasPrefix(stderr, "col: ") || out.String() != "a\nb\n" {
		t.Errorf("col = %d, %q, %q", status, out.String(), stderr)
	}
}

type errReader struct{}

func (errReader) Read([]byte) (int, error) { return 0, io.ErrUnexpectedEOF }

// pieces are the parts of the inputs of TestReference and FuzzCol.
var pieces = []string{"a", "b", "_", " ", "\b", "\b", "\n", "\n", "\r", "\t", "\v", "\x1b\a", "\x1b\b", "\x1b\t", "\x0e", "\x0f", "xyz", "    "}

// TestReference compares texts of many pieces with the program on this system.
func TestReference(t *testing.T) {
	reference(t)
	for i := range 40 {
		var b strings.Builder
		n := uint32(i)*2654435761 + 12345
		for range 5 + i*3 {
			n = n*1664525 + 1013904223
			b.WriteString(pieces[n>>16%uint32(len(pieces))])
		}
		// The text ends below the first line and right of the first column,
		// and so the reference loses nothing.
		in := "top\n\n\n" + b.String() + "\n\n\n\n\n\n\n\n\nend\n"
		for _, args := range [][]string{nil, {"-b"}, {"-f"}, {"-x"}, {"-bx"}} {
			cmd := exec.CommandContext(t.Context(), "col", args...)
			cmd.Stdin, cmd.Env = strings.NewReader(in), []string{"LC_ALL=C"}
			var stdout, stderr, got strings.Builder
			cmd.Stdout, cmd.Stderr = &stdout, &stderr
			if err := cmd.Run(); err != nil {
				t.Fatal(err)
			}
			errs, _ := call(t, strings.NewReader(in), &got, "C", args...)
			if got.String() != stdout.String() || errs != stderr.String() {
				t.Errorf("col %q on %q:\n%q %q\nwant %q %q", args, in, got.String(), errs, stdout.String(), stderr.String())
			}
		}
	}
}

// reference skips a test when col of util-linux is not on PATH.
func reference(t *testing.T) {
	t.Helper()
	out, _ := exec.CommandContext(t.Context(), "col", "--version").Output()
	if !strings.Contains(string(out), "util-linux 2.42") {
		t.Skip("col of util-linux 2.42 is not on PATH")
	}
}

// FuzzCol makes sure that every input ends, and that the output with -b has no
// backspace.
func FuzzCol(f *testing.F) {
	f.Add([]byte("a\b_\n\x1b\ab\r\v"), true)
	f.Add([]byte("\xe6\xbc\xa2\b\xcc\x81\t\x0e"), false)
	f.Fuzz(func(t *testing.T, in []byte, plain bool) {
		args := []string{"-l", "4"}
		if plain {
			args = append(args, "-b")
		}
		var out strings.Builder
		if stderr, status := call(t, bytes.NewReader(in), &out, "C.UTF-8", args...); status != 0 && stderr == "" {
			t.Errorf("col %q on %q = %d without a message", args, in, status)
		}
		if plain && strings.Contains(out.String(), "\b") {
			t.Errorf("col -b on %q gave %q", in, out.String())
		}
	})
}
