/*
 * Copyright (c) 2007 Nicholas Marriott <nicholas.marriott@gmail.com>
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

// This file translates the helpers for text of input.c of tmux (D107).

package input

import (
	"math"
	"strings"

	"github.com/xo/hail/guests/tmux/internal/char"
)

// spaces holds the white space of C.
const spaces = " \t\n\v\f\r"

// clean returns a text of the program in a form that a terminal can show and
// that a format does not run. It reports false when s is not UTF-8 (clean_name
// with CLEAN_UNTRUSTED).
func clean(s string) (string, bool) {
	if !char.Valid(s) {
		return "", false
	}
	s = strings.ReplaceAll(s, "#(", "_(")
	return char.Escape(s, char.VisOctal|char.VisCStyle|char.VisTab|char.VisNewline), true
}

// integer reads a number at the start of s as strtol does. Without one, it
// returns 0 and s.
func integer(s string) (n int64, rest string) {
	t := strings.TrimLeft(s, spaces)
	negative := strings.HasPrefix(t, "-")
	if negative || strings.HasPrefix(t, "+") {
		t = t[1:]
	}
	i := 0
	for ; i < len(t) && t[i] >= '0' && t[i] <= '9'; i++ {
		// Every number that is too large is the same for the callers.
		if n < math.MaxInt32 {
			n = n*10 + int64(t[i]-'0')
		}
	}
	if i == 0 {
		return 0, s
	}
	if negative {
		n = -n
	}
	return n, t[i:]
}

func isAlnum(c byte) bool {
	return c >= '0' && c <= '9' || c|0x20 >= 'a' && c|0x20 <= 'z'
}

// hexDigit returns the value of a hexadecimal digit, or -1.
func hexDigit(c byte) int {
	switch {
	case c >= '0' && c <= '9':
		return int(c - '0')
	case c|0x20 >= 'a' && c|0x20 <= 'f':
		return int(c|0x20-'a') + 10
	}
	return -1
}

// digit64 returns the value of a character of base64, or -1.
func digit64(c byte) int {
	switch {
	case c >= 'A' && c <= 'Z':
		return int(c - 'A')
	case c >= 'a' && c <= 'z':
		return int(c-'a') + 26
	case c >= '0' && c <= '9':
		return int(c-'0') + 52
	case c == '+':
		return 62
	case c == '/':
		return 63
	}
	return -1
}

// decode64 reads base64 as b64_pton of the C library does: it skips white space,
// needs the padding, and wants the bits that are left over to be 0.
func decode64(s string) ([]byte, bool) {
	b := make([]byte, 0, len(s)/4*3+3)
	bits, n := uint32(0), 0
	i := 0
	for ; i < len(s) && s[i] != '='; i++ {
		if strings.IndexByte(spaces, s[i]) >= 0 {
			continue
		}
		v := digit64(s[i])
		if v < 0 {
			return nil, false
		}
		bits = bits<<6 | uint32(v)
		if n++; n%4 != 1 {
			b = append(b, byte(bits>>(6-2*((n-1)%4))))
		}
	}
	rest := strings.Map(func(r rune) rune {
		if strings.ContainsRune(spaces, r) {
			return -1
		}
		return r
	}, s[i:])
	switch n % 4 {
	case 0:
		return b, rest == ""
	case 2:
		return b, rest == "==" && bits&0xf == 0
	case 3:
		return b, rest == "=" && bits&3 == 0
	}
	return nil, false
}
