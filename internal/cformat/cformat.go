// Package cformat formats numbers as the printf of C does, for the printf
// builtin of the shell and the printf applet (W81). Both bash and GNU
// coreutils format a number with the printf of glibc, so the two share this
// code. Each caller reads its own arguments and gives its own messages.
package cformat

import (
	"math"
	"strconv"
	"strings"
)

// Spec holds the flags, the width and the precision of a conversion.
type Spec struct {
	Flags       string
	Width, Prec int
	HasWidth    bool
	HasPrec     bool
}

// Has reports whether the spec has the flag c.
func (c Spec) Has(flag byte) bool {
	return strings.IndexByte(c.Flags, flag) >= 0
}

// FloatPrefix returns the length of the number at the start of t, as
// strtod reads it: a decimal or hex number with an exponent, inf, or nan.
func FloatPrefix(t string) int {
	i := 0
	if i < len(t) && (t[i] == '+' || t[i] == '-') {
		i++
	}
	lower := strings.ToLower(t[i:])
	for _, word := range []string{"infinity", "inf", "nan"} {
		if strings.HasPrefix(lower, word) {
			return i + len(word)
		}
	}
	base := 10
	if strings.HasPrefix(lower, "0x") {
		base = 16
		i += 2
	}
	start := i
	for i < len(t) && isDigit(t[i], base) {
		i++
	}
	if i < len(t) && t[i] == '.' {
		i++
		for i < len(t) && isDigit(t[i], base) {
			i++
		}
	}
	if i == start || i == start+1 && t[start] == '.' {
		if base == 16 {
			return start - 1
		}
		return 0
	}
	exp := byte('e')
	if base == 16 {
		exp = 'p'
	}
	if i < len(t) && (t[i]|0x20) == exp {
		j := i + 1
		if j < len(t) && (t[j] == '+' || t[j] == '-') {
			j++
		}
		k := j
		for k < len(t) && t[k] >= '0' && t[k] <= '9' {
			k++
		}
		if k > j {
			i = k
		}
	}
	return i
}

func Int(spec Spec, n int64) string {
	if spec.HasPrec && spec.Prec == 0 && n == 0 {
		return signOf(spec, false)
	}
	digits := strconv.FormatUint(uint64(n), 10)
	neg := n < 0
	if neg {
		digits = strconv.FormatUint(-uint64(n), 10)
	}
	return zeroPad(spec, signOf(spec, neg), digits)
}

// signOf returns the sign that a number takes: "-" for a negative number,
// and "+" or " " with the flags + and space.
func signOf(spec Spec, neg bool) string {
	switch {
	case neg:
		return "-"
	case spec.Has('+'):
		return "+"
	case spec.Has(' '):
		return " "
	}
	return ""
}

// zeroPad pads the digits of a number to its precision with zeros, or to
// its width with the flag 0, after its sign or prefix.
func zeroPad(spec Spec, prefix, digits string) string {
	if spec.HasPrec && len(digits) < spec.Prec {
		digits = strings.Repeat("0", spec.Prec-len(digits)) + digits
	}
	if spec.Has('0') && !spec.Has('-') && !spec.HasPrec && spec.HasWidth {
		if n := spec.Width - len(prefix) - len(digits); n > 0 {
			digits = strings.Repeat("0", n) + digits
		}
	}
	return prefix + digits
}

// Uint formats n as %o, %u, %x or %X does in C.
func Uint(spec Spec, conv byte, n uint64) string {
	if spec.HasPrec && spec.Prec == 0 && n == 0 {
		if conv == 'o' && spec.Has('#') {
			return "0"
		}
		return ""
	}
	var digits, prefix string
	switch conv {
	case 'o':
		digits = strconv.FormatUint(n, 8)
		if spec.Has('#') && digits[0] != '0' && (!spec.HasPrec || spec.Prec <= len(digits)) {
			digits = "0" + digits
		}
	case 'u':
		digits = strconv.FormatUint(n, 10)
	case 'x', 'X':
		digits = strconv.FormatUint(n, 16)
		if spec.Has('#') && n != 0 {
			prefix = "0x"
		}
		if conv == 'X' {
			digits, prefix = strings.ToUpper(digits), strings.ToUpper(prefix)
		}
	}
	return zeroPad(spec, prefix, digits)
}

