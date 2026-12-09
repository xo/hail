// Package date holds what the applets share about dates: the reader of a
// date in words, such as date -d and touch -d take it, the writer of a
// format of strftime with the extensions of GNU date, and the reader of TZ.
//
// The rules come from what date of GNU coreutils 9.12 does on Linux in the
// C locale. No code of GNU is in this package.
package date

import (
	"errors"
	"math"
	"strings"
	"time"
)

// ErrInvalid is the error of a text that is not a date.
var ErrInvalid = errors.New("invalid date")

// The range of years that GNU date takes: the years whose number less 1900
// fits in 32 bits, as the field tm_year of C holds it.
const (
	MinYear = math.MinInt32 + 1900
	MaxYear = math.MaxInt32 + 1900
)

// Parse returns the time that the text s describes, as date -d of GNU
// reads it. now is the current time, and loc the time zone of TZ. zone
// returns the time zone of the value of a leading TZ="...", as LoadZone
// does.
//
// The text holds items in any order, separated by spaces: a date of the
// calendar ("2020-01-31", "1/31/2020", "31 Jan 2020", "Jan 31"), a time
// of day ("13:04:05.5", "1pm", "13:04 +0130"), a time zone ("UTC", "EST",
// "UTC+3"), a day of the week ("Friday", "next fri"), relative items ("1
// day ago", "+2 weeks", "tomorrow"), and plain numbers, which are a time or
// a date by their digits. "@N" is N seconds after the Epoch. A text in
// parentheses is a comment. The empty text is the start of the current day.
func Parse(s string, now time.Time, loc *time.Location, zone func(string) *time.Location) (time.Time, error) {
	rest, tz, hasTZ, ok := tzPrefix(s)
	if !ok {
		return time.Time{}, ErrInvalid
	}
	if hasTZ {
		loc = zone(tz)
	}
	toks, err := lex(rest, localZones(now, loc))
	if err != nil {
		return time.Time{}, err
	}
	p := &parser{toks: toks, meridian: mer24}
	if len(toks) > 0 && toks[0].kind == tChar && toks[0].c == '@' {
		return p.timestamp()
	}
	for p.peek(0).kind != tEOF {
		if err := p.item(); err != nil {
			return time.Time{}, err
		}
	}
	return p.compute(now, loc)
}

// tzPrefix splits a leading TZ="..." from the text s. hasTZ is true when
// there is one, and ok is false when its quote does not end.
func tzPrefix(s string) (rest, tz string, hasTZ, ok bool) {
	t := strings.TrimLeft(s, " \t\n\v\f\r")
	if !strings.HasPrefix(t, `TZ="`) {
		return s, "", false, true
	}
	var b strings.Builder
	for i := 4; i < len(t); i++ {
		c := t[i]
		switch {
		case c == '\\' && i+1 < len(t) && (t[i+1] == '\\' || t[i+1] == '"'):
			i++
			b.WriteByte(t[i])
		case c == '"':
			return t[i+1:], b.String(), true, true
		default:
			b.WriteByte(c)
		}
	}
	return "", "", true, false
}

// The kinds of tokens.
type kind int

const (
	tEOF      kind = iota
	tChar          // a byte of punctuation, in c
	tNum           // a number without a sign
	tSNum          // a number with a sign
	tUDec          // a number without a sign, with a fraction in ns
	tSDec          // a number with a sign, with a fraction in ns
	tMeridian      // am (0) or pm (1)
	tMonth         // a month, 1 to 12
	tDay           // a day of the week, 0 for Sunday
	tOrdinal       // last, this, next, first, third...
	tUnit          // a unit of a relative item, with its multiple
	tAgo           // ago (-1) or hence (1)
	tShift         // tomorrow, yesterday, today, now: a count of days
	tZone          // a time zone, in minutes east of UTC
	tDayZone       // a time zone of summer time
	tLocal         // a name of the local time zone: 1 for summer time
	tDST           // the word DST
	tT             // the letter T: the zone of -7 hours, or the T of ISO 8601
	tNoop          // the letter J, which GNU takes and ignores
)

