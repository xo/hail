package bc

import (
	"math"
	"math/big"
	"math/bits"
)

// The functions of the library of -l compute in fixed point: a number x is
// the integer x * 2^p for a precision of p bits. Each function reduces its
// argument, adds the series of Taylor, and undoes the reduction. The
// function near then cuts the result to the digits that bc gives.
//
// GNU bc computes with a few digits more than it gives, and drops the digits
// past them at each step. So its result for sin(0.00001) with 5 digits is
// .00001, and not .00000, which the digits of the sine give. The functions
// below give the digits that GNU bc keeps, as its answers show. For a large
// argument of a sine or a cosine, GNU bc has too few digits of pi, and its
// last digits are wrong. The applet gives the right ones there.

// guard returns how many digits more than scale the result of a function is
// rounded to, or a negative number when no digit is rounded.
type guard func(scale int) int

func noGuard(int) int         { return -1 }
func arcGuard(int) int        { return 3 }
func sineGuard(scale int) int { return scale/10 + 2 }

func cosineGuard(scale int) int {
	if scale < 2 {
		return -1
	}
	return max(4, scale/5+1)
}

// near returns the value of f with scale digits. f takes a precision and
// returns a fixed point number of that precision, whose error is below 2^8
// units. need is a precision at which the error cannot matter any more.
func (a *arith) near(scale int, g guard, need int, f func(p int) *big.Int) (num, error) {
	extra := g(scale)
	round := extra >= 0
	extra = max(extra, 0)
	if scale > maxBits/8 {
		return num{}, ErrTooLarge
	}
	ten, err := a.pow(10, scale+extra)
	if err != nil {
		return num{}, err
	}
	past, err := a.pow(10, extra)
	if err != nil {
		return num{}, err
	}
	p := digitBits(scale+extra) + 40
	for {
		v := f(p)
		if a.stop() {
			return num{}, nil
		}
		cut := func(d int64) *big.Int {
			t := new(big.Int).Add(v, big.NewInt(d))
			neg := t.Sign() < 0
			t = a.mulBig(t.Abs(t), ten)
			if round {
				t.Add(t, new(big.Int).Lsh(one, uint(p-1)))
			}
			t.Rsh(t, uint(p))
			if extra > 0 {
				t = a.quoBig(t, past)
			}
			if neg {
				t.Neg(t)
			}
			return t
		}
		lo, hi := cut(-256), cut(256)
		if a.stop() {
			return num{}, nil
		}
		if lo.Cmp(hi) == 0 {
			return bigNum(lo, scale), nil
		}
		if p > need {
			return bigNum(cut(0), scale), nil
		}
		p *= 2
	}
}

// fixed returns n in fixed point with the precision p.
func (a *arith) fixed(n num, p int) *big.Int {
	v := new(big.Int).Lsh(n.value(), uint(p))
	if n.scale > 0 {
		t, err := a.pow(10, n.scale)
		if err != nil {
			return v
		}
		v = a.quoBig(v, t)
	}
	return v
}

// mulFixed returns x * y in fixed point.
func (a *arith) mulFixed(x, y *big.Int, p int) *big.Int {
	z := a.mulBig(x, y)
	return z.Rsh(z, uint(p))
}

// needBits returns the precision at which the function near stops for the
// argument x: the digits of a result can follow the digits of x closely,
// up to about twice its scale.
func needBits(x num, scale int) int {
	return digitBits(scale) + 2*digitBits(x.scale) + 64
}

// magnitude returns the size of n as a float64, for an estimate.
func magnitude(n num) float64 {
	b := n.bitLen()
	if b == 0 {
		return 0
	}
	v := n.value()
	e := 0
	if b > 60 {
		e = b - 60
		v = new(big.Int).Rsh(v, uint(e))
		if v.Sign() < 0 {
			v.Add(v, one)
		}
	}
	m := math.Abs(float64(v.Int64()))
	return m * math.Pow(2, float64(e)-float64(n.scale)*math.Log2(10))
}

// exp returns e^x.
func (a *arith) exp(x num, scale int) (num, error) {
	if x.sign() == 0 {
		return a.one(scale)
	}
	size := magnitude(x)
	switch {
	case x.sign() < 0 && size*math.Log10(math.E) > float64(scale)+1:
		return num{scale: scale}, nil
	case size*math.Log2(math.E) > maxBits/2:
		return num{}, ErrTooLarge
	}
	return a.near(scale, noGuard, needBits(x, scale), func(p int) *big.Int {
		return a.expFixed(x, size, p)
	})
}

// one returns 1 with scale digits after the point.
func (a *arith) one(scale int) (num, error) {
	if scale > maxBits {
		return num{}, ErrTooLarge
	}
	b, err := a.rescale(num{small: 1}, scale)
	if err != nil {
		return num{}, err
	}
	return bigNum(new(big.Int).Set(b), scale), nil
}

