package bc

import (
	"math"
	"math/big"
	"math/bits"
)

// maxScale is the largest value of scale, obase and history, INT_MAX of C,
// as in GNU bc.
const maxScale = math.MaxInt32

// maxBits is the size of the largest number, in bits. It is about 80
// million digits in 32 MB. GNU bc has no such limit and ends when it finds
// no memory. The applet can run in the process of a shell, so it stops
// first.
const maxBits = 1 << 28

// maxSmall is the largest value of num.small. The sum of two such values
// fits in 64 bits.
const maxSmall = 1<<62 - 1

// fault is an error of the arithmetic, which ends the block of statements
// that runs. Its text is the message of the applet.
type fault string

func (f fault) Error() string {
	return string(f)
}

// The faults of the arithmetic.
const (
	ErrDivide   = fault("Divide by zero")
	ErrModulo   = fault("Modulo by zero")
	ErrInverse  = fault("divide by zero")
	ErrRoot     = fault("Square root of a negative number")
	ErrExponent = fault("exponent too large in raise")
	ErrTooLarge = fault("number too large")
)

// num is a number of bc: an integer, divided by 10 to the power of scale.
// The integer is in small when it fits there, and then big is nil. A num
// never changes, so two variables can hold the same big.
type num struct {
	big   *big.Int
	small int64
	scale int
}

// intNum returns the number n, with a scale of 0.
func intNum(n int64) num {
	if n > maxSmall || n < -maxSmall {
		return num{big: big.NewInt(n)}
	}
	return num{small: n}
}

// boolNum returns 1 for true and 0 for false.
func boolNum(b bool) num {
	if b {
		return num{small: 1}
	}
	return num{}
}

// bigNum returns the number b / 10^scale. It takes b over.
func bigNum(b *big.Int, scale int) num {
	if b.BitLen() <= 62 {
		return num{small: b.Int64(), scale: scale}
	}
	return num{big: b, scale: scale}
}

// sign returns -1, 0 or 1, as the sign of n.
func (n num) sign() int {
	switch {
	case n.big != nil:
		return n.big.Sign()
	case n.small > 0:
		return 1
	case n.small < 0:
		return -1
	}
	return 0
}

// value returns the integer of n, which the caller must not change.
func (n num) value() *big.Int {
	if n.big != nil {
		return n.big
	}
	return big.NewInt(n.small)
}

// bitLen returns the number of bits of the integer of n.
func (n num) bitLen() int {
	if n.big != nil {
		return n.big.BitLen()
	}
	return bits.Len64(uint64(max(n.small, -n.small)))
}

// neg returns -n.
func (n num) neg() num {
	if n.big != nil {
		return num{big: new(big.Int).Neg(n.big), scale: n.scale}
	}
	return num{small: -n.small, scale: n.scale}
}

// pow10s holds the powers of 10 that fit in 64 bits.
var pow10s = func() (p [19]int64) {
	p[0] = 1
	for i := 1; i < len(p); i++ {
		p[i] = p[i-1] * 10
	}
	return p
}()

// arith computes. It holds the powers that the last operations used, and
// the test that says that the applet must stop. After that test is true,
// each operation returns at once with a number that means nothing, and
// the caller must ask the test before it uses the result.
type arith struct {
	stop func() bool
	// pows holds powers of a base, by the base and the exponent.
	pows map[[2]int]*big.Int
	// held is the size of pows, in bits.
	held int
	// pi and two hold pi and ln(2).
	pi, two constant
}

// digitBits returns a number of bits that holds n decimal digits.
func digitBits(n int) int {
	return int(float64(n)*math.Log2(10)) + 1
}

// pow returns base^n. The caller must not change it.
func (a *arith) pow(base, n int) (*big.Int, error) {
	if float64(n)*math.Log2(float64(base)) > maxBits {
		return nil, ErrTooLarge
	}
	k := [2]int{base, n}
	if p := a.pows[k]; p != nil {
		return p, nil
	}
	p := a.power(big.NewInt(int64(base)), n)
	if a.stop() {
		return p, nil
	}
	if a.pows == nil || len(a.pows) >= 256 || a.held > 1<<26 {
		a.pows, a.held = make(map[[2]int]*big.Int), 0
	}
	a.pows[k] = p
	a.held += p.BitLen()
	return p, nil
}

