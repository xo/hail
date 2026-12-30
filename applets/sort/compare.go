package sort

import (
	"bytes"
	"crypto/md5"
	"errors"
	"math/big"
	"strings"

	"github.com/xo/hail/applets/internal/vercmp"
	"github.com/xo/hail/internal/ldouble"
)

// comparer compares lines by the keys of the options.
type comparer struct {
	o *options
	// salt starts the hash of -R.
	salt []byte
}

// compare compares the lines a and b, without their ends. It returns a
// number below 0 when a sorts first, 0 when they are equal, and above 0
// otherwise. Lines with equal keys compare as bytes, last, unless -s or -u
// is given.
func (c *comparer) compare(a, b []byte) int {
	if r := c.keys(a, b); r != 0 || c.o.stable || c.o.unique {
		return r
	}
	r := bytes.Compare(a, b)
	if c.o.global.reverse {
		r = -r
	}
	return r
}

// floatKey is the number of a key of -g, as float reads it.
type floatKey struct {
	class int
	v     *big.Float
}

// compareSpans compares the lines a and b as compare does. sa and sb hold
// where each key of a and of b starts and ends, as sortBatch found them.
// fa and fb hold the number of each key of -g, or are nil.
func (c *comparer) compareSpans(a []byte, sa []int, fa []floatKey, b []byte, sb []int, fb []floatKey) int {
	for i, k := range c.o.keys {
		var r int
		if fa != nil && k.general && !k.random {
			r = compareFloats(fa[i], fb[i])
		} else {
			r = c.key(k, a[sa[2*i]:sa[2*i+1]], b[sb[2*i]:sb[2*i+1]])
		}
		if r != 0 {
			if k.reverse {
				return -r
			}
			return r
		}
	}
	if c.o.stable || c.o.unique {
		return 0
	}
	r := bytes.Compare(a, b)
	if c.o.global.reverse {
		r = -r
	}
	return r
}

// keys compares the lines a and b by their keys only.
func (c *comparer) keys(a, b []byte) int {
	for _, k := range c.o.keys {
		ka, kb := k.field(a, c.o.tab), k.field(b, c.o.tab)
		r := c.key(k, ka, kb)
		if r != 0 {
			if k.reverse {
				return -r
			}
			return r
		}
	}
	return 0
}

// key compares the keys a and b of the key k.
func (c *comparer) key(k *key, a, b []byte) int {
	switch {
	case k.random:
		if r := bytes.Compare(c.hash(k, a), c.hash(k, b)); r != 0 {
			return r
		}
		return text(k, a, b)
	case k.numeric:
		return compareNumbers(c.o.number(skipBlanks(a)), c.o.number(skipBlanks(b)))
	case k.human:
		a, b = c.o.number(skipBlanks(a)), c.o.number(skipBlanks(b))
		if d := unitOrder(a) - unitOrder(b); d != 0 {
			return d
		}
		return compareNumbers(a, b)
	case k.general:
		return compareFloats(c.o.float(a), c.o.float(b))
	case k.month:
		return month(a) - month(b)
	case k.version:
		return vercmp.Compare(a, b)
	}
	return text(k, a, b)
}

// hash returns the hash of -R of the key s, after the translations of k:
// the MD5 of the salt and then the key, as GNU sort gives in the C
// locale, so that one random source gives the order of GNU sort.
func (c *comparer) hash(k *key, s []byte) []byte {
	h := md5.New()
	h.Write(c.salt)
	if k.translate || k.dictionary || k.printable {
		s = filter(k, s)
	}
	h.Write(s)
	return h.Sum(nil)
}

// filter returns s with the characters that k ignores left out, and the
// rest translated.
func filter(k *key, s []byte) []byte {
	out := make([]byte, 0, len(s))
	for _, ch := range s {
		if ignored(k, ch) {
			continue
		}
		if k.translate {
			ch = upper(ch)
		}
		out = append(out, ch)
	}
	return out
}

// ignored reports whether k leaves out the character ch.
func ignored(k *key, ch byte) bool {
	switch {
	case k.dictionary:
		return !(isBlank(ch) || isAlnum(ch))
	case k.printable:
		return ch < 0x20 || ch > 0x7e
	}
	return false
}

// isAlnum reports whether ch is a letter or a digit in the C locale.
func isAlnum(ch byte) bool {
	return '0' <= ch && ch <= '9' || 'a' <= ch && ch <= 'z' || 'A' <= ch && ch <= 'Z'
}

// upper returns ch in upper case in the C locale.
func upper(ch byte) byte {
	if 'a' <= ch && ch <= 'z' {
		return ch - 'a' + 'A'
	}
	return ch
}

