package parallel

import (
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// errNotNumber is the error of a text that is not a number.
var errNotNumber = errors.New("not a number")

// parseSize reads a size, such as 10M or 1M-12*2.024*2k.
func parseSize(s string) (int64, error) {
	f, err := parseNumber(s)
	if err != nil || math.IsNaN(f) || math.IsInf(f, 0) || math.Abs(f) > 1<<62 {
		return 0, errNotNumber
	}
	return int64(f), nil
}

// sizeValue reads the size v of the option name.
func sizeValue(name, v string) (int64, error) {
	n, err := parseSize(v)
	if err != nil || n < 0 {
		return 0, &usageError{fmt.Sprintf("the value %q of %s is not a size", v, name)}
	}
	return n, nil
}

// maxDuration is the longest time of an option: 100 years.
const maxDuration = 100 * 365 * 24 * time.Hour

// parseDuration reads a time in seconds, which can have parts with the units
// s, m, h and d, such as 1d3.5h16.6m4s.
func parseDuration(s string) (time.Duration, error) {
	neg := strings.HasPrefix(s, "-")
	rest := strings.TrimPrefix(strings.TrimPrefix(s, "-"), "+")
	if rest == "" {
		return 0, errNotNumber
	}
	var sum float64
	for rest != "" {
		n := 0
		for n < len(rest) && (digit(rest[n]) || rest[n] == '.') {
			n++
		}
		f, err := strconv.ParseFloat(rest[:n], 64)
		if err != nil {
			return 0, errNotNumber
		}
		if rest = rest[n:]; rest != "" {
			unit := map[byte]float64{'s': 1, 'm': 60, 'h': 3600, 'd': 86400}[rest[0]|0x20]
			if unit == 0 {
				return 0, errNotNumber
			}
			f *= unit
			rest = rest[1:]
			if rest != "" && !strings.ContainsAny(rest[len(rest)-1:], "smhdSMHD") {
				return 0, errNotNumber // the last part of several needs a unit
			}
		}
		sum += f
	}
	d := maxDuration
	if sum < maxDuration.Seconds() {
		d = time.Duration(sum * float64(time.Second))
	}
	if neg {
		d = -d
	}
	return d, nil
}

// durationValue reads the time v of the option name.
func durationValue(name, v string) (time.Duration, error) {
	d, err := parseDuration(v)
	if err != nil {
		return 0, &usageError{fmt.Sprintf("the value %q of %s is not a time", v, name)}
	}
	return d, nil
}

// unescape reads the escapes of a delimiter, such as \n, \t, \0, \x41 and
// \101.
func unescape(s string) string {
	if !strings.Contains(s, `\`) {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] != '\\' || i+1 == len(s) {
			b.WriteByte(s[i])
			continue
		}
		i++
		switch c := s[i]; {
		case strings.IndexByte("abefnrtv", c) >= 0:
			b.WriteByte("\a\b\x1b\f\n\r\t\v"[strings.IndexByte("abefnrtv", c)])
		case c == 'x':
			n := i + 1
			for n < len(s) && n < i+3 && strings.IndexByte("0123456789abcdefABCDEF", s[n]) >= 0 {
				n++
			}
			v, _ := strconv.ParseUint("0"+s[i+1:n], 16, 8)
			b.WriteByte(byte(v))
			i = n - 1
		case c >= '0' && c <= '7':
			n := i
			for n < len(s) && n < i+3 && s[n] >= '0' && s[n] <= '7' {
				n++
			}
			v, _ := strconv.ParseUint(s[i:n], 8, 16)
			b.WriteByte(byte(v))
			i = n - 1
		case c == '\\':
			b.WriteByte(c)
		default:
			b.WriteByte('\\') // no escape
			b.WriteByte(c)
		}
	}
	return b.String()
}

// splitWords splits the options of a profile or of the variable PARALLEL
// into words, as a shell does. A line that starts with # is a comment.
func splitWords(s string) []string {
	var lines []string
	for line := range strings.Lines(s) {
		if !strings.HasPrefix(strings.TrimLeft(line, " \t"), "#") {
			lines = append(lines, line)
		}
	}
	s = strings.Join(lines, "")
	var out []string
	var b strings.Builder
	in := false // inside a word
	for i := 0; i < len(s); i++ {
		switch c := s[i]; c {
		case ' ', '\t', '\n', '\r':
			if in {
				out, in = append(out, b.String()), false
				b.Reset()
			}
		case '\\':
			in = true
			if i++; i < len(s) && s[i] != '\n' {
				b.WriteByte(s[i])
			}
		case '\'':
			in = true
			for i++; i < len(s) && s[i] != '\''; i++ {
				b.WriteByte(s[i])
			}
		case '"':
			in = true
			for i++; i < len(s) && s[i] != '"'; i++ {
				if s[i] == '\\' && i+1 < len(s) && strings.IndexByte("$`\"\\\n", s[i+1]) >= 0 {
					i++
				}
				b.WriteByte(s[i])
			}
		default:
			in = true
			b.WriteByte(c)
		}
	}
	if in {
		out = append(out, b.String())
	}
	return out
}

// cutText returns s, cut to n bytes at the end of a character.
func cutText(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}
