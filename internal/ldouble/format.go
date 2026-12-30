package ldouble

import (
	"math/big"
	"runtime"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/xo/hail/internal/cformat"
)

// Spec holds the flags, the width and the precision of a conversion of
// printf, such as "-08" and 5 and 2 for "%-08.2f".
type Spec = cformat.Spec

// Format formats v as printf of glibc formats a long double with the
// conversion conv: one of a, A, e, E, f, F, g and G.
func Format(s Spec, conv byte, v *big.Float) string {
	return Long.Format(s, conv, v)
}

// FormatNaN formats a value that is not a number, with the sign neg, as
// Format formats a number.
func FormatNaN(s Spec, conv byte, neg bool) string {
	return pad(s, false, sign(s, neg), "nan", conv)
}

// Format formats v, a value of kind k, as the function Format does.
func (k Kind) Format(s Spec, conv byte, v *big.Float) string {
	a := new(big.Float).Abs(v)
	prefix := sign(s, v.Signbit())
	var body string
	switch {
	case v.IsInf():
		body = "inf"
	case conv == 'a' || conv == 'A':
		prefix += "0x"
		body = k.hexBody(s, a)
	case conv == 'e' || conv == 'E':
		body = expBody(s, a, prec(s, 6))
	case conv == 'f' || conv == 'F':
		body = a.Text('f', prec(s, 6))
		if s.Has('#') && prec(s, 6) == 0 {
			body += "."
		}
	default:
		body = gBody(s, a)
	}
	return pad(s, s.Has('0') && !v.IsInf(), prefix, body, conv)
}

// sign returns the sign of a number that is negative when neg is true.
func sign(s Spec, neg bool) string {
	switch {
	case neg:
		return "-"
	case s.Has('+'):
		return "+"
	case s.Has(' '):
		return " "
	}
	return ""
}

// pad joins the prefix and the body of a number, and pads them to the width
// of s, with zeros after the prefix when zeros is true. A conversion conv
// in upper case gives upper case.
func pad(s Spec, zeros bool, prefix, body string, conv byte) string {
	if conv >= 'A' && conv <= 'Z' {
		prefix = strings.ToUpper(prefix)
		body = strings.ToUpper(body)
	}
	body = localize(s, body, conv)
	n := s.Width - len(prefix) - width(runtime.GOOS, body)
	switch {
	case n <= 0:
		return prefix + body
	case s.Has('-'):
		return prefix + body + strings.Repeat(" ", n)
	case zeros:
		return prefix + strings.Repeat("0", n) + body
	}
	return strings.Repeat(" ", n) + prefix + body
}

// width returns how much of the width of a conversion the number s takes on the
// system goos. glibc counts characters, where it counts bytes for an integer.
// The C libraries of macOS and BSD count bytes for both. The two differ when a
// sign of the locale has more than one byte.
func width(goos, s string) int {
	switch goos {
	case "darwin", "dragonfly", "freebsd", "netbsd":
		return len(s)
	}
	return utf8.RuneCountInString(s)
}

// localize gives body, a number without its sign, the signs of the locale of
// s. The flag ' puts the digits of %f and %g before the point in groups.
func localize(s Spec, body string, conv byte) string {
	n := 0
	for n < len(body) && body[n] >= '0' && body[n] <= '9' {
		n++
	}
	whole, rest := body[:n], s.Locale.Swap(body[n:])
	if s.Has('\'') && strings.IndexByte("fFgG", conv) >= 0 && !strings.ContainsAny(rest, "eE") {
		whole = s.Locale.Group(whole)
	}
	return whole + rest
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
	if s.Has('#') && p == 0 {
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
	if !s.Has('#') {
		// No long double has more digits, and the zeros after them go away.
		p = min(p, maxDigits)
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
	if s.Has('#') {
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

// hexBody formats a, which is not negative, as %a of glibc does. For a long
// double, the first hexadecimal digit holds the top 4 bits of the mantissa,
// as in 0x8p-3 for 1. For a double, it holds the top bit, as in 0x1p+0.
func (k Kind) hexBody(s Spec, a *big.Float) string {
	var m uint64
	exp := 0
	if a.Sign() != 0 {
		mant := new(big.Float)
		e := a.MantExp(mant)
		mant.SetMantExp(mant, k.prec)
		m, _ = mant.Uint64()
		if e < k.minExp {
			// A value below the smallest normal shifts its bits
			// right, and keeps the exponent of the smallest normal.
			m >>= uint(k.minExp - e)
			e = k.minExp
		}
		exp = e - k.lead
	}
	// all is the number of digits after the point.
	all := (k.prec - k.lead) / 4
	digits := all
	if s.HasPrec && s.Prec < all {
		digits = s.Prec
		drop := uint(4 * (all - digits))
		rest := m & (1<<drop - 1)
		m >>= drop
		half := uint64(1) << (drop - 1)
		if rest > half || rest == half && m&1 == 1 {
			m++
		}
	}
	lead := m >> (4 * uint(digits))
	frac := m & (1<<(4*uint(digits)) - 1)
	if lead == 16 {
		lead = 1
		exp += 4
	}
	hex := ""
	if digits > 0 {
		hex = strconv.FormatUint(frac, 16)
		hex = strings.Repeat("0", digits-len(hex)) + hex
	}
	if !s.HasPrec {
		hex = strings.TrimRight(hex, "0")
	}
	if s.HasPrec && s.Prec > all {
		hex += strings.Repeat("0", s.Prec-all)
	}
	body := strconv.FormatUint(lead, 16)
	if hex != "" || s.Has('#') {
		body += "." + hex
	}
	if exp >= 0 {
		return body + "p+" + strconv.Itoa(exp)
	}
	return body + "p" + strconv.Itoa(exp)
}