// The units of relative items.
type unit int

const (
	uYear unit = iota
	uMonth
	uDay
	uHour
	uMinute
	uSecond
)

// token is one token of a date.
type token struct {
	kind kind
	// val is the value. For a number with a fraction it is the floor of
	// the number, and ns holds the fraction.
	val int64
	ns  int64
	// neg is true for a number after '-', even "-0".
	neg bool
	// digits counts the digits of a number.
	digits int
	unit   unit
	c      byte
}

// The words of months and days. A word of three letters, or of three and a
// dot, matches the first three letters of a name.
var monthDays = []struct {
	name string
	kind kind
	val  int64
}{
	{"JANUARY", tMonth, 1}, {"FEBRUARY", tMonth, 2}, {"MARCH", tMonth, 3},
	{"APRIL", tMonth, 4}, {"MAY", tMonth, 5}, {"JUNE", tMonth, 6},
	{"JULY", tMonth, 7}, {"AUGUST", tMonth, 8}, {"SEPTEMBER", tMonth, 9},
	{"SEPT", tMonth, 9}, {"OCTOBER", tMonth, 10}, {"NOVEMBER", tMonth, 11},
	{"DECEMBER", tMonth, 12},
	{"SUNDAY", tDay, 0}, {"MONDAY", tDay, 1}, {"TUESDAY", tDay, 2},
	{"TUES", tDay, 2}, {"WEDNESDAY", tDay, 3}, {"WEDNES", tDay, 3},
	{"THURSDAY", tDay, 4}, {"THUR", tDay, 4}, {"THURS", tDay, 4},
	{"FRIDAY", tDay, 5}, {"SATURDAY", tDay, 6},
}

// zoneWord is a named time zone: its offset in minutes east of UTC, and
// whether it is a zone of summer time.
type zoneWord struct {
	off    int64
	summer bool
}

// zones holds the names of time zones that GNU date knows in every
// locale.
var zones = map[string]zoneWord{
	"GMT": {0, false}, "UT": {0, false}, "UTC": {0, false},
	"WET": {0, false}, "WEST": {60, true}, "BST": {60, true},
	"ART": {-180, false}, "BRT": {-180, false}, "BRST": {-120, true},
	"NST": {-210, false}, "NDT": {-150, true},
	"AST": {-240, false}, "ADT": {-180, true},
	"CLT": {-240, false}, "CLST": {-180, true},
	"EST": {-300, false}, "EDT": {-240, true},
	"CST": {-360, false}, "CDT": {-300, true},
	"MST": {-420, false}, "MDT": {-360, true},
	"PST": {-480, false}, "PDT": {-420, true},
	"AKST": {-540, false}, "AKDT": {-480, true},
	"HST": {-600, false}, "HAST": {-600, false}, "HADT": {-540, true},
	"SST": {-720, false},
	"WAT": {60, false}, "CET": {60, false}, "CEST": {120, true},
	"MET": {60, false}, "MEZ": {60, false}, "MEST": {120, true}, "MESZ": {120, true},
	"EET": {120, false}, "EEST": {180, true},
	"CAT": {120, false}, "SAST": {120, false}, "EAT": {180, false},
	"MSK": {180, false}, "MSD": {240, true},
	"IST": {330, false}, "SGT": {480, false},
	"KST": {540, false}, "JST": {540, false},
	"GST": {600, false}, "NZST": {720, false}, "NZDT": {780, true},
}

// units holds the units of relative items and their multiples.
var units = map[string]struct {
	unit unit
	mult int64
}{
	"YEAR": {uYear, 1}, "MONTH": {uMonth, 1}, "FORTNIGHT": {uDay, 14},
	"WEEK": {uDay, 7}, "DAY": {uDay, 1}, "HOUR": {uHour, 1},
	"MINUTE": {uMinute, 1}, "MIN": {uMinute, 1},
	"SECOND": {uSecond, 1}, "SEC": {uSecond, 1},
}

