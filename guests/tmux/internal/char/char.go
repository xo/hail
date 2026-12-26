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

// This file translates the parts of utf8.c of tmux that hold and read one
// character (D107).

// Package char holds the characters of tmux: what one cell shows, how many
// columns it takes and which characters share a cell.
//
// A [Data] is a character with all of its bytes. A [Char] is the same in 32
// bits, for a cell of a grid. The [Table] of a server holds the characters
// that do not fit in a Char, and the options that change a width (D102).
package char

import (
	"unicode/utf8"
)

// Size is the largest number of bytes in one cell.
const Size = 32

// Data is what one cell shows: a character and the characters that combine
// with it.
type Data struct {
	Bytes [Size]byte
	// Have counts the bytes that are read, and Size the bytes of the whole
	// character.
	Have, Size uint8
	// Width is the number of columns.
	Width uint8
}

// State is the result of a step in reading a character.
type State uint8

const (
	// More says that the character needs more bytes.
	More State = iota
	// Done says that the character is complete.
	Done
	// Invalid says that the bytes are not a character.
	Invalid
)

// invalidWidth marks a character with a wrong byte until its last byte.
const invalidWidth = 0xff

// OneByte returns the data of the byte c, which takes one column.
func OneByte(c byte) Data {
	return Data{Bytes: [Size]byte{c}, Have: 1, Size: 1, Width: 1}
}

// String returns the bytes of d.
func (d *Data) String() string {
	return string(d.bytes())
}

func (d *Data) bytes() []byte {
	return d.Bytes[:min(d.Size, Size)]
}

// Is reports whether d holds the bytes of s.
func (d *Data) Is(s string) bool {
	return string(d.bytes()) == s
}

// Open starts a character with its first byte. The result is More, or Invalid
// when no character of two or more bytes starts with c.
func (d *Data) Open(c byte) State {
	*d = Data{}
	switch {
	case c >= 0xc2 && c <= 0xdf:
		d.Size = 2
	case c >= 0xe0 && c <= 0xef:
		d.Size = 3
	case c >= 0xf0 && c <= 0xf4:
		d.Size = 4
	default:
		return Invalid
	}
	d.Bytes[0], d.Have = c, 1
	return More
}

// Append adds the next byte of a character that Open started. It gives the
// character its width with the last byte. A wrong byte makes the result
// Invalid only then, so the caller always reads the same number of bytes.
func (t *Table) Append(d *Data, c byte) State {
	if d.Have >= d.Size || d.Size > Size {
		panic("char: too many bytes for a character")
	}
	if c&0xc0 != 0x80 {
		d.Width = invalidWidth
	}
	d.Bytes[d.Have] = c
	d.Have++
	if d.Have != d.Size {
		return More
	}
	if d.Width == invalidWidth {
		return Invalid
	}
	r, ok := d.Rune()
	if !ok {
		return Invalid
	}
	d.Width = uint8(t.RuneWidth(r))
	return Done
}

// Read reads one character of two or more bytes from the start of s. It
// returns the number of its bytes, or 0 when there is no such character.
func (t *Table) Read(s string) (Data, int) {
	r, n := readRune(s)
	if n == 0 {
		return Data{}, 0
	}
	d := Data{Have: uint8(n), Size: uint8(n), Width: uint8(t.RuneWidth(r))}
	copy(d.Bytes[:], s[:n])
	return d, n
}

// readRune reads one character of two or more bytes from the start of s.
func readRune(s string) (rune, int) {
	if s == "" || s[0] < utf8.RuneSelf {
		return 0, 0
	}
	r, n := utf8.DecodeRuneInString(s)
	if n < 2 {
		return 0, 0
	}
	return r, n
}

// Rune returns the first codepoint of d.
func (d *Data) Rune() (rune, bool) {
	r, n := d.next(0)
	return r, n != 0
}

// next returns the codepoint at the byte i and the number of its bytes, which
// is 0 when there is none.
func (d *Data) next(i int) (rune, int) {
	b := d.bytes()
	if i >= len(b) {
		return 0, 0
	}
	r, n := utf8.DecodeRune(b[i:])
	if r == utf8.RuneError && n < 2 {
		return 0, 0
	}
	return r, n
}

// FromRune returns the data of the codepoint r. It reports false when r is not
// a character.
func (t *Table) FromRune(r rune) (Data, bool) {
	if !utf8.ValidRune(r) {
		return Data{}, false
	}
	var d Data
	n := utf8.EncodeRune(d.Bytes[:], r)
	d.Have, d.Size, d.Width = uint8(n), uint8(n), uint8(t.RuneWidth(r))
	return d, true
}

// HasSpace reports whether a codepoint of d is white space of Unicode.
func (d *Data) HasSpace() bool {
	for i := 0; ; {
		r, n := d.next(i)
		if n == 0 {
			return false
		}
		if isSpace(r) {
			return true
		}
		i += n
	}
}

func isSpace(r rune) bool {
	switch r {
	case '\t', '\n', '\v', '\f', '\r', ' ', 0x85, 0xa0, 0x1680, 0x2028, 0x2029, 0x202f, 0x205f, 0x3000:
		return true
	}
	return r >= 0x2000 && r <= 0x200a
}
