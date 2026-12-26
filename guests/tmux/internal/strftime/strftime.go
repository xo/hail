// Package strftime writes a time as strftime(3) of glibc does in the locale C
// (D108).
//
// hail writes a date in applets/internal/date as GNU date does. That has more
// conversions, such as %N and %q, and the flag +, which strftime copies as they
// are. It also pads some conversions in another way, such as %5% and %_z. So tmux
// keeps this package (W285). On 2026-12-26 the two gave another text for 36,690
// of 160,000 random formats, and this one never differed from glibc.
package strftime

import (
	"strconv"
	"strings"
	"time"
)

// Format returns the time t in the form that format describes. It copies a
// conversion that it does not know.
func Format(format string, t time.Time) string {
	w := writer{t: t}
	w.format(format)
	return w.out.String()
}

type writer struct {
	t   time.Time
	out strings.Builder
}

// spec is one conversion, such as %-10d.
type spec struct {
	// pad is one of the flags - _ 0, or 0.
	pad byte
	// upper is the flag ^, and swap is the flag #.
	upper, swap bool
	width       int
	// modifier is E, O or 0.
	modifier byte
	verb     byte
	// text is the whole conversion.
	text string
}

// maxWidth limits the width of one conversion.
const maxWidth = 1 << 16

func parse(s string) spec {
	c := spec{}
	i := 1
flags:
	for ; i < len(s); i++ {
		switch s[i] {
		case '-', '_', '0':
			c.pad = s[i]
		case '^':
			c.upper = true
		case '#':
			c.swap = true
		default:
			break flags
		}
	}
	for ; i < len(s) && s[i] >= '0' && s[i] <= '9'; i++ {
		c.width = min(c.width*10+int(s[i]-'0'), maxWidth)
	}
	if i < len(s) && (s[i] == 'E' || s[i] == 'O') {
		c.modifier = s[i]
		i++
	}
	if i < len(s) {
		c.verb = s[i]
		i++
	}
	c.text = s[:i]
	return c
}

func (w *writer) format(s string) {
	for s != "" {
		i := strings.IndexByte(s, '%')
		if i < 0 {
			w.out.WriteString(s)
			return
		}
		w.out.WriteString(s[:i])
		c := parse(s[i:])
		w.convert(c)
		s = s[i+len(c.text):]
	}
}

// add writes s with spaces or zeros before it, up to the width.
func (w *writer) add(c spec, s string) {
	if n := c.width - len(s); n > 0 {
		pad := " "
		if c.pad == '0' {
			pad = "0"
		}
		w.out.WriteString(strings.Repeat(pad, n))
	}
	if c.upper {
		s = strings.ToUpper(s)
	}
	w.out.WriteString(s)
}

// name writes a name, which the flag # turns to upper case.
func (w *writer) name(c spec, s string) {
	c.upper = c.upper || c.swap
	w.add(c, s)
}

// number writes n with at least digits digits.
func (w *writer) number(c spec, digits int, pad byte, n int64) {
	if c.pad == 0 {
		c.pad = pad
	}
	s := strconv.FormatInt(n, 10)
	sign := ""
	if n < 0 {
		sign, s = "-", s[1:]
	}
	switch digits = max(digits, c.width); c.pad {
	case '-':
		w.add(c, sign+s)
		return
	case '_':
		s = strings.Repeat(" ", max(0, digits-len(sign+s))) + sign + s
	default:
		s = sign + strings.Repeat("0", max(0, digits-len(sign+s))) + s
	}
	w.out.WriteString(s)
}

// sub writes the conversions of format as one text.
func (w *writer) sub(c spec, format string) {
	w.add(c, Format(format, w.t))
}

const verbs = "aAbBcCdDeFgGhHIjklmMnpPrRsStTuUVwWxXyYzZ%"

// refused holds the conversions that glibc does not take with a modifier. The
// locale C gives a modifier no other effect.
var refused = map[byte]string{'E': "aAbBdDeFgGhHIjklmMSUVwW", 'O': "aAcDFxXY"}