// relatives holds the other words of relative items.
var relatives = map[string]token{
	"TOMORROW": {kind: tShift, val: 1}, "YESTERDAY": {kind: tShift, val: -1},
	"TODAY": {kind: tShift}, "NOW": {kind: tShift},
	"LAST": {kind: tOrdinal, val: -1}, "THIS": {kind: tOrdinal},
	"NEXT": {kind: tOrdinal, val: 1}, "FIRST": {kind: tOrdinal, val: 1},
	"THIRD": {kind: tOrdinal, val: 3}, "FOURTH": {kind: tOrdinal, val: 4},
	"FIFTH": {kind: tOrdinal, val: 5}, "SIXTH": {kind: tOrdinal, val: 6},
	"SEVENTH": {kind: tOrdinal, val: 7}, "EIGHTH": {kind: tOrdinal, val: 8},
	"NINTH": {kind: tOrdinal, val: 9}, "TENTH": {kind: tOrdinal, val: 10},
	"ELEVENTH": {kind: tOrdinal, val: 11}, "TWELFTH": {kind: tOrdinal, val: 12},
	"AGO": {kind: tAgo, val: -1}, "HENCE": {kind: tAgo, val: 1},
}

// localZones returns the names of the zone loc in the year of now. The
// value is 1 for a name of summer time and 0 for the other.
func localZones(now time.Time, loc *time.Location) map[string]int64 {
	m := make(map[string]int64)
	y := now.In(loc).Year()
	for _, mon := range []time.Month{time.January, time.July} {
		t := time.Date(y, mon, 1, 12, 0, 0, 0, loc)
		if name, _ := t.Zone(); name != "" {
			if _, ok := m[name]; !ok {
				m[name] = 0
				if t.IsDST() {
					m[name] = 1
				}
			}
		}
	}
	return m
}

// universal holds the names of UTC, which come before the names of the
// local zone.
var universal = map[string]bool{"GMT": true, "UT": true, "UTC": true}

// lookup returns the token of the word w, or false for a word that GNU
// does not know.
func lookup(w string, local map[string]int64) (token, bool) {
	w = strings.ToUpper(w)
	switch w {
	case "AM", "A.M.":
		return token{kind: tMeridian, val: 0}, true
	case "PM", "P.M.":
		return token{kind: tMeridian, val: 1}, true
	}
	abbrev := len(w) == 3 || len(w) == 4 && w[3] == '.'
	for _, e := range monthDays {
		if abbrev && strings.HasPrefix(e.name, w[:3]) || !abbrev && w == e.name {
			return token{kind: e.kind, val: e.val}, true
		}
	}
	if dst, ok := local[w]; ok && !universal[w] {
		return token{kind: tLocal, val: dst}, true
	}
	if w == "DST" {
		return token{kind: tDST}, true
	}
	if z, ok := zones[w]; ok {
		return zoneToken(z), true
	}
	if u, ok := units[w]; ok {
		return token{kind: tUnit, unit: u.unit, val: u.mult}, true
	}
	if s, ok := strings.CutSuffix(w, "S"); ok {
		if u, ok := units[s]; ok {
			return token{kind: tUnit, unit: u.unit, val: u.mult}, true
		}
	}
	if t, ok := relatives[w]; ok {
		return t, true
	}
	if len(w) == 1 {
		switch c := w[0]; {
		case c == 'T':
			return token{kind: tT, val: -7 * 60}, true
		case c == 'J':
			return token{kind: tNoop}, true
		case c >= 'A' && c <= 'I':
			return token{kind: tZone, val: int64(c-'A'+1) * 60}, true
		case c >= 'K' && c <= 'M':
			return token{kind: tZone, val: int64(c-'K'+10) * 60}, true
		case c >= 'N' && c <= 'Y':
			return token{kind: tZone, val: -int64(c-'N'+1) * 60}, true
		case c == 'Z':
			return token{kind: tZone}, true
		}
	}
	if strings.Contains(w, ".") {
		if z, ok := zones[strings.ReplaceAll(w, ".", "")]; ok {
			return zoneToken(z), true
		}
	}
	return token{}, false
}

