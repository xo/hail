package jq

import (
	"encoding/json"
	"math"
	"math/big"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

// The kinds of value, in the order of the colors of JQ_COLORS: null,
// false, true, numbers, strings, arrays, objects and the keys of objects.
const (
	kindNull = iota
	kindFalse
	kindTrue
	kindNumber
	kindString
	kindArray
	kindObject
	kindKey
	kinds
)

// defaultColors holds the colors of jq 1.8.
var defaultColors = [kinds]string{"0;90", "0;39", "0;39", "0;39", "0;32", "1;39", "1;39", "1;34"}

// palette holds the escape sequence of each kind of value.
type palette [kinds]string

// newPalette returns the colors that the value env of JQ_COLORS sets, as
// jq_set_colors of jq 1.8 reads them. ok is false when env holds a
// character other than a digit, ';' or ':', and the colors are then the
// default.
func newPalette(env string, set bool) (palette, bool) {
	var p palette
	for i, c := range defaultColors {
		p[i] = "\x1b[" + c + "m"
	}
	if !set || env == "" {
		return p, true
	}
	// jq reads at most eight colors, and ignores what follows the
	// eighth.
	var codes []string
	rest := env
	for {
		n := strings.IndexFunc(rest, func(r rune) bool {
			return !(r >= '0' && r <= '9' || r == ';')
		})
		if n < 0 {
			n = len(rest)
		}
		codes = append(codes, rest[:n])
		rest = rest[n:]
		if rest == "" || len(codes) >= kinds {
			break
		}
		if rest[0] != ':' {
			return p, false
		}
		rest = rest[1:]
	}
	// An empty last color is left out, as in "0:".
	if codes[len(codes)-1] == "" && len(codes) < kinds {
		codes = codes[:len(codes)-1]
	}
	for i, c := range codes {
		p[i] = "\x1b[" + c + "m"
	}
	return p, true
}

// colorReset ends a color.
const colorReset = "\x1b[0m"

// printer writes values as jq_dump of jq writes them.
type printer struct {
	pretty bool
	tab    bool
	indent int
	ascii  bool
	// colors is nil for output without color.
	colors *palette
}

// write appends the value v to b.
func (p *printer) write(b []byte, v any) []byte {
	return p.term(b, v, 0)
}

// term appends the value v at the depth depth to b, as jv_dump_term does.
func (p *printer) term(b []byte, v any, depth int) []byte {
	color := ""
	if p.colors != nil {
		color = p.colors[kindOf(v)]
		b = append(b, color...)
	}
	switch v := v.(type) {
	case nil:
		b = append(b, "null"...)
	case bool:
		if v {
			b = append(b, "true"...)
		} else {
			b = append(b, "false"...)
		}
	case int:
		b = strconv.AppendInt(b, int64(v), 10)
	case float64:
		if math.IsNaN(v) {
			// jq prints NaN as null, in the color of null inside the
			// color of a number.
			b = p.term(b, nil, depth)
			break
		}
		b = appendFloat(b, v)
	case *big.Int:
		b = v.Append(b, 10)
	case json.Number:
		b = appendLiteral(b, string(v))
	case string:
		b = appendString(b, v, p.ascii)
	case []any:
		if len(v) == 0 {
			b = append(b, "[]"...)
			break
		}
		b = append(b, '[')
		for i, x := range v {
			if i > 0 {
				b = append(b, color...)
				b = append(b, ',')
			}
			if color != "" {
				b = append(b, colorReset...)
			}
			b = p.newline(b, depth+1)
			b = p.term(b, x, depth+1)
		}
		b = p.newline(b, depth)
		b = append(b, color...)
		b = append(b, ']')
	case map[string]any:
		if len(v) == 0 {
			b = append(b, "{}"...)
			break
		}
		b = append(b, '{')
		keys := make([]string, 0, len(v))
		for k := range v {
			keys = append(keys, k)
		}
		slices.Sort(keys)
		for i, k := range keys {
			if i > 0 {
				b = append(b, color...)
				b = append(b, ',')
			}
			if color != "" {
				b = append(b, colorReset...)
			}
			b = p.newline(b, depth+1)
			if color != "" {
				b = append(b, p.colors[kindKey]...)
			}
			b = appendString(b, k, p.ascii)
			if color != "" {
				b = append(b, colorReset...)
				b = append(b, color...)
			}
			b = append(b, ':')
			if color != "" {
				b = append(b, colorReset...)
			}
			if p.pretty {
				b = append(b, ' ')
			}
			b = p.term(b, v[k], depth+1)
		}
		b = p.newline(b, depth)
		b = append(b, color...)
		b = append(b, '}')
	default:
		b = append(b, "null"...)
	}
	if color != "" {
		b = append(b, colorReset...)
	}
	return b
}

// newline appends a newline and the indent of the depth depth, when the
// output is pretty.
func (p *printer) newline(b []byte, depth int) []byte {
	if !p.pretty {
		return b
	}
	b = append(b, '\n')
	if p.tab {
		for range depth {
			b = append(b, '\t')
		}
		return b
	}
	for range depth * p.indent {
		b = append(b, ' ')
	}
	return b
}

// kindOf returns the kind of the value v, for its color.
func kindOf(v any) int {
	switch v := v.(type) {
	case nil:
		return kindNull
	case bool:
		if v {
			return kindTrue
		}
		return kindFalse
	case string:
		return kindString
	case []any:
		return kindArray
	case map[string]any:
		return kindObject
	}
	return kindNumber
}

// appendString appends the string s as JSON, as jvp_dump_string of jq
// writes it. With ascii, it escapes each character outside ASCII. A byte
// that is not UTF-8 is the replacement character, as in a string of jq.
func appendString(b []byte, s string, ascii bool) []byte {
	const hex = "0123456789abcdef"
	b = append(b, '"')
	for i := 0; i < len(s); {
		c, size := utf8.DecodeRuneInString(s[i:])
		i += size
		switch {
		case c == '"' || c == '\\':
			b = append(b, '\\', byte(c))
		case c >= 0x20 && c <= 0x7e:
			b = append(b, byte(c))
		case c == '\b':
			b = append(b, '\\', 'b')
		case c == '\t':
			b = append(b, '\\', 't')
		case c == '\r':
			b = append(b, '\\', 'r')
		case c == '\n':
			b = append(b, '\\', 'n')
		case c == '\f':
			b = append(b, '\\', 'f')
		case c < 0x20 || c == 0x7f || ascii:
			if c > 0xffff {
				c -= 0x10000
				hi, lo := 0xd800|(c>>10)&0x3ff, 0xdc00|c&0x3ff
				b = append(b, '\\', 'u', hex[hi>>12], hex[hi>>8&15], hex[hi>>4&15], hex[hi&15])
				b = append(b, '\\', 'u', hex[lo>>12], hex[lo>>8&15], hex[lo>>4&15], hex[lo&15])
				break
			}
			b = append(b, '\\', 'u', hex[c>>12], hex[c>>8&15], hex[c>>4&15], hex[c&15])
		default:
			b = utf8.AppendRune(b, c)
		}
	}
	return append(b, '"')
}

// appendFloat appends the number f as jvp_dtoa_fmt of jq writes it: the
// shortest digits that read back as f, with an exponent of at least two
// digits when the point is far from the digits. NaN is null, and an
// infinity is the largest number of its sign.
func appendFloat(b []byte, f float64) []byte {
	if math.IsNaN(f) {
		return append(b, "null"...)
	}
	f = max(min(f, math.MaxFloat64), -math.MaxFloat64)
	if f == 0 {
		if math.Signbit(f) {
			return append(b, "-0"...)
		}
		return append(b, '0')
	}
	// strconv gives the shortest digits, as d.ddde±x.
	e := strconv.FormatFloat(f, 'e', -1, 64)
	if e[0] == '-' {
		b = append(b, '-')
		e = e[1:]
	}
	mant, exp, _ := strings.Cut(e, "e")
	digits := strings.Replace(mant, ".", "", 1)
	x, _ := strconv.Atoi(exp)
	// decpt is the place of the point after the first digit, as dtoa
	// gives it.
	decpt := x + 1
	switch {
	case decpt <= -4 || decpt > len(digits)+15:
		b = append(b, digits[0])
		if len(digits) > 1 {
			b = append(b, '.')
			b = append(b, digits[1:]...)
		}
		b = append(b, 'e')
		x = decpt - 1
		if x < 0 {
			b = append(b, '-')
			x = -x
		} else {
			b = append(b, '+')
		}
		if x < 10 {
			b = append(b, '0')
		}
		return strconv.AppendInt(b, int64(x), 10)
	case decpt <= 0:
		b = append(b, "0."...)
		for ; decpt < 0; decpt++ {
			b = append(b, '0')
		}
		return append(b, digits...)
	}
	if decpt >= len(digits) {
		b = append(b, digits...)
		for range decpt - len(digits) {
			b = append(b, '0')
		}
		return b
	}
	b = append(b, digits[:decpt]...)
	b = append(b, '.')
	return append(b, digits[decpt:]...)
}

// appendLiteral appends the number of the input lit, which jq 1.8 keeps as
// a decimal number and prints as the decNumber library prints it: with
// the digits of the input, and with an exponent when the point is far
// from them, as 1E+2 for 1e2.
func appendLiteral(b []byte, lit string) []byte {
	s := lit
	neg := strings.HasPrefix(s, "-")
	s = strings.TrimPrefix(s, "-")
	mant, exp, hasExp := strings.Cut(strings.ToLower(s), "e")
	x := 0
	if hasExp {
		n, err := strconv.Atoi(exp)
		if err != nil {
			// An exponent that does not fit: keep the text.
			return append(b, lit...)
		}
		x = n
	}
	intPart, frac, _ := strings.Cut(mant, ".")
	coef := strings.TrimLeft(intPart+frac, "0")
	if coef == "" {
		coef = "0"
	}
	x -= len(frac)
	if neg {
		b = append(b, '-')
	}
	adjusted := x + len(coef) - 1
	if x <= 0 && adjusted >= -6 {
		if x == 0 {
			return append(b, coef...)
		}
		point := len(coef) + x
		if point <= 0 {
			b = append(b, "0."...)
			for range -point {
				b = append(b, '0')
			}
			return append(b, coef...)
		}
		b = append(b, coef[:point]...)
		b = append(b, '.')
		return append(b, coef[point:]...)
	}
	b = append(b, coef[0])
	if len(coef) > 1 {
		b = append(b, '.')
		b = append(b, coef[1:]...)
	}
	b = append(b, 'E')
	if adjusted >= 0 {
		b = append(b, '+')
	}
	return strconv.AppendInt(b, int64(adjusted), 10)
}