// Float formats v as a conversion of a floating point number does
// in C.
func Float(spec Spec, conv byte, v float64) string {
	upper := conv == 'E' || conv == 'F' || conv == 'G' || conv == 'A'
	neg := math.Signbit(v)
	sign := signOf(spec, neg)
	if math.IsInf(v, 0) || math.IsNaN(v) {
		text := "inf"
		if math.IsNaN(v) {
			text = "nan"
		}
		if upper {
			text = strings.ToUpper(text)
		}
		return sign + text
	}
	a := math.Abs(v)
	prec := 6
	if spec.HasPrec {
		prec = spec.Prec
	}
	var body string
	switch conv | 0x20 {
	case 'f':
		body = strconv.FormatFloat(a, 'f', prec, 64)
		if spec.Has('#') && prec == 0 {
			body += "."
		}
	case 'e':
		body = formatExp(a, prec, spec.Has('#'))
	case 'g':
		body = formatG(a, prec, spec.Has('#'))
	case 'a':
		body = formatHexFloat(a, spec)
	}
	if upper {
		body = strings.ToUpper(body)
	}
	if spec.Has('0') && !spec.Has('-') && spec.HasWidth {
		if n := spec.Width - len(sign) - len(body); n > 0 {
			prefix := ""
			if conv|0x20 == 'a' {
				prefix, body = body[:2], body[2:]
			}
			body = prefix + strings.Repeat("0", n) + body
		}
	}
	return sign + body
}

// formatExp formats a as %e does in C, with at least two digits in the
// exponent.
func formatExp(a float64, prec int, alt bool) string {
	body := strconv.FormatFloat(a, 'e', prec, 64)
	if alt && prec == 0 {
		mant, exp, _ := strings.Cut(body, "e")
		body = mant + ".e" + exp
	}
	return body
}

// formatG formats a as %g does in C: as %e when the exponent is below -4
// or not below the precision, and as %f otherwise, without the zeros at
// the end unless alt is true.
func formatG(a float64, prec int, alt bool) string {
	if prec == 0 {
		prec = 1
	}
	exp := 0
	if a != 0 {
		e := strconv.FormatFloat(a, 'e', prec-1, 64)
		_, es, _ := strings.Cut(e, "e")
		exp, _ = strconv.Atoi(es)
	}
	var body string
	if exp < -4 || exp >= prec {
		body = strconv.FormatFloat(a, 'e', prec-1, 64)
		if !alt {
			mant, e, _ := strings.Cut(body, "e")
			body = trimZeros(mant) + "e" + e
		} else if !strings.Contains(body, ".") {
			mant, e, _ := strings.Cut(body, "e")
			body = mant + ".e" + e
		}
		return body
	}
	body = strconv.FormatFloat(a, 'f', prec-1-exp, 64)
	if !alt {
		return trimZeros(body)
	}
	if !strings.Contains(body, ".") {
		body += "."
	}
	return body
}

// trimZeros removes the zeros at the end of the fraction of a number, and
// the point when nothing follows it.
func trimZeros(s string) string {
	if !strings.Contains(s, ".") {
		return s
	}
	s = strings.TrimRight(s, "0")
	return strings.TrimSuffix(s, ".")
}

// formatHexFloat formats a as %a does in bash, whose numbers are the long
// double of x86: the first hex digit holds the top four bits of the
// mantissa, from 8 to f.
func formatHexFloat(a float64, spec Spec) string {
	if a == 0 {
		if spec.HasPrec && spec.Prec > 0 {
			return "0x0." + strings.Repeat("0", spec.Prec) + "p+0"
		}
		return "0x0p+0"
	}
	frac, exp := math.Frexp(a)
	// frac is in [0.5, 1). Its first hex digit holds four bits, from 8 to
	// f, and the exponent counts the other ones.
	mant := uint64(math.Ldexp(frac, 64))
	exp -= 4
	digits := strconv.FormatUint(mant, 16)
	first, rest := digits[:1], strings.TrimRight(digits[1:], "0")
	if spec.HasPrec {
		if spec.Prec < len(rest) {
			rest = rest[:spec.Prec]
		} else {
			rest += strings.Repeat("0", spec.Prec-len(rest))
		}
	}
	body := "0x" + first
	if rest != "" || spec.Has('#') {
		body += "." + rest
	}
	sign := "+"
	if exp < 0 {
		sign, exp = "-", -exp
	}
	return body + "p" + sign + strconv.Itoa(exp)
}

// isDigit reports whether c is a digit in base.
func isDigit(c byte, base int) bool {
	switch {
	case base == 16:
		return c >= '0' && c <= '9' || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F'
	case base == 8:
		return c >= '0' && c <= '7'
	}
	return c >= '0' && c <= '9'
}
