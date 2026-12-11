package icdiff

import (
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// isSpace reports whether r is white space as icdiff sees it: the white
// space of Unicode, and the separators 0x1c to 0x1f (W133).
func isSpace(r rune) bool {
	return unicode.IsSpace(r) || r >= 0x1c && r <= 0x1f
}

// allSpace reports whether s holds at least one character and only white
// space.
func allSpace(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if !isSpace(r) {
			return false
		}
	}
	return true
}

// errInt is the error of a number that parseInt refuses.
var errInt = errors.New("invalid literal for int()")

// parseInt reads s as icdiff reads a number (W133): white space around it,
// a sign, decimal digits of any script, and single underscores between
// digits. A number too large for an int becomes the largest int of its
// sign.
func parseInt(s string) (int, error) {
	s = strings.TrimFunc(s, isSpace)
	neg := false
	if s != "" && (s[0] == '+' || s[0] == '-') {
		neg = s[0] == '-'
		s = s[1:]
	}
	var digits []byte
	last := '_'
	for _, r := range s {
		switch {
		case r == '_' && last != '_':
		case unicode.Is(unicode.Nd, r):
			digits = append(digits, byte('0'+digitValue(r)))
		default:
			return 0, errInt
		}
		last = r
	}
	if len(digits) == 0 || last == '_' {
		return 0, errInt
	}
	n, err := strconv.ParseInt(string(digits), 10, 64)
	if err != nil {
		n = math.MaxInt64
	}
	if neg {
		n = -n
	}
	return int(max(min(n, math.MaxInt), math.MinInt+1)), nil
}

// digitValue returns the value of the decimal digit r. The decimal digits
// of Unicode come in runs of ten, from zero to nine.
func digitValue(r rune) int {
	n := 0
	for n < 100 && unicode.Is(unicode.Nd, r-rune(n)-1) {
		n++
	}
	return n % 10
}

// formatLabel fills the fields of the label s, as str.format of Python
// fills them with the arguments path and basename (W133). It supports a
// conversion and a format spec for text, and an index of a character.
func formatLabel(s string, args map[string]string) (string, error) {
	var b strings.Builder
	for i := 0; i < len(s); {
		c := s[i]
		switch {
		case c == '}':
			if i+1 < len(s) && s[i+1] == '}' {
				b.WriteByte('}')
				i += 2
				continue
			}
			return "", errors.New("Single '}' encountered in format string")
		case c != '{':
			b.WriteByte(c)
			i++
			continue
		case i+1 < len(s) && s[i+1] == '{':
			b.WriteByte('{')
			i += 2
			continue
		}
		end := strings.IndexByte(s[i:], '}')
		if end < 0 {
			return "", errors.New("expected '}' before end of string")
		}
		field := s[i+1 : i+end]
		i += end + 1
		if strings.Contains(field, "{") {
			return "", errors.New("nested fields are not read")
		}
		v, err := formatField(field, args)
		if err != nil {
			return "", err
		}
		b.WriteString(v)
	}
	return b.String(), nil
}

// formatField returns the text of one field, as in "path!r:>9".
func formatField(field string, args map[string]string) (string, error) {
	name, spec, _ := strings.Cut(field, ":")
	name, conv, hasConv := strings.Cut(name, "!")
	key := name
	index := -1
	if k := strings.IndexAny(name, ".["); k >= 0 {
		key = name[:k]
		rest := name[k:]
		if rest[0] != '[' || !strings.HasSuffix(rest, "]") || strings.Count(rest, "[") != 1 {
			return "", fmt.Errorf("the field %q is not one that this applet reads", name)
		}
		n, err := strconv.Atoi(rest[1 : len(rest)-1])
		if err != nil || n < 0 || !isASCIIDigits(rest[1:len(rest)-1]) {
			return "", fmt.Errorf("string indices must be integers, in %q", name)
		}
		index = n
	}
	if key == "" || isASCIIDigits(key) {
		return "", fmt.Errorf("Replacement index %s out of range for positional args tuple", cmpOr(key, "0"))
	}
	v, ok := args[key]
	if !ok {
		return "", fmt.Errorf("KeyError: '%s'", key)
	}
	if index >= 0 {
		r := []rune(v)
		if index >= len(r) {
			return "", errors.New("string index out of range")
		}
		v = string(r[index])
	}
	if hasConv {
		switch conv {
		case "s":
		case "r":
			v = pyRepr(v, false)
		case "a":
			v = pyRepr(v, true)
		default:
			return "", fmt.Errorf("Unknown conversion specifier %s", conv)
		}
	}
	return formatSpec(v, spec)
}

// cmpOr returns s, or def when s is empty.
func cmpOr(s, def string) string {
	if s == "" {
		return def
	}
	return s
}

