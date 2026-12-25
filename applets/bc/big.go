package bc

import (
	"math/big"
)

// The operations of math/big on long numbers run for seconds, and nothing
// can stop them. The functions of this file split such an operation into
// parts, and ask a.stop between the parts. splitBits is the size of a part
// in bits. An operation of math/big on such parts takes some milliseconds.
const splitBits = 1 << 19

// low returns the n lowest bits of x, which is not negative.
func low(x *big.Int, n int) *big.Int {
	m := new(big.Int).Lsh(one, uint(n))
	return m.And(x, m.Sub(m, one))
}

// one is 1. Nothing changes it.
var one = big.NewInt(1)

// mulBig returns x * y.
func (a *arith) mulBig(x, y *big.Int) *big.Int {
	n, m := x.BitLen(), y.BitLen()
	if n < m {
		x, y, n, m = y, x, m, n
	}
	z := new(big.Int)
	switch {
	case m <= splitBits && n <= 8*splitBits:
		return z.Mul(x, y)
	case a.stop():
		return z
	}
	if x.Sign() < 0 || y.Sign() < 0 {
		z = a.mulBig(new(big.Int).Abs(x), new(big.Int).Abs(y))
		if x.Sign() != y.Sign() {
			z.Neg(z)
		}
		return z
	}
	if n >= 2*m {
		// x is much longer, so each part of x multiplies y.
		h := uint(n / 2)
		x1, x0 := new(big.Int).Rsh(x, h), low(x, int(h))
		z = a.mulBig(x1, y)
		z.Lsh(z, h)
		return z.Add(z, a.mulBig(x0, y))
	}
	// the method of Karatsuba: three products of half the size
	h := uint(n+1) / 2
	x1, x0 := new(big.Int).Rsh(x, h), low(x, int(h))
	y1, y0 := new(big.Int).Rsh(y, h), low(y, int(h))
	z2, z0 := a.mulBig(x1, y1), a.mulBig(x0, y0)
	z1 := a.mulBig(x1.Add(x1, x0), y1.Add(y1, y0))
	z1.Sub(z1, z2)
	z1.Sub(z1, z0)
	z.Lsh(z2, h)
	z.Add(z, z1)
	z.Lsh(z, h)
	return z.Add(z, z0)
}

// quoBig returns x / y without its remainder, as Quo of math/big gives it.
func (a *arith) quoBig(x, y *big.Int) *big.Int {
	q, _ := a.quoRemBig(x, y)
	return q
}

// quoRemBig returns the quotient of x and y, and the remainder, which has
// the sign of x. y is 0 only when a stop cut the operation that made it, and
// then both results are 0.
func (a *arith) quoRemBig(x, y *big.Int) (*big.Int, *big.Int) {
	n, m := x.BitLen(), y.BitLen()
	switch {
	case m == 0:
		return new(big.Int), new(big.Int)
	case n <= 2*splitBits || m <= 64 || n-m <= 64:
		return new(big.Int).QuoRem(x, y, new(big.Int))
	case a.stop():
		return new(big.Int), new(big.Int)
	}
	if x.Sign() < 0 || y.Sign() < 0 {
		q, r := a.quoRemBig(new(big.Int).Abs(x), new(big.Int).Abs(y))
		if x.Sign() != y.Sign() {
			q.Neg(q)
		}
		if x.Sign() < 0 {
			r.Neg(r)
		}
		return q, r
	}
	// The divisor gets a length that halves evenly down to a part, and
	// its highest bit is 1. The dividend is then a row of blocks of that
	// length.
	size := evenly(max(m, splitBits), splitBits)
	shift := uint(size - m)
	x, y = new(big.Int).Lsh(x, shift), new(big.Int).Lsh(y, shift)
	q, r := new(big.Int), new(big.Int)
	for i := x.BitLen() / size; i >= 0; i-- {
		if a.stop() {
			return q, r
		}
		part := low(new(big.Int).Rsh(x, uint(i*size)), size)
		r.Lsh(r, uint(size))
		var d *big.Int
		d, r = a.halve(r.Add(r, part), y, size)
		q.Lsh(q, uint(size))
		q.Add(q, d)
	}
	return q, r.Rsh(r, shift)
}

