package bzip2w

// The tests in this file are of hail, and not of dsnet. Each one writes
// with the copy and reads with compress/bzip2 of Go, which the applet
// bzip2 uses to decompress.

import (
	"bytes"
	"compress/bzip2"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"strings"
	"testing"
)

// compress compresses data at level, in writes of chunk bytes, or in one
// write when chunk is 0.
func compress(t *testing.T, data []byte, level, chunk int) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw, err := NewWriter(&buf, &WriterConfig{Level: level})
	if err != nil {
		t.Fatalf("NewWriter(level %d): %v", level, err)
	}
	if chunk <= 0 {
		chunk = max(len(data), 1)
	}
	for p := data; len(p) > 0; {
		n := min(chunk, len(p))
		m, err := zw.Write(p[:n])
		if err != nil || m != n {
			t.Fatalf("Write = (%d, %v), want (%d, nil)", m, err, n)
		}
		p = p[n:]
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if zw.InputOffset != int64(len(data)) {
		t.Errorf("InputOffset = %d, want %d", zw.InputOffset, len(data))
	}
	if zw.OutputOffset != int64(buf.Len()) {
		t.Errorf("OutputOffset = %d, want %d", zw.OutputOffset, buf.Len())
	}
	return buf.Bytes()
}

// roundTrip compresses data at level and checks that compress/bzip2 gives
// it back. It returns the compressed bytes.
func roundTrip(t *testing.T, data []byte, level, chunk int) []byte {
	t.Helper()
	z := compress(t, data, level, chunk)
	if want := fmt.Sprintf("BZh%d", level); !bytes.HasPrefix(z, []byte(want)) {
		t.Fatalf("header = %q, want %q", z[:min(len(z), 4)], want)
	}
	got, err := io.ReadAll(bzip2.NewReader(bytes.NewReader(z)))
	if err != nil {
		t.Fatalf("level %d, %d bytes: reading: %v", level, len(data), err)
	}
	if !bytes.Equal(got, data) {
		t.Fatalf("level %d: got %d bytes back, want %d bytes that differ", level, len(got), len(data))
	}
	return z
}

// noRuns returns n bytes in which no byte equals the byte before it, so
// that RLE1 leaves them as they are.
func noRuns(r *rand.Rand, n int) []byte {
	b := make([]byte, n)
	for i := range b {
		b[i] = byte(r.Uint32())
		if i > 0 && b[i] == b[i-1] {
			b[i] ^= 1
		}
	}
	return b
}

// small returns n bytes from an alphabet of k bytes, in runs of up to
// maxRun bytes.
func small(r *rand.Rand, n, k, maxRun int) []byte {
	b := make([]byte, 0, n)
	for len(b) < n {
		c := byte('a' + r.IntN(k))
		for i := 1 + r.IntN(maxRun); i > 0 && len(b) < n; i-- {
			b = append(b, c)
		}
	}
	return b
}

func TestRoundTripEdges(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	all := make([]byte, 256)
	for i := range all {
		all[i] = byte(i)
	}
	tests := map[string][]byte{
		"empty":       nil,
		"one byte":    {'x'},
		"zero byte":   {0},
		"byte ff":     {0xff},
		"two bytes":   []byte("ab"),
		"two equal":   []byte("aa"),
		"all bytes":   all,
		"all reverse": bytes.Repeat([]byte{3, 2, 1, 0}, 64),
		"text":        []byte(strings.Repeat("The quick brown fox jumps over the lazy dog.\n", 300)),
		"periodic":    bytes.Repeat([]byte("abc"), 10000),
		"two runs":    append(bytes.Repeat([]byte{'a'}, 1000), bytes.Repeat([]byte{'b'}, 1000)...),
		"random 1k":   noRuns(r, 1000),
		"random 100k": noRuns(r, 100_000),
		"small runs":  small(r, 50_000, 3, 10),
		"long runs":   small(r, 50_000, 2, 600),
	}
	// Runs of one byte, around the edges of RLE1: 4, 255, 256 and 259.
	for _, n := range []int{1, 2, 3, 4, 5, 6, 7, 8, 254, 255, 256, 257, 258, 259, 260, 261, 509, 510, 511, 514, 515, 1000} {
		tests[fmt.Sprintf("run %d", n)] = bytes.Repeat([]byte{'a'}, n)
		tests[fmt.Sprintf("x then run %d", n)] = append([]byte{'x'}, bytes.Repeat([]byte{'a'}, n)...)
		tests[fmt.Sprintf("run %d then x", n)] = append(bytes.Repeat([]byte{'a'}, n), 'x')
	}
	for name, data := range tests {
		t.Run(name, func(t *testing.T) {
			for level := BestSpeed; level <= BestCompression; level++ {
				roundTrip(t, data, level, 0)
			}
		})
	}
}

// TestRoundTripBlockLimits writes data whose size after RLE1 is around the
// size of a block, level*100000 bytes, so that the writer starts a new
// block at the edge. A run at the end checks the case where RLE1 needs two
// bytes for the fourth byte of a run and only one is left.
func TestRoundTripBlockLimits(t *testing.T) {
	r := rand.New(rand.NewPCG(3, 4))
	for _, level := range []int{1, 2, 9} {
		size := level * blockSize
		for _, n := range []int{size - 1, size, size + 1, 2*size - 1, 2 * size, 2*size + 1} {
			roundTrip(t, noRuns(r, n), level, 0)
		}
		if level != 1 {
			continue
		}
		for _, n := range []int{size - 6, size - 5, size - 4, size - 3, size - 2, size - 1, size} {
			for _, k := range []int{1, 2, 3, 4, 5, 6, 255, 256, 260} {
				data := append(noRuns(r, n), bytes.Repeat([]byte{'a'}, k)...)
				data = append(data, 'b')
				roundTrip(t, data, level, 0)
			}
		}
	}
}

