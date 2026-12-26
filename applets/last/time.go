package last

import (
	"math"
	"strconv"
	"strings"
	"time"
)

// parseTime reads the time s of -s, -t and -p, as util-linux reads it: a
// date, a time of day or both, a word such as yesterday, a number of seconds
// since 1970 after "@", or a time from now such as "-2days" and "5 min ago".
// The result is in seconds since 1970. now gives the zone too.
func parseTime(s string, now time.Time) (sec int64, ok bool) {
	day := func(n int) int64 {
		return time.Date(now.Year(), now.Month(), now.Day()+n, 0, 0, 0, 0, now.Location()).Unix()
	}
	switch s {
	case "":
		return 0, false
	case "now":
		return now.Unix(), true
	case "today":
		return day(0), true
	case "yesterday":
		return day(-1), true
	case "tomorrow":
		return day(1), true
	}
	at := now.UnixMicro()
	switch before, ago := strings.CutSuffix(s, " ago"); {
	case s[0] == '@':
		return parseSeconds(s[1:])
	case s[0] == '+':
		us, ok := parseSpan(s[1:])
		return floorSec(at + us), ok
	case s[0] == '-':
		us, ok := parseSpan(s[1:])
		return floorSec(at - us), ok
	case ago:
		us, ok := parseSpan(before)
		return floorSec(at - us), ok
	}
	want := -1
	if name, rest, ok := strings.Cut(s, " "); ok {
		for d := time.Sunday; d <= time.Saturday; d++ {
			if strings.EqualFold(name, d.String()) || strings.EqualFold(name, d.String()[:3]) {
				want, s = int(d), rest
			}
		}
	}
	t, ok := parseDate(s, now)
	if !ok || want >= 0 && int(t.Weekday()) != want {
		return 0, false
	}
	return t.Unix(), true
}

// parseSeconds reads a number of seconds since 1970. The part after a point
// does not count, and a negative number has none.
func parseSeconds(s string) (int64, bool) {
	s = strings.TrimLeft(s, blanks)
	whole, frac, point := cutPoint(s)
	if point && strings.Trim(frac, digits) == "" {
		s = whole
	}
	n, err := strconv.ParseInt(s, 10, 64)
	return n, err == nil && (n >= 0 || !point)
}

const (
	digits = "0123456789"
	blanks = " \t\n\v\f\r"
)

// cutPoint cuts s at the point or the comma of a fraction.
func cutPoint(s string) (whole, frac string, ok bool) {
	if i := strings.IndexAny(s, ".,"); i >= 0 {
		return s[:i], s[i+1:], true
	}
	return s, "", false
}

// floorSec returns the whole seconds of us microseconds.
func floorSec(us int64) int64 {
	return int64(math.Floor(float64(us) / 1e6))
}

// units holds the units of a span of time, in microseconds. A month and a
// year are those of systemd: 30.44 and 365.25 days.
var units = map[string]float64{
	"us": 1, "usec": 1,
	"ms": 1e3, "msec": 1e3,
	"s": 1e6, "sec": 1e6, "second": 1e6, "seconds": 1e6,
	"m": 60e6, "min": 60e6, "minute": 60e6, "minutes": 60e6,
	"h": 3600e6, "hr": 3600e6, "hour": 3600e6, "hours": 3600e6,
	"d": 86400e6, "day": 86400e6, "days": 86400e6,
	"w": 7 * 86400e6, "week": 7 * 86400e6, "weeks": 7 * 86400e6,
	"month": 2629800e6, "months": 2629800e6,
	"y": 31557600e6, "year": 31557600e6, "years": 31557600e6,
}

