package bc

import (
	"math"
	"math/big"
	"math/bits"
	"strconv"
	"strings"
)

// partDigits is the number of digits that math/big reads or writes at a
// time.
const partDigits = 1 << 14

// parse returns the number of the digits s, which holds 0 to 9 and A to Z
// and at most one point, in the base base. As in GNU bc, a digit is worth
// at most base-1, but a number of one digit is worth that digit.
func (a *arith) parse(s string, base int) (num, error) {
	whole, frac, _ := strings.Cut(s, ".")
	whole = strings.TrimLeft(whole, "0")
	digits := whole + frac
	if len(digits) == 0 {
		return num{}, nil
	}
	if len(whole) == 1 && frac == "" {
		return num{small: int64(digit(whole[0]))}, nil
	}
	if base == 10 && len(digits) < len(pow10s) {
		var v int64
		for i := 0; i < len(digits); i++ {
			v = v*10 + int64(min(digit(digits[i]), 9))
		}
		return num{small: v, scale: len(frac)}, nil
	}
	if digitBits(len(digits)) > maxBits {
		return num{}, ErrTooLarge
	}
	b := []byte(digits)
	for i, c := range b {
		if digit(c) >= base {
			b[i] = strconv.FormatInt(int64(base-1), base)[0]
		}
	}
	v, err := a.parseBig(string(b), base)
	if err != nil || a.stop() {
		return num{}, err
	}
	if d := digit(digits[0]); base != 10 && len(whole) == 1 && d >= base {
		// A digit alone before the point keeps its value in GNU bc, but
		// not in the base 10.
		p, err := a.pow(base, len(frac))
		if err != nil {
			return num{}, err
		}
		v.Add(v, new(big.Int).Mul(p, big.NewInt(int64(d-base+1))))
	}
	if base != 10 && len(frac) > 0 {
		// The part after the point is a division, with as many digits as
		// the program wrote.
		p, err := a.pow(base, len(frac))
		if err != nil {
			return num{}, err
		}
		return a.div(bigNum(v, 0), bigNum(new(big.Int).Set(p), 0), len(frac))
	}
	return bigNum(v, len(frac)), nil
}

// digit returns the value of the digit c.
func digit(c byte) int {
	if c <= '9' {
		return int(c - '0')
	}
	return int(c-'A') + 10
}

// parseBig returns the integer of the digits s in the base base.
func (a *arith) parseBig(s string, base int) (*big.Int, error) {
	if len(s) <= partDigits || a.stop() {
		v, _ := new(big.Int).SetString(s[:min(len(s), partDigits)], base)
		return v, nil
	}
	half := partDigits
	for half < len(s)-half {
		half *= 2
	}
	p, err := a.pow(base, half)
	if err != nil {
		return nil, err
	}
	hi, err := a.parseBig(s[:len(s)-half], base)
	if err != nil {
		return nil, err
	}
	lo, err := a.parseBig(s[len(s)-half:], base)
	if err != nil {
		return nil, err
	}
	hi = a.mulBig(hi, p)
	return hi.Add(hi, lo), nil
}

// format appends the text of n in the base base, as bc prints it. A digit
// of a base above 16 is a decimal number between spaces.
func (a *arith) format(dst []byte, n num, base int) ([]byte, error) {
	if n.sign() == 0 {
		return append(dst, '0'), nil
	}
	if n.sign() < 0 {
		dst = append(dst, '-')
	}
	if base == 10 {
		return a.formatDecimal(dst, n)
	}
	v := new(big.Int).Abs(n.value())
	whole, frac := v, new(big.Int)
	var p *big.Int
	if n.scale > 0 {
		var err error
		if p, err = a.pow(10, n.scale); err != nil {
			return dst, err
		}
		whole, frac = a.quoRemBig(v, p)
	}
	if whole.Sign() != 0 {
		var err error
		if dst, err = a.appendDigits(dst, whole, base, 0, true); err != nil {
			return dst, err
		}
	}
	if n.scale == 0 {
		return dst, nil
	}
	dst = append(dst, '.')
	// The part after the point has the fewest digits whose number of
	// values is not below that of the decimal digits.
	count := int(float64(n.scale) * math.Log(10) / math.Log(float64(base)))
	count = max(count-1, 1)
	q, err := a.pow(base, count)
	for err == nil && !a.stop() && q.Cmp(p) < 0 {
		count++
		q = a.mulBig(q, big.NewInt(int64(base)))
	}
	if err != nil {
		return dst, err
	}
	return a.appendDigits(dst, a.quoBig(a.mulBig(frac, q), p), base, count, false)
}