// zoneToken returns the token of the named zone z.
func zoneToken(z zoneWord) token {
	if z.summer {
		return token{kind: tDayZone, val: z.off}
	}
	return token{kind: tZone, val: z.off}
}

// isSpace reports whether c is a space for the C locale.
func isSpace(c byte) bool {
	return c == ' ' || c >= '\t' && c <= '\r'
}

// isDigit reports whether c is a decimal digit.
func isDigit(c byte) bool {
	return '0' <= c && c <= '9'
}

// isAlpha reports whether c is a letter of ASCII.
func isAlpha(c byte) bool {
	return 'a' <= c && c <= 'z' || 'A' <= c && c <= 'Z'
}

// lex splits the text s into tokens.
func lex(s string, local map[string]int64) ([]token, error) {
	var toks []token
	for i := 0; ; {
		for i < len(s) && isSpace(s[i]) {
			i++
		}
		if i >= len(s) {
			return toks, nil
		}
		c := s[i]
		switch {
		case isDigit(c) || c == '-' || c == '+':
			neg, signed := false, false
			if c == '-' || c == '+' {
				neg, signed = c == '-', true
				i++
				for i < len(s) && isSpace(s[i]) {
					i++
				}
				if i >= len(s) || !isDigit(s[i]) {
					// GNU skips a sign that no digit follows.
					continue
				}
			}
			t, n, err := number(s[i:], neg, signed)
			if err != nil {
				return nil, err
			}
			toks = append(toks, t)
			i += n
		case isAlpha(c):
			j := i
			for j < len(s) && (isAlpha(s[j]) || s[j] == '.') {
				j++
			}
			w := s[i:j]
			if len(w) > 20 {
				w = w[:20]
			}
			t, ok := lookup(w, local)
			if !ok {
				return nil, ErrInvalid
			}
			toks = append(toks, t)
			i = j
		case c == '(':
			depth := 0
			for ; i < len(s); i++ {
				if s[i] == '(' {
					depth++
				} else if s[i] == ')' {
					depth--
				}
				if depth == 0 {
					break
				}
			}
			if i >= len(s) {
				// A comment that does not end ends the text.
				return toks, nil
			}
			i++
		default:
			toks = append(toks, token{kind: tChar, c: c})
			i++
		}
	}
}

// number reads the number at the start of s, after a sign when signed is
// true. It returns the token and the count of bytes that it read.
func number(s string, neg, signed bool) (token, int, error) {
	t := token{kind: tNum, neg: neg}
	if signed {
		t.kind = tSNum
	}
	i := 0
	var v uint64
	for i < len(s) && isDigit(s[i]) {
		d := uint64(s[i] - '0')
		if v > (math.MaxInt64-d)/10 {
			return token{}, 0, ErrInvalid
		}
		v = v*10 + d
		i++
	}
	t.digits = i
	t.val = int64(v)
	if neg {
		t.val = -t.val
	}
	if i+1 < len(s) && (s[i] == '.' || s[i] == ',') && isDigit(s[i+1]) {
		i++
		var ns int64
		n := 0
		for ; i < len(s) && isDigit(s[i]); i++ {
			if n < 9 {
				ns = ns*10 + int64(s[i]-'0')
				n++
			}
		}
		for ; n < 9; n++ {
			ns *= 10
		}
		if neg && ns != 0 {
			t.val--
			ns = 1e9 - ns
		}
		t.ns = ns
		t.kind = tUDec
		if signed {
			t.kind = tSDec
		}
	}
	return t, i, nil
}

// The meridians of a time.
const (
	merAM = iota
	merPM
	mer24
)

// relative holds the sum of the relative items.
type relative struct {
	year, month, day, hour, minute, second, ns int64
}

// parser reads the items of a date.
type parser struct {
	toks []token
	i    int

	dates, times, days, zones int
	rels                      bool
	// locals counts the names of the local zone, and isDST is true
	// when the name is one of summer time.
	locals int
	isDST  bool

	year, month, day   int64
	yearDigits         int
	hour, minute, sec  int64
	ns                 int64
	meridian           int
	dayOrdinal, dayNum int64
	zone               int64
	rel                relative
}

