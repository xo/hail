package pattern

import (
	"testing"
	"unicode/utf8"
)

// big5Tests hold patterns and texts of Big5 with the answer of bash 5.3
// in the locale zh_TW.big5, checked with [[ $s == $pat ]] on 2026-11-30.
// The Greek alpha is 0xa3 0x5c, whose trail byte is "\".
var big5Tests = []struct {
	pat, s string
	mode   Mode
	want   bool
}{
	{"?", "\xa3\x5c", Big5, false},
	{"??", "\xa3\x5c", Big5, true},
	{"?", "\xa4\xa4", Big5, true},
	{"a?b", "a\xa3\x5cb", Big5, true},
	{"[\xa3\x5c]", "\xa3\x5c", Big5, false},
	{"[\xa3\x5c]", "\x5c", Big5, false},
	{"[!\xa3\x5c]", "\xa3\x5c", Big5, false},
	{"[[:alpha:]]", "\xa3\x5c", Big5, false},
	{"[[:alpha:]]", "\xa4\xa4", Big5, true},
	{"[[:punct:]]", "\xa1\x41", Big5, true},
	{"[[:space:]]", "\xa1\x40", Big5, true},
	{"[\xa3\x5c-\xa3\x5e]", "\xa3\x5d", Big5, true},
	{"[\xa3\x5c-\xa3\x5e]", "\xa3\x5f", Big5, false},
	{"\xa3\x5c*", "\xa3\x5cb", Big5, false},
	{"\xa3\x5c*", "\xa3\x5c", Big5, false},
	{"*\xa3\x5c", "x\xa3\x5c", Big5, true},
	{"\xa3\x5c", "\xa3\x5c", Big5, true},
	{"\xa3\x5c\x5c", "\xa3\x5c", Big5, true},
	{"\xa3?", "\xa3\x5c", Big5, true},
	{"?", "\xa3", Big5, true},
	{"?", "\x80", Big5, true},
	{"??", "\xa3\x41", Big5, false},
	{"?", "\xa3\x41", Big5, true},
	{"*\x5c", "\xa3\x5c", Big5, false},
	{"*\x5c\x5c", "a\x5c", Big5, true},
	{"@(\xa3\x5c|b)", "\xa3\x5c", Big5 | ExtGlob, false},
	{"*(\xa3\x5c)", "\xa3\x5c\xa3\x5c", Big5 | ExtGlob, false},
	{"+(\xa3\x5c|x)", "x\xa3\x5cx", Big5 | ExtGlob, true},
	{"!(\xa3\x5c)", "\xa3\x5c", Big5 | ExtGlob, true},
	{"!(\xa3\x5c)", "b", Big5 | ExtGlob, true},
	{"@(\xa3\x7c)", "\xa3\x7c", Big5 | ExtGlob, true},
	{"\xa3\x44", "\xa3\x5c", Big5 | NoCase, false},
	{"[\xa3\x44]", "\xa3\x5c", Big5 | NoCase, false},
	{"\xa3\x44*", "\xa3\x5cb", Big5 | NoCase, false},
	{"x\xa3\x44", "x\xa3\x5c", Big5 | NoCase, true},
	{"a???", "a\xa3\x5c\xa3\x5c", Big5, true},
	{"a??", "a\xa3\x5c\xa3\x5c", Big5, false},
	{"????", "\xa3\x5c\xa3\x5c", Big5, true},
	{"x?x?", "x\xa3\x5cx\xa3\x5c", Big5, true},
	{"x[\xa3\x5c]", "x\xa3\x5c", Big5, true},
	{"x[!\xa3\x5c]", "x\xa3\x5c", Big5, false},
	{"x\xa3\x5c*", "x\xa3\x5cb", Big5, true},
	{"*", "\xa3\x5c", Big5, true},
	{"?\x5c", "\xa3\x5c", Big5, true},
	{"\xa4\xa4?", "\xa4\xa4\xa3\x5c", Big5, true},
	{"\xa4\xa4??", "\xa4\xa4\xa3\x5c", Big5, false},
	{"[[:alpha:]]?", "\xa3\x5c", Big5, false},
	{"\xa3\x5c\x5c\xa3\x5c", "\xa3\x5c\xa3\x5c", Big5, true},
	{"x@(\xa3\x5c|b)", "x\xa3\x5c", Big5 | ExtGlob, true},
}

func TestBig5Match(t *testing.T) {
	for _, tt := range big5Tests {
		if got := Match(tt.pat, tt.s, tt.mode); got != tt.want {
			t.Errorf("Match(%q, %q, %d) = %v, want %v", tt.pat, tt.s, tt.mode, got, tt.want)
		}
	}
}

// TestBig5Codes reads and writes characters of Big5. The codes are those
// that mbrtowc and wctomb of glibc 2.44 give in zh_TW.big5, and that the
// bash test unicode1.sub expects.
func TestBig5Codes(t *testing.T) {
	codes := []struct {
		r    rune
		big5 string
	}{
		{0x03a8, "\xa3\x5a"}, {0x03a9, "\xa3\x5b"}, {0x03b1, "\xa3\x5c"},
		{0x03b2, "\xa3\x5d"}, {0x03b3, "\xa3\x5e"}, {0x03b4, "\xa3\x5f"},
		{0x03b5, "\xa3\x60"}, {0x03b6, "\xa3\x61"}, {0x4e2d, "\xa4\xa4"},
		{0x3000, "\xa1\x40"}, {0xff5c, "\xa1\x55"}, {0x2550, "\xa2\xa4"},
		{0x5341, "\xa4\x51"}, {0x5345, "\xa4\xca"}, {0x80, "\x80"},
		{'a', "a"},
	}
	for _, c := range codes {
		got, ok := AppendRune(nil, c.r, Big5)
		if !ok || string(got) != c.big5 {
			t.Errorf("AppendRune(%#x) = %q, %v, want %q", c.r, got, ok, c.big5)
		}
	}
	for _, r := range []rune{0xe9, 0x1f600, -1} {
		if got, ok := AppendRune(nil, r, Big5); ok {
			t.Errorf("AppendRune(%#x) = %q, want none", r, got)
		}
	}
	decodes := []struct {
		s    string
		r    rune
		size int
	}{
		{"\xa3\x5cb", 0x03b1, 2}, {"\xa4\xa4", 0x4e2d, 2}, {"\xf9\xf9", 0x2550, 2},
		{"\x80", 0x80, 1}, {"\x81\x40", utf8.RuneError, 1}, {"\xa3", utf8.RuneError, 1},
		{"\xa3\x3f", utf8.RuneError, 1}, {"\xfa\x40", utf8.RuneError, 1}, {"a", 'a', 1},
	}
	for _, d := range decodes {
		if r, size := DecodeRune(d.s, Big5); r != d.r || size != d.size {
			t.Errorf("DecodeRune(%q) = %#x, %d, want %#x, %d", d.s, r, size, d.r, d.size)
		}
	}
	if n := RuneCount("a\xa3\x5c\xa4\xa4\xa3", Big5); n != 4 {
		t.Errorf("RuneCount = %d, want 4", n)
	}
	if ValidString("a\xa3", Big5) || !ValidString("a\xa3\x5c", Big5) {
		t.Errorf("ValidString is wrong")
	}
	if got := QuoteChars("\xa3\x5c*", Big5); got != "\xa3\x5c\\*" {
		t.Errorf("QuoteChars = %q", got)
	}
	if got := UnescapeChars("\\\xa3\x5c\\*", Big5); got != "\xa3\x5c*" {
		t.Errorf("UnescapeChars = %q", got)
	}
}
