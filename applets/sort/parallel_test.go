package sort

import (
	"bytes"
	"cmp"
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"

	"github.com/xo/hail/applet/applettest"
)

// TestPsort checks that psort gives the order of a stable sort, for
// lengths around the size of the parts and each count of goroutines.
func TestPsort(t *testing.T) {
	type pair struct{ k, i int }
	r := rand.New(rand.NewPCG(1, 2))
	for _, n := range []int{0, 1, minChunk - 1, 2 * minChunk, 3*minChunk + 7, 9*minChunk + 1} {
		for workers := 1; workers <= 9; workers++ {
			in := make([]pair, n)
			for i := range in {
				in[i] = pair{r.IntN(500), i}
			}
			want := slices.Clone(in)
			byKey := func(a, b pair) int { return cmp.Compare(a.k, b.k) }
			slices.SortStableFunc(want, byKey)
			got := slices.Clone(in)
			psort(got, byKey, true, workers)
			if !slices.Equal(got, want) {
				t.Errorf("n %d, workers %d: the order differs from a stable sort", n, workers)
			}
		}
	}
}

// TestPrefixes checks that two keys whose prefixes differ compare as
// their prefixes do.
func TestPrefixes(t *testing.T) {
	r := rand.New(rand.NewPCG(3, 4))
	parts := []string{"", "-", "0", "00", "1", "9", "5", ".", "0.", ".0", "12", "123456789", "98765432109876543210",
		"K", "M", "k", "G", "Q", "x", " ", "\t", "a", "A", "z", "Z", "\x00", "\xff", "_"}
	word := func() []byte {
		var b strings.Builder
		for range r.IntN(6) {
			b.WriteString(parts[r.IntN(len(parts))])
		}
		return []byte(b.String())
	}
	f := &key{translate: true}
	human := &key{human: true}
	c := &comparer{o: &options{}}
	order := func(a1, a2, b1, b2 uint64) int {
		if r := cmp.Compare(a1, b1); r != 0 {
			return r
		}
		return cmp.Compare(a2, b2)
	}
	sign := func(n int) int { return cmp.Compare(n, 0) }
	for range 200000 {
		a, b := word(), word()
		checks := []struct {
			name   string
			pre    func([]byte) (uint64, uint64)
			actual int
		}{
			{"bytes", prefix, bytes.Compare(a, b)},
			{"-f", upperPrefix, text(f, a, b)},
			{"-n", numericPrefix, compareNumbers(a, b)},
			{"-h", humanPrefix, c.key(human, a, b)},
		}
		for _, ch := range checks {
			a1, a2 := ch.pre(a)
			b1, b2 := ch.pre(b)
			if p := order(a1, a2, b1, b2); p != 0 && p != sign(ch.actual) {
				t.Fatalf("%s: %q against %q: prefix gives %d, the key %d", ch.name, a, b, p, ch.actual)
			}
		}
	}
}

// TestParallel sorts enough lines for several goroutines, with each kind
// of key that has a prefix, and checks that the answer is that of
// --parallel=1.
func TestParallel(t *testing.T) {
	r := rand.New(rand.NewPCG(5, 6))
	var in strings.Builder
	for range 6 * minChunk {
		fmt.Fprintf(&in, "%c%d\t%d.%d\t%s%d%c\tsame\n", 'a'+r.IntN(26), r.IntN(100), r.IntN(2000)-1000, r.IntN(10),
			[]string{"", "-", " "}[r.IntN(3)], r.IntN(50), "KMG x"[r.IntN(5)])
	}
	for _, args := range [][]string{
		{},
		{"-r"},
		{"-u"},
		{"-f"},
		{"-t", "\t", "-k2,2n"},
		{"-t", "\t", "-k2,2nr", "-k1,1"},
		{"-t", "\t", "-k3,3h", "-s"},
		{"-t", "\t", "-k4,4", "-u"},
		{"-t", "\t", "-k4,4", "-s"},
		{"-k1.2,1.3", "-k2"},
		{"-R", "--random-source=src"},
	} {
		run := func(parallel string) string {
			c := &applettest.Case{
				Name:  "parallel",
				Args:  append([]string{"sort", parallel}, args...),
				Stdin: in.String(),
				Files: []applettest.File{{Path: "src", Data: "0123456789abcdef"}},
			}
			got, err := applettest.Run(Sort, c)
			if err != nil {
				t.Fatal(err)
			}
			if got.Status != 0 {
				t.Fatalf("%v: status %d: %s", c.Args, got.Status, got.Stderr)
			}
			return got.Stdout
		}
		if one, four := run("--parallel=1"), run("--parallel=4"); one != four {
			t.Errorf("%v: --parallel=4 gives another answer than --parallel=1", args)
		}
	}
}
