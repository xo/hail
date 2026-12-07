package oldopt

import (
	"math"
	"strconv"
	"strings"

	"github.com/xo/hail/applet"
)

// The releases of POSIX that _POSIX2_VERSION can name, which change what a
// GNU program takes.
const (
	// Posix2001 is the release of 2001, which refused the old operands
	// that start with +, such as tail +3 and sort +1.
	Posix2001 = 200112
	// Posix2008 is the release of 2008, the default of GNU coreutils
	// 9.12, which takes them again.
	Posix2008 = 200809
)

// Posix2Version returns the release of POSIX that a GNU program follows:
// the number in _POSIX2_VERSION, read as strtol(3) reads it in base 10,
// and [Posix2008] when the variable is unset or does not hold a number and
// nothing else. A number that is too large is the largest int64.
func Posix2Version(inv *applet.Invocation) int64 {
	s, ok := inv.Env.Lookup("_POSIX2_VERSION")
	if !ok || s == "" {
		return Posix2008
	}
	t := strings.TrimLeft(s, " \t\n\v\f\r")
	if t == "" {
		return Posix2008
	}
	neg := t[0] == '-'
	if t[0] == '-' || t[0] == '+' {
		t = t[1:]
	}
	if t == "" || strings.Trim(t, "0123456789") != "" {
		return Posix2008
	}
	v, err := strconv.ParseInt(t, 10, 64)
	if err != nil {
		v = math.MaxInt64
	}
	if neg {
		v = -v
	}
	return v
}

// Plus reports whether the release of POSIX in the environment of inv
// takes the old operands that start with +, such as tail +3, sort +1 and
// uniq +1: every release but those from [Posix2001] to before
// [Posix2008].
func Plus(inv *applet.Invocation) bool {
	v := Posix2Version(inv)
	return v < Posix2001 || v >= Posix2008
}
