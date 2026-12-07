// Package cfloat reads a floating-point number as strtod of C reads it in
// the C locale, for the applets that take a time in seconds, such as flock
// -w, watch -n and top -d.
package cfloat

import (
	"strconv"
	"strings"
)

// Parse reads the whole string s as strtod reads it: leading white space,
// an optional sign, and a decimal or hexadecimal number with an optional
// exponent, or inf, infinity or nan. ok is false when s holds anything
// else, or nothing. A value too large gives an infinity, as strtod gives
// HUGE_VAL, and ok is true.
func Parse(s string) (v float64, ok bool) {
	t := strings.TrimLeft(s, " \t\n\v\f\r")
	body := strings.TrimLeft(t, "+-")
	if len(t)-len(body) > 1 || body == "" || strings.ContainsAny(body, "_ \t\n\v\f\r+") && !exponentSign(body) {
		return 0, false
	}
	lower := strings.ToLower(body)
	if strings.HasPrefix(lower, "0x") {
		if !strings.Contains(lower, "p") {
			t += "p0"
		}
	} else if lower != "inf" && lower != "infinity" && lower != "nan" {
		if strings.ContainsAny(lower, "abcdf") || strings.ContainsRune(lower, 'x') {
			return 0, false
		}
	}
	v, err := strconv.ParseFloat(t, 64)
	if err != nil {
		if ne, isNum := err.(*strconv.NumError); isNum && ne.Err == strconv.ErrRange {
			return v, true
		}
		return 0, false
	}
	return v, true
}

// exponentSign reports whether every "+" in s follows an exponent letter,
// as in "1e+3", and s has no "_" and no white space.
func exponentSign(s string) bool {
	if strings.ContainsAny(s, "_ \t\n\v\f\r") {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] == '+' && (i == 0 || !strings.ContainsRune("eEpP", rune(s[i-1]))) {
			return false
		}
	}
	return true
}
