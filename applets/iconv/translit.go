package iconv

import (
	"strings"
	"unicode"

	"golang.org/x/text/unicode/norm"
)

// replacements holds what //TRANSLIT writes for characters that have no
// decomposition in Unicode, or a decomposition that reads badly. A character
// stands before the text that takes its place. iconv of glibc writes the same
// for these. It also has texts for the letters of Greek, Cyrillic and other
// alphabets, and hail writes "?" for those.
var replacements = strings.Fields(`
“ " ” " „ ,, ‟ " ‘ ' ’ ' ‚ , ‛ ' « << » >> ‹ < › >
‐ - ‑ - ‒ - – - — -- ― -- − -
• o ‣ > ⁃ - ← <- → -> ↔ <-> ⇐ <= ⇒ => ⇔ <=> ≤ <= ≥ >= ≪ << ≫ >> ∣ | ∥ || ∖ \
© (C) ® (R) ™ (TM) ℠ (SM) × x € EUR ß ss ẞ SS Æ AE æ ae Œ OE œ oe
`)

// plainLetters holds what //TRANSLIT writes only in a UTF-8 locale, as iconv
// of glibc does.
var plainLetters = strings.Fields(`
£ GBP ¥ JPY ¢ c ₣ FF ₤ ITL ₧ PTS ₩ KRW ₪ ILS ₫ VND ± +- ¡ !
Ø O ø o Đ D đ d Ð D ð d Þ TH þ th Ł L ł l Ħ H ħ h Ŧ T ŧ t ı i
`)

// invisible holds the characters that //TRANSLIT leaves out.
const invisible = "\u00ad\u200b\u200c\u200d\u2060\ufeff"

// replacement returns the text that //TRANSLIT writes for r. isUTF8 is true in
// a UTF-8 locale. The text is "?" when there is none.
func replacement(r rune, isUTF8 bool) string {
	s := string(r)
	lists := [][]string{replacements}
	if isUTF8 {
		lists = append(lists, plainLetters)
	}
	for _, list := range lists {
		for i := 0; i+1 < len(list); i += 2 {
			if list[i] == s {
				return list[i+1]
			}
		}
	}
	if strings.ContainsRune(invisible, r) || isUTF8 && unicode.Is(unicode.Mn, r) && r < 0x370 {
		return ""
	}
	switch {
	case r == '─' || r == '═' || r == '━':
		return "-"
	case r == '│' || r == '║' || r == '┃':
		return "|"
	case r >= '─' && r <= '╬':
		return "+"
	}
	switch r {
	case '¼':
		return " 1/4 "
	case '½':
		return " 1/2 "
	case '¾':
		return " 3/4 "
	}
	marks := false
	text := strings.Map(func(c rune) rune {
		switch {
		case unicode.Is(unicode.Mn, c):
			marks = true
			return -1
		case c == '\u2044':
			return '/'
		}
		return c
	}, norm.NFKD.String(s))
	if text == "" || text == s || !isUTF8 && (marks || strings.ContainsRune("¹²³ªº", r)) {
		return "?"
	}
	return text
}
