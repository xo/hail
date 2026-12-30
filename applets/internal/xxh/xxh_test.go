package xxh

import (
	"bufio"
	"fmt"
	"os"
	"testing"
)

// data returns the first n bytes of the data of testdata/vectors.c.
func data(n int) []byte {
	b := make([]byte, n)
	for i := range b {
		b[i] = byte(uint32(i) * 2654435761 >> 13)
	}
	return b
}

// TestVectors compares each hash with the library xxHash.
func TestVectors(t *testing.T) {
	f, err := os.Open("testdata/vectors.txt")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	all := data(5000)
	lines := 0
	for sc := bufio.NewScanner(f); sc.Scan(); lines++ {
		var n int
		var seed, h64, h3 uint64
		var h128 string
		if _, err := fmt.Sscanf(sc.Text(), "%d %x %x %x %s", &n, &seed, &h64, &h3, &h128); err != nil {
			t.Fatal(err)
		}
		p := all[:n]
		if got := Sum64(p, seed); got != h64 {
			t.Errorf("Sum64 of %d bytes with seed %x = %016x, want %016x", n, seed, got, h64)
		}
		if got := Sum3(p, seed); got != h3 {
			t.Errorf("Sum3 of %d bytes with seed %x = %016x, want %016x", n, seed, got, h3)
		}
		if got := hex(Sum3x128(p, seed)); got != h128 {
			t.Errorf("Sum3x128 of %d bytes with seed %x = %s, want %s", n, seed, got, h128)
		}
		// The data in parts gives the same.
		for _, step := range []int{1, 7, 64, 1000, 1024, 1500} {
			a, b := New64(seed), New3(seed)
			for i := 0; i < n; i += step {
				_, _ = a.Write(p[i:min(i+step, n)])
				_, _ = b.Write(p[i:min(i+step, n)])
			}
			if a.Sum64() != h64 || b.Sum64() != h3 || hex(b.Sum128()) != h128 {
				t.Fatalf("%d bytes with seed %x in parts of %d give %016x, %016x, %s", n, seed, step, a.Sum64(), b.Sum64(), hex(b.Sum128()))
			}
		}
	}
	if lines < 1000 {
		t.Errorf("the file has %d lines", lines)
	}
}

// hex returns h as the library prints it.
func hex(h Sum128) string { return fmt.Sprintf("%016x%016x", h.Hi, h.Lo) }

func BenchmarkHash3(b *testing.B) {
	p := data(1 << 20)
	h := New3(0)
	b.SetBytes(int64(len(p)))
	for b.Loop() {
		_, _ = h.Write(p)
	}
}

func BenchmarkHash64(b *testing.B) {
	p := data(1 << 20)
	h := New64(0)
	b.SetBytes(int64(len(p)))
	for b.Loop() {
		_, _ = h.Write(p)
	}
}
