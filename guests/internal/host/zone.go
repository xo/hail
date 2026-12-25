//go:build !tinygo && !js && !wasip1

package host

import (
	"fmt"
	"strings"
	"time"
)

// Zone returns the time zone loc in the form of the variable TZ of POSIX, as
// in <-05>5<-04>,M3.2.0/2,M11.1.0/2, with the rules of the year of now. An
// interpreter that finds neither TZ nor /etc/localtime, as on Windows, uses
// UTC without it.
func Zone(now time.Time, loc *time.Location) string {
	now = now.In(loc)
	start := time.Date(now.Year(), time.January, 1, 0, 0, 0, 0, loc)
	changes := transitions(start, start.AddDate(1, 0, 0))
	if len(changes) != 2 {
		// The zone keeps one offset for the year, or it changes in a way
		// that TZ cannot say.
		return offsetText(now)
	}
	on, off := changes[0], changes[1]
	if !on.IsDST() {
		on, off = off, on
	}
	if !on.IsDST() || off.IsDST() {
		return offsetText(now)
	}
	return offsetText(off) + offsetText(on) + "," + ruleText(on, off) + "," + ruleText(off, on)
}

// transitions returns the first instant of each offset that starts after
// from and before to. For a year that the data of the zone gives by a rule,
// ZoneBounds also ends a range near the turn of the year, where the offset
// stays the same. transitions leaves those out.
func transitions(from, to time.Time) []time.Time {
	var out []time.Time
	for t := from; ; {
		_, end := t.ZoneBounds()
		if end.IsZero() || !end.Before(to) {
			return out
		}
		_, before := t.Zone()
		if _, after := end.Zone(); after != before || end.IsDST() != t.IsDST() {
			out = append(out, end)
		}
		t = end
	}
}

// offsetText returns the name and the offset of the zone at t, as in
// <-05>5. The name is the offset, because Windows gives names that TZ cannot
// hold. The offset of TZ counts to the west.
func offsetText(t time.Time) string {
	_, east := t.Zone()
	sign, west := "+", "-"
	if east < 0 {
		sign, west, east = "-", "", -east
	}
	h, m := east/3600, east/60%60
	name, value := fmt.Sprintf("%s%02d", sign, h), fmt.Sprintf("%s%d", west, h)
	if m != 0 {
		name += fmt.Sprintf("%02d", m)
		value += fmt.Sprintf(":%02d", m)
	}
	return "<" + name + ">" + value
}

// ruleText returns the rule for the change at t: the month, the week, the
// day of the week, and the time of the clock before the change. before is an
// instant with the offset that ends at t.
func ruleText(t, before time.Time) string {
	_, east := before.Zone()
	t = t.In(time.FixedZone("", east))
	week := (t.Day()-1)/7 + 1
	if t.AddDate(0, 0, 7).Month() != t.Month() {
		// Week 5 is the last one of the month.
		week = 5
	}
	clock := strings.TrimSuffix(t.Format("15:04"), ":00")
	return fmt.Sprintf("M%d.%d.%d/%s", t.Month(), week, t.Weekday(), strings.TrimPrefix(clock, "0"))
}
