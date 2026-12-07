package date

import (
	"context"
	"errors"
	"io"
	"math"
	"strconv"
	"strings"
	"time"
)

// ErrFormat is the error of a format that cannot be written, such as a
// field width that does not fit in 64 bits.
var ErrFormat = errors.New("fprintftime error")

// The names of the days and the months in the C locale.
var (
	dayNames = [...]string{"Sunday", "Monday", "Tuesday", "Wednesday", "Thursday", "Friday", "Saturday"}
	monNames = [...]string{"January", "February", "March", "April", "May", "June", "July",
		"August", "September", "October", "November", "December"}
)

// Format writes the time t to w in the format format, as strftime of glibc
// writes it with the extensions of GNU date, in the C locale. It writes a
// wide field in pieces, and stops when ctx ends. It returns ErrFormat for a
// width that is too large, or the error of w.
//
// The conversions are those of GNU date: %a %A %b %B %c %C %d %D %e %F %g
// %G %h %H %I %j %k %l %m %M %n %N %p %P %q %r %R %s %S %t %T %u %U %V %w
// %W %x %X %y %Y %z %:z %::z %:::z %Z and %%. The flags are _ - 0 + ^ and #,
// then a width, then the modifier E or O. A conversion that GNU does not
// know is written as it is.
func Format(ctx context.Context, w io.Writer, t time.Time, format string) error {
	f := &formatter{ctx: ctx, w: w, t: t}
	f.format(format, false)
	return f.err
}

// String returns the time t in the format format, for a format without a
// wide field.
func String(t time.Time, format string) (string, error) {
	var b strings.Builder
	err := Format(context.Background(), &b, t, format)
	return b.String(), err
}

// formatter writes one format.
type formatter struct {
	ctx context.Context
	w   io.Writer
	t   time.Time
	err error
}

// spec holds the flags, the width and the modifier of one conversion.
type spec struct {
	// pad is the padding flag: '_', '-', '0', '+', or 0 for none.
	pad byte
	// width is the width, or -1 when the conversion gives none.
	width int64
	// upper is the flag ^, and swap the flag #.
	upper, swap bool
	// colons counts the colons before z.
	colons int
}

// write writes s.
func (f *formatter) write(s string) {
	if f.err != nil {
		return
	}
	_, f.err = io.WriteString(f.w, s)
}

// fill writes n copies of the byte c, in pieces, and stops when the
// context ends.
func (f *formatter) fill(c byte, n int64) {
	if n <= 0 || f.err != nil {
		return
	}
	chunk := strings.Repeat(string(c), int(min(n, 4096)))
	for n > 0 && f.err == nil {
		if err := f.ctx.Err(); err != nil {
			f.err = err
			return
		}
		k := min(n, int64(len(chunk)))
		f.write(chunk[:k])
		n -= k
	}
}

// format writes the format format. upper is true inside a conversion with
// the flag ^, such as %^c.
func (f *formatter) format(format string, upper bool) {
	for i := 0; i < len(format) && f.err == nil; i++ {
		c := format[i]
		if c != '%' {
			j := strings.IndexByte(format[i:], '%')
			if j < 0 {
				j = len(format) - i
			}
			f.write(caseOf(format[i:i+j], upper))
			i += j - 1
			continue
		}
		start := i
		s := spec{width: -1, upper: upper}
		i++
		// The flags.
	flags:
		for ; i < len(format); i++ {
			switch format[i] {
			case '_', '-', '0', '+':
				s.pad = format[i]
			case '^':
				s.upper = true
			case '#':
				s.swap = true
			default:
				break flags
			}
		}
		// The width.
		for ; i < len(format) && '0' <= format[i] && format[i] <= '9'; i++ {
			if s.width < 0 {
				s.width = 0
			}
			d := int64(format[i] - '0')
			if s.width > (math.MaxInt64-d)/10 {
				f.err = ErrFormat
				return
			}
			s.width = s.width*10 + d
		}
		// The modifier.
		var mod byte
		if i < len(format) && (format[i] == 'E' || format[i] == 'O') {
			mod = format[i]
			i++
		}
		if i >= len(format) {
			f.bad(format[start:], s)
			return
		}
		conv := format[i]
		switch {
		case conv == '%' && i > start+1:
			// A % after flags, a width or a modifier is not a
			// conversion. GNU writes what came before it, and
			// starts again at the %.
			f.bad(format[start:i], s)
			i--
			continue
		case conv == ':':
			n := 0
			for i+n < len(format) && format[i+n] == ':' {
				n++
			}
			if i+n >= len(format) || format[i+n] != 'z' {
				f.bad(format[start:i+1], s)
				continue
			}
			if n > 3 {
				f.bad(format[start:i+n+1], s)
				i += n
				continue
			}
			s.colons = n
			i += n
			conv = 'z'
		}
		if !f.conv(conv, mod, s) {
			f.bad(format[start:i+1], s)
		}
	}
}