// parseSpan reads a span of time, such as "1h 30m" or "1.5 days", in
// microseconds. Each number has a unit.
func parseSpan(s string) (us int64, ok bool) {
	total := 0.0
	for s = strings.TrimLeft(s, blanks); s != ""; s = strings.TrimLeft(s, blanks) {
		rest := strings.TrimLeft(s, digits)
		number := s[:len(s)-len(rest)]
		if after, dot := strings.CutPrefix(rest, "."); dot {
			rest = strings.TrimLeft(after, digits)
			if len(rest) == len(after) {
				return 0, false
			}
			number = s[:len(s)-len(rest)]
		}
		v, err := strconv.ParseFloat(number, 64)
		if err != nil {
			return 0, false
		}
		rest = strings.TrimLeft(rest, blanks)
		after := strings.TrimLeft(rest, "abcdefghijklmnopqrstuvwxyz")
		unit, known := units[rest[:len(rest)-len(after)]]
		if total += v * unit; !known || total > 1e18 {
			return 0, false
		}
		s, ok = after, true
	}
	return int64(total), ok
}

// scanner reads a date from the front of a string.
type scanner struct {
	s  string
	ok bool
}

// number reads a number of at most width digits from low to high.
func (p *scanner) number(width, low, high int) int {
	p.s = strings.TrimLeft(p.s, blanks)
	n, i := 0, 0
	for i < width && i < len(p.s) && p.s[i] >= '0' && p.s[i] <= '9' {
		n = n*10 + int(p.s[i]-'0')
		i++
	}
	p.s = p.s[i:]
	p.ok = p.ok && i > 0 && n >= low && n <= high
	return n
}

// skip reads the text t.
func (p *scanner) skip(t string) {
	rest, ok := strings.CutPrefix(p.s, t)
	p.s, p.ok = rest, p.ok && ok
}

// clock reads a time of day, with the seconds when they are there. A
// fraction of a second can follow them.
func (p *scanner) clock() (h, m, s int) {
	h = p.number(2, 0, 23)
	p.skip(":")
	m = p.number(2, 0, 59)
	if !strings.HasPrefix(p.s, ":") {
		return h, m, 0
	}
	p.skip(":")
	s = p.number(2, 0, 61)
	if p.s != "" && (p.s[0] == '.' || p.s[0] == ',') {
		p.s = strings.TrimLeft(p.s[1:], digits)
	}
	return h, m, s
}

// parseDate reads a date, a time of day, or a date and a time of day. A date
// without a time is at midnight, and a time without a date is today. The day
// 30 of February is the first or the second of March, as mktime(3) takes it.
func parseDate(s string, now time.Time) (time.Time, bool) {
	p := &scanner{s: s, ok: true}
	year, month, day := now.Date()
	var h, m, sec int
	trimmed := strings.TrimLeft(s, blanks)
	n := len(trimmed) - len(strings.TrimLeft(trimmed, digits))
	switch count := len(strings.Join(strings.Fields(s), "")); {
	case strings.Trim(s, digits+blanks) == "" && (count == 13 || count == 14):
		year = p.number(4, 0, 9999)
		month = time.Month(p.number(2, 1, 12))
		day = p.number(2, 1, 31)
		h, m, sec = p.number(2, 0, 23), p.number(2, 0, 59), p.number(2, 0, 61)
	case strings.HasPrefix(trimmed[n:], "-"):
		year = p.number(4, 0, 9999)
		if n <= 2 {
			// A year of two digits is from 1969 to 2068.
			if year += 1900; year < 1969 {
				year += 100
			}
		}
		p.skip("-")
		month = time.Month(p.number(2, 1, 12))
		p.skip("-")
		day = p.number(2, 1, 31)
		if p.s != "" {
			withT := strings.HasPrefix(p.s, "T")
			p.s = strings.TrimPrefix(p.s, "T")
			colons := strings.Count(p.s, ":")
			h, m, sec = p.clock()
			// A T needs the seconds after it.
			p.ok = p.ok && (!withT || colons == 2)
		}
	default:
		h, m, sec = p.clock()
	}
	return time.Date(year, month, day, h, m, sec, 0, now.Location()), p.ok && p.s == ""
}
