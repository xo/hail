package awk

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/date"
)

// defaultTimeFormat is the format of strftime with no argument, as in GNU
// awk.
const defaultTimeFormat = "%a %b %e %H:%M:%S %Z %Y"

// gawkFuncs returns the functions of GNU awk that GoAWK lacks and that take
// only plain values: the functions of time, and the functions of bits
// (W147). GoAWK calls them as Go functions of Config.Funcs, so the copy of
// GoAWK needs no change for them. A function of the program with the same
// name takes the place of one of these.
func gawkFuncs(inv *applet.Invocation) map[string]any {
	return map[string]any{
		"systime": func() int64 {
			return inv.Now().Unix()
		},
		"strftime": func(args ...string) (string, error) {
			return strftime(inv, args)
		},
		"mktime": func(args ...string) (int64, error) {
			return mktime(inv, args)
		},
		"and": func(args ...float64) (float64, error) {
			return bits("and", args, func(a, b uint64) uint64 { return a & b })
		},
		"or": func(args ...float64) (float64, error) {
			return bits("or", args, func(a, b uint64) uint64 { return a | b })
		},
		"xor": func(args ...float64) (float64, error) {
			return bits("xor", args, func(a, b uint64) uint64 { return a ^ b })
		},
		"compl": compl,
		"lshift": func(v, n float64) (float64, error) {
			return shift("lshift", v, n, func(a uint64, s uint) uint64 { return a << s })
		},
		"rshift": func(v, n float64) (float64, error) {
			return shift("rshift", v, n, func(a uint64, s uint) uint64 { return a >> s })
		},
	}
}

// strftime is strftime([FORMAT [, TIMESTAMP [, UTC]]]) of GNU awk. It
// formats the time TIMESTAMP, or now, in the zone of the invocation, or in
// UTC when UTC is true.
func strftime(inv *applet.Invocation, args []string) (string, error) {
	if len(args) > 3 {
		return "", fmt.Errorf("strftime: called with more than three arguments")
	}
	format := defaultTimeFormat
	if len(args) > 0 {
		format = args[0]
	}
	t := inv.Now()
	if len(args) > 1 {
		t = time.Unix(toInt(number(args[1])), 0)
	}
	// glibc names UTC "GMT" for gmtime, as GNU awk shows it.
	loc := inv.Zone()
	if len(args) > 2 && truth(args[2]) {
		loc = time.FixedZone("GMT", 0)
	}
	s, err := date.String(t.In(loc), format)
	if err != nil {
		return "", fmt.Errorf("strftime: %w", err)
	}
	return s, nil
}

// mktime is mktime(SPEC [, UTC]) of GNU awk. SPEC is "YYYY MM DD HH MM SS
// [DST]". A value out of its range moves into the next unit, as mktime of C
// does. It returns -1 when SPEC has fewer than six numbers. The flag DST is
// read and not used: the zone of the invocation gives the offset of the
// time.
func mktime(inv *applet.Invocation, args []string) (int64, error) {
	if len(args) < 1 || len(args) > 2 {
		return 0, fmt.Errorf("mktime: called with %d arguments", len(args))
	}
	fields := strings.Fields(args[0])
	if len(fields) < 6 {
		return -1, nil
	}
	var v [6]int
	for i := range v {
		n, err := strconv.Atoi(fields[i])
		if err != nil {
			return -1, nil
		}
		v[i] = n
	}
	loc := inv.Zone()
	if len(args) > 1 && truth(args[1]) {
		loc = time.UTC
	}
	return time.Date(v[0], time.Month(v[1]), v[2], v[3], v[4], v[5], 0, loc).Unix(), nil
}

// maxBits is the mask of the values of the functions of bits: GNU awk
// without MPFR keeps them in the 53 bits of a double.
const maxBits = 1<<53 - 1

// bits applies op to the values args of the function name, as and, or and
// xor of GNU awk do.
func bits(name string, args []float64, op func(a, b uint64) uint64) (float64, error) {
	if len(args) < 2 {
		return 0, fmt.Errorf("%s: called with less than two arguments", name)
	}
	var r uint64
	for i, a := range args {
		if a < 0 {
			return 0, fmt.Errorf("%s: argument %d negative value %g is not allowed", name, i+1, a)
		}
		if i == 0 {
			r = toUint(a)
			continue
		}
		r = op(r, toUint(a))
	}
	return float64(r), nil
}

// compl is compl(V) of GNU awk, the complement of V in 53 bits.
func compl(v float64) (float64, error) {
	if v < 0 {
		return 0, fmt.Errorf("compl(%f): negative value is not allowed", v)
	}
	return float64(^toUint(v) & maxBits), nil
}

// shift shifts v by n bits with op, as lshift and rshift of GNU awk do.
func shift(name string, v, n float64, op func(a uint64, s uint) uint64) (float64, error) {
	if v < 0 || n < 0 {
		return 0, fmt.Errorf("%s(%f, %f): negative values are not allowed", name, v, n)
	}
	return float64(op(toUint(v), uint(min(toUint(n), 64)))), nil
}

// number reads the number at the start of s, as awk reads a string as a
// number, and gives 0 when there is none.
func number(s string) float64 {
	s = strings.TrimSpace(s)
	for end := len(s); end > 0; end-- {
		if f, err := strconv.ParseFloat(s[:end], 64); err == nil && !math.IsNaN(f) {
			return f
		}
	}
	return 0
}

// truth tells whether the argument s is true: a string that is not empty
// and not the number 0.
func truth(s string) bool {
	return s != "" && !isZero(s)
}

// toUint returns the whole part of v, which is not negative. Go leaves the
// conversion of a float out of range to the compiler, so a value too large
// for 64 bits gives all ones, and NaN gives 0, under Go and TinyGo alike.
func toUint(v float64) uint64 {
	switch {
	case math.IsNaN(v):
		return 0
	case v >= 1<<64:
		return math.MaxUint64
	}
	return uint64(v)
}

// toInt returns the whole part of v, held in the range of int64.
func toInt(v float64) int64 {
	switch {
	case math.IsNaN(v):
		return 0
	case v >= 1<<63:
		return math.MaxInt64
	case v < -(1 << 63):
		return math.MinInt64
	}
	return int64(v)
}

// isZero tells whether s is a number that equals 0.
func isZero(s string) bool {
	f, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
	return err == nil && f == 0
}