// power returns b^n for n >= 0.
func (a *arith) power(b *big.Int, n int) *big.Int {
	p := big.NewInt(1)
	for i := bits.Len(uint(n)) - 1; i >= 0; i-- {
		if a.stop() {
			return p
		}
		p = a.mulBig(p, p)
		if n>>i&1 != 0 {
			p = a.mulBig(p, b)
		}
	}
	return p
}

// rescale returns the integer of n at the scale scale. It drops the digits
// past that scale, and does not round.
func (a *arith) rescale(n num, scale int) (*big.Int, error) {
	v := n.value()
	switch d := scale - n.scale; {
	case d == 0 || v.Sign() == 0:
		return v, nil
	case d > 0:
		p, err := a.pow(10, d)
		if err != nil {
			return nil, err
		}
		if p.BitLen()+v.BitLen() > maxBits {
			return nil, ErrTooLarge
		}
		return a.mulBig(v, p), nil
	default:
		p, err := a.pow(10, -d)
		if err != nil {
			return nil, err
		}
		return a.quoBig(v, p), nil
	}
}

// cut returns n with at most scale digits after the point.
func (a *arith) cut(n num, scale int) (num, error) {
	if n.scale <= scale {
		return n, nil
	}
	if d := n.scale - scale; n.big == nil {
		if d >= len(pow10s) {
			return num{scale: scale}, nil
		}
		return num{small: n.small / pow10s[d], scale: scale}, nil
	}
	b, err := a.rescale(n, scale)
	if err != nil {
		return num{}, err
	}
	return bigNum(b, scale), nil
}

// smallAt returns the integer of n at the scale scale, which is not less
// than that of n, or false when it does not fit in 64 bits.
func (n num) smallAt(scale int) (int64, bool) {
	d := scale - n.scale
	switch {
	case n.big != nil:
		return 0, false
	case d == 0 || n.small == 0:
		return n.small, true
	case d >= len(pow10s):
		return 0, false
	}
	return mulSmall(n.small, pow10s[d])
}

// mulSmall returns x * y, or false when the product is more than maxSmall.
func mulSmall(x, y int64) (int64, bool) {
	hi, lo := bits.Mul64(uint64(max(x, -x)), uint64(max(y, -y)))
	if hi != 0 || lo > maxSmall {
		return 0, false
	}
	if (x < 0) != (y < 0) {
		return -int64(lo), true
	}
	return int64(lo), true
}

// add returns x + y, with the larger of the two scales.
func (a *arith) add(x, y num) (num, error) {
	scale := max(x.scale, y.scale)
	if i, ok := x.smallAt(scale); ok {
		if j, ok := y.smallAt(scale); ok {
			if s := i + j; s <= maxSmall && s >= -maxSmall {
				return num{small: s, scale: scale}, nil
			}
		}
	}
	i, err := a.rescale(x, scale)
	if err != nil {
		return num{}, err
	}
	j, err := a.rescale(y, scale)
	if err != nil {
		return num{}, err
	}
	return bigNum(new(big.Int).Add(i, j), scale), nil
}

// cmp compares x and y, and returns -1, 0 or 1.
func (a *arith) cmp(x, y num) (int, error) {
	if s, t := x.sign(), y.sign(); s != t || s == 0 {
		if s < t {
			return -1, nil
		} else if s > t {
			return 1, nil
		}
		return 0, nil
	}
	scale := max(x.scale, y.scale)
	if i, ok := x.smallAt(scale); ok {
		if j, ok := y.smallAt(scale); ok {
			switch {
			case i < j:
				return -1, nil
			case i > j:
				return 1, nil
			}
			return 0, nil
		}
	}
	i, err := a.rescale(x, scale)
	if err != nil {
		return 0, err
	}
	j, err := a.rescale(y, scale)
	if err != nil {
		return 0, err
	}
	return i.Cmp(j), nil
}

