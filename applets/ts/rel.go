package ts

import (
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

// stampPattern finds the timestamps that ts -r turns into relative times.
// The forms are, in this order:
//
//	21 dec 17:05, 21-dec 17:05:33 +0100, 19/Dec/2026:10:00:00 +0000
//	Dec 19 10:00:00, as syslog writes it
//	2026-12-19T10:00:00.123Z, with a fraction of a second
//	Sat, 16 Jun 94 07:29:35 GMT, as RFC 822 writes it
//	Sat Jun 16 07:29, as lastlog writes it
//
// The groups name the parts that parseStamp reads. The patterns of this file
// compile at their first use, so that no other applet waits for them at the
// start of the process.
var stampPattern = pattern(`\b(?:` +
	`(?P<a>\d\d[-\s/]\w\w\w(?:/\d\d+)?[\s:]\d\d:\d\d(?::\d\d)?(?:\s+[+-]\d\d\d\d)?)` +
	`|(?P<b>\w{3}\s+\d{1,2}\s+\d\d:\d\d:\d\d)` +
	`|(?P<c>\d\d\d\d[-:]\d\d[-:]\d\dT\d\d:\d\d:\d\d.\d+Z?)` +
	`|(?P<d>(?:\w\w\w,?\s+)?\d+\s+\w\w\w\s+\d\d+\s+\d\d:\d\d:\d\d(?:\s+\w\w\w|\s[+-]\d\d\d\d)?)` +
	`|(?P<e>\w\w\w\s+\w\w\w\s+\d\d\s+\d\d:\d\d)` +
	`)\b`)

// The patterns that read each form of stampPattern.
var (
	formA = pattern(`^(\d\d)([-\s/])(\w\w\w)(?:/(\d\d+))?[\s:](\d\d):(\d\d)(?::(\d\d))?(?:\s+([+-]\d\d\d\d))?$`)
	formB = pattern(`^(\w{3})\s+(\d{1,2})\s+(\d\d):(\d\d):(\d\d)$`)
	formC = pattern(`^(\d\d\d\d)[-:](\d\d)[-:](\d\d)T(\d\d):(\d\d):(\d\d).(\d+)(Z?)$`)
	formD = pattern(`^(?:(\w\w\w),?\s+)?(\d+)\s+(\w\w\w)\s+(\d\d+)\s+(\d\d):(\d\d):(\d\d)(?:\s+(\w\w\w)|\s([+-]\d\d\d\d))?$`)
	formE = pattern(`^(\w\w\w)\s+(\w\w\w)\s+(\d\d)\s+(\d\d):(\d\d)$`)
)

// pattern returns a function that compiles expr at its first call, and
// returns the same regular expression at each call.
func pattern(expr string) func() *regexp.Regexp {
	return sync.OnceValue(func() *regexp.Regexp { return regexp.MustCompile(expr) })
}

// relative returns the line line with each timestamp in it turned into the
// time from it to now, such as "15m5s ago", or into the format of o when o
// has one. A timestamp that matches a form and is not a time, such as
// "31 Feb 17:05", is the start of 1970, as ts takes the undefined time
// of Date::Parse.
func relative(line string, o options, now time.Time, loc *time.Location) string {
	return stampPattern().ReplaceAllStringFunc(line, func(s string) string {
		t, ok := parseStamp(s, now, loc)
		if !ok {
			t = time.Unix(0, 0)
		}
		if o.hasFormat {
			return formatTime(time.Unix(t.Unix(), 0).In(loc), o.format)
		}
		return ago(now.Sub(t))
	})
}

// months holds the names of the months, in lower case.
var months = []string{"jan", "feb", "mar", "apr", "may", "jun", "jul", "aug", "sep", "oct", "nov", "dec"}

// days holds the names of the days of the week, in lower case.
var days = []string{"sun", "mon", "tue", "wed", "thu", "fri", "sat"}

// zones holds the offsets in minutes of the names of time zones that the
// RFC 822 form takes. The form takes names of three letters only.
var zones = map[string]int{
	"gmt": 0, "utc": 0, "wet": 0, "bst": 60, "cet": 60, "met": 60,
	"mez": 60, "eet": 120, "msk": 180, "ist": 330, "hkt": 480,
	"jst": 540, "kst": 540, "nzt": 720, "ast": -240, "adt": -180,
	"est": -300, "edt": -240, "cst": -360, "cdt": -300, "mst": -420,
	"mdt": -360, "pst": -480, "pdt": -420, "hst": -600, "nst": -210,
	"ndt": -150,
}

// month returns the number of the month name, from 1, or 0.
func month(name string) int {
	for i, m := range months {
		if strings.EqualFold(name, m) {
			return i + 1
		}
	}
	return 0
}

// isDay reports whether name is the name of a day of the week.
func isDay(name string) bool {
	for _, d := range days {
		if strings.EqualFold(name, d) {
			return true
		}
	}
	return false
}

// atoi returns the number in s, which holds only digits, or 0.
func atoi(s string) int {
	n, _ := strconv.Atoi(s)
	return n
}

// fullYear returns the year y of two digits as a year of four: 69 to 99
// are 1969 to 1999, and 0 to 68 are 2000 to 2068.
func fullYear(y string) int {
	n := atoi(y)
	switch {
	case len(y) > 2:
		if n < 1000 {
			n += 1900
		}
		return n
	case n >= 69:
		return 1900 + n
	}
	return 2000 + n
}

// offsetZone returns the zone of the offset s, such as "+0100".
func offsetZone(s string) *time.Location {
	mins := atoi(s[1:3])*60 + atoi(s[3:5])
	if s[0] == '-' {
		mins = -mins
	}
	return time.FixedZone("", mins*60)
}

// guessYear returns the year of a timestamp without one: this year, or
// the last year when the month and the day come after today.
func guessYear(mon, day int, now time.Time, loc *time.Location) int {
	today := now.In(loc)
	y := today.Year()
	if mon > int(today.Month()) || mon == int(today.Month()) && day > today.Day() {
		y--
	}
	return y
}

// makeTime returns the time of the fields, or false when a field is out
// of its range, such as the 31st of February.
func makeTime(year, mon, day, hour, min, sec, nsec int, loc *time.Location) (time.Time, bool) {
	if mon < 1 || mon > 12 || day < 1 || hour > 23 || min > 59 || sec > 59 {
		return time.Time{}, false
	}
	t := time.Date(year, time.Month(mon), day, hour, min, sec, nsec, loc)
	if t.Day() != day {
		return time.Time{}, false
	}
	return t, true
}

// parseStamp reads the timestamp s, which stampPattern matched. A time
// without a zone is in the zone loc. A time without a year is in the year
// that guessYear gives.
func parseStamp(s string, now time.Time, loc *time.Location) (time.Time, bool) {
	if m := formA().FindStringSubmatch(s); m != nil {
		mon := month(m[3])
		if mon == 0 {
			return time.Time{}, false
		}
		day := atoi(m[1])
		year := 0
		switch {
		case m[4] == "":
			year = guessYear(mon, day, now, loc)
		case m[2] != "/":
			// Date::Parse reads a year after the month only in the
			// form 21/dec/93.
			return time.Time{}, false
		default:
			year = fullYear(m[4])
		}
		zone := loc
		if m[8] != "" {
			zone = offsetZone(m[8])
		}
		return makeTime(year, mon, day, atoi(m[5]), atoi(m[6]), atoi(m[7]), 0, zone)
	}
	if m := formB().FindStringSubmatch(s); m != nil {
		mon, day := month(m[1]), atoi(m[2])
		if mon == 0 {
			return time.Time{}, false
		}
		return makeTime(guessYear(mon, day, now, loc), mon, day, atoi(m[3]), atoi(m[4]), atoi(m[5]), 0, loc)
	}
	if m := formC().FindStringSubmatch(s); m != nil {
		frac := m[7]
		if len(frac) > 9 {
			frac = frac[:9]
		}
		nsec := atoi(frac + strings.Repeat("0", 9-len(frac)))
		zone := loc
		if m[8] == "Z" {
			zone = time.UTC
		}
		return makeTime(atoi(m[1]), atoi(m[2]), atoi(m[3]), atoi(m[4]), atoi(m[5]), atoi(m[6]), nsec, zone)
	}
	if m := formD().FindStringSubmatch(s); m != nil {
		if m[1] != "" && !isDay(m[1]) {
			return time.Time{}, false
		}
		mon := month(m[3])
		if mon == 0 {
			return time.Time{}, false
		}
		zone := loc
		switch {
		case m[8] != "":
			off, ok := zones[strings.ToLower(m[8])]
			if !ok {
				return time.Time{}, false
			}
			zone = time.FixedZone("", off*60)
		case m[9] != "":
			zone = offsetZone(m[9])
		}
		return makeTime(fullYear(m[4]), mon, atoi(m[2]), atoi(m[5]), atoi(m[6]), atoi(m[7]), 0, zone)
	}
	if m := formE().FindStringSubmatch(s); m != nil {
		mon, day := month(m[2]), atoi(m[3])
		if !isDay(m[1]) || mon == 0 {
			return time.Time{}, false
		}
		return makeTime(guessYear(mon, day, now, loc), mon, day, atoi(m[4]), atoi(m[5]), 0, 0, loc)
	}
	return time.Time{}, false
}

// The units of ago, from the largest: a year of 365 days, a day, an hour,
// a minute and a second.
var (
	unitSize = [...]int64{365 * 86400, 86400, 3600, 60, 1}
	unitName = [...]string{"y", "d", "h", "m", "s"}
	// unitMax is how many of a unit make one of the unit above it.
	unitMax = [...]int64{0, 365, 24, 60, 60}
)

// ago returns the duration d as the module Time::Duration of Perl writes
// concise(ago(d, 2)): at most two units that are not zero, such as "1d3h
// ago" or "5m from now", or "right now". The units that it leaves out
// round the last unit that it keeps.
func ago(d time.Duration) string {
	secs := int64(d / time.Second)
	suffix := " ago"
	if secs < 0 {
		secs, suffix = -secs, " from now"
	}
	if secs == 0 {
		return "right now"
	}
	var v [5]int64
	for i, size := range unitSize {
		v[i] = secs / size
		secs %= size
	}
	for {
		var nonzero []int
		for i, n := range v {
			if n != 0 {
				nonzero = append(nonzero, i)
			}
		}
		if len(nonzero) <= 2 {
			break
		}
		last, prev := nonzero[len(nonzero)-1], nonzero[len(nonzero)-2]
		// a unit rounds up at half of the unit above it
		if 2*v[last] >= unitMax[last] {
			v[prev]++
			for k := prev; k > 0 && v[k] >= unitMax[k]; k-- {
				v[k] -= unitMax[k]
				v[k-1]++
			}
		}
		v[last] = 0
	}
	var b strings.Builder
	for i, n := range v {
		if n != 0 {
			b.WriteString(strconv.FormatInt(n, 10))
			b.WriteString(unitName[i])
		}
	}
	return b.String() + suffix
}
