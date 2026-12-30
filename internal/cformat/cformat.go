// Package cformat formats integers as the printf of C does, for the printf
// builtin of the shell and the printf applet (W81). Both bash and GNU
// coreutils format a number with the printf of glibc, so the two share this
// code. Each caller reads its own arguments and gives its own messages. The
// package ldouble formats floating point numbers.
package cformat

import (
	"strconv"
	"strings"

	"github.com/xo/hail/internal/numeric"
)

// Spec holds the flags, the width and the precision of a conversion.
type Spec struct {
	Flags       string
	Width, Prec int
	HasWidth    bool
	HasPrec     bool
	// Locale gives the decimal sign, and the sign that the flag ' puts between
	// the thousands. The zero value is the locale C.
	Locale numeric.Locale
}

// Has reports whether the spec has the flag c.
func (c Spec) Has(flag byte) bool {
	return strings.IndexByte(c.Flags, flag) >= 0
}

// FloatPrefix returns the length of the number at the start of t, as
// strtod reads it: a decimal or hex number with an exponent, inf, or nan,
// which can have letters, digits and _ in parentheses after it.
func FloatPrefix(t string) int {
	i := 0
	if i < len(t) && (t[i] == '+' || t[i] == '-') {
		i++
	}
	lower := strings.ToLower(t[i:])
	for _, word := range []string{"infinity", "inf"} {
		if strings.HasPrefix(lower, word) {
			return i + len(word)
		}
	}
	if strings.HasPrefix(lower, "nan") {
		return i + 3 + nanChars(lower[3:])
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

// nanChars returns the length of the part in parentheses at the start of t,
// which follows "nan", or 0. The letters of t are in lower case.
func nanChars(t string) int {
	if t == "" || t[0] != '(' {
		return 0
	}
	i := 1
	for i < len(t) && (isDigit(t[i], 10) || t[i] >= 'a' && t[i] <= 'z' || t[i] == '_') {
		i++
	}
	if i == len(t) || t[i] != ')' {
		return 0
	}
	return i + 1
}

// Int formats n as %d does in C.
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
// its width with the flag 0, after its sign or prefix. With the flag ', it
// first puts the digits in groups. As in glibc, the zeros of the padding are
// in no group, and the width counts the bytes of the signs.
func zeroPad(spec Spec, prefix, digits string) string {
	zeros := 0
	if spec.HasPrec && len(digits) < spec.Prec {
		zeros = spec.Prec - len(digits)
	}
	if spec.Has('\'') {
		digits = spec.Locale.Group(digits)
	}
	digits = strings.Repeat("0", zeros) + digits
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
