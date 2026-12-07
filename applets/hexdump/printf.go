package hexdump

import (
	"math"
	"strconv"
	"strings"
)

// cInt formats the integer v as printf of C formats it with the flags
// flags, the width width, the precision prec (-1 for none) and the verb
// verb: d, o, u, x or X. neg is true when v is the magnitude of a negative
// number.
func cInt(flags string, width, prec int, verb byte, v uint64, neg bool) string {
	var digits string
	switch verb {
	case 'o':
		digits = strconv.FormatUint(v, 8)
	case 'x':
		digits = strconv.FormatUint(v, 16)
	case 'X':
		digits = strings.ToUpper(strconv.FormatUint(v, 16))
	default:
		digits = strconv.FormatUint(v, 10)
	}
	if prec == 0 && v == 0 {
		digits = ""
	}
	for len(digits) < prec {
		digits = "0" + digits
	}
	prefix := ""
	switch {
	case verb == 'd' && neg:
		prefix = "-"
	case verb == 'd' && strings.Contains(flags, "+"):
		prefix = "+"
	case verb == 'd' && strings.Contains(flags, " "):
		prefix = " "
	}
	if strings.Contains(flags, "#") {
		switch {
		case verb == 'o' && !strings.HasPrefix(digits, "0"):
			digits = "0" + digits
		case verb == 'x' && v != 0:
			prefix = "0x"
		case verb == 'X' && v != 0:
			prefix = "0X"
		}
	}
	zero := strings.Contains(flags, "0") && !strings.Contains(flags, "-") && prec < 0
	return pad(flags, width, prefix, digits, zero)
}

// pad pads prefix and body to width, on the left with spaces or zeros, or
// on the right with the flag -.
func pad(flags string, width int, prefix, body string, zero bool) string {
	n := len(prefix) + len(body)
	if n >= width {
		return prefix + body
	}
	fill := strings.Repeat(" ", width-n)
	switch {
	case strings.Contains(flags, "-"):
		return prefix + body + fill
	case zero:
		return prefix + strings.Repeat("0", width-n) + body
	}
	return fill + prefix + body
}

// cStr formats the string s as "%s" of C.
func cStr(flags string, width, prec int, s string) string {
	if i := strings.IndexByte(s, 0); i >= 0 {
		s = s[:i]
	}
	if prec >= 0 && len(s) > prec {
		s = s[:prec]
	}
	return pad(flags, width, "", s, false)
}

// cFloat formats v as printf of C formats it with the verb e, E, f, g or
// G.
func cFloat(flags string, width, prec int, verb byte, v float64) string {
	if prec < 0 {
		prec = 6
	}
	sign := ""
	switch {
	case math.Signbit(v) && !math.IsNaN(v):
		sign, v = "-", -v
	case strings.Contains(flags, "+"):
		sign = "+"
	case strings.Contains(flags, " "):
		sign = " "
	}
	upper := verb == 'E' || verb == 'G'
	var body string
	switch {
	case math.IsNaN(v):
		body = "nan"
	case math.IsInf(v, 0):
		body = "inf"
	default:
		alt := strings.Contains(flags, "#")
		switch verb {
		case 'e', 'E':
			body = cExp(v, prec, alt)
		case 'f':
			body = strconv.FormatFloat(v, 'f', prec, 64)
			if alt && prec == 0 {
				body += "."
			}
		default:
			if prec == 0 {
				prec = 1
			}
			e := strconv.FormatFloat(v, 'e', prec-1, 64)
			_, exps, _ := strings.Cut(e, "e")
			exp, _ := strconv.Atoi(exps)
			if exp < -4 || exp >= prec {
				body = cExp(v, prec-1, alt)
				if !alt {
					m, x, _ := strings.Cut(body, "e")
					if strings.Contains(m, ".") {
						m = strings.TrimRight(strings.TrimRight(m, "0"), ".")
					}
					body = m + "e" + x
				}
			} else {
				body = strconv.FormatFloat(v, 'f', prec-1-exp, 64)
				if !alt && strings.Contains(body, ".") {
					body = strings.TrimRight(strings.TrimRight(body, "0"), ".")
				}
			}
		}
	}
	if upper {
		body = strings.ToUpper(body)
	}
	finite := !math.IsNaN(v) && !math.IsInf(v, 0)
	zero := finite && strings.Contains(flags, "0") && !strings.Contains(flags, "-")
	return pad(flags, width, sign, body, zero)
}

// cExp formats v as "%.*e" of C, with an exponent of at least 2 digits.
func cExp(v float64, prec int, alt bool) string {
	s := strconv.FormatFloat(v, 'e', prec, 64)
	if alt && prec == 0 {
		m, x, _ := strings.Cut(s, "e")
		s = m + ".e" + x
	}
	return s
}