// expFixed returns e^x in fixed point, where size is the size of x. It
// divides x by 2^k, adds the series, and squares the sum k times.
func (a *arith) expFixed(x num, size float64, p int) *big.Int {
	j := int(math.Sqrt(float64(p)))*2/3 + 1
	k := j + max(0, int(math.Log2(size+1))+1)
	q := p + k + 24
	if x.sign() > 0 {
		q += int(size*math.Log2(math.E)) + 2
	}
	r := a.fixed(x, q)
	r.Abs(r).Rsh(r, uint(k))
	sum := new(big.Int).Lsh(one, uint(q))
	term := new(big.Int).Set(sum)
	for i := int64(1); term.Sign() != 0 && !a.stop(); i++ {
		term = a.mulFixed(term, r, q)
		term.Quo(term, big.NewInt(i))
		sum.Add(sum, term)
	}
	for range k {
		sum = a.mulFixed(sum, sum, q)
	}
	if x.sign() < 0 {
		sum = a.quoBig(new(big.Int).Lsh(one, uint(2*q)), sum)
	}
	return sum.Rsh(sum, uint(q-p))
}

// ln returns the natural logarithm of x. As in GNU bc, the result for a
// number that is not above 0 is the lowest number with as many digits
// before the point as after it.
func (a *arith) ln(x num, scale int) (num, error) {
	if x.sign() <= 0 {
		o, err := a.one(scale)
		if err != nil {
			return num{}, err
		}
		t := new(big.Int).Set(o.value())
		t.Sub(one, t)
		b, err := a.rescale(bigNum(t, 0), scale)
		if err != nil {
			return num{}, err
		}
		return bigNum(new(big.Int).Set(b), scale), nil
	}
	if c, err := a.cmp(x, num{small: 1}); err != nil || c == 0 {
		return num{scale: scale}, err
	}
	return a.near(scale, noGuard, needBits(x, scale), func(p int) *big.Int {
		return a.lnFixed(x, p)
	})
}

// lnFixed returns the logarithm of x in fixed point. It takes x as
// m * 2^n, with m near 1, and takes the square root of m some times.
func (a *arith) lnFixed(x num, p int) *big.Int {
	j := int(math.Sqrt(float64(p)))/4 + 1
	v := x.value()
	den := one
	if x.scale > 0 {
		t, err := a.pow(10, x.scale)
		if err != nil {
			return new(big.Int)
		}
		den = t
	}
	n := v.BitLen() - den.BitLen()
	q := p + j + 24 + bits.Len(uint(max(n, -n)))
	m := a.quoBig(new(big.Int).Lsh(v, uint(q+max(-n, 0))), new(big.Int).Lsh(den, uint(max(n, 0))))
	// m is between 1/2 and 2, and becomes a number from 3/4 to 3/2.
	switch t := new(big.Int).Rsh(m, uint(q-3)).Int64(); {
	case t < 6:
		m.Lsh(m, 1)
		n--
	case t >= 12:
		m.Rsh(m, 1)
		n++
	}
	for range j {
		m = a.rootBig(m.Lsh(m, uint(q)))
	}
	// ln(m) = 2 * artanh((m-1) / (m+1))
	unit := new(big.Int).Lsh(one, uint(q))
	t := a.quoBig(new(big.Int).Lsh(new(big.Int).Sub(m, unit), uint(q)), new(big.Int).Add(m, unit))
	sum := a.oddSeries(t, q, false)
	sum.Lsh(sum, uint(j+1))
	if n != 0 {
		sum.Add(sum, new(big.Int).Mul(a.lnTwo(q), big.NewInt(int64(n))))
	}
	return sum.Rsh(sum, uint(q-p))
}

// oddSeries returns t + t^3/3 + t^5/5 and so on, which is artanh(t), or
// with each second term taken away when alternate is true, which is
// arctan(t).
func (a *arith) oddSeries(t *big.Int, q int, alternate bool) *big.Int {
	square := a.mulFixed(t, t, q)
	sum, power := new(big.Int).Set(t), new(big.Int).Abs(t)
	neg := t.Sign() < 0
	for i := int64(3); power.Sign() != 0 && !a.stop(); i += 2 {
		power = a.mulFixed(power, square, q)
		d := new(big.Int).Quo(power, big.NewInt(i))
		if neg != (alternate && i&2 != 0) {
			sum.Sub(sum, d)
		} else {
			sum.Add(sum, d)
		}
	}
	return sum
}

