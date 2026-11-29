package expand

import "testing"

// benchWords are words that a loop of a script expands again and again.
var benchWords = []string{
	`plain`,
	`"$x"`,
	`${x%c}`,
	`"${y//./:}"`,
	`${u:-default}`,
	`"${a[@]}"`,
	`${#a[@]}`,
	`$((n * 2 + 1))`,
	`{p,q}.txt`,
	`"${m^^} ${A[k]}"`,
}

// BenchmarkFields measures the expansion of words, which parses each word
// when it expands it (D26), so that a change can be measured with go test
// -bench.
func BenchmarkFields(b *testing.B) {
	cfg := paramEnv()
	for b.Loop() {
		for _, w := range benchWords {
			if _, err := Fields(cfg, w); err != nil {
				b.Fatal(err)
			}
		}
	}
}

// BenchmarkArith measures the expansion and evaluation of the text of an
// arithmetic expression, as (( )) and for (( )) run it.
func BenchmarkArith(b *testing.B) {
	cfg := paramEnv()
	for b.Loop() {
		if _, err := Arith(cfg, "n * 3 + ${#x} - $n"); err != nil {
			b.Fatal(err)
		}
	}
}