// bad writes the text of a conversion that is not valid as it is, padded to
// the width of s with spaces, or zeros for the flags 0 and +.
func (f *formatter) bad(text string, s spec) {
	if s.pad != '-' && s.width > int64(len(text)) {
		c := byte(' ')
		if s.pad == '0' || s.pad == '+' {
			c = '0'
		}
		f.fill(c, s.width-int64(len(text)))
	}
	f.write(text)
}

// modifierOK reports whether the conversion conv takes the modifier mod,
// as GNU date takes it.
func modifierOK(conv, mod byte) bool {
	switch mod {
	case 0:
		return true
	case 'E':
		return !strings.ContainsRune("aAbBDFdegGHIjklmMNSUVwWh", rune(conv))
	}
	return !strings.ContainsRune("aADFcxX", rune(conv))
}

// conv writes the conversion conv. It returns false for a conversion that
// it does not know.
func (f *formatter) conv(conv, mod byte, s spec) bool {
	if !modifierOK(conv, mod) {
		return false
	}
	if mod == 'E' && s.width >= 0 && (conv == 'C' || conv == 'y' || conv == 'Y') {
		// The alternate form of a year is a text, padded as a text.
		var b strings.Builder
		inner := &formatter{ctx: f.ctx, w: &b, t: f.t}
		inner.conv(conv, 0, spec{width: -1})
		f.pad(s, b.String(), ' ')
		return true
	}
	t := f.t
	switch conv {
	case '%':
		f.write("%")
	case 'n':
		f.str(s, "\n", 0)
	case 't':
		f.str(s, "\t", 0)
	case 'a':
		f.str(s, dayNames[t.Weekday()][:3], 'U')
	case 'A':
		f.str(s, dayNames[t.Weekday()], 'U')
	case 'b', 'h':
		f.str(s, monNames[t.Month()-1][:3], 'U')
	case 'B':
		f.str(s, monNames[t.Month()-1], 'U')
	case 'p', 'P':
		ampm := "AM"
		if t.Hour() >= 12 {
			ampm = "PM"
		}
		if conv == 'P' {
			s.upper, s.swap = false, false
			ampm = strings.ToLower(ampm)
		}
		f.str(s, ampm, 'L')
	case 'Z':
		name, _ := t.Zone()
		f.str(s, name, 'L')
	case 'c':
		f.sub(s, "%a %b %e %H:%M:%S %Y")
	case 'D', 'x':
		f.sub(s, "%m/%d/%y")
	case 'r':
		f.sub(s, "%I:%M:%S %p")
	case 'R':
		f.sub(s, "%H:%M")
	case 'T', 'X':
		f.sub(s, "%H:%M:%S")
	case 'F':
		f.dateF(s)
	case 'C':
		y := int64(t.Year())
		c := y / 100
		if y%100 < 0 {
			c--
		}
		f.year(s, 2, c)
	case 'y':
		f.num(s, 2, '0', int64((t.Year()%100+100)%100))
	case 'Y':
		f.year(s, 4, int64(t.Year()))
	case 'G':
		y, _ := t.ISOWeek()
		f.year(s, 4, int64(y))
	case 'g':
		y, _ := t.ISOWeek()
		f.num(s, 2, '0', int64((y%100+100)%100))
	case 'm':
		f.num(s, 2, '0', int64(t.Month()))
	case 'd':
		f.num(s, 2, '0', int64(t.Day()))
	case 'e':
		f.num(s, 2, '_', int64(t.Day()))
	case 'H':
		f.num(s, 2, '0', int64(t.Hour()))
	case 'k':
		f.num(s, 2, '_', int64(t.Hour()))
	case 'I':
		f.num(s, 2, '0', int64(hour12(t)))
	case 'l':
		f.num(s, 2, '_', int64(hour12(t)))
	case 'M':
		f.num(s, 2, '0', int64(t.Minute()))
	case 'S':
		f.num(s, 2, '0', int64(t.Second()))
	case 'N':
		f.nanos(s)
	case 's':
		f.num(s, 1, '0', t.Unix())
	case 'j':
		f.num(s, 3, '0', int64(t.YearDay()))
	case 'q':
		f.num(s, 1, '0', int64((t.Month()-1)/3+1))
	case 'u':
		f.num(s, 1, '0', int64((t.Weekday()+6)%7+1))
	case 'w':
		f.num(s, 1, '0', int64(t.Weekday()))
	case 'U':
		f.num(s, 2, '0', int64((t.YearDay()-1+7-int(t.Weekday()))/7))
	case 'W':
		f.num(s, 2, '0', int64((t.YearDay()-1+7-(int(t.Weekday())+6)%7)/7))
	case 'V':
		_, w := t.ISOWeek()
		f.num(s, 2, '0', int64(w))
	case 'z':
		f.zone(s)
	default:
		return false
	}
	return true
}

