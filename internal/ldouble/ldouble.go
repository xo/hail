// Package ldouble computes as the long double of C computes on x86, which
// the builtin printf of bash, GNU printf, GNU seq and GNU numfmt use: a
// float of 64 bits of mantissa and 15 bits of exponent. A *big.Float of 64
// bits of precision holds each value, and Round keeps it in the range of the
// long double. The package also reads a number as strtold reads it and
// formats one as printf formats a long double. The printf of bash computes
// with a double in POSIX mode, so a Kind gives the limits of either type.
package ldouble

import (
	"errors"
	"math/big"
	"strings"

	"github.com/xo/hail/internal/cformat"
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

// Kind is a type of C for floating point numbers.
type Kind struct {
	// prec is the number of bits of the mantissa. maxExp and minExp are the
	// limits of the exponent, as the constants of the same names.
	prec, maxExp, minExp int
	// lead is the number of bits of the mantissa that the first
	// hexadecimal digit of %a holds.
	lead int
}

// The two types that printf formats.
var (
	// Long is the long double of x86.
	Long = Kind{prec: Prec, maxExp: maxExp, minExp: minExp, lead: 4}
	// Double is the double, a float64 of Go.
	Double = Kind{prec: 53, maxExp: 1024, minExp: -1021, lead: 1}
)

// The errors of Parse.
var (
	// ErrSyntax is a string that is not a number.
	ErrSyntax = errors.New("invalid number")
	// ErrRange is a number that the type cannot hold. For Parse, it is a
	// number too large. For Scan, it is also a number too small, which
	// loses digits.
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
// gives ErrRange, and a number too small gives 0 or the nearest value.
func Parse(s string) (*big.Float, error) {
	v, n, err := Long.Scan(s)
	switch {
	case n == 0 || n < len(s):
		return nil, ErrSyntax
	case errors.Is(err, ErrNaN), errors.Is(err, ErrRange) && v.IsInf():
		return nil, err
	}
	return v, nil
}

// Scan reads the number at the start of s, as strtold and strtod of glibc
// read it. It returns the value and the length of the number, with the
// white space before it. The length is 0 when s starts with no number.
//
// Where C sets ERANGE, the error is ErrRange. The value is then an infinity
// for a number too large, and the nearest value for a number too small. For
// "nan", the error is ErrNaN, and the value is a zero with the sign of the
// number.
func (k Kind) Scan(s string) (*big.Float, int, error) {
	i := 0
	for i < len(s) && isSpace(s[i]) {
		i++
	}
	v := New()
	n := cformat.FloatPrefix(s[i:])
	if n == 0 {
		return v, 0, nil
	}
	t, end := s[i:i+n], i+n
	neg := t[0] == '-'
	t = strings.TrimLeft(t, "+-")
	var err error
	switch {
	case t[0]|0x20 == 'i':
		v.SetInf(false)
	case t[0]|0x20 == 'n':
		err = ErrNaN
	case len(t) > 1 && t[1]|0x20 == 'x':
		err = k.hex(v, t[2:])
	default:
		err = k.decimal(v, t)
	}
	if neg {
		v.Neg(v)
	}
	return v, end, err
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
// returns the digits without the point and without the zeros at the start,
// the number of digits after the point, and the length that it read.
func mantissa(t string, base int) (digits string, frac, n int) {
	point := -1
	for n < len(t) && (t[n] == '.' || digitValue(t[n], base) >= 0) {
		if t[n] == '.' {
			point = n
		}
		n++
	}
	digits = t[:n]
	if point >= 0 {
		digits, frac = t[:point]+t[point+1:n], n-point-1
	}
	return strings.TrimLeft(digits, "0"), frac, n
}

// exponent reads an exponent such as "e-5". It returns 0 for an empty
// string, and a number of the size of 2^40 for a larger one.
func exponent(t string) int64 {
	if t == "" {
		return 0
	}
	t = t[1:]
	neg := t[0] == '-'
	var e int64
	for _, c := range []byte(strings.TrimLeft(t, "+-")) {
		if e < 1<<40 {
			e = e*10 + int64(c-'0')
		}
	}
	if neg {
		return -e
	}
	return e
}

// maxDigits is the number of decimal digits that can decide how a number
// rounds. A point halfway between two long doubles has less than 11600
// digits.
const maxDigits = 12000

// decimal sets v to the value of kind k that is nearest to the decimal
// number t, with an optional exponent.
func (k Kind) decimal(v *big.Float, t string) error {
	digits, frac, n := mantissa(t, 10)
	if digits == "" {
		return nil
	}
	exp := exponent(t[n:]) - int64(frac)
	if len(digits) > maxDigits {
		// The digits past the limit count only as more than 0.
		exp += int64(len(digits) - maxDigits)
		rest := strings.Trim(digits[maxDigits:], "0")
		digits = digits[:maxDigits]
		if rest != "" {
			digits += "1"
			exp--
		}
	}
	// The value is about 10^(len(digits)+exp-1). Beyond the range of a
	// long double, skip the exact arithmetic.
	mag := int64(len(digits)) + exp
	switch {
	case mag > 4934:
		v.SetInf(false)
		return ErrRange
	case mag < -4952:
		return ErrRange
	}
	m, _ := new(big.Int).SetString(digits, 10)
	if exp >= 0 {
		return k.quo(v, m.Mul(m, power10(exp)), big.NewInt(1), 0)
	}
	return k.quo(v, m, power10(-exp), 0)
}

// power10 returns 10^n.
func power10(n int64) *big.Int {
	return new(big.Int).Exp(big.NewInt(10), big.NewInt(n), nil)
}

// hex sets v to the value of kind k that is nearest to the hexadecimal
// number t, which follows 0x, with an optional exponent of 2.
func (k Kind) hex(v *big.Float, t string) error {
	digits, frac, n := mantissa(t, 16)
	if digits == "" {
		return nil
	}
	exp := exponent(t[n:]) - 4*int64(frac)
	m, _ := new(big.Int).SetString(digits, 16)
	mag := int64(m.BitLen()) + exp
	switch {
	case mag > maxExp+1:
		v.SetInf(false)
		return ErrRange
	case mag < minExp-Prec-2:
		return ErrRange
	}
	return k.quo(v, m, big.NewInt(1), int(exp))
}

// quo sets v to the value of kind k that is nearest to num/den*2^exp, and
// rounds only once. Both num and den are above 0. It returns ErrRange for a
// value too large, and for one below the smallest normal value that is not
// exact, as x86 raises an underflow.
func (k Kind) quo(v *big.Float, num, den *big.Int, exp int) error {
	x := new(big.Float).SetInt(num)
	y := new(big.Float).SetInt(den)
	// div gives the quotient in bits of precision, and its exponent.
	div := func(bits int, mode big.RoundingMode) (*big.Float, int) {
		z := new(big.Float).SetPrec(uint(bits)).SetMode(mode).Quo(x, y)
		return z, z.MantExp(nil) + exp
	}
	z, e := div(k.prec, big.ToNearestEven)
	if e > k.maxExp {
		v.SetInf(false)
		return ErrRange
	}
	// To round can only raise the exponent, so a value whose exponent is
	// not above minExp can be below the smallest normal value.
	normal := e >= k.minExp
	if e > k.minExp {
		v.SetMantExp(v.Set(z), exp)
		return nil
	}
	z, e = div(k.prec, big.ToZero)
	bits := e - (k.minExp - k.prec)
	switch {
	case bits > 0:
		z, _ = div(min(bits, k.prec), big.ToNearestEven)
		v.SetMantExp(v.Set(z), exp)
		if normal || z.Acc() == big.Exact {
			return nil
		}
	case bits == 0 && (z.Acc() != big.Exact || z.MinPrec() > 1):
		// The value is more than half of the smallest value.
		v.SetMantExp(big.NewFloat(0.5), e+1)
	}
	return ErrRange
}
