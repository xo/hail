package interp

// This file reads a time zone that $TZ gives in the form of POSIX, such as
// "EST5EDT" or "<+0545>-5:45", which the C library reads and the time
// package of Go does not. brush-core has no such file. It uses the time
// zone that it started with, which the YAML cases mark as a known failure.

import (
	"strconv"
	"strings"
	"time"
)

// posixZone returns the time zone that tz describes in the form of POSIX,
// as it stands at the time t. A zone with a time of summer and no rules
// for it takes the rules of the C library: from the second Sunday of March
// to the first Sunday of November, at 2:00.
func posixZone(tz string, t time.Time) (*time.Location, bool) {
	p := &tzParser{s: tz}
	std, ok := p.name()
	if !ok {
		return nil, false
	}
	stdOff, ok := p.offset()
	if !ok {
		return nil, false
	}
	if p.done() {
		return time.FixedZone(std, -stdOff), true
	}
	dst, ok := p.name()
	if !ok {
		return nil, false
	}
	dstOff := stdOff - 3600
	if !p.done() && p.s[p.i] != ',' {
		if dstOff, ok = p.offset(); !ok {
			return nil, false
		}
	}
	start, end := "M3.2.0", "M11.1.0"
	if !p.done() {
		rules := strings.Split(p.s[p.i+1:], ",")
		if p.s[p.i] != ',' || len(rules) != 2 {
			return nil, false
		}
		start, end = rules[0], rules[1]
	}
	year := t.UTC().Year()
	// The rule of the start is in the time of the standard zone, and the
	// rule of the end in the time of summer.
	on, ok1 := tzRule(start, year, stdOff)
	off, ok2 := tzRule(end, year, dstOff)
	if !ok1 || !ok2 {
		return nil, false
	}
	u := t.Unix()
	summer := u >= on && u < off
	if on > off {
		// The southern half of the world has its summer across the new
		// year.
		summer = u >= on || u < off
	}
	if summer {
		return time.FixedZone(dst, -dstOff), true
	}
	return time.FixedZone(std, -stdOff), true
}

// tzParser reads a string of TZ in the form of POSIX.
type tzParser struct {
	s string
	i int
}

// done reports whether the parser read all of the string.
func (p *tzParser) done() bool {
	return p.i >= len(p.s)
}

// name reads the name of a zone: three letters or more, or any text in
// angle brackets.
func (p *tzParser) name() (string, bool) {
	if !p.done() && p.s[p.i] == '<' {
		end := strings.IndexByte(p.s[p.i:], '>')
		if end < 0 {
			return "", false
		}
		name := p.s[p.i+1 : p.i+end]
		p.i += end + 1
		return name, len(name) >= 3
	}
	start := p.i
	for !p.done() && (p.s[p.i] >= 'a' && p.s[p.i] <= 'z' || p.s[p.i] >= 'A' && p.s[p.i] <= 'Z') {
		p.i++
	}
	return p.s[start:p.i], p.i-start >= 3
}

// offset reads an offset such as "-5:45", the time to add to the local
// time to get the time of Greenwich, in seconds.
func (p *tzParser) offset() (int, bool) {
	sign := 1
	if !p.done() && (p.s[p.i] == '+' || p.s[p.i] == '-') {
		if p.s[p.i] == '-' {
			sign = -1
		}
		p.i++
	}
	secs, ok := p.clock()
	return sign * secs, ok
}

// clock reads a time of day such as "2", "2:30" or "2:30:15", in seconds.
func (p *tzParser) clock() (int, bool) {
	total := 0
	for part := 0; part < 3; part++ {
		start := p.i
		for !p.done() && p.s[p.i] >= '0' && p.s[p.i] <= '9' {
			p.i++
		}
		if p.i == start {
			return 0, false
		}
		n, _ := strconv.Atoi(p.s[start:p.i])
		total += n * []int{3600, 60, 1}[part]
		if p.done() || p.s[p.i] != ':' {
			break
		}
		p.i++
	}
	return total, true
}

// tzRule returns the time, in seconds of Unix, at which the rule of POSIX
// rule falls in year, for a zone at the offset off. A rule is "Mm.w.d",
// "Jn" or "n", with "/time" after it, 2:00 by default.
func tzRule(rule string, year, off int) (int64, bool) {
	at := 7200
	if day, clock, ok := strings.Cut(rule, "/"); ok {
		p := &tzParser{s: clock}
		var good bool
		if at, good = p.offset(); !good || !p.done() {
			return 0, false
		}
		rule = day
	}
	var date time.Time
	switch {
	case strings.HasPrefix(rule, "M"):
		f := strings.Split(rule[1:], ".")
		if len(f) != 3 {
			return 0, false
		}
		m, err1 := strconv.Atoi(f[0])
		w, err2 := strconv.Atoi(f[1])
		d, err3 := strconv.Atoi(f[2])
		if err1 != nil || err2 != nil || err3 != nil || m < 1 || m > 12 || w < 1 || w > 5 || d < 0 || d > 6 {
			return 0, false
		}
		first := time.Date(year, time.Month(m), 1, 0, 0, 0, 0, time.UTC)
		day := 1 + (d-int(first.Weekday())+7)%7 + (w-1)*7
		for day > time.Date(year, time.Month(m)+1, 0, 0, 0, 0, 0, time.UTC).Day() {
			day -= 7
		}
		date = time.Date(year, time.Month(m), day, 0, 0, 0, 0, time.UTC)
	case strings.HasPrefix(rule, "J"):
		n, err := strconv.Atoi(rule[1:])
		if err != nil || n < 1 || n > 365 {
			return 0, false
		}
		// Day n counts from 1 and never counts February 29.
		date = time.Date(year, time.January, 1, 0, 0, 0, 0, time.UTC).AddDate(0, 0, n-1)
		if n >= 60 && time.Date(year, time.February, 29, 0, 0, 0, 0, time.UTC).Month() == time.February {
			date = date.AddDate(0, 0, 1)
		}
	default:
		n, err := strconv.Atoi(rule)
		if err != nil || n < 0 || n > 365 {
			return 0, false
		}
		date = time.Date(year, time.January, 1, 0, 0, 0, 0, time.UTC).AddDate(0, 0, n)
	}
	return date.Unix() + int64(at) + int64(off), true
}
