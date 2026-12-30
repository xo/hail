package od

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"math/big"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/xo/hail/internal/numeric"
)

// spec is one output format, such as x2 or fD.
type spec struct {
	// kind is a, c, d, f, o, u or x.
	kind byte
	// size is the number of bytes of one unit.
	size int
	// float is F, D, L, H or B for the kind f.
	float byte
	// z adds the printable characters at the end of each line.
	z bool
	// width is the width of one field.
	width int
	// pad is the number of spaces that each block of the line adds, so
	// that the fields of every format line up.
	pad int
	// numbers gives the decimal sign of the kind f.
	numbers numeric.Locale
}

// newSpec returns the format of the kind kind and the size size.
func newSpec(kind byte, size int, z bool) *spec {
	s := &spec{kind: kind, size: size, z: z}
	switch kind {
	case 'a', 'c':
		s.width = 3
	case 'o':
		s.width = (size*8 + 2) / 3
	case 'x':
		s.width = 2 * size
	case 'u':
		s.width = len(strconv.FormatUint(maxUint(size), 10))
	case 'd':
		s.width = len(strconv.FormatInt(-int64(maxUint(size)/2)-1, 10))
	}
	return s
}

// newFloat returns the floating point format of the kind k: F, D, L, H
// or B.
func newFloat(k byte, z bool) *spec {
	s := &spec{kind: 'f', float: k, z: z}
	switch k {
	case 'F':
		s.size, s.width = 4, 15
	case 'D':
		s.size, s.width = 8, 24
	case 'L':
		s.size, s.width = 16, 29
	case 'H', 'B':
		s.size, s.width = 2, 15
	}
	return s
}

// maxUint returns the largest unsigned number of size bytes.
func maxUint(size int) uint64 {
	if size >= 8 {
		return math.MaxUint64
	}
	return 1<<(8*size) - 1
}

// parseTypes parses the type string t of -t, which quote quotes in a
// message. It returns the message of a
// bad string.
func parseTypes(t string, quote func(string) string) ([]*spec, string) {
	var specs []*spec
	for i := 0; i < len(t); {
		c := t[i]
		i++
		var s *spec
		switch c {
		case 'a', 'c':
			s = newSpec(c, 1, false)
		case 'd', 'o', 'u', 'x':
			size := 4
			switch {
			case i < len(t) && t[i] >= '0' && t[i] <= '9':
				j := i
				for j < len(t) && t[j] >= '0' && t[j] <= '9' {
					j++
				}
				n, err := strconv.Atoi(t[i:j])
				if err != nil || n != 1 && n != 2 && n != 4 && n != 8 {
					return nil, fmt.Sprintf("invalid type string %s;\nthis system doesn't provide a %s-byte integral type", quote(t), t[i:j])
				}
				size, i = n, j
			case i < len(t) && strings.IndexByte("CSIL", t[i]) >= 0:
				size = map[byte]int{'C': 1, 'S': 2, 'I': 4, 'L': 8}[t[i]]
				i++
			}
			s = newSpec(c, size, false)
		case 'f':
			k := byte('D')
			switch {
			case i < len(t) && t[i] >= '0' && t[i] <= '9':
				j := i
				for j < len(t) && t[j] >= '0' && t[j] <= '9' {
					j++
				}
				switch t[i:j] {
				case "2":
					k = 'H'
				case "4":
					k = 'F'
				case "8":
					k = 'D'
				case "16":
					k = 'L'
				default:
					return nil, fmt.Sprintf("invalid type string %s;\nthis system doesn't provide a %s-byte floating point type", quote(t), t[i:j])
				}
				i = j
			case i < len(t) && strings.IndexByte("FDLHB", t[i]) >= 0:
				k = t[i]
				i++
			}
			s = newFloat(k, false)
		default:
			return nil, fmt.Sprintf("invalid character '%c' in type string %s", c, quote(t))
		}
		if i < len(t) && t[i] == 'z' {
			s.z = true
			i++
		}
		specs = append(specs, s)
	}
	return specs, ""
}

// layout computes the padding of each format, so that the fields of all
// formats line up under one another.
func (d *dumper) layout() {
	most := 0
	for _, s := range d.specs {
		most = max(most, (s.width+1)*(d.block/s.size))
	}
	for _, s := range d.specs {
		s.pad = most - (s.width+1)*(d.block/s.size)
	}
}