// halve divides x by y, which has n bits, where x is less than y * 2^n. It
// is the division of Burnikel and Ziegler, which costs as much as some
// products of the same size.
func (a *arith) halve(x, y *big.Int, n int) (*big.Int, *big.Int) {
	if n <= splitBits {
		return new(big.Int).QuoRem(x, y, new(big.Int))
	}
	if a.stop() {
		return new(big.Int), new(big.Int)
	}
	h := n / 2
	q1, r := a.third(new(big.Int).Rsh(x, uint(h)), y, h)
	r.Lsh(r, uint(h))
	q0, r := a.third(r.Add(r, low(x, h)), y, h)
	q1.Lsh(q1, uint(h))
	return q1.Add(q1, q0), r
}

// third divides x by y, which has 2*h bits, where x is less than y * 2^h.
func (a *arith) third(x, y *big.Int, h int) (*big.Int, *big.Int) {
	y1, y0 := new(big.Int).Rsh(y, uint(h)), low(y, h)
	top := new(big.Int).Rsh(x, uint(h))
	var q, r *big.Int
	if new(big.Int).Rsh(top, uint(h)).Cmp(y1) < 0 {
		q, r = a.halve(top, y1, h)
	} else {
		q = new(big.Int).Lsh(one, uint(h))
		q.Sub(q, one)
		r = top.Sub(top, a.mulBig(q, y1))
	}
	r.Lsh(r, uint(h))
	r.Add(r, low(x, h))
	r.Sub(r, a.mulBig(q, y0))
	// The quotient is at most 2 too large.
	for r.Sign() < 0 && !a.stop() {
		q.Sub(q, one)
		r.Add(r, y)
	}
	return q, r
}

// evenly returns the smallest n' that is not less than n and that halves
// evenly until it is at most unit.
func evenly(n, unit int) int {
	k := 1
	for n > unit*k {
		k *= 2
	}
	return (n + k - 1) / k * k
}

// rootBig returns the integer square root of x, which is not negative.
func (a *arith) rootBig(x *big.Int) *big.Int {
	if x.BitLen() <= splitBits {
		return new(big.Int).Sqrt(x)
	}
	// The length becomes 4*n or 4*n - 1 bits, for a shift of an even
	// number of bits, where n halves evenly.
	shift := (4*evenly((x.BitLen()+3)/4, splitBits/4) - x.BitLen()) &^ 1
	s, _ := a.rootRem(new(big.Int).Lsh(x, uint(shift)))
	return s.Rsh(s, uint(shift/2))
}

// rootRem returns the integer square root of x, and x less the square of
// it. The length of x is 4*n or 4*n - 1 bits. It is the method of
// Zimmermann: the root of the upper half, and a division for the rest.
func (a *arith) rootRem(x *big.Int) (*big.Int, *big.Int) {
	if x.BitLen() <= splitBits {
		s := new(big.Int).Sqrt(x)
		return s, new(big.Int).Sub(x, new(big.Int).Mul(s, s))
	}
	if a.stop() {
		return new(big.Int).Set(one), new(big.Int)
	}
	n := (x.BitLen() + 1) / 4
	s, r := a.rootRem(new(big.Int).Rsh(x, uint(2*n)))
	r.Lsh(r, uint(n))
	r.Add(r, low(new(big.Int).Rsh(x, uint(n)), n))
	q, u := a.quoRemBig(r, new(big.Int).Lsh(s, 1))
	s.Lsh(s, uint(n))
	s.Add(s, q)
	r = u.Lsh(u, uint(n))
	r.Add(r, low(x, n))
	r.Sub(r, a.mulBig(q, q))
	for r.Sign() < 0 && !a.stop() {
		r.Add(r, s)
		s.Sub(s, one)
		r.Add(r, s)
	}
	return s, r
}
