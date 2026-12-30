package ul

import (
	"bytes"
	"io"
	"os"
	"regexp"
	"runtime"
	"strings"
	"testing"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applet/applettest"
	"github.com/xo/hail/vfs"
)

// TestGolden runs the cases of ul and compares the answers with ul of
// util-linux.
func TestGolden(t *testing.T) {
	applettest.Golden(t, Ul)
}

// entries returns the entries of terminals of the cases, by name.
func entries(t testing.TB) map[string]string {
	t.Helper()
	data, err := os.ReadFile("../../testdata/applets/ul.yaml")
	if err != nil {
		t.Fatal(err)
	}
	m := map[string]string{}
	for _, v := range regexp.MustCompile(`&(\w+) "TERMINFO=([^"]+)"`).FindAllStringSubmatch(string(data), -1) {
		m[v[1]] = v[2]
	}
	return m
}

// call runs ul on the text in for the terminal term of the cases, or for the
// terminal dumb.
func call(t testing.TB, in io.Reader, stdout io.Writer, term string, args ...string) (stderr string, status int) {
	t.Helper()
	env := applet.Environ{"LC_ALL=C.UTF-8", "TERM=" + term}
	if term != "dumb" {
		env = append(env, "TERMINFO="+entries(t)[term])
	}
	var errs bytes.Buffer
	res := Ul.Run(t.Context(), &applet.Invocation{
		Args: append([]string{"ul"}, args...), Applet: "ul", FS: vfs.NewMem(), Dir: "/", Env: env,
		Stdin: in, Stdout: stdout, Stderr: &errs, Host: applet.SystemHost(),
	})
	return errs.String(), res.Status
}

// TestDifferences checks the inputs where hail does not do what the reference
// does.
func TestDifferences(t *testing.T) {
	for _, tt := range []struct{ name, term, in, want, errs string }{
		// The reference loses the end of the line.
		{"the end of a line after another character", "xterm", "abc\ra\bXY\n", "abc\n", ""},
		{"a wide character over a narrow one", "xterm", "ab cd\r漢\n", "ab cd\n", ""},
		{"a combining mark", "xterm", "e\u0301x\n", "e\u0301x\n", ""},
	} {
		var out strings.Builder
		stderr, status := call(t, strings.NewReader(tt.in), &out, tt.term)
		if got := out.String(); got != tt.want || stderr != tt.errs || (status != 0) != (tt.errs != "") {
			t.Errorf("%s: %q = %d, %q, %q, want %q, %q", tt.name, tt.in, status, got, stderr, tt.want, tt.errs)
		}
	}
}

// repeat is an input of n bytes that repeats text. It notes the most memory that
// the collector leaves.
type repeat struct {
	text        string
	n, pos      int64
	most, atPos uint64
}

func (r *repeat) Read(p []byte) (int, error) {
	if uint64(r.pos)-r.atPos > 1<<20 {
		runtime.GC()
		var m runtime.MemStats
		runtime.ReadMemStats(&m)
		r.most, r.atPos = max(r.most, m.HeapAlloc), uint64(r.pos)
	}
	if r.pos >= r.n {
		return 0, io.EOF
	}
	n := 0
	for n < len(p) && r.pos < r.n {
		k := copy(p[n:min(len(p), n+int(r.n-r.pos))], r.text[int(r.pos%int64(len(r.text))):])
		n += k
		r.pos += int64(k)
	}
	return n, nil
}

// TestEndless reads much more than ul can keep. Its memory has a bound.
func TestEndless(t *testing.T) {
	const size = 6 << 20
	for _, term := range []string{"xterm", "lpr"} {
		for _, tt := range []struct{ name, text string }{
			{"one line", "abc def "},
			{"one column", "a\b"},
			{"bold and underlined text", "a\ba_\bb"},
			{"lines", "abc _\bdef\n"},
			{"combining marks", "a\u0301\u0302\u0303"},
			{"tabs", "\t"},
		} {
			t.Run(term+" "+tt.name, func(t *testing.T) {
				in := &repeat{text: tt.text, n: size}
				if stderr, status := call(t, in, io.Discard, term); status != 0 && stderr == "" {
					t.Errorf("status %d without a message", status)
				}
				limit := uint64(16 << 20)
				if term == "lpr" && tt.name == "combining marks" {
					// This terminal needs the whole line for the next one.
					limit = 128 << 20
				}
				if in.most > limit {
					t.Errorf("ul used %d MB of memory for %d MB of input", in.most>>20, size>>20)
				}
			})
		}
	}
}