// line writes one line of each format for the bytes data at the offset
// off.
func (d *dumper) line(off uint64, data []byte) error {
	lead := ""
	if d.radix != 'n' {
		lead = d.addressText(off)
		if d.hasLbl {
			lead += " (" + d.addressText(off-d.skip+d.label) + ")"
		}
	}
	var b []byte
	for k, s := range d.specs {
		if k == 0 {
			b = append(b, lead...)
		} else {
			b = append(b, strings.Repeat(" ", len(lead))...)
		}
		start := len(b)
		per := d.block / s.size
		units := (len(data) + s.size - 1) / s.size
		unit := make([]byte, s.size)
		for u := range units {
			clear(unit)
			copy(unit, data[u*s.size:])
			// The padding of a block goes to its fields as GNU spreads
			// it: field j of n gets pad*(n-j)/n - pad*(n-j-1)/n.
			j := u % per
			extra := s.pad*(per-j)/per - s.pad*(per-j-1)/per
			b = append(b, ' ')
			for range extra {
				b = append(b, ' ')
			}
			b = d.field(b, s, unit)
		}
		if s.z {
			full := (d.width / d.block) * ((s.width+1)*per + s.pad)
			for len(b)-start < full {
				b = append(b, ' ')
			}
			b = append(b, "  >"...)
			for _, c := range data {
				if c < 0x20 || c >= 0x7f {
					c = '.'
				}
				b = append(b, c)
			}
			b = append(b, '<')
		}
		b = append(b, '\n')
	}
	_, err := d.out.Write(b)
	return err
}

// names holds the names of the control characters and the space for -t
// a, each in 4 bytes.
const names = "nul soh stx etx eot enq ack bel bs  ht  nl  vt  ff  cr  so  si  " +
	"dle dc1 dc2 dc3 dc4 nak syn etb can em  sub esc fs  gs  rs  us  sp  "

// field appends the field of the unit u in the format s to b.
func (d *dumper) field(b []byte, s *spec, u []byte) []byte {
	if d.big {
		for i, j := 0, len(u)-1; i < j; i, j = i+1, j-1 {
			u[i], u[j] = u[j], u[i]
		}
	}
	var v uint64
	switch s.size {
	case 1:
		v = uint64(u[0])
	case 2:
		v = uint64(binary.LittleEndian.Uint16(u))
	case 4:
		v = uint64(binary.LittleEndian.Uint32(u))
	case 8:
		v = binary.LittleEndian.Uint64(u)
	}
	// num holds the digits of an integer.
	var num [24]byte
	var text string
	switch s.kind {
	case 'a':
		c := u[0] & 0x7f
		switch {
		case int(c) < len(names)/4:
			text = strings.TrimRight(names[4*int(c):4*int(c)+4], " ")
		case c == 0x7f:
			text = "del"
		default:
			text = string(rune(c))
		}
	case 'c':
		c := u[0]
		switch {
		case c == 0:
			text = `\0`
		case c == '\a':
			text = `\a`
		case c == '\b':
			text = `\b`
		case c == '\f':
			text = `\f`
		case c == '\n':
			text = `\n`
		case c == '\r':
			text = `\r`
		case c == '\t':
			text = `\t`
		case c == '\v':
			text = `\v`
		case c >= 0x20 && c < 0x7f:
			text = string(rune(c))
		default:
			text = fmt.Sprintf("%03o", c)
		}
	case 'o':
		return appendPadded(b, strconv.AppendUint(num[:0], v, 8), s.width, '0')
	case 'x':
		return appendPadded(b, strconv.AppendUint(num[:0], v, 16), s.width, '0')
	case 'u':
		return appendPadded(b, strconv.AppendUint(num[:0], v, 10), s.width, ' ')
	case 'd':
		shift := 64 - 8*s.size
		return appendPadded(b, strconv.AppendInt(num[:0], int64(v<<shift)>>shift, 10), s.width, ' ')
	case 'f':
		switch s.float {
		case 'F':
			text = formatFloat(float64(math.Float32frombits(uint32(v))), 32)
		case 'D':
			text = formatFloat(math.Float64frombits(v), 64)
		case 'H':
			text = formatFloat(float64(halfToFloat(uint16(v))), 32)
		case 'B':
			text = formatFloat(float64(math.Float32frombits(uint32(v)<<16)), 32)
		case 'L':
			text = formatLong(u)
		}
		text = s.numbers.Swap(text)
	}
	return appendPadded(b, []byte(text), s.width, ' ')
}

