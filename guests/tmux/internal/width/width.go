// Package width gives the number of columns that a character takes, as C tmux
// built with utf8proc does (D108). Every system gets the same answer.
//
// The options of tmux that change a width are not here.
//
// hail has another table in applets/internal/width, which follows wcwidth of
// glibc for GNU. C tmux does not ask glibc, so tmux keeps its own (W285). On
// 2026-12-26 the two differed for 806,409 of the 1,114,112 code points. Most of
// those have no character, but 160 are vowels and consonants of Hangul (U+1160)
// and 467 are marks such as U+0903.
package width

import "sort"

// span is a range of characters whose width is not 1.
type span struct {
	first, last rune
	width       uint8
}

// Rune returns the width of r, which is 0, 1 or 2.
func Rune(r rune) int {
	// Printable ASCII is by far the most common.
	if r >= ' ' && r <= '~' {
		return 1
	}
	i := sort.Search(len(spans), func(i int) bool { return spans[i].last >= r })
	if i < len(spans) && spans[i].first <= r {
		return int(spans[i].width)
	}
	return 1
}
