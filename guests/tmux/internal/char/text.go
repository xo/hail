/*
 * Copyright (c) 2008 Nicholas Marriott <nicholas.marriott@gmail.com>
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

// This file translates the parts of utf8.c of tmux that work on a text (D107).

package char

import (
	"strings"
)

// Escape returns s with the bytes that are not a character in the form of Vis.
func Escape(s string, flags VisFlags) string {
	dst := make([]byte, 0, len(s))
	for s != "" {
		if _, n := readRune(s); n > 0 {
			dst = append(dst, s[:n]...)
			s = s[n:]
			continue
		}
		var next byte
		if len(s) > 1 {
			next = s[1]
		}
		if flags&VisQuote != 0 && s[0] == '$' && len(s) > 1 {
			if next == '_' || next == '{' || next|0x20 >= 'a' && next|0x20 <= 'z' {
				dst = append(dst, '\\')
			}
			dst = append(dst, '$')
		} else {
			dst = Vis(dst, s[0], flags, next)
		}
		s = s[1:]
	}
	return string(dst)
}

// Valid reports whether s holds only characters, tabs and newlines.
func Valid(s string) bool {
	for s != "" {
		_, n := readRune(s)
		if n == 0 {
			if s[0] != '\t' && s[0] != '\n' && (s[0] < ' ' || s[0] > '~') {
				return false
			}
			n = 1
		}
		s = s[n:]
	}
	return true
}

// Sanitize returns s for a terminal without UTF-8. Every column of a character
// that is not printable ASCII becomes a low line.
func (t *Table) Sanitize(s string) string {
	dst := make([]byte, 0, len(s))
	for s != "" {
		d, n := t.Read(s)
		switch {
		case n > 0:
			for range d.Width {
				dst = append(dst, '_')
			}
			s = s[n:]
			continue
		case s[0] >= ' ' && s[0] <= '~':
			dst = append(dst, s[0])
		default:
			dst = append(dst, '_')
		}
		s = s[1:]
	}
	return string(dst)
}

// Width returns the number of columns of s. A control character and a byte that
// is not part of a character take none.
func (t *Table) Width(s string) int {
	total := 0
	for s != "" {
		d, n := t.Read(s)
		if n > 0 {
			s = t.JoinCluster(&d, s[n:])
			total += int(d.Width)
			continue
		}
		if s[0] >= ' ' && s[0] <= '~' {
			total++
		}
		s = s[1:]
	}
	return total
}

// PadRight returns s with spaces at its end up to the width.
func (t *Table) PadRight(s string, width int) string {
	return s + t.padding(s, width)
}

// PadLeft returns s with spaces at its start up to the width.
func (t *Table) PadLeft(s string, width int) string {
	return t.padding(s, width) + s
}

func (t *Table) padding(s string, width int) string {
	return strings.Repeat(" ", max(width-t.Width(s), 0))
}
