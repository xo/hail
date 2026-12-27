//go:build !tinygo && !js && !wasip1

package host

import (
	"fmt"
	"time"
)

// ruleYears is the count of years that a rule of the clock must hold for. The
// calendar repeats after 28 years.
const ruleYears = 28

// Zone returns the time zone loc in the form of the variable TZ of POSIX, as
// in EST5EDT4,M3.2.0/2,M11.1.0/2, with the rules of the year of now. An
// interpreter that finds neither TZ nor /etc/localtime, as on Windows, uses
// UTC without it.
func Zone(now time.Time, loc *time.Location) string {
	now = now.In(loc)
	var on, off []time.Time
	for y := range ruleYears {
		start := time.Date(now.Year()+y, time.January, 1, 0, 0, 0, 0, loc)
		changes := transitions(start, start.AddDate(1, 0, 0))
		if len(changes) != 2 || changes[0].IsDST() == changes[1].IsDST() {
			if y == 0 {
				// The zone keeps one offset for the year, or it changes in
				// a way that TZ cannot say.
				return offsetText(now)
			}
			break
		}
		if !changes[0].IsDST() {
			changes[0], changes[1] = changes[1], changes[0]
		}
		on, off = append(on, changes[0]), append(off, changes[1])
	}
	return offsetText(off[0]) + offsetText(on[0]) + "," + ruleText(on, off[0]) + "," + ruleText(off, on[0])
}

// transitions returns the first instant of each offset that starts after
// from and before to. For a year that the data of the zone gives by a rule,
// ZoneBounds also ends a range near the turn of the year, where the offset
// stays the same. transitions leaves those out.
func transitions(from, to time.Time) []time.Time {
	var out []time.Time
	for t := from; ; {
		end := boundAfter(t)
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

// boundAfter returns the end of the range of t, as ZoneBounds gives it, or the
// zero time when the range has no end. The end is always after t.
//
// Up to Go 1.27.4, ZoneBounds gives the start of December 31 as the end of a leap
// year, also for a time on that day. No zone with a rule changes its offset on
// that day, so the range then ends one day later.
func boundAfter(t time.Time) time.Time {
	_, end := t.ZoneBounds()
	if !end.IsZero() && !end.After(t) {
		return t.Add(24 * time.Hour)
	}
	return end
}

// offsetText returns the name and the offset of the zone at t, as in EST5 or
// <-03>3. The offset is the name of a zone whose own name TZ cannot hold. The
// offset of TZ counts to the west.
func offsetText(t time.Time) string {
	name, east := t.Zone()
	sign, west := "+", "-"
	if east < 0 {
		sign, west, east = "-", "", -east
	}
	h, m := east/3600, east/60%60
	offset, value := fmt.Sprintf("%s%02d", sign, h), fmt.Sprintf("%s%d", west, h)
	if east == 0 {
		value = "0"
	}
	if m != 0 {
		offset += fmt.Sprintf("%02d", m)
		value += fmt.Sprintf(":%02d", m)
	}
	letters, others := true, len(name) >= 3
	for i := range len(name) {
		switch c := name[i]; {
		case 'a' <= c && c <= 'z', 'A' <= c && c <= 'Z':
		case '0' <= c && c <= '9', c == '+', c == '-':
			letters = false
		default:
			others = false
		}
	}
	switch {
	case !others:
		name = "<" + offset + ">"
	case !letters:
		name = "<" + name + ">"
	}
	return name + value
}

// ruleText returns the rule for the changes, one for each year: the month, the
// week, the day of the week, and the time of the clock before the change.
// before is an instant with the offset that ends at the changes.
//
// The time can be negative or more than 24 hours. In Greenland, the clock
// changes one hour before the last Sunday of March starts, and that day is not
// always the last Saturday.
func ruleText(changes []time.Time, before time.Time) string {
	_, east := before.Zone()
	zone := time.FixedZone("", east)
	for _, days := range []int{0, 1, -1, 2} {
		first := changes[0].In(zone).AddDate(0, 0, -days)
		for _, week := range []int{5, (first.Day()-1)/7 + 1} {
			holds := true
			for _, t := range changes {
				t = t.In(zone).AddDate(0, 0, -days)
				holds = holds && t.Month() == first.Month() && t.Weekday() == first.Weekday() && inWeek(t, week) &&
					t.Hour() == first.Hour() && t.Minute() == first.Minute()
			}
			if holds {
				return monthText(first, week, days)
			}
		}
	}
	// The rule changes in a later year.
	first := changes[0].In(zone)
	if inWeek(first, 5) {
		return monthText(first, 5, 0)
	}
	return monthText(first, (first.Day()-1)/7+1, 0)
}

// inWeek reports whether t is in the week week of its month. Week 5 is the last
// one.
func inWeek(t time.Time, week int) bool {
	if week == 5 {
		return t.AddDate(0, 0, 7).Month() != t.Month()
	}
	return (t.Day()-1)/7+1 == week
}

// monthText returns the rule for the weekday of t in the week week of its
// month, with the clock of t, days later.
func monthText(t time.Time, week, days int) string {
	minutes := (days*24+t.Hour())*60 + t.Minute()
	sign := ""
	if minutes < 0 {
		sign, minutes = "-", -minutes
	}
	text := fmt.Sprintf("M%d.%d.%d/%s%d", t.Month(), week, t.Weekday(), sign, minutes/60)
	if minutes%60 != 0 {
		text += fmt.Sprintf(":%02d", minutes%60)
	}
	return text
}
