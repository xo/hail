package syntax

// This file is not a port. The tokenizer of brush reads characters of
// UTF-8, and fails on a byte that is not UTF-8. bash reads bytes, and in a
// locale of more than one byte a character, whose bytes after the first
// are never special. The tokenizer of hail reads runes, so a byte that is
// not UTF-8 and a character of Big5 each get a rune that stands for its
// bytes, and the tokenizer writes the bytes back into the token.

import (
	"unicode/utf8"

	"github.com/xo/hail/pattern"
)

const (
	// rawBase plus a byte of 0x80 or more is the rune of the byte, when
	// the byte starts no character. The runes 0xdc80 to 0xdcff are
	// surrogates, which no valid UTF-8 holds.
	rawBase = 0xdc00
	// big5Base plus the two bytes of a character of Big5, lead byte
	// first, is the rune of the character. The runes are past the last
	// code point of Unicode.
	big5Base = 0x110000
)

// rawChar returns the rune of the byte b, of 0x80 or more, that starts no
// character.
func rawChar(b byte) rune {
	return rawBase + rune(b)
}

// big5Char returns the rune of the character of Big5 whose bytes are lead
// and trail.
func big5Char(lead, trail byte) rune {
	return big5Base + rune(lead)<<8 + rune(trail)
}

// appendChar appends the bytes of the rune c, which the tokenizer read, to
// b.
func appendChar(b []byte, c rune) []byte {
	switch {
	case c >= rawBase+0x80 && c <= rawBase+0xff:
		return append(b, byte(c-rawBase))
	case c >= big5Base && c < big5Base+0x10000:
		return append(b, byte((c-big5Base)>>8), byte(c-big5Base))
	}
	return utf8.AppendRune(b, c)
}

// charLen returns the number of bytes of the rune c, which the tokenizer
// read.
func charLen(c rune) int {
	switch {
	case c >= rawBase+0x80 && c <= rawBase+0xff:
		return 1
	case c >= big5Base && c < big5Base+0x10000:
		return 2
	}
	return utf8.RuneLen(c)
}

// decodeChars returns the runes of s as the tokenizer reads them: the
// characters of Big5 with big5, and of UTF-8 otherwise, and a rune of its
// own for each byte that starts no character.
func decodeChars(s string, big5 bool) []rune {
	var chars []rune
	for i := 0; i < len(s); {
		c, size := decodeChar(s[i:], big5)
		chars = append(chars, c)
		i += size
	}
	return chars
}

// decodeChar returns the first rune of s, which is not empty, as
// decodeChars reads it, and its length.
func decodeChar(s string, big5 bool) (rune, int) {
	b := s[0]
	if b < utf8.RuneSelf {
		return rune(b), 1
	}
	if big5 {
		if _, size := pattern.DecodeRune(s, pattern.Big5); size == 2 {
			return big5Char(b, s[1]), 2
		}
		return rawChar(b), 1
	}
	c, size := utf8.DecodeRuneInString(s)
	if c == utf8.RuneError && size == 1 {
		return rawChar(b), 1
	}
	return c, size
}