// inverseSeries returns artanh(1/n) in fixed point, or arctan(1/n) when
// alternate is true.
func (a *arith) inverseSeries(n int64, q int, alternate bool) *big.Int {
	power := new(big.Int).Lsh(one, uint(q))
	power.Quo(power, big.NewInt(n))
	sum, square, d := new(big.Int).Set(power), big.NewInt(n*n), new(big.Int)
	for i := int64(3); power.Sign() != 0 && !a.stop(); i += 2 {
		power.Quo(power, square)
		d.Quo(power, big.NewInt(i))
		if alternate && i&2 != 0 {
			sum.Sub(sum, d)
		} else {
			sum.Add(sum, d)
		}
	}
	return sum
}

// constant is a number in fixed point that several functions use.
type constant struct {
	value *big.Int
	bits  int
}

// at returns the constant with q bits, and computes it with f when it has
// fewer.
func (c *constant) at(a *arith, q int, f func(q int) *big.Int) *big.Int {
	if c.bits < q {
		// 24 bits more take up the error of each term that the series
		// drops.
		v := f(q + 24)
		if a.stop() {
			return v
		}
		c.value, c.bits = v.Rsh(v, 24), q
	}
	return new(big.Int).Rsh(c.value, uint(c.bits-q))
}

// lnTwo returns ln(2), from 18 artanh(1/26) - 2 artanh(1/4801)
// + 8 artanh(1/8749).
func (a *arith) lnTwo(q int) *big.Int {
	return a.two.at(a, q, func(q int) *big.Int {
		v := a.inverseSeries(26, q, false)
		v.Mul(v, big.NewInt(18))
		t := a.inverseSeries(4801, q, false)
		v.Sub(v, t.Lsh(t, 1))
		t = a.inverseSeries(8749, q, false)
		return v.Add(v, t.Lsh(t, 3))
	})
}

// piFixed returns pi, from the formula of Machin:
// 16 arctan(1/5) - 4 arctan(1/239).
func (a *arith) piFixed(q int) *big.Int {
	return a.pi.at(a, q, func(q int) *big.Int {
		v := a.inverseSeries(5, q, true)
		v.Lsh(v, 4)
		t := a.inverseSeries(239, q, true)
		return v.Sub(v, t.Lsh(t, 2))
	})
}

// atan returns the arctangent of x.
func (a *arith) atan(x num, scale int) (num, error) {
	if x.sign() == 0 {
		return num{}, nil
	}
	return a.near(scale, arcGuard, needBits(x, scale), func(p int) *big.Int {
		return a.atanFixed(x, p)
	})
}

// atanFixed returns the arctangent of x in fixed point. A number above 1
// gives pi/2 less the arctangent of its inverse. The arctangent of a
// number t is twice that of t / (1 + sqrt(1 + t^2)).
func (a *arith) atanFixed(x num, p int) *big.Int {
	j := int(math.Sqrt(float64(p)))/4 + 1
	q := p + j + 24
	unit := new(big.Int).Lsh(one, uint(q))
	den := one
	if x.scale > 0 {
		t, err := a.pow(10, x.scale)
		if err != nil {
			return new(big.Int)
		}
		den = t
	}
	v := new(big.Int).Abs(x.value())
	above := v.Cmp(den)
	var sum *big.Int
	if above == 0 {
		sum = a.piFixed(q)
		sum.Rsh(sum, 2)
	} else {
		if above > 0 {
			v, den = den, v
		}
		t := a.quoBig(new(big.Int).Lsh(v, uint(q)), den)
		for range j {
			s := a.mulBig(t, t)
			s = a.rootBig(s.Add(s, new(big.Int).Lsh(one, uint(2*q))))
			t = a.quoBig(t.Lsh(t, uint(q)), s.Add(s, unit))
		}
		sum = a.oddSeries(t, q, true)
		sum.Lsh(sum, uint(j))
		if above > 0 {
			h := a.piFixed(q)
			sum.Sub(h.Rsh(h, 1), sum)
		}
	}
	if x.sign() < 0 {
		sum.Neg(sum)
	}
	return sum.Rsh(sum, uint(q-p))
}

// sin returns the sine of x.
func (a *arith) sin(x num, scale int) (num, error) {
	if x.sign() == 0 {
		return num{}, nil
	}
	return a.wave(x, scale, sineGuard, 3)
}

// cos returns the cosine of x.
func (a *arith) cos(x num, scale int) (num, error) {
	if x.sign() == 0 {
		return a.one(scale)
	}
	return a.wave(x, scale, cosineGuard, 0)
}