// appendPadded appends text to b, after as many pad bytes as make it
// width characters wide, as fmt pads a value with a width.
func appendPadded(b, text []byte, width int, pad byte) []byte {
	for i := utf8.RuneCount(text); i < width; i++ {
		b = append(b, pad)
	}
	return append(b, text...)
}

// halfToFloat returns the half precision float h as a float32.
func halfToFloat(h uint16) float32 {
	sign := uint32(h>>15) << 31
	exp := int(h>>10) & 0x1f
	frac := uint32(h & 0x3ff)
	switch {
	case exp == 0x1f:
		return math.Float32frombits(sign | 0xff<<23 | frac<<13)
	case exp == 0 && frac == 0:
		return math.Float32frombits(sign)
	case exp == 0:
		v := float32(frac) / 1024 / 16384
		if sign != 0 {
			v = -v
		}
		return v
	}
	return math.Float32frombits(sign | uint32(exp-15+127)<<23 | frac<<13)
}

// formatFloat formats v as printf of C formats it with "%.*g", with the
// least precision from the digits of the type that reads back as v.
func formatFloat(v float64, bits int) string {
	switch {
	case math.IsNaN(v):
		if math.Signbit(v) {
			return "-nan"
		}
		return "nan"
	case math.IsInf(v, 1):
		return "inf"
	case math.IsInf(v, -1):
		return "-inf"
	}
	// gnulib starts from the digits of the type, or from 1 for a number
	// below the smallest normal one.
	lo, hi := 15, 17
	if bits == 32 {
		lo, hi = 6, 9
		if math.Abs(v) < 0x1p-126 {
			lo = 1
		}
	} else if math.Abs(v) < 0x1p-1022 {
		lo = 1
	}
	var s string
	for p := lo; p <= hi; p++ {
		s = gFormat(v, p)
		if back, err := strconv.ParseFloat(s, bits); err == nil && back == v {
			break
		}
	}
	return s
}

// gFormat formats v as "%.*g" of C with the precision p.
func gFormat(v float64, p int) string {
	e := strconv.FormatFloat(v, 'e', p-1, 64)
	mant, exps, _ := strings.Cut(e, "e")
	exp, _ := strconv.Atoi(exps)
	return gChoose(mant, exp, p, func(prec int) string {
		return strconv.FormatFloat(v, 'f', prec, 64)
	})
}

// gChoose picks the form of "%g" from the digits mant in the form d.ddd
// and the exponent exp: fixed through fixed, or with an exponent.
func gChoose(mant string, exp, p int, fixed func(prec int) string) string {
	if exp < -4 || exp >= p {
		if strings.Contains(mant, ".") {
			mant = strings.TrimRight(strings.TrimRight(mant, "0"), ".")
		}
		sign := "+"
		if exp < 0 {
			sign, exp = "-", -exp
		}
		return fmt.Sprintf("%se%s%02d", mant, sign, exp)
	}
	s := fixed(p - 1 - exp)
	if strings.Contains(s, ".") {
		s = strings.TrimRight(strings.TrimRight(s, "0"), ".")
	}
	return s
}

// formatLong formats the long double of x86, 80 bits in the first 10
// bytes of u, as formatFloat formats a double.
func formatLong(u []byte) string {
	mant := binary.LittleEndian.Uint64(u)
	se := binary.LittleEndian.Uint16(u[8:])
	neg := se>>15 != 0
	exp := int(se & 0x7fff)
	sign := ""
	if neg {
		sign = "-"
	}
	switch {
	case exp == 0x7fff && mant<<1 == 0:
		return sign + "inf"
	case exp == 0x7fff:
		return sign + "nan"
	case exp != 0 && mant>>63 == 0:
		// An unnormal number, which the processor refuses.
		return sign + "nan"
	case mant == 0:
		return sign + "0"
	}
	if exp == 0 {
		exp = 1
	}
	f := new(big.Float).SetPrec(64).SetMantExp(new(big.Float).SetPrec(64).SetUint64(mant), exp-16383-63)
	if neg {
		f.Neg(f)
	}
	lo := 18
	if f.MantExp(nil) < -16381 {
		lo = 1
	}
	var s string
	for p := lo; p <= 21; p++ {
		e := f.Text('e', p-1)
		m, exps, _ := strings.Cut(e, "e")
		x, _ := strconv.Atoi(exps)
		s = gChoose(m, x, p, func(prec int) string { return f.Text('f', prec) })
		back, _, err := big.ParseFloat(s, 10, 64, big.ToNearestEven)
		if err == nil && back.Cmp(f) == 0 {
			break
		}
	}
	return s
}