// peek returns the token n places ahead.
func (p *parser) peek(n int) token {
	if p.i+n < len(p.toks) {
		return p.toks[p.i+n]
	}
	return token{kind: tEOF}
}

// next returns the next token and moves past it.
func (p *parser) next() token {
	t := p.peek(0)
	if p.i < len(p.toks) {
		p.i++
	}
	return t
}

// isChar reports whether the token n places ahead is the byte c.
func (p *parser) isChar(n int, c byte) bool {
	t := p.peek(n)
	return t.kind == tChar && t.c == c
}

// timestamp reads @N, a count of seconds since the Epoch.
func (p *parser) timestamp() (time.Time, error) {
	p.next()
	t := p.next()
	if p.peek(0).kind != tEOF {
		return time.Time{}, ErrInvalid
	}
	switch t.kind {
	case tNum, tSNum, tUDec, tSDec:
		return time.Unix(t.val, t.ns), nil
	}
	return time.Time{}, ErrInvalid
}

// item reads one item.
func (p *parser) item() error {
	t := p.peek(0)
	switch t.kind {
	case tNum:
		return p.numberItem()
	case tSNum:
		if p.peek(1).kind != tUnit {
			return ErrInvalid
		}
		p.next()
		return p.relUnit(t.val, 0)
	case tUDec, tSDec:
		if u := p.peek(1); u.kind != tUnit || u.unit != uSecond {
			return ErrInvalid
		}
		p.next()
		return p.relUnit(t.val, t.ns)
	case tMonth:
		p.next()
		n1, n2 := p.peek(0), p.peek(1)
		switch {
		case n1.kind == tSNum && n2.kind == tSNum:
			p.i += 2
			p.setDate(-n2.val, n2.digits, t.val, -n1.val)
		case n1.kind == tNum:
			p.next()
			if p.isChar(0, ',') && p.peek(1).kind == tNum {
				y := p.peek(1)
				p.i += 2
				p.setDate(y.val, y.digits, t.val, n1.val)
			} else {
				p.setDate(0, 0, t.val, n1.val)
			}
		default:
			return ErrInvalid
		}
	case tDay:
		p.next()
		if p.isChar(0, ',') {
			p.next()
		}
		p.days++
		p.dayOrdinal, p.dayNum = 0, t.val
	case tOrdinal:
		p.next()
		switch p.peek(0).kind {
		case tDay:
			p.days++
			p.dayOrdinal, p.dayNum = t.val, p.next().val
		case tUnit:
			return p.relUnit(t.val, 0)
		default:
			return ErrInvalid
		}
	case tUnit:
		return p.relUnit(1, 0)
	case tShift:
		p.next()
		p.rels = true
		p.rel.day += t.val
	case tZone, tT:
		p.next()
		p.zones++
		p.zone = t.val
		switch n := p.peek(0); {
		case n.kind == tSNum && p.peek(1).kind != tUnit:
			p.next()
			off, err := p.zoneOffset(n)
			if err != nil {
				return err
			}
			p.zone += off
		case n.kind == tDST:
			p.next()
			p.zone += 60
		}
	case tDayZone:
		p.next()
		p.zones++
		p.zone = t.val
	case tLocal:
		p.next()
		p.locals++
		p.isDST = t.val == 1
		if p.peek(0).kind == tDST {
			p.next()
			p.isDST = true
		}
	case tNoop:
		p.next()
	default:
		return ErrInvalid
	}
	return nil
}

