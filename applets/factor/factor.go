// Package factor is the applet factor, which follows GNU factor (D47,
// D51). It writes the prime factors of each number, from the operands or
// from the words of the standard input. A number below 2^64 is factored
// in words of 64 bits, and a larger one in big integers, with trial
// division, the test of Miller and Rabin, and the rho method of Pollard
// as Brent improved it.
//
// In words of 64 bits, a trial division is a multiplication by the
// inverse of the prime modulo 2^64, and the test and the rho method
// multiply in the form of Montgomery, with no division.
package factor

import (
	"bufio"
	"context"
	"io"
	"math"
	"math/big"
	"math/bits"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/xo/hail/applet"
	"github.com/xo/ox"
)

// Factor is the applet factor.
var Factor = &applet.Command{Name: "factor", Run: run}

// run runs factor.
func run(ctx context.Context, inv *applet.Invocation) applet.Result {
	var exponents bool
	operands, res, ok := inv.Parse(applet.Spec{
		Usage:    "write the prime factors of each NUMBER, or of each word of the standard input",
		Operands: "[NUMBER]...",
		Flags: ox.Flags().
			Bool("exponents", "write a factor that repeats as p^e", ox.Short("h"), ox.Bind(&exponents)),
	})
	if !ok {
		return res
	}
	w := bufio.NewWriterSize(inv.Stdout, 32*1024)
	status := 0
	var line []byte
	one := func(s string) error {
		var ok bool
		line, ok = appendLine(ctx, line[:0], s, exponents)
		if !ok {
			if err := w.Flush(); err != nil {
				return err
			}
			inv.Errorf("%s is not a valid positive integer", inv.Quote(s))
			status = 1
			return nil
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		_, err := w.Write(line)
		return err
	}
	var err error
	if len(operands) > 0 {
		for _, s := range operands {
			if err = one(s); err != nil {
				break
			}
		}
	} else {
		err = words(ctx, inv.Stdin, one)
	}
	if err == nil {
		err = w.Flush()
	}
	switch {
	case err != nil && ctx.Err() != nil:
		return applet.Canceled(ctx)
	case err != nil:
		return inv.WriteError(err)
	}
	return applet.Exit(status)
}

// words calls f with each word of r, between white space.
func words(ctx context.Context, r io.Reader, f func(string) error) error {
	s := bufio.NewScanner(r)
	s.Buffer(make([]byte, 64*1024), 1<<30)
	s.Split(bufio.ScanWords)
	for s.Scan() {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := f(s.Text()); err != nil {
			return err
		}
	}
	return s.Err()
}

// appendLine appends the line of factor for the number s to dst, and
// returns false when s is not a number. The number may have spaces and a
// + before its digits.
func appendLine(ctx context.Context, dst []byte, s string, exponents bool) ([]byte, bool) {
	t := strings.TrimLeft(s, " ")
	t = strings.TrimPrefix(t, "+")
	if t == "" {
		return dst, false
	}
	for i := 0; i < len(t); i++ {
		if t[i] < '0' || t[i] > '9' {
			return dst, false
		}
	}
	if n, err := strconv.ParseUint(t, 10, 64); err == nil {
		dst = strconv.AppendUint(dst, n, 10)
		dst = append(dst, ':')
		var ps []uint64
		if n > 1 {
			ps = factors64(ctx, n)
		}
		for i := 0; i < len(ps); {
			j := i
			for j < len(ps) && ps[j] == ps[i] {
				j++
			}
			dst = appendFactor(dst, strconv.AppendUint(nil, ps[i], 10), j-i, exponents)
			i = j
		}
		return append(dst, '\n'), true
	}
	n, _ := new(big.Int).SetString(t, 10)
	dst = n.Append(dst, 10)
	dst = append(dst, ':')
	ps := factors(ctx, n)
	for i := 0; i < len(ps); {
		j := i
		for j < len(ps) && ps[j].Cmp(ps[i]) == 0 {
			j++
		}
		dst = appendFactor(dst, ps[i].Append(nil, 10), j-i, exponents)
		i = j
	}
	return append(dst, '\n'), true
}

// appendFactor appends the digits of a factor that repeats k times to dst.
func appendFactor(dst, digits []byte, k int, exponents bool) []byte {
	if exponents {
		dst = append(dst, ' ')
		dst = append(dst, digits...)
		if k > 1 {
			dst = append(dst, '^')
			dst = strconv.AppendInt(dst, int64(k), 10)
		}
		return dst
	}
	for range k {
		dst = append(dst, ' ')
		dst = append(dst, digits...)
	}
	return dst
}

// factors returns the prime factors of n, from the smallest.
func factors(ctx context.Context, n *big.Int) []*big.Int {
	var out []*big.Int
	if n.Sign() == 0 || n.Cmp(big.NewInt(1)) == 0 {
		return nil
	}
	if n.IsUint64() {
		for _, p := range factors64(ctx, n.Uint64()) {
			out = append(out, new(big.Int).SetUint64(p))
		}
		return out
	}
	m := new(big.Int).Set(n)
	for _, p := range smallPrimes() {
		bp := big.NewInt(int64(p))
		r := new(big.Int)
		for {
			q, rem := new(big.Int).QuoRem(m, bp, r)
			if rem.Sign() != 0 {
				break
			}
			m = q
			out = append(out, bp)
		}
	}
	out = append(out, factorBig(ctx, m)...)
	slices.SortFunc(out, func(a, b *big.Int) int { return a.Cmp(b) })
	return out
}

// smallPrimes returns the primes below 1000, for trial division. The first
// call finds them, so that no other applet waits for them at the start of the
// process.
var smallPrimes = sync.OnceValue(func() []uint64 {
	var ps []uint64
	for p := uint64(2); p < 1000; p++ {
		prime := true
		for _, q := range ps {
			if p%q == 0 {
				prime = false
				break
			}
		}
		if prime {
			ps = append(ps, p)
		}
	}
	return ps
})

// divisor is an odd prime p for trial division by a multiplication. inv
// is the inverse of p modulo 2^64, and lim is the largest quotient by p in
// 64 bits. p divides n when n*inv is at most lim, and n*inv is then n/p.
type divisor struct {
	p, inv, lim uint64
}

// divisors returns the odd primes below 1000.
var divisors = sync.OnceValue(func() []divisor {
	primes := smallPrimes()[1:]
	ds := make([]divisor, 0, len(primes))
	for _, p := range primes {
		ds = append(ds, divisor{p: p, inv: inverse(p), lim: math.MaxUint64 / p})
	}
	return ds
})

// inverse returns the inverse of the odd number n modulo 2^64. Each step
// of Newton doubles the bits that are right, and n is its own inverse in
// 3 bits.
func inverse(n uint64) uint64 {
	x := n
	for range 5 {
		x *= 2 - n*x
	}
	return x
}

// factorBig returns the prime factors of n, which has no factor below
// 1000, in no order.
func factorBig(ctx context.Context, n *big.Int) []*big.Int {
	switch {
	case n.Cmp(big.NewInt(1)) == 0:
		return nil
	case n.IsUint64():
		var out []*big.Int
		for _, p := range factors64(ctx, n.Uint64()) {
			out = append(out, new(big.Int).SetUint64(p))
		}
		return out
	case n.ProbablyPrime(25):
		return []*big.Int{n}
	}
	for c := int64(1); ; c++ {
		if ctx.Err() != nil {
			return []*big.Int{n}
		}
		d := rhoBig(ctx, n, c)
		if d != nil && d.Cmp(n) != 0 {
			q := new(big.Int).Quo(n, d)
			return append(factorBig(ctx, d), factorBig(ctx, q)...)
		}
	}
}

// rhoBig looks for a factor of n with the rho method of Pollard, in the
// form of Brent, with the map x*x+c. It returns nil when it fails.
func rhoBig(ctx context.Context, n *big.Int, c int64) *big.Int {
	bc := big.NewInt(c)
	y := big.NewInt(2)
	x := new(big.Int)
	ys := new(big.Int)
	q := big.NewInt(1)
	g := big.NewInt(1)
	t := new(big.Int)
	f := func(v *big.Int) {
		v.Mul(v, v)
		v.Add(v, bc)
		v.Mod(v, n)
	}
	const m = 128
	for r := 1; g.Cmp(big.NewInt(1)) == 0; r *= 2 {
		x.Set(y)
		for range r {
			f(y)
		}
		for k := 0; k < r && g.Cmp(big.NewInt(1)) == 0; k += m {
			if ctx.Err() != nil {
				return nil
			}
			ys.Set(y)
			for i := 0; i < min(m, r-k); i++ {
				f(y)
				t.Sub(x, y)
				t.Abs(t)
				q.Mul(q, t)
				q.Mod(q, n)
			}
			g.GCD(nil, nil, q, n)
		}
	}
	if g.Cmp(n) == 0 {
		for {
			f(ys)
			t.Sub(x, ys)
			t.Abs(t)
			g.GCD(nil, nil, t, n)
			if g.Cmp(big.NewInt(1)) != 0 {
				break
			}
		}
	}
	if g.Cmp(n) == 0 {
		return nil
	}
	return g
}

// factors64 returns the prime factors of n, which is not 0, from the
// smallest.
func factors64(ctx context.Context, n uint64) []uint64 {
	var out []uint64
	k := bits.TrailingZeros64(n)
	for range k {
		out = append(out, 2)
	}
	n >>= k
	for _, d := range divisors() {
		if d.p*d.p > n {
			// n has no factor below p, and so it is 1 or a prime
			if n > 1 {
				out = append(out, n)
			}
			return out
		}
		for {
			q := n * d.inv
			if q > d.lim {
				break
			}
			out = append(out, d.p)
			n = q
		}
	}
	out = append(out, factorRest64(ctx, n)...)
	slices.Sort(out)
	return out
}

// factorRest64 returns the prime factors of n, which has no factor below
// 1000, in no order.
func factorRest64(ctx context.Context, n uint64) []uint64 {
	switch {
	case n == 1:
		return nil
	case n < 1000*1000 || isPrime64(n):
		return []uint64{n}
	}
	for c := uint64(1); ; c++ {
		if ctx.Err() != nil {
			return []uint64{n}
		}
		if d := rho64(n, c); d != 0 && d != n {
			return append(factorRest64(ctx, d), factorRest64(ctx, n/d)...)
		}
	}
}

// mulMod returns a*b mod n.
func mulMod(a, b, n uint64) uint64 {
	hi, lo := bits.Mul64(a, b)
	_, r := bits.Div64(hi%n, lo, n)
	return r
}

// mont is the arithmetic modulo an odd n in the form of Montgomery, in
// which a number a is held as a*2^64 mod n. inv is the inverse of n
// modulo 2^64, one is 2^64 mod n, the form of 1, and r2 is 2^128 mod n.
type mont struct {
	n, inv, one, r2 uint64
}

// newMont returns the arithmetic modulo the odd number n, above 1.
func newMont(n uint64) mont {
	one := -n % n
	return mont{n: n, inv: inverse(n), one: one, r2: mulMod(one, one, n)}
}

// reduce returns hi*2^64+lo divided by 2^64 modulo n, for a number below
// n*2^64. The multiple q*n of n has the same low word as the number, and
// so the difference of the high words is the quotient.
func (m mont) reduce(hi, lo uint64) uint64 {
	q := lo * m.inv
	h, _ := bits.Mul64(q, m.n)
	r := hi - h
	if hi < h {
		r += m.n
	}
	return r
}

// mul returns the product of a and b in the form of Montgomery.
func (m mont) mul(a, b uint64) uint64 {
	return m.reduce(bits.Mul64(a, b))
}

// to returns a in the form of Montgomery.
func (m mont) to(a uint64) uint64 {
	return m.mul(a%m.n, m.r2)
}

// pow returns a^e, with a in the form of Montgomery.
func (m mont) pow(a, e uint64) uint64 {
	r := m.one
	for e > 0 {
		if e&1 == 1 {
			r = m.mul(r, a)
		}
		a = m.mul(a, a)
		e >>= 1
	}
	return r
}

// bases returns the bases of the test of Miller and Rabin that decide
// every number below n. Each limit is the least strong pseudoprime to the
// primes up to the last base, from the published tables.
func bases(n uint64) []uint64 {
	all := []uint64{2, 3, 5, 7, 11, 13, 17, 19, 23, 29, 31, 37}
	switch {
	case n < 2152302898747:
		return all[:5]
	case n < 3474749660383:
		return all[:6]
	case n < 341550071728321:
		return all[:7]
	case n < 3825123056546413051:
		return all[:9]
	}
	return all
}

// isPrime64 tests n with the test of Miller and Rabin, with bases that
// decide every number below 2^64.
func isPrime64(n uint64) bool {
	if n < 2 {
		return false
	}
	for _, p := range []uint64{2, 3, 5, 7, 11, 13, 17, 19, 23, 29, 31, 37} {
		if n%p == 0 {
			return n == p
		}
	}
	s := bits.TrailingZeros64(n - 1)
	d := (n - 1) >> s
	m := newMont(n)
	minus := n - m.one
outer:
	for _, a := range bases(n) {
		x := m.pow(m.to(a), d)
		if x == m.one || x == minus {
			continue
		}
		for range s - 1 {
			x = m.mul(x, x)
			if x == minus {
				continue outer
			}
		}
		return false
	}
	return true
}

// gcd returns the greatest common divisor of a and b, by the binary
// method.
func gcd(a, b uint64) uint64 {
	if a == 0 {
		return b
	}
	if b == 0 {
		return a
	}
	k := bits.TrailingZeros64(a | b)
	a >>= bits.TrailingZeros64(a)
	for b != 0 {
		b >>= bits.TrailingZeros64(b)
		if a > b {
			a, b = b, a
		}
		b -= a
	}
	return a << k
}

// rho64 looks for a factor of the odd number n with the rho method of
// Pollard, in the form of Brent, with the map x*x+c. It works in the form
// of Montgomery, which changes the map but not the factors, because 2^64
// has no factor in common with n. It returns 0 when it fails.
func rho64(n, c uint64) uint64 {
	mt := newMont(n)
	f := func(v uint64) uint64 {
		v = mt.mul(v, v) + c
		if v >= n || v < c {
			v -= n
		}
		return v
	}
	const m = 128
	y, x, ys := mt.to(2), uint64(0), uint64(0)
	q, g := mt.one, uint64(1)
	for r := 1; g == 1; r *= 2 {
		x = y
		for range r {
			y = f(y)
		}
		for k := 0; k < r && g == 1; k += m {
			ys = y
			for i := 0; i < min(m, r-k); i++ {
				y = f(y)
				d := x - y
				if y > x {
					d = y - x
				}
				q = mt.mul(q, d)
			}
			g = gcd(q, n)
		}
	}
	if g == n {
		for {
			ys = f(ys)
			d := x - ys
			if ys > x {
				d = ys - x
			}
			g = gcd(d, n)
			if g != 1 {
				break
			}
		}
	}
	if g == n {
		return 0
	}
	return g
}
