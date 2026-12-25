// Package ldouble computes as the long double of C computes on x86, which
// GNU seq, GNU numfmt and GNU printf use: a float of 64 bits of mantissa and 15 bits
// of exponent. A *big.Float of 64 bits of precision holds each value, and
// Round keeps it in the range of the long double. The package also reads a
// number as strtold reads it and formats one as printf formats a long
// double.
package ldouble

import (
	"errors"
	"math/big"
	"strings"
)

// Prec is the number of bits of the mantissa of a long double.
const Prec = 64

// The limits of the exponent of a long double, as big.Float.MantExp gives
// it: a value is below 2^maxExp, and a normal value is at least
// 2^(minExp-1). The smallest value is 2^(minExp-64).
const (
	maxExp = 16384
	minExp = -16381
)

// The errors of Parse.
var (
	// ErrSyntax is a string that is not a number.
	ErrSyntax = errors.New("invalid number")
	// ErrRange is a number too large for a long double.
	ErrRange = errors.New("number out of range")
	// ErrNaN is a number that is not a number, such as "nan".
	ErrNaN = errors.New("not a number")
)

// New returns a new long double of the value 0.
func New() *big.Float {
	return new(big.Float).SetPrec(Prec).SetMode(big.ToNearestEven)
}

// Round rounds v into the range of a long double, as the hardware does:
// a value too large becomes an infinity, and a value too small loses the
// bits below the smallest value. It returns v.
func Round(v *big.Float) *big.Float {
	if v.IsInf() || v.Sign() == 0 {
		return v
	}
	exp := v.MantExp(nil)
	switch {
	case exp > maxExp:
		v.SetInf(v.Signbit())
	case exp <= minExp-1:
		bits := exp - (minExp - 64)
		if bits <= 0 {
			// The value is below the smallest value. It rounds up to
			// the smallest value when it is more than half of it, and
			// to 0 otherwise.
			neg := v.Signbit()
			mant := new(big.Float).SetMantExp(v, -exp)
			mant.Abs(mant)
			if bits == 0 && mant.Cmp(big.NewFloat(0.5)) > 0 {
				v.SetMantExp(big.NewFloat(0.5), exp+1)
			} else {
				v.SetInt64(0)
			}
			if neg {
				v.Neg(v)
			}
			return v
		}
		r := new(big.Float).SetPrec(uint(bits)).SetMode(big.ToNearestEven).Set(v)
		v.Set(r)
	}
	return v
}

// Add returns a+b in a long double.
func Add(a, b *big.Float) *big.Float {
	return Round(New().Add(a, b))
}

// Mul returns a*b in a long double.
func Mul(a, b *big.Float) *big.Float {
	return Round(New().Mul(a, b))
}

// Quo returns a/b in a long double.
func Quo(a, b *big.Float) *big.Float {
	return Round(New().Quo(a, b))
}

// isSpace reports whether c is white space in the C locale.
func isSpace(c byte) bool {
	return c == ' ' || c >= '\t' && c <= '\r'
}

// Parse reads all of s as strtold of glibc reads a number: white space,
// a sign, then a decimal number with an exponent e, a hexadecimal number
// after 0x with an exponent p, inf, infinity or nan. A number too large
// gives ErrRange, and a number too small gives 0.
func Parse(s string) (*big.Float, error) {
	i := 0
	for i < len(s) && isSpace(s[i]) {
		i++
	}
	neg := false
	if i < len(s) && (s[i] == '+' || s[i] == '-') {
		neg = s[i] == '-'
		i++
	}
	t := s[i:]
	lower := strings.ToLower(t)
	switch {
	case lower == "inf" || lower == "infinity":
		return New().SetInf(neg), nil
	case lower == "nan" || strings.HasPrefix(lower, "nan(") && strings.HasSuffix(lower, ")") && nanChars(lower[4:len(lower)-1]):
		return nil, ErrNaN
	case strings.HasPrefix(lower, "0x"):
		v, ok := parseHex(t[2:])
		if !ok {
			return nil, ErrSyntax
		}
		return sign(v, neg)
	}
	v, ok := parseDecimal(t)
	if !ok {
		return nil, ErrSyntax
	}
	return sign(v, neg)
}

// sign gives v the sign neg, and refuses a value that is too large.
func sign(v *big.Float, neg bool) (*big.Float, error) {
	if neg {
		v.Neg(v)
	}
	Round(v)
	if v.IsInf() {
		return nil, ErrRange
	}
	return v, nil
}