// isASCIIDigits reports whether s is a run of the digits 0 to 9.
func isASCIIDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

// formatSpec formats the text v with the format spec spec of Python:
// [[fill]align][0][width][.precision][s].
func formatSpec(v, spec string) (string, error) {
	r := []rune(spec)
	fill, align := ' ', '<'
	// hasFill is true when the spec names a fill character.
	hasFill := false
	isAlign := func(c rune) bool { return c == '<' || c == '>' || c == '^' || c == '=' }
	switch {
	case len(r) >= 2 && isAlign(r[1]):
		fill, align, hasFill = r[0], r[1], true
		r = r[2:]
	case len(r) >= 1 && isAlign(r[0]):
		align = r[0]
		r = r[1:]
	}
	if len(r) > 0 && strings.ContainsRune("+- ", r[0]) {
		return "", errors.New("Sign not allowed in string format specifier")
	}
	if len(r) > 0 && r[0] == 'z' {
		return "", errors.New("Negative zero coercion (z) not allowed in format specifier")
	}
	if len(r) > 0 && r[0] == '#' {
		return "", errors.New("Alternate form (#) not allowed in string format specifier")
	}
	if len(r) > 0 && r[0] == '0' {
		if !hasFill {
			fill = '0'
		}
		r = r[1:]
	}
	width := 0
	for len(r) > 0 && r[0] >= '0' && r[0] <= '9' {
		width = min(width*10+int(r[0]-'0'), 1<<20)
		r = r[1:]
	}
	if len(r) > 0 && (r[0] == ',' || r[0] == '_') {
		return "", errors.New("Cannot specify ',' or '_' with 's'.")
	}
	precision := -1
	if len(r) > 0 && r[0] == '.' {
		r = r[1:]
		if len(r) == 0 || r[0] < '0' || r[0] > '9' {
			return "", errors.New("Format specifier missing precision")
		}
		precision = 0
		for len(r) > 0 && r[0] >= '0' && r[0] <= '9' {
			precision = min(precision*10+int(r[0]-'0'), 1<<20)
			r = r[1:]
		}
	}
	if len(r) > 0 && r[0] == 's' {
		r = r[1:]
	}
	if len(r) > 0 {
		return "", fmt.Errorf("Unknown format code '%c' for object of type 'str'", r[0])
	}
	if align == '=' {
		return "", errors.New("'=' alignment not allowed in string format specifier")
	}
	text := []rune(v)
	if precision >= 0 && precision < len(text) {
		text = text[:precision]
	}
	pad := width - len(text)
	if pad <= 0 {
		return string(text), nil
	}
	left := 0
	switch align {
	case '>':
		left = pad
	case '^':
		left = pad / 2
	}
	f := string(fill)
	return strings.Repeat(f, left) + string(text) + strings.Repeat(f, pad-left), nil
}

// pyRepr returns the text s in quotes, with escapes, as repr of Python
// writes a string. With ascii, it also escapes each character that is
// not ASCII.
func pyRepr(s string, ascii bool) string {
	quote := byte('\'')
	if strings.Contains(s, "'") && !strings.Contains(s, "\"") {
		quote = '"'
	}
	var b strings.Builder
	b.WriteByte(quote)
	for _, r := range s {
		switch {
		case r == rune(quote) || r == '\\':
			b.WriteByte('\\')
			b.WriteRune(r)
		case r == '\t':
			b.WriteString(`\t`)
		case r == '\n':
			b.WriteString(`\n`)
		case r == '\r':
			b.WriteString(`\r`)
		case r < 0x20 || r == 0x7f:
			fmt.Fprintf(&b, `\x%02x`, r)
		case r < 0x7f:
			b.WriteRune(r)
		case !ascii && isPrintable(r):
			b.WriteRune(r)
		case r <= 0xff:
			fmt.Fprintf(&b, `\x%02x`, r)
		case r <= 0xffff:
			fmt.Fprintf(&b, `\u%04x`, r)
		default:
			fmt.Fprintf(&b, `\U%08x`, r)
		}
	}
	b.WriteByte(quote)
	return b.String()
}

// isPrintable reports whether repr writes the character r as it is: a
// character that is not a control, a format character, a separator other
// than the space, a surrogate, a private character or unassigned.
func isPrintable(r rune) bool {
	if r == ' ' {
		return true
	}
	if r == utf8.RuneError || !utf8.ValidRune(r) {
		return r == utf8.RuneError
	}
	return !unicode.In(r, unicode.Cc, unicode.Cf, unicode.Co, unicode.Cs, unicode.Zs, unicode.Zl, unicode.Zp) &&
		(unicode.In(r, unicode.L, unicode.M, unicode.N, unicode.P, unicode.S))
}