// numberItem reads an item that starts with a number without a sign.
func (p *parser) numberItem() error {
	t := p.next()
	n1 := p.peek(0)
	switch {
	case n1.kind == tChar && n1.c == ':':
		return p.clock(t)
	case n1.kind == tMeridian:
		p.next()
		p.setTime(t.val, 0, 0, 0, int(n1.val))
	case n1.kind == tChar && n1.c == '/':
		p.next()
		b := p.next()
		if b.kind != tNum {
			return ErrInvalid
		}
		if !p.isChar(0, '/') {
			p.setDate(0, 0, t.val, b.val)
			return nil
		}
		p.next()
		c := p.next()
		if c.kind != tNum {
			return ErrInvalid
		}
		if t.digits >= 4 {
			p.setDate(t.val, t.digits, b.val, c.val)
		} else {
			p.setDate(c.val, c.digits, t.val, b.val)
		}
	case n1.kind == tSNum:
		n2 := p.peek(1)
		switch n2.kind {
		case tSNum:
			p.i += 2
			p.setDate(t.val, t.digits, -n1.val, -n2.val)
			if p.peek(0).kind == tT && p.peek(1).kind == tNum {
				p.next()
				return p.isoTime(p.next())
			}
		case tUnit:
			p.digits(t)
			p.next()
			return p.relUnit(n1.val, 0)
		default:
			p.next()
			off, err := p.zoneOffset(n1)
			if err != nil {
				return err
			}
			p.setTime(t.val, 0, 0, 0, mer24)
			p.setZone(off)
		}
	case n1.kind == tMonth:
		p.next()
		switch y := p.peek(0); y.kind {
		case tSNum:
			p.next()
			p.setDate(-y.val, y.digits, n1.val, t.val)
		case tNum:
			p.next()
			p.setDate(y.val, y.digits, n1.val, t.val)
		default:
			p.setDate(0, 0, n1.val, t.val)
		}
	case n1.kind == tDay:
		p.next()
		p.days++
		p.dayOrdinal, p.dayNum = t.val, n1.val
	case n1.kind == tUnit:
		return p.relUnit(t.val, 0)
	default:
		p.digits(t)
	}
	return nil
}

// clock reads a time of day, HH:MM[:SS[.frac]], after its hour h, with a
// meridian or a zone after it.
func (p *parser) clock(h token) error {
	p.next()
	m := p.next()
	if m.kind != tNum {
		return ErrInvalid
	}
	var sec, ns int64
	if p.isChar(0, ':') {
		p.next()
		s := p.next()
		if s.kind != tNum && s.kind != tUDec {
			return ErrInvalid
		}
		sec, ns = s.val, s.ns
	}
	switch n := p.peek(0); n.kind {
	case tMeridian:
		p.next()
		p.setTime(h.val, m.val, sec, ns, int(n.val))
	case tSNum:
		p.next()
		off, err := p.zoneOffset(n)
		if err != nil {
			return err
		}
		p.setTime(h.val, m.val, sec, ns, mer24)
		p.setZone(off)
	default:
		p.setTime(h.val, m.val, sec, ns, mer24)
	}
	return nil
}

// isoTime reads the time of a date and time of ISO 8601, after the T, from
// its hour h. An hour alone needs a zone after it.
func (p *parser) isoTime(h token) error {
	if p.isChar(0, ':') {
		if err := p.clock(h); err != nil {
			return err
		}
		if p.meridian != mer24 {
			return ErrInvalid
		}
		return nil
	}
	n := p.peek(0)
	if n.kind != tSNum {
		return ErrInvalid
	}
	p.next()
	off, err := p.zoneOffset(n)
	if err != nil {
		return err
	}
	p.setTime(h.val, 0, 0, 0, mer24)
	p.setZone(off)
	return nil
}

// zoneOffset reads the offset of a time zone after its number n with a
// sign: hours, hhmm, or hh:mm. It returns minutes east of UTC.
func (p *parser) zoneOffset(n token) (int64, error) {
	abs := n.val
	if abs < 0 {
		abs = -abs
	}
	var off int64
	switch {
	case p.isChar(0, ':') && p.peek(1).kind == tNum:
		m := p.peek(1)
		p.i += 2
		if abs > 24 || m.val > 24*60 {
			return 0, ErrInvalid
		}
		off = abs*60 + m.val
	case n.digits <= 2:
		off = abs * 60
	case n.digits <= 4:
		off = abs/100*60 + abs%100
	default:
		return 0, ErrInvalid
	}
	if off > 24*60 {
		return 0, ErrInvalid
	}
	if n.neg {
		off = -off
	}
	return off, nil
}