// The errors of a number of a flag.
var (
	errInvalid = errors.New("invalid number")
	errSuffix  = errors.New("invalid suffix")
	errRange   = errors.New("number too large")
)

// parseSize reads a number of bytes as GNU reads the value of -j, -N, -S
// and -w: decimal, octal after 0, or hexadecimal after 0x, with a suffix
// of a unit such as b, k, KB, MiB or G.
func parseSize(s string) (uint64, error) {
	t := strings.TrimLeft(s, " \t\n\v\f\r")
	if strings.HasPrefix(t, "-") {
		return 0, errInvalid
	}
	t = strings.TrimPrefix(t, "+")
	base := 10
	switch {
	case len(t) > 1 && t[0] == '0' && (t[1] == 'x' || t[1] == 'X'):
		if len(t) > 2 && hexDigit(t[2]) {
			base, t = 16, t[2:]
		}
	case len(t) > 0 && t[0] == '0':
		base = 8
	}
	i := 0
	for i < len(t) && digitOf(t[i], base) {
		i++
	}
	if i == 0 {
		return 0, errInvalid
	}
	n, err := strconv.ParseUint(t[:i], base, 64)
	overflow := err != nil || n > math.MaxInt64
	suffix := t[i:]
	if suffix != "" {
		mult, ok := unit(suffix)
		if !ok {
			return 0, errSuffix
		}
		if !overflow {
			hi, lo := bitsMul(n, mult)
			overflow = hi != 0
			n = lo
		}
	}
	if overflow {
		return 0, errRange
	}
	return n, nil
}

// bitsMul returns the product of a and b in two words.
func bitsMul(a, b uint64) (uint64, uint64) {
	if a == 0 || b == 0 {
		return 0, 0
	}
	p := a * b
	if p/b != a {
		return 1, p
	}
	return 0, p
}

// unit returns the multiplier of the suffix s.
func unit(s string) (uint64, bool) {
	if s == "b" {
		return 512, true
	}
	i := strings.IndexByte("kKmMGTPEZYRQ", s[0])
	if i < 0 {
		return 0, false
	}
	power := map[byte]int{'k': 1, 'K': 1, 'm': 2, 'M': 2, 'G': 3, 'T': 4, 'P': 5, 'E': 6, 'Z': 7, 'Y': 8, 'R': 9, 'Q': 10}[s[0]]
	var base uint64
	switch s[1:] {
	case "":
		base = 1024
	case "B":
		base = 1000
	case "iB":
		base = 1024
	default:
		return 0, false
	}
	m := uint64(1)
	for range power {
		hi, lo := bitsMul(m, base)
		if hi != 0 {
			return math.MaxUint64, true
		}
		m = lo
	}
	return m, true
}

// hexDigit reports whether c is a hexadecimal digit.
func hexDigit(c byte) bool {
	return digitOf(c, 16)
}

// digitOf reports whether c is a digit of the base base.
func digitOf(c byte, base int) bool {
	switch {
	case c >= '0' && c <= '9':
		return int(c-'0') < base
	case base == 16 && (c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F'):
		return true
	}
	return false
}

// parseOffset reads an old offset operand: [+]OFFSET[.][b], octal, or
// decimal with the dot, or hexadecimal after 0x. b multiplies by 512.
func parseOffset(s string) (uint64, bool) {
	t := strings.TrimPrefix(s, "+")
	base := 8
	if len(t) > 1 && t[0] == '0' && (t[1] == 'x' || t[1] == 'X') {
		base, t = 16, t[2:]
	}
	mult := uint64(1)
	if base == 8 {
		if r, ok := strings.CutSuffix(t, "b"); ok {
			t, mult = r, 512
		}
		if r, ok := strings.CutSuffix(t, "."); ok {
			t, base = r, 10
		}
	}
	if t == "" {
		return 0, false
	}
	for i := range len(t) {
		if !digitOf(t[i], base) {
			return 0, false
		}
	}
	n, err := strconv.ParseUint(t, base, 64)
	if err != nil {
		return 0, false
	}
	hi, lo := bitsMul(n, mult)
	return lo, hi == 0
}
