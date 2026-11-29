package interp

// This file formats a time with the layout of strftime of the C library,
// in the C locale, for %(layout)T of printf.

import (
	"strconv"
	"strings"
	"time"
)

// strftime formats t with the layout of strftime. A conversion that it
// does not know stays as it is. It takes the flags and the widths of GNU:
// "-" pads a number with nothing, "_" with spaces and "0" with zeros, "^"
// gives upper case and "#" swaps the case of a name, and a width pads the
// text to that many characters. The modifiers E and O are ignored.
func strftime(layout string, t time.Time) string {
	var b strings.Builder
	for i := 0; i < len(layout); i++ {
		c := layout[i]
		if c != '%' || i+1 >= len(layout) {
			b.WriteByte(c)
			continue
		}
		start := i
		i++
		pad, upper, swap := byte(0), false, false
		for i < len(layout) && strings.IndexByte("-_0^#", layout[i]) >= 0 {
			switch layout[i] {
			case '^':
				upper = true
			case '#':
				swap = true
			default:
				pad = layout[i]
			}
			i++
		}
		width := 0
		for i < len(layout) && layout[i] >= '0' && layout[i] <= '9' {
			width = width*10 + int(layout[i]-'0')
			i++
		}
		for i < len(layout) && (layout[i] == 'E' || layout[i] == 'O') {
			i++
		}
		if i >= len(layout) {
			b.WriteString(layout[start:])
			break
		}
		conv := layout[i]
		text, ok := strftimeConv(conv, t, pad)
		if !ok {
			b.WriteString(layout[start : i+1])
			continue
		}
		switch {
		case conv == 'z' && pad != '-' && width > 1:
			// The width counts the sign, and pads the digits.
			fill := "0"
			if pad == '_' {
				fill = " "
			}
			text = text[:1] + strings.Repeat(fill, max(0, width-len(text))) + text[1:]
		case swap && strings.IndexByte("aAbBhp", conv) >= 0:
			text = strings.ToUpper(text)
		case swap && conv == 'Z', conv == 'P':
			text = strings.ToLower(text)
		case upper:
			text = strings.ToUpper(text)
		}
		if conv != 'z' && pad != '-' && len(text) < width {
			fill := " "
			if pad == '0' || pad != '_' && strings.IndexByte("CdgGHIjmMsSuUVwWyY", conv) >= 0 {
				fill = "0"
			}
			text = strings.Repeat(fill, width-len(text)) + text
		}
		b.WriteString(text)
	}
	return b.String()
}

// strftimeConv returns the text of the conversion c for t.
func strftimeConv(c byte, t time.Time, pad byte) (string, bool) {
	num := func(n, width int, fill byte) string {
		s := strconv.Itoa(n)
		switch pad {
		case '-':
			return s
		case '_':
			fill = ' '
		case '0':
			fill = '0'
		}
		for len(s) < width {
			s = string(fill) + s
		}
		return s
	}
	hour12 := t.Hour() % 12
	if hour12 == 0 {
		hour12 = 12
	}
	isoYear, isoWeek := t.ISOWeek()
	switch c {
	case 'a':
		return t.Weekday().String()[:3], true
	case 'A':
		return t.Weekday().String(), true
	case 'b', 'h':
		return t.Month().String()[:3], true
	case 'B':
		return t.Month().String(), true
	case 'c':
		return strftime("%a %b %e %H:%M:%S %Y", t), true
	case 'C':
		return num(t.Year()/100, 2, '0'), true
	case 'd':
		return num(t.Day(), 2, '0'), true
	case 'D', 'x':
		return strftime("%m/%d/%y", t), true
	case 'e':
		return num(t.Day(), 2, ' '), true
	case 'F':
		return strftime("%Y-%m-%d", t), true
	case 'g':
		return num(isoYear%100, 2, '0'), true
	case 'G':
		return num(isoYear, 1, '0'), true
	case 'H':
		return num(t.Hour(), 2, '0'), true
	case 'I':
		return num(hour12, 2, '0'), true
	case 'j':
		return num(t.YearDay(), 3, '0'), true
	case 'k':
		return num(t.Hour(), 2, ' '), true
	case 'l':
		return num(hour12, 2, ' '), true
	case 'm':
		return num(int(t.Month()), 2, '0'), true
	case 'M':
		return num(t.Minute(), 2, '0'), true
	case 'n':
		return "\n", true
	case 'p':
		if t.Hour() < 12 {
			return "AM", true
		}
		return "PM", true
	case 'P':
		if t.Hour() < 12 {
			return "am", true
		}
		return "pm", true
	case 'r':
		return strftime("%I:%M:%S %p", t), true
	case 'R':
		return strftime("%H:%M", t), true
	case 's':
		return strconv.FormatInt(t.Unix(), 10), true
	case 'S':
		return num(t.Second(), 2, '0'), true
	case 't':
		return "\t", true
	case 'T', 'X':
		return strftime("%H:%M:%S", t), true
	case 'u':
		wd := int(t.Weekday())
		if wd == 0 {
			wd = 7
		}
		return strconv.Itoa(wd), true
	case 'U':
		return num((t.YearDay()+6-int(t.Weekday()))/7, 2, '0'), true
	case 'V':
		return num(isoWeek, 2, '0'), true
	case 'w':
		return strconv.Itoa(int(t.Weekday())), true
	case 'W':
		return num((t.YearDay()+6-(int(t.Weekday())+6)%7)/7, 2, '0'), true
	case 'y':
		return num(t.Year()%100, 2, '0'), true
	case 'Y':
		return num(t.Year(), 1, '0'), true
	case 'z':
		_, off := t.Zone()
		sign := "+"
		if off < 0 {
			sign, off = "-", -off
		}
		// glibc formats the offset as one number, hhmm, so "-" and "_"
		// drop or replace its zeros.
		return sign + num(off/3600*100+off%3600/60, 4, '0'), true
	case 'Z':
		name, _ := t.Zone()
		return name, true
	case '%':
		return "%", true
	}
	return "", false
}