// mul returns x * y. The product keeps the digits of both scales, up to
// the largest of scale and the two.
func (a *arith) mul(x, y num, scale int) (num, error) {
	full := int(min(int64(x.scale)+int64(y.scale), maxScale))
	want := min(full, max(scale, x.scale, y.scale))
	if x.big == nil && y.big == nil {
		if p, ok := mulSmall(x.small, y.small); ok {
			return a.cut(num{small: p, scale: full}, want)
		}
	}
	if x.bitLen()+y.bitLen() > maxBits {
		return num{}, ErrTooLarge
	}
	return a.cut(bigNum(a.mulBig(x.value(), y.value()), full), want)
}

// div returns x / y with scale digits after the point.
func (a *arith) div(x, y num, scale int) (num, error) {
	if y.sign() == 0 {
		return num{}, ErrDivide
	}
	if x.sign() == 0 {
		return num{scale: scale}, nil
	}
	if scale > maxBits {
		return num{}, ErrTooLarge
	}
	d := scale + y.scale - x.scale
	if y.big == nil {
		if i, ok := x.smallAt(x.scale + max(d, 0)); ok {
			if j, ok := y.smallAt(y.scale + max(-d, 0)); ok {
				return num{small: i / j, scale: scale}, nil
			}
		}
	}
	if n, ok := divWide(x, y, d); ok {
		n.scale = scale
		return n, nil
	}
	i, err := a.rescale(x, x.scale+max(d, 0))
	if err != nil {
		return num{}, err
	}
	j, err := a.rescale(y, y.scale+max(-d, 0))
	if err != nil {
		return num{}, err
	}
	return bigNum(a.quoBig(i, j), scale), nil
}

// divWide returns the integer of x times 10^d divided by that of y, when the
// dividend fits in 128 bits. It saves the numbers of math/big that a usual
// division with -l takes otherwise.
func divWide(x, y num, d int) (num, bool) {
	if x.big != nil || y.big != nil || d < 0 || d >= 2*len(pow10s)-1 {
		return num{}, false
	}
	k := min(d, len(pow10s)-1)
	hi, lo := bits.Mul64(uint64(max(x.small, -x.small)), uint64(pow10s[k]))
	if d > k {
		over, h := bits.Mul64(hi, uint64(pow10s[d-k]))
		c, l := bits.Mul64(lo, uint64(pow10s[d-k]))
		var carry uint64
		if h, carry = bits.Add64(h, c, 0); over != 0 || carry != 0 {
			return num{}, false
		}
		hi, lo = h, l
	}
	j := uint64(max(y.small, -y.small))
	top, hi := hi/j, hi%j
	low, _ := bits.Div64(hi, lo, j)
	neg := (x.small < 0) != (y.small < 0)
	if top == 0 && low <= maxSmall {
		n := num{small: int64(low)}
		if neg {
			n.small = -n.small
		}
		return n, true
	}
	b := new(big.Int).SetUint64(top)
	b.Lsh(b, 64).Or(b, new(big.Int).SetUint64(low))
	if neg {
		b.Neg(b)
	}
	return num{big: b}, true
}

// mod returns x - (x/y)*y, where x/y has scale digits after the point.
func (a *arith) mod(x, y num, scale int) (num, error) {
	if y.sign() == 0 {
		return num{}, ErrModulo
	}
	if scale == 0 && x.scale == 0 && y.scale == 0 && x.big == nil && y.big == nil {
		return num{small: x.small % y.small}, nil
	}
	q, err := a.div(x, y, scale)
	if err != nil {
		return num{}, err
	}
	// The product is exact, because its scale is that of q and y.
	p, err := a.mul(q, y, scale+y.scale)
	if err != nil {
		return num{}, err
	}
	return a.add(x, p.neg())
}

