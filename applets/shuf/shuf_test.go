package shuf

import (
	"bufio"
	"bytes"
	"math/rand"
	"slices"
	"testing"

	"github.com/xo/hail/applet/applettest"
)

// TestGolden runs the cases of shuf and compares the answers with GNU shuf.
func TestGolden(t *testing.T) {
	applettest.Golden(t, Shuf)
}

// TestPerm checks that a permutation that holds every item gives the same
// items as one that keeps only the items that moved, from the same random
// bytes.
func TestPerm(t *testing.T) {
	rng := rand.New(rand.NewSource(1))
	for range 200 {
		random := make([]byte, 4096)
		rng.Read(random)
		n := uint64(rng.Intn(300) + 1)
		dense := newPerm(&source{r: bufio.NewReader(bytes.NewReader(random))}, n, n)
		sparse := newPerm(&source{r: bufio.NewReader(bytes.NewReader(random))}, n, 0)
		if dense.items == nil || sparse.moved == nil {
			t.Fatalf("n %d: the permutations do not hold their items as they should", n)
		}
		var got, want []uint64
		for range n {
			a, err := dense.next()
			if err != nil {
				t.Fatal(err)
			}
			b, err := sparse.next()
			if err != nil {
				t.Fatal(err)
			}
			got, want = append(got, a), append(want, b)
		}
		if !slices.Equal(got, want) {
			t.Fatalf("n %d: got %v, want %v", n, got, want)
		}
		slices.Sort(got)
		for i, v := range got {
			if v != uint64(i) {
				t.Fatalf("n %d: %v is not a permutation", n, got)
			}
		}
	}
}
