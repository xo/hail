package rsync

import (
	"math"
	"strconv"
	"strings"

	"github.com/xo/hail/internal/numeric"
)

// signs holds the signs in the numbers that a person reads or writes (D132).
// The two sides never send each other such a number.
type signs struct {
	locale numeric.Locale
	// thousands is the sign between the thousands. rsync does not take it
	// from the locale: it is a point when the decimal sign is another one,
	// and else a comma, in the locale C too.
	thousands string
}

func newSigns(l numeric.Locale) signs {
	l.Thousands, l.Groups = "", ""
	return signs{locale: l, thousands: pick(l.Decimal() == ".", ",", ".")}
}

// fixed returns x with prec digits after the decimal sign.
func (g signs) fixed(x float64, prec int) string { return g.locale.Fixed(x, prec) }

// group puts the sign of the thousands between each three digits of the whole
// number s of the locale C, and the decimal sign in the place of its point.
func (g signs) group(s string) string {
	sign := ""
	if strings.HasPrefix(s, "-") {
		sign, s = "-", s[1:]
	}
	whole, frac, dot := strings.Cut(s, ".")
	whole = numeric.Locale{Thousands: g.thousands}.Group(whole)
	if dot {
		frac = g.locale.Decimal() + frac
	}
	return sign + whole + frac
}

// units returns n with a unit of 1000 or of 1024, with three digits.
func (g signs) units(n float64, level int) (string, bool) {
	base, tail := 1000.0, ""
	if level >= 3 {
		base, tail = 1024, "i"
	}
	if n < base {
		return "", false
	}
	k := -1
	for n >= base && k < 5 {
		n /= base
		k++
	}
	digits := 2
	switch {
	case n >= 99.95:
		digits = 0
	case n >= 9.995:
		digits = 1
	}
	return g.fixed(n, digits) + "KMGTPE"[k:k+1] + tail, true
}

// number returns n in the form of the level.
func (g signs) number(n int64, level int) string {
	if level >= 2 {
		if s, ok := g.units(math.Abs(float64(n)), level); ok {
			return pick(n < 0, "-", "") + s
		}
	}
	s := strconv.FormatInt(n, 10)
	if level == 0 {
		return s
	}
	return g.group(s)
}

// decimal returns x with two digits in the form of the level.
func (g signs) decimal(x float64, level int) string {
	if level >= 2 {
		if s, ok := g.units(x, level); ok {
			return s
		}
	}
	if level == 0 {
		return g.fixed(x, 2)
	}
	return g.group(strconv.FormatFloat(x, 'f', 2, 64))
}

// plain returns the number s of the user with a point as its decimal sign.
// Where the decimal sign is not a point, rsync takes it, a comma and a point.
func (g signs) plain(s string) string {
	if g.locale.Decimal() == "." {
		return s
	}
	return strings.NewReplacer(g.locale.Decimal(), ".", ",", ".").Replace(s)
}

// padLeft puts spaces before s until it has width bytes, as printf of C does.
// The decimal sign can have more than one byte.
func padLeft(s string, width int) string {
	return strings.Repeat(" ", max(width-len(s), 0)) + s
}
