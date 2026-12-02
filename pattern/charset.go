package pattern

// This file reads and writes the characters of a locale: bytes in the C
// locale, UTF-8, and Big5, as glibc has them in the locale zh_TW.big5. A
// character of Big5 is one byte from 0x00 to 0x80, or a lead byte from
// 0xa1 to 0xf9 and a trail byte from 0x40 to 0x7e or from 0xa1 to 0xfe.
// A trail byte can be an ASCII character, such as "\" in the Greek alpha,
// 0xa3 0x5c. So a reader of Big5 must take the characters in turn from
// the start of the text.

import (
	"slices"
	"strings"
	"sync"
	"unicode/utf8"
)

// charMode returns the bit of mode that selects the characters: UTF8,
// Big5, or 0 for bytes. UTF8 wins when both are set.
func (m Mode) charMode() Mode {
	switch {
	case m&UTF8 != 0:
		return UTF8
	case m&Big5 != 0:
		return Big5
	}
	return 0
}

// DecodeRune returns the first character of s and its length in bytes,
// as the characters of mode read it: UTF-8 with [UTF8], Big5 with [Big5],
// and one byte otherwise, which is its own code. A byte that starts no
// valid character gives utf8.RuneError and 1, as does an empty s. A
// character of Big5 gives its Unicode code point.
func DecodeRune(s string, mode Mode) (rune, int) {
	if s == "" {
		return utf8.RuneError, 0
	}
	switch mode.charMode() {
	case UTF8:
		return utf8.DecodeRuneInString(s)
	case Big5:
		return decodeBig5(s)
	}
	return rune(s[0]), 1
}

// decodeBig5 returns the first character of s, which is not empty, as
// Big5 reads it, and its length.
func decodeBig5(s string) (rune, int) {
	b := s[0]
	if b <= 0x80 {
		return rune(b), 1
	}
	if b < 0xa1 || b > 0xf9 || len(s) < 2 {
		return utf8.RuneError, 1
	}
	t := s[1]
	var i int
	switch {
	case t >= 0x40 && t <= 0x7e:
		i = int(t) - 0x40
	case t >= 0xa1 && t <= 0xfe:
		i = int(t) - 0xa1 + 63
	default:
		return utf8.RuneError, 1
	}
	u := big5Table[(int(b)-0xa1)*157+i]
	if u == 0 {
		return utf8.RuneError, 1
	}
	return rune(u), 2
}

// ValidString reports whether s is a sequence of valid characters of
// mode. Any s is valid as bytes.
func ValidString(s string, mode Mode) bool {
	switch mode.charMode() {
	case UTF8:
		return utf8.ValidString(s)
	case Big5:
		for i := 0; i < len(s); {
			if s[i] < utf8.RuneSelf {
				i++
				continue
			}
			r, size := decodeBig5(s[i:])
			if r == utf8.RuneError && size == 1 {
				return false
			}
			i += size
		}
	}
	return true
}

// RuneCount returns the number of characters of s, as mode reads them. A
// byte that starts no valid character counts as one.
func RuneCount(s string, mode Mode) int {
	switch mode.charMode() {
	case UTF8:
		return utf8.RuneCountInString(s)
	case Big5:
		n := 0
		for i := 0; i < len(s); n++ {
			_, size := decodeBig5(s[i:])
			i += size
		}
		return n
	}
	return len(s)
}

// AppendRune appends the character r to b as mode writes it, and reports
// whether mode has a character for r. As bytes, only ASCII characters can
// be written, as in the C locale of glibc.
func AppendRune(b []byte, r rune, mode Mode) ([]byte, bool) {
	switch mode.charMode() {
	case UTF8:
		if !utf8.ValidRune(r) {
			return b, false
		}
		return utf8.AppendRune(b, r), true
	case Big5:
		if r >= 0 && r <= 0x80 {
			return append(b, byte(r)), true
		}
		code, ok := big5Code(r)
		if !ok {
			return b, false
		}
		return append(b, byte(code>>8), byte(code)), true
	}
	if r >= 0 && r < utf8.RuneSelf {
		return append(b, byte(r)), true
	}
	return b, false
}

// big5Encode holds the characters of Big5 sorted by their code points:
// the code point in the high 16 bits, and the code of Big5 in the low 16
// bits. big5Once fills it.
var (
	big5Encode []uint32
	big5Once   sync.Once
)