// wave returns the cosine of x plus quarters quarters of a turn. For 3 of
// them it is the sine of x.
func (a *arith) wave(x num, scale int, g guard, quarters int64) (num, error) {
	size := math.Log2(magnitude(x) + 1)
	if size > maxBits/8 || math.IsInf(size, 1) {
		size = float64(x.bitLen()) - float64(x.scale)*math.Log2(10) + 1
	}
	if size > maxBits/8 {
		return num{}, ErrTooLarge
	}
	return a.near(scale, g, needBits(x, scale), func(p int) *big.Int {
		q := p + int(size) + 32
		half := a.piFixed(q)
		half.Rsh(half, 1)
		if half.Sign() == 0 {
			return half
		}
		v := a.fixed(x, q)
		if quarters == 0 {
			v.Abs(v)
		}
		neg := v.Sign() < 0
		n, r := a.quoRemBig(v.Abs(v), half)
		m := (n.Uint64() + uint64(quarters)) % 4
		if m&1 != 0 {
			r.Sub(half, r)
		}
		q = p + 32
		c := a.cosFixed(r.Rsh(r, uint(int(size))), q)
		if (m == 1 || m == 2) != neg {
			c.Neg(c)
		}
		return c.Rsh(c, 32)
	})
}

// cosFixed returns the cosine of t, from 0 to pi/2, in fixed point. It
// divides t by 2^j and adds the series of v = 1 - cos(t). The value for
// twice the angle is then 2v(2 - v).
func (a *arith) cosFixed(t *big.Int, p int) *big.Int {
	j := int(math.Sqrt(float64(p)))/2 + 1
	q := p + 2*j + 24
	square := new(big.Int).Lsh(t, uint(q-p-j))
	square = a.mulFixed(square, square, q)
	term := new(big.Int).Rsh(square, 1)
	v := new(big.Int).Set(term)
	for i := int64(3); term.Sign() != 0 && !a.stop(); i += 2 {
		term = a.mulFixed(term, square, q)
		term.Quo(term, big.NewInt(i*(i+1)))
		if i&2 != 0 {
			v.Sub(v, term)
		} else {
			v.Add(v, term)
		}
	}
	two := new(big.Int).Lsh(one, uint(q+1))
	for range j {
		v = a.mulFixed(v, new(big.Int).Sub(two, v), q)
		v.Lsh(v, 1)
	}
	v.Sub(two.Rsh(two, 1), v)
	return v.Rsh(v, uint(q-p))
}

// bessel returns the function of Bessel of the integer order n of x.
func (a *arith) bessel(n, x num, scale int) (num, error) {
	n, err := a.cut(n, 0)
	if err != nil {
		return num{}, err
	}
	odd := n.value().Bit(0) != 0
	flip := odd && n.sign() < 0
	order, ok := a.int64(n)
	order = max(order, -order)
	if x.sign() == 0 {
		if ok && order == 0 {
			return a.one(scale)
		}
		return num{scale: scale}, nil
	}
	size := magnitude(x)
	if size*2 > maxBits {
		return num{}, ErrTooLarge
	}
	if !ok || float64(order) > 1e12 {
		// The result has only zeros long before such an order.
		return num{scale: scale}, nil
	}
	g := noGuard
	if order == 0 {
		g = arcGuard
	}
	return a.near(scale, g, needBits(x, scale), func(p int) *big.Int {
		// The terms grow to about e^x before they cancel each other.
		q := p + int(size*math.Log2(math.E)) + 32 + bits.Len64(uint64(size))
		half := a.fixed(x, q)
		half.Rsh(half, 1)
		term := new(big.Int).Lsh(one, uint(q))
		for i := int64(1); i <= order && term.Sign() != 0 && !a.stop(); i++ {
			term = a.mulFixed(term, half, q)
			term.Quo(term, big.NewInt(i))
		}
		square := a.mulFixed(half, half, q)
		sum := new(big.Int).Set(term)
		for i := int64(1); term.Sign() != 0 && !a.stop(); i++ {
			term = a.mulBig(term, square)
			term.Quo(term.Rsh(term, uint(q)), big.NewInt(i))
			term.Quo(term, big.NewInt(i+order))
			term.Neg(term)
			sum.Add(sum, term)
		}
		if flip {
			sum.Neg(sum)
		}
		return sum.Rsh(sum, uint(q-p))
	})
}

// library defines the functions of -l. A program can define each one
// again.
func (p *parser) library() {
	one := func(f func(a *arith, x num, scale int) (num, error)) func(*arith, []num, int) (num, error) {
		return func(a *arith, args []num, scale int) (num, error) {
			return f(a, args[0], scale)
		}
	}
	// GNU bc numbers its functions in this order.
	for _, f := range []*function{
		{name: "e", builtin: one((*arith).exp)},
		{name: "l", builtin: one((*arith).ln)},
		{name: "s", builtin: one((*arith).sin)},
		{name: "c", builtin: one((*arith).cos)},
		{name: "a", builtin: one((*arith).atan)},
		{name: "j", builtin: func(a *arith, args []num, scale int) (num, error) {
			return a.bessel(args[0], args[1], scale)
		}, params: []param{{name: "n"}}},
	} {
		f.defined = true
		f.params = append(f.params, param{name: "x"})
		// functionID can move the list, so it comes before the assignment.
		id := p.functionID(f.name)
		p.m.funcs[id] = f
	}
}
