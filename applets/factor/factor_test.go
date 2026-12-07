package factor

import (
	"context"
	"math/big"
	"math/rand"
	"testing"

	"github.com/xo/hail/applet/applettest"
)

// TestGolden runs the cases of factor and compares the answers with GNU
// factor.
func TestGolden(t *testing.T) {
	applettest.Golden(t, Factor)
}

// TestFactors checks that the factors of each number multiply to it and
// are prime.
func TestFactors(t *testing.T) {
	for _, s := range []string{"18446744073709551615", "3474749660383", "341550071728321", "1000000016000000063", "2305843009213693951", "36893488147419103231", "340282366920938463463374607431768211455"} {
		n, _ := new(big.Int).SetString(s, 10)
		p := big.NewInt(1)
		for _, f := range factors(context.Background(), n) {
			if !f.ProbablyPrime(20) {
				t.Errorf("%s: the factor %s is not prime", s, f)
			}
			p.Mul(p, f)
		}
		if p.Cmp(n) != 0 {
			t.Errorf("%s: the factors multiply to %s", s, p)
		}
	}
}

// TestFactors64 checks that the factors in 64 bits of random numbers of
// each size multiply to the number and are prime, and that isPrime64
// agrees with math/big on each number.
func TestFactors64(t *testing.T) {
	rng := rand.New(rand.NewSource(1))
	nums := []uint64{2, 3, 4, 997 * 997, 1009 * 1009, 1000003 * 1000003, 4294967291 * 4294967279,
		3215031751, 2152302898747, 3474749660383, 341550071728321, 3825123056546413051, 1<<64 - 1, 1<<64 - 59}
	for bits := 2; bits <= 64; bits++ {
		for range 300 {
			nums = append(nums, rng.Uint64()>>(64-bits)|1<<(bits-1))
		}
	}
	for _, n := range nums {
		bn := new(big.Int).SetUint64(n)
		if got, want := isPrime64(n), bn.ProbablyPrime(20); got != want {
			t.Errorf("%d: isPrime64 is %t, want %t", n, got, want)
		}
		p := big.NewInt(1)
		last := uint64(0)
		for _, f := range factors64(context.Background(), n) {
			if !new(big.Int).SetUint64(f).ProbablyPrime(20) {
				t.Errorf("%d: the factor %d is not prime", n, f)
			}
			if f < last {
				t.Errorf("%d: the factor %d comes after %d", n, f, last)
			}
			last = f
			p.Mul(p, new(big.Int).SetUint64(f))
		}
		if p.Cmp(bn) != 0 {
			t.Errorf("%d: the factors multiply to %s", n, p)
		}
	}
}