// Tiny reports whether v, which Parse read from s, is too small for a normal
// long double, so that strtold gives a range error with it.
func Tiny(v *big.Float, s string) bool {
	if v.Sign() != 0 {
		return !v.IsInf() && v.MantExp(nil) < minExp
	}
	digits := strings.ToLower(s)
	end := "e"
	if strings.Contains(digits, "0x") {
		digits, end = strings.Replace(digits, "0x", "", 1), "p"
	}
	digits, _, _ = strings.Cut(digits, end)
	return strings.Trim(digits, "+-.0") != ""
}

// nanChars reports whether s holds only the characters that strtold takes
// inside nan( and ).
func nanChars(s string) bool {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c == '_') {
			return false
		}
	}
	return true
}

// digitValue returns the value of the digit c in the base, or -1.
func digitValue(c byte, base int) int {
	d := -1
	switch {
	case c >= '0' && c <= '9':
		d = int(c - '0')
	case c >= 'a' && c <= 'f':
		d = int(c-'a') + 10
	case c >= 'A' && c <= 'F':
		d = int(c-'A') + 10
	}
	if d >= base {
		return -1
	}
	return d
}

// mantissa reads the digits of t in the base, with one optional point. It
// returns the digits without the point, the number of digits after the
// point, and the length that it read. It reads nothing without a digit.
func mantissa(t string, base int) (digits string, frac, n int) {
	var b strings.Builder
	point := false
	for n < len(t) {
		c := t[n]
		switch {
		case c == '.' && !point:
			point = true
		case digitValue(c, base) >= 0:
			b.WriteByte(c)
			if point {
				frac++
			}
		default:
			goto done
		}
		n++
	}
done:
	if b.Len() == 0 {
		return "", 0, 0
	}
	return b.String(), frac, n
}

// exponent reads an exponent after the letter of t[0], such as "e-5". It
// returns the exponent, held within ±2^40, and false when t does not hold
// one exactly.
func exponent(t string) (int64, bool) {
	if len(t) < 2 {
		return 0, false
	}
	i := 1
	neg := false
	if t[i] == '+' || t[i] == '-' {
		neg = t[i] == '-'
		i++
	}
	if i == len(t) {
		return 0, false
	}
	var e int64
	for ; i < len(t); i++ {
		if t[i] < '0' || t[i] > '9' {
			return 0, false
		}
		if e < 1<<40 {
			e = e*10 + int64(t[i]-'0')
		}
	}
	if neg {
		e = -e
	}
	return e, true
}

// parseDecimal reads a decimal number with an optional exponent, rounded
// to the nearest long double.
func parseDecimal(t string) (*big.Float, bool) {
	digits, frac, n := mantissa(t, 10)
	if n == 0 {
		return nil, false
	}
	var exp int64
	if n < len(t) {
		if t[n] != 'e' && t[n] != 'E' {
			return nil, false
		}
		e, ok := exponent(t[n:])
		if !ok {
			return nil, false
		}
		exp = e
	}
	exp -= int64(frac)
	digits = strings.TrimLeft(digits, "0")
	v := New()
	if digits == "" {
		return v, true
	}
	// The value is about 10^(len(digits)+exp-1). Beyond the range of a
	// long double, skip the exact arithmetic.
	mag := int64(len(digits)) + exp
	switch {
	case mag > 4934:
		return v.SetInf(false), true
	case mag < -4952:
		return v, true
	}
	m, _ := new(big.Int).SetString(digits, 10)
	if exp >= 0 {
		m.Mul(m, new(big.Int).Exp(big.NewInt(10), big.NewInt(exp), nil))
		return v.SetInt(m), true
	}
	d := new(big.Int).Exp(big.NewInt(10), big.NewInt(-exp), nil)
	num := new(big.Float).SetPrec(uint(max(m.BitLen(), 1))).SetInt(m)
	den := new(big.Float).SetPrec(uint(d.BitLen())).SetInt(d)
	// Quo rounds once, so the value is the nearest. A value below the
	// smallest normal is rounded again by Round, as strtold rounds it.
	return v.Quo(num, den), true
}

// parseHex reads the hexadecimal number after 0x, with an optional
// exponent of 2.
func parseHex(t string) (*big.Float, bool) {
	digits, frac, n := mantissa(t, 16)
	if n == 0 {
		return nil, false
	}
	var exp int64
	if n < len(t) {
		if t[n] != 'p' && t[n] != 'P' {
			return nil, false
		}
		e, ok := exponent(t[n:])
		if !ok {
			return nil, false
		}
		exp = e
	}
	exp -= 4 * int64(frac)
	m, _ := new(big.Int).SetString(digits, 16)
	v := New()
	if m.Sign() == 0 {
		return v, true
	}
	mag := int64(m.BitLen()) + exp
	switch {
	case mag > maxExp+1:
		return v.SetInf(false), true
	case mag < minExp-66:
		return v, true
	}
	v.SetInt(m)
	return v.SetMantExp(v, int(exp)), true
}
