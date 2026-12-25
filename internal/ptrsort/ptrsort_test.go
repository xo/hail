package ptrsort

import (
	"math/rand/v2"
	"slices"
	"testing"
)

// pair is a struct to sort by key. at is its place before the sort.
type pair struct {
	key, at int
}

// TestSort compares both functions with those of the package slices.
func TestSort(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	for n := range 200 {
		in := make([]pair, n)
		for i := range in {
			in[i] = pair{key: r.IntN(n/2 + 1), at: i}
		}
		want := slices.Clone(in)
		slices.SortStableFunc(want, func(a, b pair) int { return a.key - b.key })

		got := slices.Clone(in)
		StableFunc(got, func(a, b *pair) int { return a.key - b.key })
		if !slices.Equal(got, want) {
			t.Fatalf("StableFunc(%v)\n got %v\nwant %v", in, got, want)
		}

		// With at as the second key no two elements are equal, so the
		// order of Func is the stable order.
		got = slices.Clone(in)
		Func(got, func(a, b *pair) int {
			if a.key != b.key {
				return a.key - b.key
			}
			return a.at - b.at
		})
		if !slices.Equal(got, want) {
			t.Fatalf("Func(%v)\n got %v\nwant %v", in, got, want)
		}
	}
}
