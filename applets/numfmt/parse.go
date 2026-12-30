package numfmt

import (
	"math"
	"math/big"
	"math/bits"
	"strings"
	"unicode/utf8"

	"github.com/xo/hail/internal/ldouble"
)

// The limits of the digits of a number in the input. A part of a number,
// the integer or the fraction, with more significant digits than
// maxDigits is refused. One with more than exactDigits gets a warning of
// --debug, because a long double holds about 18 digits.
const (
	maxDigits   = 33
	exactDigits = 18
)

// units holds the letters of the powers, from 1 for K to 10 for Q.
const units = "KMGTPEZYRQ"

// power returns the power of the letter c of a unit, such as 1 for K and
// k, and 2 for M, or 0.
func power(c byte) int {
	if c == 'k' {
		return 1
	}
	return strings.IndexByte(units, c) + 1
}

// powerld returns b to the power n in a long double, by multiplication,
// as the reference computes it.
func powerld(b int64, n int) *big.Float {
	v := ldouble.New().SetInt64(1)
	f := ldouble.New().SetInt64(b)
	for range n {
		v = ldouble.Mul(v, f)
	}
	return v
}

// parsed is a number of the input.
type parsed struct {
	v *big.Float
	// prec is the number of digits after the point in the input, or 0
	// when a unit scaled the number.
	prec int
}

// parse reads the number s, which has no white space at its start and no
// suffix of --suffix at its end. It returns the message of the reference
// for a bad one.
func (n *numfmt) parse(s string) (parsed, string) {
	q := n.inv.Quote
	bad := func() (parsed, string) { return parsed{}, "invalid number: " + q(s) }
	i := 0
	neg := false
	if i < len(s) && s[i] == '-' {
		neg = true
		i++
	}
	intPart, k := n.whole(s[i:])
	i += k
	fracPart := ""
	if point := n.numbers.Decimal(); strings.HasPrefix(s[i:], point) {
		i += len(point)
		start := i
		for i < len(s) && isDigit(s[i]) {
			i++
		}
		fracPart = s[start:i]
		if fracPart == "" {
			if strings.HasPrefix(s[i:], point) {
				return parsed{}, "invalid suffix in input: " + q(s)
			}
			return bad()
		}
	}
	if intPart == "" && fracPart == "" {
		return bad()
	}
	intSig := len(strings.TrimLeft(intPart, "0"))
	fracSig := len(strings.TrimLeft(fracPart, "0"))
	if intSig > maxDigits || fracSig > maxDigits {
		return parsed{}, "value too large to be converted: " + q(s)
	}
	if n.o.debug && (intSig > exactDigits || fracSig > exactDigits) {
		n.inv.Errorf("large input value %s: possible precision loss", q(s))
	}
	v := digits(intPart)
	if fracPart != "" {
		v = ldouble.Add(v, ldouble.Quo(digits(fracPart), powerld(10, len(fracPart))))
	}
	if neg {
		v.Neg(v)
	}
	p := parsed{v: v, prec: len(fracPart)}
	rest := s[i:]
	rest = n.beforeUnit(rest)
	if rest == "" {
		return p, ""
	}
	pow := power(rest[0])
	if pow == 0 {
		return parsed{}, "invalid suffix in input: " + q(s)
	}
	if n.o.from == scaleNone {
		return parsed{}, "rejecting suffix in input: " + q(s) + " (consider using --from)"
	}
	rest = rest[1:]
	base := int64(1000)
	switch n.o.from {
	case scaleIEC:
		base = 1024
	case scaleAuto:
		if strings.HasPrefix(rest, "i") {
			base = 1024
			rest = rest[1:]
		}
	case scaleIECI:
		if !strings.HasPrefix(rest, "i") {
			return parsed{}, "missing 'i' suffix in input: " + q(s) + " (e.g Ki/Mi/Gi)"
		}
		base = 1024
		rest = rest[1:]
	}
	if rest := trimSpace(rest); rest != "" {
		return parsed{}, "invalid suffix in input " + q(s) + ": " + q(rest)
	}
	p.v = ldouble.Mul(p.v, powerld(base, pow))
	p.prec = 0
	return p, ""
}