// big5Preferred holds the code of Big5 that wcrtomb of glibc writes for
// a code point that two codes of Big5 stand for.
var big5Preferred = map[rune]uint16{
	0x2550: 0xa2a4, 0x255e: 0xa2a5, 0x2561: 0xa2a7, 0x256a: 0xa2a6,
	0x256d: 0xa27e, 0x256e: 0xa2a1, 0x256f: 0xa2a3, 0x2570: 0xa2a2,
	0x5341: 0xa451, 0x5345: 0xa4ca,
}

// big5Code returns the code of Big5 of the code point r.
func big5Code(r rune) (uint16, bool) {
	if code, ok := big5Preferred[r]; ok {
		return code, true
	}
	if r <= 0 || r > 0xffff {
		return 0, false
	}
	big5Once.Do(func() {
		big5Encode = make([]uint32, 0, len(big5Table))
		for i, u := range big5Table {
			if u == 0 {
				continue
			}
			t := i % 157
			trail := 0x40 + t
			if t >= 63 {
				trail = 0xa1 + t - 63
			}
			code := uint32(0xa1+i/157)<<8 | uint32(trail)
			big5Encode = append(big5Encode, uint32(u)<<16|code)
		}
		slices.Sort(big5Encode)
	})
	i, _ := slices.BinarySearch(big5Encode, uint32(r)<<16)
	if i < len(big5Encode) && big5Encode[i]>>16 == uint32(r) {
		return uint16(big5Encode[i]), true
	}
	return 0, false
}

// QuoteChars is Quote for the characters of mode: it puts a backslash
// before each special character, and keeps each character of two bytes
// as it is. In Big5, the trail byte of a character can be a special
// byte, such as "\", that Quote would escape.
func QuoteChars(s string, mode Mode) string {
	if mode.charMode() != Big5 || isASCII(s) {
		return Quote(s)
	}
	var b strings.Builder
	for i := 0; i < len(s); {
		_, size := decodeBig5(s[i:])
		if size == 1 && strings.IndexByte(specials, s[i]) >= 0 {
			b.WriteByte('\\')
		}
		b.WriteString(s[i : i+size])
		i += size
	}
	return b.String()
}

// UnescapeChars is Unescape for the characters of mode. It keeps each
// character of two bytes as it is.
func UnescapeChars(pat string, mode Mode) string {
	if mode.charMode() != Big5 || isASCII(pat) {
		return Unescape(pat)
	}
	var b strings.Builder
	for i := 0; i < len(pat); {
		if pat[i] == '\\' && i+1 < len(pat) {
			i++
		}
		_, size := decodeBig5(pat[i:])
		b.WriteString(pat[i : i+size])
		i += size
	}
	return b.String()
}

// isASCII reports whether s holds only ASCII characters, which every
// mode reads alike.
func isASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= utf8.RuneSelf {
			return false
		}
	}
	return true
}

// charText holds the characters of a text of Big5, as bash reads them
// for a match.
type charText struct {
	// runes holds the character that starts at each offset, and sizes
	// its length, or 0 where no character starts.
	runes []rune
	sizes []uint8
}

// start reports whether a character starts at the offset i, or i is the
// end of the text.
func (t *charText) start(i int) bool {
	return i == len(t.sizes) || t.sizes[i] > 0
}

// big5Text reads s, which is valid Big5, into its characters. With
// split, it reads them as xdupmbstowcs2 of bash does for a match: bash
// converts the text in pieces that end at each "\" byte, so a character
// whose trail byte is "\" and that starts the text, or comes right after
// another "\" byte, is read as two characters. The first is its lead
// byte, which bash keeps as a negative wide character, and the second is
// "\". So in a pattern, the "\" of the Greek alpha, 0xa3 0x5c, escapes
// the next character when the alpha starts the pattern.
func big5Text(s string, split bool) *charText {
	t := &charText{runes: make([]rune, len(s)), sizes: make([]uint8, len(s))}
	for i := 0; i < len(s); {
		r, size := decodeBig5(s[i:])
		if split && size == 2 && s[i+1] == '\\' && (i == 0 || s[i-1] == '\\') {
			r, size = rune(int8(s[i])), 1
		}
		t.runes[i], t.sizes[i] = r, uint8(size)
		i += size
	}
	return t
}
