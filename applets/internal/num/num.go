// Package num reads the counts and sizes that the GNU programs take, such
// as "10", "2K", "1MB" and "3MiB", as the GNU programs read them with
// xstrtoumax of gnulib. The rules come from what GNU coreutils 9.13 does.
// No code of GNU is in it. [Human] writes a size as procps-ng does.
package num

import (
	"errors"
	"math"
	"math/bits"
	"strconv"
	"strings"
)

// The errors of [Parse].
var (
	// ErrInvalid is a value that is not a number, or that has a suffix
	// that the caller does not allow.
	ErrInvalid = errors.New("invalid number")
	// ErrOverflow is a number that does not fit in 64 bits. [Parse]
	// returns math.MaxUint64 with it.
	ErrOverflow = errors.New("number too large")
)

// Suffixes that the callers commonly allow. A '0' in a set of suffixes
// allows "B" and "iB" after a letter of a power, as in "1kB" for 1000 and
// "1KiB" for 1024.
const (
	// Size is the set that head, tail and split take.
	Size = "bkKmMGTPEZYRQ0"
	// All is every suffix that GNU knows.
	All = "bcBwkKmMgGtTpPeEzZyYrRqQ0"
)

// power returns the power of the base for the letter c of a suffix, such
// as 1 for k and 2 for M, or 0.
func power(c byte) int {
	return strings.IndexByte("kmgtpezyrq", c|0x20) + 1
}

// Parse reads s as a count in base 10, as xstrtoumax reads it. It takes
// white space at the start, an optional '+', the digits and a suffix.
// suffixes holds the letters that the caller allows. The suffix b is 512,
// c is 1, w is 2, B is 1024, and each letter of a power, such as K or M,
// is a power of 1024. With '0' in suffixes, "B" after that letter makes it
// a power of 1000, as does "D", and "iB" keeps it a power of 1024. Without
// digits, the suffix alone counts 1 of it: "K" is 1024.
func Parse(s, suffixes string) (uint64, error) {
	return parse(s, suffixes, false)
}

// ParseC is as [Parse], but it reads the digits after 0x in base 16, and
// those after 0 in base 8, as strtoumax does with the base 0.
func ParseC(s, suffixes string) (uint64, error) {
	return parse(s, suffixes, true)
}

// digit returns the value of the digit c, or 16.
func digit(c byte) uint64 {
	switch {
	case '0' <= c && c <= '9':
		return uint64(c - '0')
	case 'a' <= c|0x20 && c|0x20 <= 'f':
		return uint64(c|0x20-'a') + 10
	}
	return 16
}

// parse reads s for Parse, and for ParseC when prefix is true.
func parse(s, suffixes string, prefix bool) (uint64, error) {
	i := 0
	for i < len(s) && isSpace(s[i]) {
		i++
	}
	if i < len(s) && s[i] == '-' {
		return 0, ErrInvalid
	}
	if i < len(s) && s[i] == '+' {
		i++
	}
	base := uint64(10)
	if prefix && i < len(s) && s[i] == '0' {
		base = 8
		if i+2 < len(s) && s[i+1]|0x20 == 'x' && digit(s[i+2]) < 16 {
			base = 16
			i += 2
		}
	}
	start := i
	var v uint64
	over := false
	for i < len(s) && digit(s[i]) < base {
		d := digit(s[i])
		hi, lo := bits.Mul64(v, base)
		lo, carry := bits.Add64(lo, d, 0)
		if hi != 0 || carry != 0 {
			over = true
		}
		v = lo
		i++
	}
	rest := s[i:]
	if i == start {
		// Without digits, a suffix that the caller allows counts 1.
		if rest == "" || strings.IndexByte(suffixes, rest[0]) < 0 {
			return 0, ErrInvalid
		}
		v = 1
	}
	if rest != "" {
		m, big, ok := multiplier(rest, suffixes)
		if !ok {
			return 0, ErrInvalid
		}
		hi, lo := bits.Mul64(v, m)
		if hi != 0 || big && v != 0 {
			over = true
		}
		v = lo
	}
	if over {
		return math.MaxUint64, ErrOverflow
	}
	return v, nil
}

// multiplier returns the factor of the suffix s, whether the factor is too
// large for 64 bits, and false when s is not a suffix of the set suffixes.
func multiplier(s, suffixes string) (m uint64, big, ok bool) {
	c := s[0]
	if strings.IndexByte(suffixes, c) < 0 || c == '0' {
		return 0, false, false
	}
	base := uint64(1024)
	n := 1
	if strings.IndexByte(suffixes, '0') >= 0 && len(s) > 1 {
		switch {
		case s[1:] == "iB":
			n = 3
		case s[1:] == "B" || s[1:] == "D":
			base, n = 1000, 2
		}
	}
	if len(s) != n {
		return 0, false, false
	}
	switch c {
	case 'b':
		return 512, false, true
	case 'B':
		return 1024, false, true
	case 'c':
		return 1, false, true
	case 'w':
		return 2, false, true
	}
	p := power(c)
	if p == 0 {
		return 0, false, false
	}
	m = 1
	for range p {
		hi, lo := bits.Mul64(m, base)
		if hi != 0 {
			return 0, true, true
		}
		m = lo
	}
	return m, false, true
}

// isSpace reports whether c is white space in the C locale.
func isSpace(c byte) bool {
	return c == ' ' || '\t' <= c && c <= '\r'
}

// Human returns bytes as procps-ng writes a size for people: in the smallest
// unit in which the number takes at most three characters, with a decimal when
// that fits. The units are powers of 1024, such as Ki, or with si of 1000,
// such as k.
func Human(bytes uint64, si bool) string {
	base := 1024.0
	units := []string{"Ki", "Mi", "Gi", "Ti", "Pi", "Ei"}
	if si {
		base = 1000
		units = []string{"k", "M", "G", "T", "P", "E"}
	}
	const width = 3
	if s := strconv.FormatUint(bytes, 10); len(s) <= width {
		return s + "B"
	}
	v := float64(bytes)
	s := ""
	for _, u := range units {
		v /= base
		if s = strconv.FormatFloat(v, 'f', 1, 64); len(s) <= width {
			return s + u
		}
		if s = strconv.FormatInt(int64(v), 10); len(s) <= width {
			return s + u
		}
	}
	return s + units[len(units)-1]
}