// formatDecimal appends the digits of n without its sign.
func (a *arith) formatDecimal(dst []byte, n num) ([]byte, error) {
	start := len(dst)
	if n.big == nil {
		dst = strconv.AppendInt(dst, max(n.small, -n.small), 10)
	} else {
		var err error
		if dst, err = a.appendDigits(dst, new(big.Int).Abs(n.big), 10, 0, true); err != nil {
			return dst, err
		}
	}
	if n.scale == 0 {
		return dst, nil
	}
	have := len(dst) - start
	if have < n.scale {
		if n.scale > maxBits {
			return dst, ErrTooLarge
		}
		zeros := n.scale - have
		dst = append(dst, make([]byte, zeros)...)
		copy(dst[start+zeros:], dst[start:start+have])
		for i := range zeros {
			dst[start+i] = '0'
		}
		have = n.scale
	}
	dst = append(dst, 0)
	point := start + have - n.scale
	copy(dst[point+1:], dst[point:])
	dst[point] = '.'
	return dst, nil
}

// appendDigits appends the digits of v, which is not negative, in the base
// base. count is the number of digits, with zeros at the start, or 0 for
// no such zeros. In a base above 16, first is true when a space comes
// before the first digit too. After a stop, it appends nothing more.
func (a *arith) appendDigits(dst []byte, v *big.Int, base, count int, first bool) ([]byte, error) {
	if a.stop() {
		return dst, nil
	}
	have := int(float64(max(v.BitLen()-1, 0))/math.Log2(float64(base))) + 1
	if base <= 16 && have <= partDigits {
		start := len(dst)
		dst = v.Append(dst, base)
		if base > 10 {
			for i := start; i < len(dst); i++ {
				if dst[i] >= 'a' {
					dst[i] -= 'a' - 'A'
				}
			}
		}
		if n := count - (len(dst) - start); n > 0 {
			have := len(dst) - start
			dst = append(dst, make([]byte, n)...)
			copy(dst[start+n:], dst[start:start+have])
			for i := range n {
				dst[start+i] = '0'
			}
		}
		return dst, nil
	}
	if base > 16 && v.IsUint64() {
		return appendWide(dst, v.Uint64(), base, count, first), nil
	}
	// Split v at a power of the base with about half of its digits.
	half := 1 << (bits.Len(uint(have-1)) - 1)
	p, err := a.pow(base, half)
	for err == nil && count <= half && v.Cmp(p) < 0 && !a.stop() {
		half /= 2
		p, err = a.pow(base, half)
	}
	if err != nil {
		return dst, err
	}
	hi, lo := a.quoRemBig(v, p)
	if hi.Sign() != 0 || count > half {
		if dst, err = a.appendDigits(dst, hi, base, max(count-half, 0), first); err != nil {
			return dst, err
		}
		first, count = true, half
	}
	return a.appendDigits(dst, lo, base, count, first)
}

// appendWide appends the digits of v in a base above 16, each as a decimal
// number with as many digits as the largest one has.
func appendWide(dst []byte, v uint64, base, count int, first bool) []byte {
	width := len(strconv.Itoa(base - 1))
	var row [64]uint64
	n := 0
	for ; v > 0 || n == 0 && count == 0; n++ {
		row[n] = v % uint64(base)
		v /= uint64(base)
	}
	for i := max(n, count) - 1; i >= 0; i-- {
		if first {
			dst = append(dst, ' ')
		}
		first = true
		var d uint64
		if i < n {
			d = row[i]
		}
		s := strconv.FormatUint(d, 10)
		for range width - len(s) {
			dst = append(dst, '0')
		}
		dst = append(dst, s...)
	}
	return dst
}