// hour12 returns the hour of t on a clock of 12 hours.
func hour12(t time.Time) int {
	h := t.Hour() % 12
	if h == 0 {
		h = 12
	}
	return h
}

// caseOf returns s in upper case when upper is true.
func caseOf(s string, upper bool) string {
	if upper {
		return strings.ToUpper(s)
	}
	return s
}

// str writes the text s for the flags of s. swap is the case that the flag
// # gives: 'U' for upper case and 'L' for lower case.
func (f *formatter) str(s spec, text string, swap byte) {
	switch {
	case s.swap && swap == 'U', s.upper:
		text = strings.ToUpper(text)
	case s.swap && swap == 'L':
		text = strings.ToLower(text)
	}
	f.pad(s, text, ' ')
}

// pad writes text padded to the width of s, with the byte def when the
// flags give no padding.
func (f *formatter) pad(s spec, text string, def byte) {
	if s.pad != '-' && s.width > int64(len(text)) {
		c := def
		switch s.pad {
		case '0', '+':
			c = '0'
		case '_':
			c = ' '
		}
		f.fill(c, s.width-int64(len(text)))
	}
	f.write(text)
}

// sub writes the conversions of the format format as one field of s.
func (f *formatter) sub(s spec, format string) {
	if s.width <= 0 || s.pad == '-' {
		f.format(format, s.upper)
		return
	}
	var b strings.Builder
	inner := &formatter{ctx: f.ctx, w: &b, t: f.t}
	inner.format(format, s.upper)
	if inner.err != nil {
		f.err = inner.err
		return
	}
	f.pad(s, b.String(), ' ')
}

// dateF writes %F: the year, at least four digits, and -%m-%d. A width
// goes to the year, less the six bytes of -%m-%d.
func (f *formatter) dateF(s spec) {
	ys := spec{pad: '+', width: 4, upper: s.upper}
	if s.width >= 0 {
		ys.pad, ys.width = s.pad, max(s.width-6, 0)
		if ys.pad == 0 {
			ys.pad = '0'
		}
	}
	f.year(ys, 4, int64(f.t.Year()))
	f.format("-%m-%d", false)
}

