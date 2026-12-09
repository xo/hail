package numfmt

import (
	"math"
	"strconv"
	"strings"
)

// This file holds the fast way of numfmt, for an integer that fits in 64
// bits. The reference computes in a long double, which the slow way
// follows with math/big through the package ldouble. A long double holds
// an integer below 2^64 exactly, and a division by 1024 exactly. So for
// such an integer most steps give the exact answer, and the fast way
// computes it with integers. Where a long double can round, after a
// division by 1000, the fast way gives up when the exact answer is near a
// point where the rounding of the long double could change the output.
// The slow way then gives the answer.

// The limits of the fast way. maxPlain is the largest value, with the
// zeros of its precision, that it writes without a unit. maxFastScaled is
// the largest value that it writes with a unit. Below it a long double
// has 11 bits more than the value, so that the divisions by 1000 cannot
// change a comparison of the value with a power of 1000.
const (
	maxPlain      = 1<<63 - 1
	maxFastScaled = 1<<53 - 1
)

// margin is how near the fraction of a value divided by a power of 1000
// can come to 0, 1/2 or 1 before the fast way gives up. The error of the
// long double is below 1e-15 there.
const margin = 1e-9

// fast converts the number s as field does, when s is an integer that fits
// in 64 bits and the options need no fraction. It reports false when the
// slow way must convert s, also to give the message for a bad number.
func (n *numfmt) fast(s string) (number, bool) {
	if n.o.toUnit != 1 {
		return number{}, false
	}
	neg := strings.HasPrefix(s, "-")
	if neg {
		s = s[1:]
	}
	i := 0
	for i < len(s) && isDigit(s[i]) {
		i++
	}
	if i == 0 || i > exactDigits {
		return number{}, false
	}
	v, _ := strconv.ParseUint(s[:i], 10, 64)
	base, pow, ok := n.fastUnit(s[i:])
	if !ok {
		return number{}, false
	}
	for range pow {
		if v > maxPlain/base {
			return number{}, false
		}
		v *= base
	}
	if v > maxPlain/n.o.fromUnit {
		return number{}, false
	}
	v *= n.o.fromUnit
	if n.o.to == scaleNone {
		return n.fastPlain(neg, v)
	}
	return n.fastScaled(neg, v)
}

// fastUnit reads the text after the digits of a number, as parse does,
// and returns the base and the power of its unit. It reports false for a
// fraction, and for a text that parse refuses.
func (n *numfmt) fastUnit(rest string) (uint64, int, bool) {
	if sep := n.o.unitSep; sep != "" && strings.HasPrefix(rest, sep) {
		rest = rest[len(sep):]
	}
	rest = trimSpace(rest)
	if rest == "" {
		return 1, 0, true
	}
	pow := power(rest[0])
	if pow == 0 || n.o.from == scaleNone {
		return 0, 0, false
	}
	rest = rest[1:]
	base := uint64(1000)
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
			return 0, 0, false
		}
		base = 1024
		rest = rest[1:]
	}
	if trimSpace(rest) != "" {
		return 0, 0, false
	}
	return base, pow, true
}

// fastPlain formats the integer v, negative for neg, without a unit, as
// renderPlain does.
func (n *numfmt) fastPlain(neg bool, v uint64) (number, bool) {
	var prec int64
	if n.f.hasPrec {
		prec = n.f.prec
	}
	if prec > exactDigits || v > maxPlain/pow10(int(prec)) {
		return number{}, false
	}
	return n.fastNumber(neg && v != 0, strconv.FormatUint(v, 10), int(prec)), true
}

// fastScaled formats the integer v, negative for neg, with the unit of
// --to, as renderScaled does.
func (n *numfmt) fastScaled(neg bool, v uint64) (number, bool) {
	if v > maxFastScaled {
		return number{}, false
	}
	base := uint64(1024)
	if n.o.to == scaleSI {
		base = 1000
	}
	// d is base to the power pow, the largest power not above v.
	d, pow := uint64(1), 0
	for v >= d*base {
		d *= base
		pow++
	}
	if pow == 0 {
		// The value is below the base, and keeps no fraction.
		var show int64
		if n.f.hasPrec {
			show = n.f.prec
		}
		if show > exactDigits {
			return number{}, false
		}
		return n.fastNumber(neg && v != 0, strconv.FormatUint(v, 10), int(show)), true
	}
	if n.f.hasPrec {
		return number{}, false
	}
	// A value below 10 in its unit keeps one digit after the point.
	p := uint64(1)
	if v < 10*d {
		p = 10
	}
	x := v * p
	r, rem := x/d, x%d
	if base == 1000 {
		frac := float64(rem) / float64(d)
		if frac < margin || frac > 1-margin || math.Abs(frac-0.5) < margin {
			return number{}, false
		}
	}
	var up bool
	switch n.o.round {
	case roundUp:
		up = !neg && rem > 0
	case roundDown:
		up = neg && rem > 0
	case roundFromZero:
		up = rem > 0
	case roundNearest:
		up = 2*rem >= d
	}
	if up {
		r++
	}
	var digits string
	switch {
	case r >= base*p:
		// The value rounded up to the next unit.
		pow++
		digits = "1.0"
	case p == 10 && r < 100:
		digits = strconv.FormatUint(r/10, 10) + "." + strconv.FormatUint(r%10, 10)
	case p == 10 && r == 100:
		digits = "10"
	case p == 10:
		return number{}, false
	case r < 10:
		digits = strconv.FormatUint(r, 10) + ".0"
	default:
		digits = strconv.FormatUint(r, 10)
	}
	x2 := n.fastNumber(neg, digits, 0)
	x2.unit = n.unit(pow)
	return x2, true
}

// fastNumber returns the number to write for the digits, with prec zeros
// after a point, and the zeros of the flag 0 of --format, as digitsOf
// does.
func (n *numfmt) fastNumber(neg bool, digits string, prec int) number {
	if prec > 0 {
		digits += "." + strings.Repeat("0", prec)
	}
	return n.padZeros(number{neg: neg, digits: digits})
}

// pow10 returns 10 to the power k, for k from 0 to 19.
func pow10(k int) uint64 {
	v := uint64(1)
	for range k {
		v *= 10
	}
	return v
}