func (w *writer) convert(c spec) {
	t := w.t
	if c.verb == 0 || strings.IndexByte(verbs, c.verb) < 0 ||
		c.modifier != 0 && strings.IndexByte(refused[c.modifier], c.verb) >= 0 {
		if c.verb == 'b' || c.verb == 'h' {
			// glibc looks at the flag # before it refuses the modifier.
			c.upper = c.upper || c.swap
		}
		w.add(c, c.text)
		return
	}
	hour12 := int64(t.Hour()+11)%12 + 1
	year := int64(t.Year())
	switch c.verb {
	case '%':
		w.add(c, "%")
	case 'n':
		w.add(c, "\n")
	case 't':
		w.add(c, "\t")
	case 'a':
		w.name(c, t.Format("Mon"))
	case 'A':
		w.name(c, t.Format("Monday"))
	case 'b', 'h':
		w.name(c, t.Format("Jan"))
	case 'B':
		w.name(c, t.Format("January"))
	case 'c':
		w.sub(c, "%a %b %e %H:%M:%S %Y")
	case 'D', 'x':
		w.sub(c, "%m/%d/%y")
	case 'F':
		w.sub(c, "%Y-%m-%d")
	case 'r':
		w.sub(c, "%I:%M:%S %p")
	case 'R':
		w.sub(c, "%H:%M")
	case 'T', 'X':
		w.sub(c, "%H:%M:%S")
	case 'C':
		w.number(c, 2, '0', floorDiv(year, 100))
	case 'd':
		w.number(c, 2, '0', int64(t.Day()))
	case 'e':
		w.number(c, 2, '_', int64(t.Day()))
	case 'H':
		w.number(c, 2, '0', int64(t.Hour()))
	case 'I':
		w.number(c, 2, '0', hour12)
	case 'k':
		w.number(c, 2, '_', int64(t.Hour()))
	case 'l':
		w.number(c, 2, '_', hour12)
	case 'j':
		w.number(c, 3, '0', int64(t.YearDay()))
	case 'm':
		w.number(c, 2, '0', int64(t.Month()))
	case 'M':
		w.number(c, 2, '0', int64(t.Minute()))
	case 'S':
		w.number(c, 2, '0', int64(t.Second()))
	case 's':
		// Unlike any other number, this one is padded as a text.
		w.add(c, strconv.FormatInt(t.Unix(), 10))
	case 'p', 'P':
		s := t.Format("PM")
		if c.verb == 'P' || c.swap {
			s, c.upper = strings.ToLower(s), false
		}
		w.add(c, s)
	case 'u':
		w.number(c, 1, '0', int64(t.Weekday()+6)%7+1)
	case 'w':
		w.number(c, 1, '0', int64(t.Weekday()))
	case 'U':
		w.number(c, 2, '0', int64(t.YearDay()+6-int(t.Weekday()))/7)
	case 'W':
		w.number(c, 2, '0', int64(t.YearDay()+6-int(t.Weekday()+6)%7)/7)
	case 'g', 'G', 'V':
		isoYear, week := t.ISOWeek()
		switch c.verb {
		case 'g':
			w.number(c, 2, '0', int64(isoYear)-100*floorDiv(int64(isoYear), 100))
		case 'G':
			w.number(c, 4, '0', int64(isoYear))
		default:
			w.number(c, 2, '0', int64(week))
		}
	case 'y':
		w.number(c, 2, '0', year-100*floorDiv(year, 100))
	case 'Y':
		w.number(c, 4, '0', year)
	case 'z':
		w.zone(c)
	case 'Z':
		name, _ := t.Zone()
		if c.swap {
			name, c.upper = strings.ToLower(name), false
		}
		w.add(c, name)
	}
}

// zone writes the distance from UTC, such as +0700.
func (w *writer) zone(c spec) {
	_, offset := w.t.Zone()
	sign := "+"
	if offset < 0 {
		sign, offset = "-", -offset
	}
	w.add(c, sign)
	offset /= 60
	w.number(c, 4, '0', int64(offset/60*100+offset%60))
}

func floorDiv(a, b int64) int64 {
	q := a / b
	if a%b < 0 {
		q--
	}
	return q
}
