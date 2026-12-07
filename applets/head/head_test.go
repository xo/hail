package head

import (
	"bufio"
	"bytes"
	"context"
	"io"
	"math/rand"
	"testing"
	"testing/iotest"

	"github.com/xo/hail/applet/applettest"
)

// TestGolden runs the cases of head and compares the answers with GNU head.
func TestGolden(t *testing.T) {
	applettest.Golden(t, Head)
}

// TestElideLines checks that elideLines writes all but the last n lines,
// where a last line without its end counts as a line, for reads of every
// size.
func TestElideLines(t *testing.T) {
	rng := rand.New(rand.NewSource(1))
	readers := []func(io.Reader) io.Reader{
		func(r io.Reader) io.Reader { return r },
		iotest.OneByteReader,
		iotest.HalfReader,
	}
	for range 500 {
		data := make([]byte, rng.Intn(300))
		for i := range data {
			data[i] = "ab\n"[rng.Intn(3)]
		}
		if rng.Intn(4) == 0 {
			data = bytes.Repeat(data, 1000)
		}
		n := uint64(rng.Intn(8))
		if rng.Intn(4) == 0 {
			n = uint64(rng.Intn(3000))
		}
		lines := bytes.SplitAfter(data, []byte("\n"))
		if len(lines[len(lines)-1]) == 0 {
			lines = lines[:len(lines)-1]
		}
		var want []byte
		if uint64(len(lines)) > n {
			want = bytes.Join(lines[:uint64(len(lines))-n], nil)
		}
		for _, wrap := range readers {
			var got bytes.Buffer
			out := bufio.NewWriter(&got)
			if err := elideLines(context.Background(), wrap(bytes.NewReader(data)), out, n, '\n'); err != nil {
				t.Fatal(err)
			}
			out.Flush()
			if !bytes.Equal(got.Bytes(), want) {
				t.Fatalf("%q with n %d: got %q, want %q", data, n, got.Bytes(), want)
			}
		}
	}
}