// TestLinesBack goes back a line at each character. The terminal gets the way to
// the column each time, as from the reference.
func TestLinesBack(t *testing.T) {
	const n = 300
	var out strings.Builder
	stderr, status := call(t, strings.NewReader(strings.Repeat("\x1b7a", n)), &out, "xterm")
	if got := strings.Count(out.String(), "\x1b[C"); got != n*(n-1)/2 || stderr != "" || status != 0 {
		t.Errorf("ul = %d, %q, and %d moves to the right, want %d", status, stderr, got, n*(n-1)/2)
	}
}

// TestLongLine writes a line that is longer than ul keeps, as it is.
func TestLongLine(t *testing.T) {
	for _, line := range []string{
		strings.Repeat("abcdefgh", maxLine/4) + "\n",
		// A part of the line does not end inside a wide character.
		"a" + strings.Repeat("漢", maxLine) + "\n",
		strings.Repeat("e\u0301", maxMarked*2) + "\n" + strings.Repeat("\n", 100),
	} {
		var out strings.Builder
		if stderr, status := call(t, strings.NewReader(line), &out, "xterm"); status != 0 || stderr != "" || out.String() != line {
			t.Errorf("ul = %d, %q, and %d bytes for %d", status, stderr, out.Len(), len(line))
		}
	}
}

// pieces are the parts of the inputs of TestReference. No part puts another
// character over one, because the reference then loses the end of the line.
var pieces = []string{"a\ba", "b", "_\bc", "d\b_", " ", "\n", "\t", "\x0e", "\x0f", "\x1b9e\x1b8", "\x1b8f\x1b9", "\f", "xyz", "_"}

// TestReference compares texts of many pieces with the program on this system.
func TestReference(t *testing.T) {
	version, _, _ := applettest.Reference(t, nil, "ul", "--version")
	if !strings.Contains(string(version), "util-linux 2.42") {
		t.Skip("ul of util-linux 2.42 is not on PATH")
	}
	for name, entry := range entries(t) {
		for i := range 25 {
			var b strings.Builder
			n := uint32(i)*2654435761 + 12345
			for range 5 + i*3 {
				n = n*1664525 + 1013904223
				b.WriteString(pieces[n>>16%uint32(len(pieces))])
			}
			in := b.String() + "\n"
			for _, arg := range []string{"-t", "-it"} {
				stdout, stderr, status := applettest.Reference(t, []byte(in), "env", "TERMINFO="+entry, "ul", arg, name)
				var got strings.Builder
				errs, st := call(t, strings.NewReader(in), &got, name, arg, name)
				if got.String() != string(stdout) || errs != stderr || st != status {
					t.Errorf("ul %s %s on %q:\n%q %q %d\nwant %q %q %d", arg, name, in, got.String(), errs, st, stdout, stderr, status)
				}
			}
		}
	}
}

// FuzzUl makes sure that every input ends, with a message when it fails.
func FuzzUl(f *testing.F) {
	f.Add([]byte("a\ba_\bb\n\x1b7b\r"), uint8(0))
	f.Add([]byte("\xe6\xbc\xa2\b_\xcc\x81\t\x0e"), uint8(3))
	terms := []string{"xterm", "lpr", "vt52", "dumb"}
	f.Fuzz(func(t *testing.T, in []byte, n uint8) {
		var args []string
		if n&4 != 0 {
			args = []string{"-i"}
		}
		if stderr, status := call(t, bytes.NewReader(in), io.Discard, terms[n&3], args...); status != 0 && stderr == "" {
			t.Errorf("ul on %q = %d without a message", in, status)
		}
	})
}