// whole reads the digits before the decimal sign at the start of s, without the
// signs of the thousands of the locale in them. It returns the digits and the
// length that it read.
func (n *numfmt) whole(s string) (string, int) {
	sep := n.numbers.Thousands
	var b strings.Builder
	i := 0
	for {
		start := i
		for i < len(s) && isDigit(s[i]) {
			i++
		}
		b.WriteString(s[start:i])
		next := i + len(sep)
		if i == 0 || sep == "" || !strings.HasPrefix(s[i:], sep) || next == len(s) || !isDigit(s[next]) {
			return b.String(), i
		}
		i = next
	}
}

// beforeUnit returns the text rest after a number without the separator
// before its unit: the text of --unit-separator, or else white space.
func (n *numfmt) beforeUnit(rest string) string {
	if n.o.unitSepSet && strings.HasPrefix(rest, n.o.unitSep) {
		return rest[len(n.o.unitSep):]
	}
	if n.utf8 {
		if r, size := utf8.DecodeRuneInString(rest); noBreak(r) {
			return rest[size:]
		}
	}
	return trimSpace(rest)
}

// trimSpace returns s without the white space at its start.
func trimSpace(s string) string {
	for s != "" && isSpace(s[0]) {
		s = s[1:]
	}
	return s
}

// digits returns the value of the decimal digits s in a long double, one
// digit after another, as the reference reads them.
func digits(s string) *big.Float {
	v := ldouble.New()
	ten := ldouble.New().SetInt64(10)
	for i := 0; i < len(s); i++ {
		v = ldouble.Add(ldouble.Mul(v, ten), ldouble.New().SetInt64(int64(s[i]-'0')))
	}
	return v
}

// parseUnitSize reads the N of --from-unit and --to-unit: digits with an
// optional unit, such as 1K for 1000 and 1Ki for 1024. It reports false
// for a bad one, 0 or one too large for 64 bits.
func parseUnitSize(s string) (uint64, bool) {
	i := 0
	for i < len(s) && isSpace(s[i]) {
		i++
	}
	if i < len(s) && s[i] == '+' {
		i++
	}
	start := i
	var v uint64
	for i < len(s) && isDigit(s[i]) {
		hi, lo := bits.Mul64(v, 10)
		lo, carry := bits.Add64(lo, uint64(s[i]-'0'), 0)
		if hi != 0 || carry != 0 {
			return 0, false
		}
		v = lo
		i++
	}
	rest := s[i:]
	if i == start {
		if rest == "" || power(rest[0]) == 0 {
			return 0, false
		}
		v = 1
	}
	if rest != "" {
		pow := power(rest[0])
		if pow == 0 {
			return 0, false
		}
		base := uint64(1000)
		switch rest[1:] {
		case "":
		case "i":
			base = 1024
		default:
			return 0, false
		}
		for range pow {
			hi, lo := bits.Mul64(v, base)
			if hi != 0 {
				return 0, false
			}
			v = lo
		}
	}
	return v, v != 0
}

// parseCount reads the N of --header: digits after optional white space
// and an optional '+', with no more. It reports false for a bad one, 0
// or one too large for 64 bits.
func parseCount(s string) (uint64, bool) {
	i := 0
	for i < len(s) && isSpace(s[i]) {
		i++
	}
	if i < len(s) && s[i] == '+' {
		i++
	}
	if i == len(s) {
		return 0, false
	}
	var v uint64
	for ; i < len(s); i++ {
		if !isDigit(s[i]) {
			return 0, false
		}
		d := uint64(s[i] - '0')
		if v > (math.MaxUint64-d)/10 {
			return 0, false
		}
		v = v*10 + d
	}
	return v, v != 0
}