// relUnit reads a unit after its count n, and the fraction ns of a count
// of seconds, then "ago" or "hence".
func (p *parser) relUnit(n, ns int64) error {
	u := p.next()
	if u.kind != tUnit {
		return ErrInvalid
	}
	if ns != 0 && u.unit != uSecond {
		return ErrInvalid
	}
	v, ok := mul(n, u.val)
	if !ok {
		return ErrInvalid
	}
	if a := p.peek(0); a.kind == tAgo {
		p.next()
		if a.val < 0 {
			// -(v + ns) as a floor and a fraction.
			v = -v
			if ns != 0 {
				v--
				ns = 1e9 - ns
			}
		}
	}
	var dst *int64
	switch u.unit {
	case uYear:
		dst = &p.rel.year
	case uMonth:
		dst = &p.rel.month
	case uDay:
		dst = &p.rel.day
	case uHour:
		dst = &p.rel.hour
	case uMinute:
		dst = &p.rel.minute
	default:
		dst = &p.rel.second
		p.rel.ns += ns
	}
	sum, ok := add(*dst, v)
	if !ok {
		return ErrInvalid
	}
	*dst = sum
	p.rels = true
	return nil
}

// digits reads a number alone as GNU reads it: a year after a date, a date
// YYYYMMDD with more than four digits, or a time HHMM or HH.
func (p *parser) digits(t token) {
	switch {
	case p.dates > 0 && p.yearDigits == 0 && !p.rels && (p.times > 0 || t.digits > 2):
		p.year, p.yearDigits = t.val, t.digits
	case t.digits > 4:
		p.dates++
		p.day, p.month = t.val%100, t.val/100%100
		p.year, p.yearDigits = t.val/10000, t.digits-4
	case t.digits <= 2:
		p.setTime(t.val, 0, 0, 0, mer24)
	default:
		p.setTime(t.val/100, t.val%100, 0, 0, mer24)
	}
}

// setDate records a date. A year of 0 digits is the current year.
func (p *parser) setDate(year int64, digits int, month, day int64) {
	p.dates++
	p.year, p.yearDigits, p.month, p.day = year, digits, month, day
}

// setTime records a time of day.
func (p *parser) setTime(h, m, s, ns int64, mer int) {
	p.times++
	p.hour, p.minute, p.sec, p.ns, p.meridian = h, m, s, ns, mer
}

// setZone records a time zone from the offset of a time.
func (p *parser) setZone(off int64) {
	p.zones++
	p.zone = off
}