// raise returns x^e. The number e has no digits after the point.
func (a *arith) raise(x, e num, scale int) (num, error) {
	if e.big != nil {
		return num{}, ErrExponent
	}
	n, inverse := e.small, e.small < 0
	if inverse {
		n = -n
	}
	switch {
	case n == 0:
		return num{small: 1}, nil
	case x.sign() == 0 && inverse:
		return num{}, ErrInverse
	}
	want := scale
	if !inverse {
		want = max(scale, x.scale)
		if n <= int64(want) || x.scale == 0 {
			want = int(min(int64(want), int64(x.scale)*n))
		}
	}
	if x.sign() == 0 {
		return num{scale: want}, nil
	}
	if want > maxBits {
		return num{}, ErrTooLarge
	}
	x, err := a.strip(x)
	if err != nil {
		return num{}, err
	}
	if x.scale == 0 && x.big == nil && (x.small == 1 || x.small == -1) {
		if n%2 == 0 {
			x.small = 1
		}
		if !inverse {
			b, err := a.rescale(x, want)
			if err != nil {
				return num{}, err
			}
			return bigNum(b, want), nil
		}
		return a.div(x, num{small: 1}, want)
	}
	// size is the size of x^n without its scale. An inverse that has only
	// zeros at the scale is 0, whatever the size of the power is. A power
	// below 1 can also have only zeros.
	size := (float64(x.bitLen()-1) - float64(x.scale)*math.Log2(10)) * float64(n)
	if inverse && size > float64(want+1)*math.Log2(10) {
		return num{scale: want}, nil
	}
	size = (float64(x.bitLen()) - float64(x.scale)*math.Log2(10)) * float64(n)
	if !inverse && size < -float64(want+1)*math.Log2(10) {
		return num{scale: want}, nil
	}
	if float64(x.bitLen())*float64(n) > maxBits || float64(x.scale)*float64(n) > maxBits {
		return num{}, ErrTooLarge
	}
	p := bigNum(a.power(x.value(), int(n)), x.scale*int(n))
	if a.stop() {
		return num{}, nil
	}
	if inverse {
		return a.div(num{small: 1}, p, want)
	}
	b, err := a.rescale(p, want)
	if err != nil {
		return num{}, err
	}
	return bigNum(b, want), nil
}

// strip returns n without the zeros at the end of its digits after the
// point.
func (a *arith) strip(n num) (num, error) {
	for step := n.scale; step > 0 && n.scale > 0; {
		step = min(step, n.scale)
		var ok bool
		if n.big == nil {
			step = min(step, len(pow10s)-1)
			ok = n.small%pow10s[step] == 0
		} else if n.big.TrailingZeroBits() >= uint(step) {
			p, err := a.pow(10, step)
			if err != nil {
				return num{}, err
			}
			q, r := a.quoRemBig(n.big, p)
			if a.stop() {
				return n, nil
			}
			if ok = r.Sign() == 0; ok {
				n = bigNum(q, n.scale-step)
				continue
			}
		}
		if !ok {
			step /= 2
			continue
		}
		n = num{small: n.small / pow10s[step], scale: n.scale - step}
	}
	return n, nil
}

// root returns the square root of x, with the larger of scale and the
// scale of x.
func (a *arith) root(x num, scale int) (num, error) {
	if x.sign() < 0 {
		return num{}, ErrRoot
	}
	if x.sign() == 0 {
		return num{}, nil
	}
	c, err := a.cmp(x, num{small: 1})
	if err != nil || c == 0 {
		return num{small: 1}, err
	}
	scale = max(scale, x.scale)
	if scale > maxBits {
		return num{}, ErrTooLarge
	}
	b, err := a.rescale(x, 2*scale)
	if err != nil {
		return num{}, err
	}
	return bigNum(a.rootBig(b), scale), nil
}

// digits returns the number of digits of n, as length gives it.
func (a *arith) digits(n num) (int, error) {
	if n.sign() == 0 {
		return max(1, n.scale), nil
	}
	if n.big == nil {
		d := 0
		for v := max(n.small, -n.small); v > 0; v /= 10 {
			d++
		}
		return max(d, n.scale), nil
	}
	d := int(float64(n.big.BitLen()-1) * math.Log10(2))
	for {
		p, err := a.pow(10, d)
		if err != nil {
			return 0, err
		}
		if a.stop() || n.big.CmpAbs(p) < 0 {
			return max(d, n.scale), nil
		}
		d++
	}
}

// int64 returns the integer part of n, or false when it does not fit in 63
// bits.
func (a *arith) int64(n num) (int64, bool) {
	c, err := a.cut(n, 0)
	if err != nil || c.big != nil {
		return 0, false
	}
	return c.small, true
}