// TestRoundTripEqualBytes writes runs of one byte that fill one or more
// blocks. RLE1 writes 5 bytes for each 255 bytes of a run, so a block of
// level 1 holds 5,100,000 bytes.
func TestRoundTripEqualBytes(t *testing.T) {
	const full = blockSize / 5 * 255
	for _, n := range []int{full - 1, full, full + 1, full + 300, 2*full + 7} {
		for _, c := range []byte{0, 'a', 0xff} {
			roundTrip(t, bytes.Repeat([]byte{c}, n), BestSpeed, 0)
		}
	}
	roundTrip(t, make([]byte, 1_000_000), BestCompression, 0)
}

// TestRoundTripChunks checks that the size of each write changes no byte
// of the output.
func TestRoundTripChunks(t *testing.T) {
	r := rand.New(rand.NewPCG(5, 6))
	data := append(small(r, 150_000, 4, 300), noRuns(r, 60_000)...)
	want := roundTrip(t, data, 1, 0)
	for _, chunk := range []int{1, 3, 4, 5, 255, 4096, 99_999, 100_001} {
		if got := roundTrip(t, data, 1, chunk); !bytes.Equal(got, want) {
			t.Errorf("writes of %d bytes give other bytes than one write", chunk)
		}
	}
}

// TestRoundTripRandom compresses random inputs of random sizes, alphabets
// and levels.
func TestRoundTripRandom(t *testing.T) {
	r := rand.New(rand.NewPCG(7, 8))
	for i := range 200 {
		n := r.IntN(20_000)
		var data []byte
		switch i % 3 {
		case 0:
			data = noRuns(r, n)
		case 1:
			data = small(r, n, 1+r.IntN(255), 1+r.IntN(300))
		default:
			data = small(r, n, 1+r.IntN(4), 1+r.IntN(20))
		}
		roundTrip(t, data, 1+r.IntN(9), 1+r.IntN(5000))
	}
}

func TestReset(t *testing.T) {
	r := rand.New(rand.NewPCG(9, 10))
	a, b := small(r, 30_000, 5, 50), noRuns(r, 30_000)
	var buf bytes.Buffer
	zw, err := NewWriter(&buf, &WriterConfig{Level: 2})
	if err != nil {
		t.Fatal(err)
	}
	for _, data := range [][]byte{a, b, a} {
		buf.Reset()
		if err := zw.Reset(&buf); err != nil {
			t.Fatalf("Reset: %v", err)
		}
		if _, err := zw.Write(data); err != nil {
			t.Fatalf("Write: %v", err)
		}
		if err := zw.Close(); err != nil {
			t.Fatalf("Close: %v", err)
		}
		if want := compress(t, data, 2, 0); !bytes.Equal(buf.Bytes(), want) {
			t.Errorf("a writer after Reset gives other bytes than a new writer")
		}
	}
}

func TestLevels(t *testing.T) {
	for _, level := range []int{-1, 10, 100} {
		if _, err := NewWriter(io.Discard, &WriterConfig{Level: level}); err == nil {
			t.Errorf("NewWriter(level %d) = nil error, want an error", level)
		}
	}
	for _, conf := range []*WriterConfig{nil, {}} {
		var buf bytes.Buffer
		zw, err := NewWriter(&buf, conf)
		if err != nil {
			t.Fatal(err)
		}
		if err := zw.Close(); err != nil {
			t.Fatal(err)
		}
		if !bytes.HasPrefix(buf.Bytes(), []byte("BZh6")) {
			t.Errorf("the default level writes %q, want BZh6", buf.Bytes()[:4])
		}
	}
}

func TestClose(t *testing.T) {
	var buf bytes.Buffer
	zw, err := NewWriter(&buf, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := zw.Write([]byte("hello")); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("first Close: %v", err)
	}
	n := buf.Len()
	if err := zw.Close(); err != nil {
		t.Errorf("second Close: %v, want nil", err)
	}
	if buf.Len() != n {
		t.Errorf("second Close wrote %d bytes", buf.Len()-n)
	}
	if _, err := zw.Write([]byte("x")); err == nil {
		t.Errorf("Write after Close = nil error, want an error")
	}
}

var errFull = errors.New("full")

// limitWriter takes n bytes and then fails.
type limitWriter struct{ n int }

func (w *limitWriter) Write(p []byte) (int, error) {
	if len(p) > w.n {
		m := w.n
		w.n = 0
		return m, errFull
	}
	w.n -= len(p)
	return len(p), nil
}

// TestWriteError checks that the error of the underlying writer comes back
// from Write or Close.
func TestWriteError(t *testing.T) {
	r := rand.New(rand.NewPCG(11, 12))
	data := noRuns(r, 350_000)
	for _, limit := range []int{0, 3, 100, 10_000, 200_000} {
		zw, err := NewWriter(&limitWriter{n: limit}, &WriterConfig{Level: 1})
		if err != nil {
			t.Fatal(err)
		}
		_, err = zw.Write(data)
		if err == nil {
			err = zw.Close()
		}
		if !errors.Is(err, errFull) {
			t.Errorf("limit %d: error = %v, want %v", limit, err, errFull)
		}
	}
}