// compute returns the time of the items, from the time now in the zone
// loc.
func (p *parser) compute(now time.Time, loc *time.Location) (time.Time, error) {
	if p.dates > 1 || p.times > 1 || p.days > 1 || p.zones+p.locals > 1 {
		return time.Time{}, ErrInvalid
	}
	nowL := now.In(loc)
	zl := loc
	if p.zones > 0 {
		// The date and the clock of now are those of TZ, read in the
		// zone of the text, as GNU reads them.
		zl = time.FixedZone("", int(p.zone*60))
		nowL = time.Date(nowL.Year(), nowL.Month(), nowL.Day(),
			nowL.Hour(), nowL.Minute(), nowL.Second(), nowL.Nanosecond(), zl)
	}
	year, month, day := int64(nowL.Year()), int64(nowL.Month()), int64(nowL.Day())
	if p.dates > 0 {
		month, day = p.month, p.day
		if p.yearDigits > 0 {
			year = p.year
			if p.yearDigits == 2 {
				if year < 69 {
					year += 2000
				} else {
					year += 1900
				}
			}
		}
	}
	var hour, minute, sec, ns int64
	switch {
	case p.times > 0:
		h, ok := toHour(p.hour, p.meridian)
		if !ok || p.minute < 0 || p.minute > 59 || p.sec < 0 || p.sec > 59 {
			return time.Time{}, ErrInvalid
		}
		hour, minute, sec, ns = h, p.minute, p.sec, p.ns
	case p.rels && p.dates == 0 && p.days == 0:
		hour, minute, sec = int64(nowL.Hour()), int64(nowL.Minute()), int64(nowL.Second())
		ns = int64(now.Nanosecond())
	}
	// A year that does not fit in an int, as on a system of 32 bits, is
	// not valid either.
	if year < MinYear || year > MaxYear || int64(int(year)) != year || month < 1 || month > 12 || day < 1 || day > 31 {
		return time.Time{}, ErrInvalid
	}
	t := time.Date(int(year), time.Month(month), int(day), int(hour), int(minute), int(sec), 0, zl)
	// A day that the month lacks, a time in the gap of a change to
	// summer time, and a name of the local zone that does not hold at
	// that time are not valid, as mktime of C finds them.
	if int64(t.Day()) != day || int64(t.Hour()) != hour || int64(t.Minute()) != minute ||
		p.locals > 0 && t.IsDST() != p.isDST {
		return time.Time{}, ErrInvalid
	}
	if p.days > 0 && p.dates == 0 {
		wday := int64(t.Weekday())
		shift := int64(0)
		if p.dayOrdinal > 0 && wday != p.dayNum {
			shift = 1
		}
		delta := (p.dayNum-wday+7)%7 + 7*(p.dayOrdinal-shift)
		t = time.Date(t.Year(), t.Month(), t.Day()+int(delta), int(hour), int(minute), int(sec), 0, zl)
	}
	r := p.rel
	if r.year != 0 || r.month != 0 || r.day != 0 {
		const limit = 1 << 40
		if abs(r.year) > limit || abs(r.month) > limit || abs(r.day) > limit {
			return time.Time{}, ErrInvalid
		}
		months := int64(t.Year())*12 + int64(t.Month()) - 1 + r.year*12 + r.month
		if months/12 < MinYear-1 || months/12 > MaxYear+1 || int64(int(months/12)) != months/12 {
			return time.Time{}, ErrInvalid
		}
		t = time.Date(int(months/12), time.Month(months%12+1), t.Day()+int(r.day),
			int(hour), int(minute), int(sec), 0, zl)
	}
	secs, ok := mul(r.hour, 3600)
	if ok {
		var m int64
		m, ok = mul(r.minute, 60)
		if ok {
			secs, ok = add(secs, m)
		}
	}
	if ok {
		secs, ok = add(secs, r.second)
	}
	if ok {
		secs, ok = add(secs, t.Unix())
	}
	if !ok {
		return time.Time{}, ErrInvalid
	}
	t = time.Unix(secs, ns+r.ns)
	if !InRange(t.In(loc)) {
		return time.Time{}, ErrInvalid
	}
	return t, nil
}

// InRange reports whether the year of t is in the range of GNU date, from
// MinYear to MaxYear. On a system of 32 bits, the year must also fit in an
// int, or the time package gives a year that wrapped around.
func InRange(t time.Time) bool {
	y := int64(t.Year())
	if y < MinYear || y > MaxYear {
		return false
	}
	u := t.UTC()
	back := time.Date(u.Year(), u.Month(), u.Day(), u.Hour(), u.Minute(), u.Second(), u.Nanosecond(), time.UTC)
	return back.Unix() == t.Unix()
}

// toHour returns the hour of the day of the hour h with the meridian mer.
func toHour(h int64, mer int) (int64, bool) {
	switch mer {
	case mer24:
		return h, 0 <= h && h <= 23
	case merAM:
		return h % 12, 1 <= h && h <= 12
	}
	return h%12 + 12, 1 <= h && h <= 12
}

// abs returns the absolute value of v.
func abs(v int64) int64 {
	if v < 0 {
		return -v
	}
	return v
}

// add returns a+b, and false when the sum overflows.
func add(a, b int64) (int64, bool) {
	s := a + b
	if (s > a) != (b > 0) {
		return 0, false
	}
	return s, true
}

// mul returns a*b, and false when the product overflows.
func mul(a, b int64) (int64, bool) {
	if a == 0 || b == 0 {
		return 0, true
	}
	p := a * b
	if p/b != a || (a == -1 && b == math.MinInt64) || (b == -1 && a == math.MinInt64) {
		return 0, false
	}
	return p, true
}