// year writes a year, or a part of one, that has digits digits as a rule.
// The flag + puts a + before a year with more digits than that, or before a
// width that is larger.
func (f *formatter) year(s spec, digits int, v int64) {
	f.number(s, digits, '0', v < 0, magnitude(v), true, false)
}

// num writes the number v with at least digits digits, padded with the
// byte def when the flags give no padding.
func (f *formatter) num(s spec, digits int, def byte, v int64) {
	f.number(s, digits, def, v < 0, magnitude(v), false, false)
}

// magnitude returns the absolute value of v.
func magnitude(v int64) uint64 {
	if v < 0 {
		return uint64(-(v + 1)) + 1
	}
	return uint64(v)
}

// number writes a number as strftime of GNU writes it. neg and abs give
// the number. yearish turns on the + of a long year. sign writes a + before
// a number that is not negative, as for a time zone.
func (f *formatter) number(s spec, digits int, def byte, neg bool, abs uint64, yearish, sign bool) {
	f.signed(s, digits, def, neg, strconv.FormatUint(abs, 10), yearish, sign, "")
}

// signed writes the digits ds after a sign, padded, then the text suffix.
// The width of s takes the suffix in.
func (f *formatter) signed(s spec, digits int, def byte, neg bool, ds string, yearish, sign bool, suffix string) {
	pad := s.pad
	if pad == 0 {
		pad = def
	}
	sg := ""
	switch {
	case neg:
		sg = "-"
	case sign:
		sg = "+"
	case pad == '+' && yearish && (len(ds) > digits || s.width > int64(digits)):
		sg = "+"
	}
	if pad == '-' {
		f.write(sg + ds + suffix)
		return
	}
	w := int64(digits + len(sg))
	if s.width >= 0 {
		w = s.width - int64(len(suffix))
	}
	n := w - int64(len(sg)) - int64(len(ds))
	if pad == '_' {
		f.fill(' ', n)
		f.write(sg)
	} else {
		f.write(sg)
		f.fill('0', n)
	}
	f.write(ds + suffix)
}

// nanos writes %N: the nanoseconds, with as many digits as the width, nine
// by default. The flag _ writes the zeros at the end as spaces, and the
// flag - with a width drops them. Both keep the first digit.
func (f *formatter) nanos(s spec) {
	ds := strconv.Itoa(f.t.Nanosecond())
	ds = strings.Repeat("0", 9-len(ds)) + ds
	n := s.width
	if n <= 0 {
		n = 9
	}
	if n < 9 {
		ds = ds[:n]
	}
	if s.pad == '_' || s.pad == '-' && s.width > 0 {
		k := len(strings.TrimRight(ds[1:], "0")) + 1
		if s.pad == '_' {
			f.write(ds[:k])
			f.fill(' ', int64(len(ds)-k))
			if n > 9 {
				f.fill(' ', n-9)
			}
			return
		}
		f.write(ds[:k])
		return
	}
	f.write(ds)
	f.fill('0', n-9)
}

// zone writes %z, %:z, %::z or %:::z.
func (f *formatter) zone(s spec) {
	_, off := f.t.Zone()
	neg := off < 0
	if neg {
		off = -off
	}
	hh, mm, ss := off/3600, off/60%60, off%60
	two := func(v int) string {
		return string([]byte{byte('0' + v/10), byte('0' + v%10)})
	}
	switch s.colons {
	case 0:
		f.signed(s, 4, '0', neg, strconv.Itoa(hh*100+mm), false, true, "")
	case 1:
		f.signed(s, 2, '0', neg, strconv.Itoa(hh), false, true, ":"+two(mm))
	case 2:
		f.signed(s, 2, '0', neg, strconv.Itoa(hh), false, true, ":"+two(mm)+":"+two(ss))
	default:
		suffix := ""
		switch {
		case ss != 0:
			suffix = ":" + two(mm) + ":" + two(ss)
		case mm != 0:
			suffix = ":" + two(mm)
		}
		f.signed(s, 2, '0', neg, strconv.Itoa(hh), false, true, suffix)
	}
}