// text compares the keys a and b as text, with the translations of k.
func text(k *key, a, b []byte) int {
	if !k.translate && !k.dictionary && !k.printable {
		return bytes.Compare(a, b)
	}
	i, j := 0, 0
	for {
		for i < len(a) && ignored(k, a[i]) {
			i++
		}
		for j < len(b) && ignored(k, b[j]) {
			j++
		}
		if i == len(a) || j == len(b) {
			return (len(a) - i) - (len(b) - j)
		}
		ca, cb := a[i], b[j]
		if k.translate {
			ca, cb = upper(ca), upper(cb)
		}
		if ca != cb {
			return int(ca) - int(cb)
		}
		i++
		j++
	}
}

// skipBlanks returns s without blanks at its start.
func skipBlanks(s []byte) []byte {
	for len(s) > 0 && isBlank(s[0]) {
		s = s[1:]
	}
	return s
}

// number returns the key s of -n or -h in the form of the locale C. s starts at
// its number. In the locale of the options, a number can have the sign of the
// thousands between its digits, and a comma as the decimal sign.
//
// As in GNU sort, a sign of the thousands counts only when it is one byte, and
// it can stand anywhere before the decimal sign. A number with one that is not
// between two digits has no unit for -h.
func (o *options) number(s []byte) []byte {
	l := o.numbers
	sep := -1
	if len(l.Thousands) == 1 {
		sep = int(l.Thousands[0])
	}
	point := byte('.')
	if len(l.Point) == 1 {
		point = l.Point[0]
	}
	if point == '.' && sep < 0 {
		return s
	}
	i := 0
	if len(s) > 0 && s[0] == '-' {
		i++
	}
	for i < len(s) && isDigit(s[i]) {
		i++
	}
	if i == len(s) || s[i] != '.' && s[i] != point && int(s[i]) != sep {
		return s
	}
	out := append(make([]byte, 0, len(s)), s[:i]...)
	// digit is true after a digit, and bad after a sign of the thousands that is
	// not between two digits.
	digit, bad := i > 0 && isDigit(s[i-1]), false
	for ; i < len(s); i++ {
		if int(s[i]) == sep {
			bad = bad || !digit || i+1 == len(s) || !isDigit(s[i+1])
			digit = false
			continue
		}
		if !isDigit(s[i]) {
			break
		}
		out = append(out, s[i])
		digit = true
	}
	if i < len(s) && s[i] == point {
		out = append(out, '.')
		for i++; i < len(s) && isDigit(s[i]); i++ {
			out = append(out, s[i])
		}
	}
	if !bad && i < len(s) && s[i] != '.' {
		out = append(out, s[i])
	}
	return out
}

// isDigit reports whether ch is a digit.
func isDigit(ch byte) bool { return '0' <= ch && ch <= '9' }

// number is a number of -n, split into its parts.
type number struct {
	neg bool
	// whole holds the digits before the point, without leading zeros,
	// and frac the digits after it, without trailing zeros.
	whole, frac []byte
}

// parseNumber reads the number at the start of s, as -n reads it: an
// optional minus, digits, and a point with more digits. Anything else
// ends it, and no number is 0.
func parseNumber(s []byte) number {
	var n number
	if len(s) > 0 && s[0] == '-' {
		n.neg = true
		s = s[1:]
	}
	i := 0
	for i < len(s) && s[i] == '0' {
		i++
	}
	start := i
	for i < len(s) && '0' <= s[i] && s[i] <= '9' {
		i++
	}
	n.whole = s[start:i]
	if i < len(s) && s[i] == '.' {
		i++
		start = i
		for i < len(s) && '0' <= s[i] && s[i] <= '9' {
			i++
		}
		n.frac = bytes.TrimRight(s[start:i], "0")
	}
	if len(n.whole) == 0 && len(n.frac) == 0 {
		n.neg = false
	}
	return n
}

// compareNumbers compares the numbers at the start of a and b.
func compareNumbers(a, b []byte) int {
	na, nb := parseNumber(a), parseNumber(b)
	if na.neg != nb.neg {
		if na.neg {
			return -1
		}
		return 1
	}
	r := len(na.whole) - len(nb.whole)
	if r == 0 {
		r = bytes.Compare(na.whole, nb.whole)
	}
	if r == 0 {
		r = bytes.Compare(na.frac, nb.frac)
	}
	if na.neg {
		return -r
	}
	return r
}

