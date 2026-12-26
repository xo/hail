package tac

import (
	"bytes"
	"context"
	"math/rand"
	"testing"
	"time"

	"github.com/xo/hail/regex"

	"github.com/xo/hail/applet/applettest"
)

// TestGolden runs the cases of tac and compares the answers with GNU tac.
func TestGolden(t *testing.T) {
	applettest.Golden(t, Tac)
}

// TestRegexTime checks that tac -r takes time that grows with the length
// of the input, and not with its square. Each expression gets 1 MB with no
// separator, and then 1 MB of short records.
func TestRegexTime(t *testing.T) {
	inputs := map[string][]byte{
		"none":    bytes.Repeat([]byte("a"), 1<<20),
		"records": bytes.Repeat([]byte("abcxy"), 1<<20/5),
	}
	for _, expr := range []string{`x+y`, `\(x\)y`, `\<x`, `[xz][xz]?y`} {
		re, err := regex.Compile(expr, regex.EmacsSyntax|regex.NewlineAnchor)
		if err != nil {
			t.Fatal(err)
		}
		for name, data := range inputs {
			var out bytes.Buffer
			begin := time.Now()
			if err := reverse(context.Background(), &out, data, backward(re), false); err != nil {
				t.Fatal(err)
			}
			if d := time.Since(begin); d > time.Second {
				t.Errorf("%s on %s: took %v", expr, name, d)
			}
			if out.Len() != len(data) {
				t.Errorf("%s on %s: wrote %d bytes, want %d", expr, name, out.Len(), len(data))
			}
		}
	}
}

// slowBackward is the finder of the expression re that tries every start,
// with no set of first bytes.
func slowBackward(re *regex.Regexp) finder {
	return func(data []byte) func(int) (int, int, error) {
		in := re.Prepare(string(data))
		return func(limit int) (int, int, error) {
			for p := limit - 1; p >= 0; p-- {
				m, err := re.MatchAt(in, p, limit)
				if err != nil {
					return -1, -1, err
				}
				if m != nil {
					return p, m[1], nil
				}
			}
			return -1, -1, nil
		}
	}
}

// TestRegexRecords checks that tac -r finds the records that a try at each
// start finds, on texts made of a few characters.
func TestRegexRecords(t *testing.T) {
	exprs := []string{`x+`, `\(a\)\1`, `^b`, `b$`, `a*`, `\<b`, `b\>`, `x\|ab`, `[^a]`, `.b`, `\(a*\)b\1`, `[0-9][0-9]*`}
	rng := rand.New(rand.NewSource(1))
	for _, expr := range exprs {
		re, err := regex.Compile(expr, regex.EmacsSyntax|regex.NewlineAnchor)
		if err != nil {
			t.Fatal(err)
		}
		for range 200 {
			data := make([]byte, rng.Intn(12))
			for i := range data {
				data[i] = "abx1\n\xe9"[rng.Intn(6)]
			}
			for _, before := range []bool{false, true} {
				var got, want bytes.Buffer
				if err := reverse(context.Background(), &got, data, backward(re), before); err != nil {
					t.Fatal(err)
				}
				if err := reverse(context.Background(), &want, data, slowBackward(re), before); err != nil {
					t.Fatal(err)
				}
				if got.String() != want.String() {
					t.Errorf("%q on %q, before %t: got %q, want %q", expr, data, before, got.String(), want.String())
				}
			}
		}
	}
}

// TestReverseAt checks that reverseAt, which reads a file from the end in
// blocks, writes what reverse writes for the whole file. The inputs are
// larger than a block, and hold records longer than a block and
// separators that overlap.
func TestReverseAt(t *testing.T) {
	r := rand.New(rand.NewSource(1))
	for _, sep := range []string{"\n", "aa", "ab", "aba", "x"} {
		for _, size := range []int{0, 1, 5, 70000, 300000} {
			for _, alphabet := range []string{"ab\n", "aaab", "abcdefgh"} {
				data := make([]byte, size)
				for i := range data {
					data[i] = alphabet[r.Intn(len(alphabet))]
				}
				for _, before := range []bool{false, true} {
					var want, got bytes.Buffer
					if err := reverse(context.Background(), &want, data, plain([]byte(sep)), before); err != nil {
						t.Fatal(err)
					}
					err := reverseAt(context.Background(), &got, bytes.NewReader(data), int64(len(data)), []byte(sep), before)
					if err != nil {
						t.Fatal(err)
					}
					if !bytes.Equal(got.Bytes(), want.Bytes()) {
						t.Errorf("sep %q, size %d, alphabet %q, before %v: the output differs", sep, size, alphabet, before)
					}
				}
			}
		}
	}
}

// TestExactSize checks the sizes of a file that holds another number of
// bytes, as the files of /proc and /sys do.
func TestExactSize(t *testing.T) {
	r := bytes.NewReader([]byte("a\nb\n"))
	for size, want := range map[int64]bool{0: false, 3: false, 4: true, 5: false, 4096: false} {
		if got := exactSize(r, size); got != want {
			t.Errorf("exactSize(%d) = %t, want %t", size, got, want)
		}
	}
	if !exactSize(bytes.NewReader(nil), 0) {
		t.Error("exactSize(0) = false for an empty file")
	}
}
