package interp

// This file holds the rules of awk that z.sh depends on (builtin_z.go). z.sh
// passes its values to gawk with -v and reads the data file as fields of
// gawk. The value of a field, or of a -v, that looks like a number compares
// as a number, and any other value compares as text. A number prints as an
// integer when it has no fraction, and with %.6g otherwise. These rules
// follow the POSIX text on awk, and the answers of gawk 5.4.

import (
	"math"
	"strconv"
	"strings"
)

// awkKind is the kind of an awk value.
type awkKind int

// The kinds of an awk value.
const (
	// awkStr is text, such as a constant string or a field that does not
	// look like a number.
	awkStr awkKind = iota
	// awkNum is a number, such as the result of arithmetic.
	awkNum
	// awkStrNum is a field or a -v value that looks like a number. It
	// keeps its text, and compares as a number.
	awkStrNum
)

// awkValue is a value of awk.
type awkValue struct {
	kind awkKind
	str  string
	num  float64
}

// awkNumber returns the number n.
func awkNumber(n float64) awkValue {
	return awkValue{kind: awkNum, num: n}
}

// awkInput returns the value of a field or of a -v assignment: a strnum
// when the text looks like a number, and text otherwise.
func awkInput(s string) awkValue {
	if n, ok := awkLooksNumeric(s); ok {
		return awkValue{kind: awkStrNum, str: s, num: n}
	}
	return awkValue{kind: awkStr, str: s}
}

// String returns the text of v. A number gets the format of CONVFMT, %.6g,
// or the form of an integer when it has no fraction.
func (v awkValue) String() string {
	if v.kind != awkNum {
		return v.str
	}
	return awkFormat(v.num)
}

// Num returns the number of v. Text gives the number at its start, as
// strtod reads it, or 0.
func (v awkValue) Num() float64 {
	if v.kind != awkStr {
		return v.num
	}
	return awkStrtod(v.str)
}

// True reports whether v is true in a condition: a number other than 0,
// or text that is not empty.
func (v awkValue) True() bool {
	if v.kind == awkStr {
		return v.str != ""
	}
	return v.num != 0
}

// awkCompare compares a with b, as the relational operators of awk do. Two
// numbers, or a number and a strnum, compare as numbers. Any other pair
// compares as text, byte by byte, as in the C locale.
func awkCompare(a, b awkValue) int {
	if a.kind != awkStr && b.kind != awkStr {
		switch {
		case a.num < b.num:
			return -1
		case a.num > b.num:
			return 1
		}
		return 0
	}
	return strings.Compare(a.String(), b.String())
}

// awkFormat returns the text of the number n, as gawk converts a number to
// text: an integer when n has no fraction, and %.6g otherwise.
func awkFormat(n float64) string {
	switch {
	case math.IsNaN(n):
		return "+nan"
	case math.IsInf(n, 1):
		return "+inf"
	case math.IsInf(n, -1):
		return "-inf"
	case n == 0:
		// gawk prints -0 as 0.
		return "0"
	case n == math.Trunc(n):
		return strconv.FormatFloat(n, 'f', 0, 64)
	}
	return strconv.FormatFloat(n, 'g', 6, 64)
}

// awkLooksNumeric reports whether s looks like a number, as POSIX says of
// a field: blanks, a sign, digits with an optional point and fraction, an
// optional exponent, and blanks. It returns the number.
func awkLooksNumeric(s string) (float64, bool) {
	t := strings.Trim(s, " \t\n")
	if t == "" {
		return 0, false
	}
	n, end := awkScanNumber(t)
	if end != len(t) {
		return 0, false
	}
	return n, true
}

// awkStrtod returns the number at the start of s, after blanks, or 0.
func awkStrtod(s string) float64 {
	n, _ := awkScanNumber(strings.TrimLeft(s, " \t\n"))
	return n
}

// awkScanNumber reads a decimal number at the start of s: a sign, digits
// with an optional point and fraction, and an optional exponent. It
// returns the number and where it ends, which is 0 when s starts with no
// number.
func awkScanNumber(s string) (float64, int) {
	i := 0
	if i < len(s) && (s[i] == '+' || s[i] == '-') {
		i++
	}
	digits := 0
	for i < len(s) && isDigit(s[i]) {
		i++
		digits++
	}
	if i < len(s) && s[i] == '.' {
		i++
		for i < len(s) && isDigit(s[i]) {
			i++
			digits++
		}
	}
	if digits == 0 {
		return 0, 0
	}
	if i < len(s) && (s[i] == 'e' || s[i] == 'E') {
		j := i + 1
		if j < len(s) && (s[j] == '+' || s[j] == '-') {
			j++
		}
		if j < len(s) && isDigit(s[j]) {
			for j < len(s) && isDigit(s[j]) {
				j++
			}
			i = j
		}
	}
	// ParseFloat gives the nearest number, such as an infinity, with the
	// error of a range, which awk takes too.
	n, _ := strconv.ParseFloat(s[:i], 64)
	return n, i
}

// awkEscapes returns s with the escape sequences of awk replaced, as gawk
// reads the value of a -v assignment. A backslash before another character
// gives that character, as gawk does after a warning. A backslash at the
// end stays. warn, when it is not nil, gets each warning of gawk the first
// time that one run of gawk prints it. warned holds the characters of the
// warnings that the run printed.
func awkEscapes(s string, warned map[byte]bool, warn func(string)) string {
	if !strings.Contains(s, `\`) {
		return s
	}
	once := func(c byte, text string) {
		if warn != nil && !warned[c] {
			warned[c] = true
			warn(text)
		}
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c != '\\' || i+1 == len(s) {
			b.WriteByte(c)
			continue
		}
		i++
		switch c = s[i]; c {
		case '\\', '"':
			b.WriteByte(c)
		case 'a':
			b.WriteByte('\a')
		case 'b':
			b.WriteByte('\b')
		case 'f':
			b.WriteByte('\f')
		case 'n':
			b.WriteByte('\n')
		case 'r':
			b.WriteByte('\r')
		case 't':
			b.WriteByte('\t')
		case 'v':
			b.WriteByte('\v')
		case '0', '1', '2', '3', '4', '5', '6', '7':
			n := 0
			j := i
			for ; j < len(s) && j < i+3 && '0' <= s[j] && s[j] <= '7'; j++ {
				n = n*8 + int(s[j]-'0')
			}
			b.WriteByte(byte(n))
			i = j - 1
		case 'x':
			n, j := 0, i+1
			for ; j < len(s) && j < i+3; j++ {
				d, ok := hexValue(s[j])
				if !ok {
					break
				}
				n = n*16 + d
			}
			if j == i+1 {
				once(c, "no hex digits in `\\x' escape sequence")
				b.WriteByte('x')
				continue
			}
			b.WriteByte(byte(n))
			i = j - 1
		default:
			once(c, "escape sequence `\\"+string(c)+"' treated as plain `"+string(c)+"'")
			b.WriteByte(c)
		}
	}
	return b.String()
}

// awkField returns field n of line, counted from 1, as awk -F"|" splits it.
// A field past the last is empty.
func awkField(line string, n int) string {
	for i := 1; i < n; i++ {
		j := strings.IndexByte(line, '|')
		if j < 0 {
			return ""
		}
		line = line[j+1:]
	}
	if j := strings.IndexByte(line, '|'); j >= 0 {
		return line[:j]
	}
	return line
}
