package ldouble

import (
	"math/big"
	"strconv"
	"strings"
)

// Spec holds the flags, the width and the precision of a conversion of
// printf, such as "-08" and 5 and 2 for "%-08.2f".
type Spec struct {
	Flags   string
	Width   int
	Prec    int
	HasPrec bool
}

// has reports whether the spec has the flag c.
func (s Spec) has(c byte) bool {
	return strings.IndexByte(s.Flags, c) >= 0
}

// Format formats v as printf of glibc formats a long double with the
// conversion conv: one of a, A, e, E, f, F, g and G.
func Format(s Spec, conv byte, v *big.Float) string {
	upper := conv >= 'A' && conv <= 'Z'
	sign := ""
	switch {
	case v.Signbit():
		sign = "-"
	case s.has('+'):
		sign = "+"
	case s.has(' '):
		sign = " "
	}
	a := new(big.Float).Abs(v)
	prefix := sign
	var body string
	switch {
	case v.IsInf():
		body = "inf"
	case conv == 'a' || conv == 'A':
		prefix += "0x"
		body = hexBody(s, a)
	case conv == 'e' || conv == 'E':
		body = expBody(s, a, prec(s, 6))
	case conv == 'f' || conv == 'F':
		body = a.Text('f', prec(s, 6))
		if s.has('#') && prec(s, 6) == 0 {
			body += "."
		}
	default:
		body = gBody(s, a)
	}
	if upper {
		prefix = strings.ToUpper(prefix)
		body = strings.ToUpper(body)
	}
	n := len(prefix) + len(body)
	if n >= s.Width {
		return prefix + body
	}
	switch {
	case s.has('-'):
		return prefix + body + strings.Repeat(" ", s.Width-n)
	case s.has('0') && !v.IsInf():
		return prefix + strings.Repeat("0", s.Width-n) + body
	}
	return strings.Repeat(" ", s.Width-n) + prefix + body
}

// prec returns the precision of s, or def without one.
func prec(s Spec, def int) int {
	if s.HasPrec {
		return s.Prec
	}
	return def
}

// expBody formats a, which is not negative, as %e with p digits after the
// point.
func expBody(s Spec, a *big.Float, p int) string {
	body := a.Text('e', p)
	if s.has('#') && p == 0 {
		m, e, _ := strings.Cut(body, "e")
		body = m + ".e" + e
	}
	return body
}

// gBody formats a, which is not negative, as %g: as %e when the exponent
// is below -4 or not below the precision, and as %f otherwise, without
// the zeros at the end unless the flag # is given.
func gBody(s Spec, a *big.Float) string {
	p := prec(s, 6)
	if p == 0 {
		p = 1
	}
	e := a.Text('e', p-1)
	_, es, _ := strings.Cut(e, "e")
	x, _ := strconv.Atoi(es)
	var body string
	if x < -4 || x >= p {
		body = e
	} else {
		body = a.Text('f', p-1-x)
	}
	if s.has('#') {
		if !strings.Contains(body, ".") {
			m, e, found := strings.Cut(body, "e")
			body = m + "."
			if found {
				body += "e" + e
			}
		}
		return body
	}
	m, rest, found := strings.Cut(body, "e")
	if strings.Contains(m, ".") {
		m = strings.TrimRight(strings.TrimRight(m, "0"), ".")
	}
	if found {
		return m + "e" + rest
	}
	return m
}

// hexBody formats a, which is not negative, as %a of glibc formats a long
// double: the first hexadecimal digit holds the top 4 bits of the
// mantissa of 64 bits, as in 0x8p-3 for 1.
func hexBody(s Spec, a *big.Float) string {
	var m uint64
	exp := 0
	if a.Sign() != 0 {
		mant := new(big.Float)
		e := a.MantExp(mant)
		mant.SetMantExp(mant, 64)
		m, _ = mant.Uint64()
		exp = e - 4
		if e < minExp {
			// A value below the smallest normal shifts its bits
			// right, and keeps the exponent of the smallest normal.
			m >>= uint(minExp - e)
			exp = minExp - 4
		}
	}
	lead := m >> 60
	frac := m & (1<<60 - 1)
	digits := 15
	if s.HasPrec && s.Prec < 15 {
		digits = s.Prec
		drop := uint(4 * (15 - digits))
		rest := frac & (1<<drop - 1)
		frac >>= drop
		half := uint64(1) << (drop - 1)
		if rest > half || rest == half && frac&1 == 1 {
			frac++
			if frac == 1<<(4*uint(digits)) {
				frac = 0
				lead++
			}
		}
		if lead == 16 {
			lead = 1
			exp += 4
		}
	}
	hex := ""
	if digits > 0 {
		hex = strconv.FormatUint(frac, 16)
		hex = strings.Repeat("0", digits-len(hex)) + hex
	}
	if !s.HasPrec {
		hex = strings.TrimRight(hex, "0")
	}
	if s.HasPrec && s.Prec > 15 {
		hex += strings.Repeat("0", s.Prec-15)
	}
	body := strconv.FormatUint(lead, 16)
	if hex != "" || s.has('#') {
		body += "." + hex
	}
	if exp >= 0 {
		return body + "p+" + strconv.Itoa(exp)
	}
	return body + "p" + strconv.Itoa(exp)
}
