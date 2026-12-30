// Package sleep is the applet sleep, which follows sleep of GNU coreutils
// (D47, D51). It waits on the clock of the host, and ends at once when its
// context ends.
package sleep

import (
	"context"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/xo/hail/applet"
)

// Sleep is the applet sleep.
var Sleep = &applet.Command{Name: "sleep", Run: run}

// run runs sleep.
func run(ctx context.Context, inv *applet.Invocation) applet.Result {
	operands, res, ok := inv.Parse(applet.Spec{
		Usage:    "wait for the sum of the times NUMBER, in seconds, or with a suffix s, m, h or d",
		Operands: "NUMBER[SUFFIX]...",
	})
	if !ok {
		return res
	}
	if len(operands) == 0 {
		return inv.Usage(1, "missing operand")
	}
	total, bad := 0.0, false
	l := inv.Numbers()
	for _, s := range operands {
		v, ok := Interval(l.Either(s))
		if !ok {
			inv.Errorf("invalid time interval %s", inv.Quote(s))
			bad = true
			continue
		}
		total += v
	}
	if bad {
		return inv.Usage(1, "")
	}
	d := time.Duration(math.MaxInt64)
	if ns := total * 1e9; ns < float64(math.MaxInt64) {
		d = time.Duration(math.Ceil(ns))
	}
	if err := inv.Sleep(ctx, d); err != nil {
		return applet.Canceled(ctx)
	}
	return applet.Exit(0)
}

// Interval reads a time as GNU sleep reads it: a number that strtod of C
// reads, such as "1.5", ".5", "1e3", "0x1p-2" or "inf", and an optional
// suffix: s for seconds, m for minutes, h for hours and d for days. It
// returns the time in seconds, and false for a value that is not valid or
// is below 0.
func Interval(s string) (float64, bool) {
	t := strings.TrimLeft(s, " \t\n\v\f\r")
	v, ok := strtod(t)
	mult := 1.0
	if !ok && t != "" {
		switch t[len(t)-1] {
		case 's':
		case 'm':
			mult = 60
		case 'h':
			mult = 3600
		case 'd':
			mult = 86400
		default:
			return 0, false
		}
		v, ok = strtod(t[:len(t)-1])
	}
	if !ok || math.IsNaN(v) || v < 0 {
		return 0, false
	}
	return v * mult, true
}

// strtod reads the whole of s as strtod of C reads a number in the C
// locale.
func strtod(s string) (float64, bool) {
	if s == "" || strings.ContainsAny(s, "_ \t\n") {
		return 0, false
	}
	body := strings.TrimLeft(s, "+-")
	if len(s)-len(body) > 1 {
		return 0, false
	}
	lower := strings.ToLower(body)
	if strings.HasPrefix(lower, "0x") && !strings.Contains(lower, "p") {
		// C takes a hexadecimal number without an exponent.
		s += "p0"
	}
	v, err := strconv.ParseFloat(s, 64)
	if err != nil {
		if ne, ok := err.(*strconv.NumError); ok && ne.Err == strconv.ErrRange {
			return v, true
		}
		return 0, false
	}
	return v, true
}
