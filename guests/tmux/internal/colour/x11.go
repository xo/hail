/*
 * Copyright (c) 2008 Nicholas Marriott <nicholas.marriott@gmail.com>
 * Copyright (c) 2016 Avi Halachmi <avihpit@yahoo.com>
 *
 * Permission to use, copy, modify, and distribute this software for any
 * purpose with or without fee is hereby granted, provided that the above
 * copyright notice and this permission notice appear in all copies.
 *
 * THE SOFTWARE IS PROVIDED "AS IS" AND THE AUTHOR DISCLAIMS ALL WARRANTIES
 * WITH REGARD TO THIS SOFTWARE INCLUDING ALL IMPLIED WARRANTIES OF
 * MERCHANTABILITY AND FITNESS. IN NO EVENT SHALL THE AUTHOR BE LIABLE FOR
 * ANY SPECIAL, DIRECT, INDIRECT, OR CONSEQUENTIAL DAMAGES OR ANY DAMAGES
 * WHATSOEVER RESULTING FROM LOSS OF MIND, USE, DATA OR PROFITS, WHETHER
 * IN AN ACTION OF CONTRACT, NEGLIGENCE OR OTHER TORTIOUS ACTION, ARISING
 * OUT OF OR IN CONNECTION WITH THE USE OR PERFORMANCE OF THIS SOFTWARE.
 */

// This file translates the reader of X11 colours in colour.c of tmux (D107). C
// tmux uses sscanf(3), so the scanner here reads what the one of glibc reads
// (D108).

package colour

import (
	"math"
	"strconv"
	"strings"
)

// ParseX11 returns the colour that s names in one of the forms of X11, such as
// rgb:ff/00/80, #ff0080, cmy:0/1/0.5 or a name. It reports false when there is
// no such colour.
func ParseX11(s string) (Colour, bool) {
	var v [3]uint32
	switch {
	case len(s) == 12 && scanInts(s, "rgb:", "/", 16, 2, &v),
		len(s) == 7 && scanInts(s, "#", "", 16, 2, &v),
		scanInts(s, "", ",", 10, math.MaxInt, &v):
		return RGB(uint8(v[0]), uint8(v[1]), uint8(v[2])), true
	case len(s) == 18 && scanInts(s, "rgb:", "/", 16, 4, &v),
		len(s) == 13 && scanInts(s, "#", "", 16, 4, &v):
		return RGB(uint8(v[0]>>8), uint8(v[1]>>8), uint8(v[2]>>8)), true
	}
	// The last one is black, which cmy does not have.
	var f [4]float64
	if (scanFloats(s, "cmyk:", f[:]) || scanFloats(s, "cmy:", f[:3])) && inUnit(f[:]) {
		part := func(v float64) uint8 { return uint8((1 - v) * (1 - f[3]) * 255) }
		return RGB(part(f[0]), part(f[1]), part(f[2])), true
	}
	return ByName(strings.Trim(s, " "))
}

func inUnit(list []float64) bool {
	for _, f := range list {
		// This is false for a value that is not a number.
		if !(f >= 0 && f <= 1) {
			return false
		}
	}
	return true
}

// scanInts reads three numbers of at most width characters, with a separator
// between them. It ignores what follows the last one.
func scanInts(s, prefix, separator string, base, width int, v *[3]uint32) bool {
	s, ok := strings.CutPrefix(s, prefix)
	for i := range v {
		if !ok {
			return false
		}
		if v[i], s, ok = scanInt(s, base, width); !ok {
			return false
		}
		if i < len(v)-1 {
			s, ok = strings.CutPrefix(s, separator)
		}
	}
	return true
}

func digit(c byte, base int) bool {
	return c >= '0' && c <= '9' || base == 16 && (c|0x20 >= 'a' && c|0x20 <= 'f')
}

func scanInt(s string, base, width int) (uint32, string, bool) {
	s = strings.TrimLeft(s, spaces)
	field, i := s[:min(len(s), width)], 0
	if i < len(field) && (field[i] == '-' || field[i] == '+') {
		i++
	}
	minus := i > 0 && field[0] == '-'
	start := i
	if base == 16 && len(field) >= i+2 && field[i] == '0' && field[i+1]|0x20 == 'x' {
		// Only the prefix is not a number.
		i += 2
		start = i
	}
	for i < len(field) && digit(field[i], base) {
		i++
	}
	if i == start {
		return 0, s, false
	}
	n, err := strconv.ParseInt(field[start:i], base, 64)
	if minus {
		n = -n
		if err != nil {
			n = math.MinInt64
		}
	}
	return uint32(n), s[i:], true
}

func scanFloats(s, prefix string, v []float64) bool {
	s, ok := strings.CutPrefix(s, prefix)
	for i := range v {
		if !ok {
			return false
		}
		if v[i], s, ok = scanFloat(s); !ok {
			return false
		}
		if i < len(v)-1 {
			s, ok = strings.CutPrefix(s, "/")
		}
	}
	return true
}

// scanFloat reads a number as %lf does. It never goes back, so 1e without an
// exponent is an error and not the number 1.
func scanFloat(s string) (float64, string, bool) {
	s = strings.TrimLeft(s, spaces)
	i := 0
	if s != "" && (s[0] == '-' || s[0] == '+') {
		i++
	}
	rest := lower(s[i:])
	if strings.HasPrefix(rest, "i") || strings.HasPrefix(rest, "n") {
		// The caller refuses these numbers, so the rest means nothing.
		return 0, s, false
	}
	base, exponent := 10, byte('e')
	if strings.HasPrefix(rest, "0x") {
		base, exponent = 16, 'p'
		i += 2
	}
	digits := 0
	run := func() {
		for i < len(s) && digit(s[i], base) {
			i++
			digits++
		}
	}
	run()
	if i < len(s) && s[i] == '.' {
		i++
		run()
	}
	if digits == 0 {
		return 0, s, false
	}
	number := s[:i]
	if i < len(s) && s[i]|0x20 == exponent {
		i++
		if i < len(s) && (s[i] == '-' || s[i] == '+') {
			i++
		}
		start := i
		for i < len(s) && digit(s[i], 10) {
			i++
		}
		if i == start {
			return 0, s, false
		}
		number = s[:i]
	} else if base == 16 {
		number += "p0"
	}
	// A number that is too large becomes infinite, as in C.
	f, _ := strconv.ParseFloat(number, 64)
	return f, s[i:], true
}