// unitOrder returns the power of the suffix after the number at the start
// of s, for -h: 1 for K, 2 for M and so on, negative for a negative number.
func unitOrder(s []byte) int {
	neg := len(s) > 0 && s[0] == '-'
	if neg {
		s = s[1:]
	}
	i := 0
	zero := true
	for i < len(s) && '0' <= s[i] && s[i] <= '9' {
		zero = zero && s[i] == '0'
		i++
	}
	if i < len(s) && s[i] == '.' {
		i++
		for i < len(s) && '0' <= s[i] && s[i] <= '9' {
			zero = zero && s[i] == '0'
			i++
		}
	}
	if zero {
		// 0K is as small as 0.
		return 0
	}
	if i == 0 || i == len(s) || s[0] == '.' && i == 1 {
		return 0
	}
	order := strings.IndexByte("KMGTPEZYRQ", s[i]) + 1
	if s[i] == 'k' {
		order = 1
	}
	if neg {
		return -order
	}
	return order
}

// month returns the month at the start of s, from 1 for JAN to 12 for DEC,
// or 0.
func month(s []byte) int {
	s = skipBlanks(s)
	if len(s) < 3 {
		return 0
	}
	name := string([]byte{upper(s[0]), upper(s[1]), upper(s[2])})
	i := strings.Index("JANFEBMARAPRMAYJUNJULAUGSEPOCTNOVDEC", name)
	if i < 0 || i%3 != 0 {
		return 0
	}
	return i/3 + 1
}

// The classes of a value of -g, in their order.
const (
	classNone = iota
	classNaN
	classNumber
)

// float returns the number of the key s of -g, with the decimal sign of the
// locale. A sign of the thousands ends the number.
func (o *options) float(s []byte) floatKey {
	if o.numbers.Point != "" {
		s = []byte(o.numbers.Swap(string(s)))
	}
	var f floatKey
	f.class, f.v = float(s)
	return f
}

// float reads the number at the start of s as strtold reads it, and
// returns its class and its value.
func float(s []byte) (int, *big.Float) {
	p := floatPrefix(s)
	if p == "" {
		return classNone, nil
	}
	v, err := ldouble.Parse(p)
	switch {
	case errors.Is(err, ldouble.ErrNaN):
		return classNaN, nil
	case errors.Is(err, ldouble.ErrRange):
		neg := strings.HasPrefix(strings.TrimLeft(p, " \t\n\v\f\r"), "-")
		return classNumber, ldouble.New().SetInf(neg)
	case err != nil:
		return classNone, nil
	}
	return classNumber, v
}

// compareFloats compares the numbers of two keys as -g does: no number first,
// then NaN, then the numbers.
func compareFloats(x, y floatKey) int {
	if x.class != y.class || x.class != classNumber {
		return x.class - y.class
	}
	return x.v.Cmp(y.v)
}

// floatPrefix returns the longest start of s that strtold reads as a
// number, with the white space before it, or "".
func floatPrefix(s []byte) string {
	i := 0
	for i < len(s) && (s[i] == ' ' || '\t' <= s[i] && s[i] <= '\r') {
		i++
	}
	start := 0
	if i < len(s) && (s[i] == '+' || s[i] == '-') {
		i++
	}
	rest := strings.ToLower(string(s[i:min(len(s), i+8)]))
	switch {
	case strings.HasPrefix(rest, "infinity"):
		return string(s[start : i+8])
	case strings.HasPrefix(rest, "inf"):
		return string(s[start : i+3])
	case strings.HasPrefix(rest, "nan"):
		j := i + 3
		if j < len(s) && s[j] == '(' {
			k := j + 1
			for k < len(s) && (isAlnum(s[k]) || s[k] == '_') {
				k++
			}
			if k < len(s) && s[k] == ')' {
				j = k + 1
			}
		}
		return string(s[start:j])
	}
	isHex := func(c byte) bool { return isDigit(c) || 'a' <= c|0x20 && c|0x20 <= 'f' }
	digit, exp := isDigit, byte('e')
	if i+1 < len(s) && s[i] == '0' && s[i+1]|0x20 == 'x' {
		j := i + 2
		if j < len(s) && isHex(s[j]) || j+1 < len(s) && s[j] == '.' && isHex(s[j+1]) {
			i, digit, exp = j, isHex, 'p'
		}
	}
	n := 0
	for i < len(s) && digit(s[i]) {
		i++
		n++
	}
	if i < len(s) && s[i] == '.' {
		j := i + 1
		for j < len(s) && digit(s[j]) {
			j++
			n++
		}
		if n > 0 {
			i = j
		}
	}
	if n == 0 {
		return ""
	}
	if i < len(s) && s[i]|0x20 == exp {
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
	return string(s[start:i])
}
