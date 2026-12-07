package numfmt

import (
	"math"
	"strings"
)

// format is a FORMAT of --format, such as "x%'-10.2fy".
type format struct {
	// prefix and suffix are written before and after the number.
	prefix, suffix string
	// width pads the number to at least its absolute value. A negative
	// width aligns the number on the left.
	width int64
	// zero pads with zeros inside the number, in place of spaces.
	zero bool
	// group asks for the grouping of digits, the flag '.
	group bool
	// prec is the number of digits after the point, when hasPrec is set.
	prec    int64
	hasPrec bool
}

// parseFormat reads the FORMAT s. It returns the message of the reference
// for a bad one, with s quoted by quote.
func parseFormat(s string, quote func(string) string) (format, string) {
	var f format
	// The text before the directive. A "%%" in it stands for one %, but
	// GNU keeps as many bytes of the text as the text has characters
	// after that, so "a%%b" gives "a%%". hail does the same.
	n, i := 0, 0
	for ; i < len(s); i++ {
		if s[i] == '%' {
			if i+1 < len(s) && s[i+1] == '%' {
				i++
			} else {
				break
			}
		}
		n++
	}
	if i == len(s) {
		return f, "format " + quote(s) + " has no % directive"
	}
	f.prefix = s[:n]
	i++
	for i < len(s) && strings.IndexByte(" 0'", s[i]) >= 0 {
		switch s[i] {
		case '0':
			f.zero = true
		case '\'':
			f.group = true
		}
		i++
	}
	if i == len(s) {
		return f, "format " + quote(s) + " ends in %"
	}
	w, k := strtol(s[i:])
	f.width = w
	i += k
	if i < len(s) && s[i] == '.' {
		i++
		if i < len(s) && (s[i] == '-' || s[i] == '+' || isSpace(s[i])) {
			return f, "invalid precision in format " + quote(s)
		}
		p, k := strtol(s[i:])
		if p == math.MaxInt64 {
			return f, "invalid precision in format " + quote(s)
		}
		f.prec, f.hasPrec = p, true
		i += k
	}
	if i == len(s) {
		return f, "format " + quote(s) + " ends in %"
	}
	if s[i] != 'f' {
		return f, "invalid format " + quote(s) + ", directive must be %[0]['][-][N][.][N]f"
	}
	i++
	for j := i; j < len(s); j++ {
		if s[j] != '%' {
			continue
		}
		if j+1 < len(s) && s[j+1] == '%' {
			j++
			continue
		}
		return f, "format " + quote(s) + " has too many % directives"
	}
	f.suffix = s[i:]
	if f.width < 0 {
		f.zero = false
	}
	return f, ""
}

// strtol reads an integer at the start of s as strtol of C reads it: white
// space, a sign and digits. A value too large becomes the largest or the
// smallest int64. It returns the value and the length that it read, which
// is 0 without digits.
func strtol(s string) (int64, int) {
	i := 0
	for i < len(s) && isSpace(s[i]) {
		i++
	}
	neg := false
	if i < len(s) && (s[i] == '+' || s[i] == '-') {
		neg = s[i] == '-'
		i++
	}
	start := i
	var v uint64
	over := false
	for i < len(s) && isDigit(s[i]) {
		d := uint64(s[i] - '0')
		if v > (math.MaxUint64-d)/10 {
			over = true
		} else {
			v = v*10 + d
		}
		i++
	}
	if i == start {
		return 0, 0
	}
	switch {
	case neg && (over || v > 1<<63):
		return math.MinInt64, i
	case neg:
		return -int64(v), i
	case over || v > math.MaxInt64:
		return math.MaxInt64, i
	}
	return int64(v), i
}

// isSpace reports whether c is white space in the C locale.
func isSpace(c byte) bool {
	return c == ' ' || c >= '\t' && c <= '\r'
}

// isDigit reports whether c is a decimal digit.
func isDigit(c byte) bool {
	return c >= '0' && c <= '9'
}
