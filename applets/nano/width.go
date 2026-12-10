package nano

import (
	"strings"
	"unicode/utf8"

	"github.com/mattn/go-runewidth"
)

// This file lays out a line in the columns of the terminal. The widths of
// the characters come from go-runewidth (D58): 2 for a wide character of
// East Asia or an emoji, 0 for a combining mark, and 1 for the rest.

// runeWidth returns the columns of the character r, which prints. Each
// call makes its own condition, because the defaults of go-runewidth
// follow the locale of the process and not that of the invocation.
func runeWidth(r rune) int {
	c := runewidth.Condition{StrictEmojiNeutral: true}
	return c.RuneWidth(r)
}

// glyph is what the editor shows for one character of a line, with the
// combining marks that follow it.
type glyph struct {
	// s is the text of the glyph on the terminal.
	s string
	// col is the column of the glyph in the line, from 0, and w its
	// width in columns.
	col, w int
	// off is the offset of the glyph in the line, and n the count of its
	// bytes.
	off, n int
	// ctl is true for a glyph that stands for a byte that does not print
	// as itself: a tab, a control character or a byte that is not UTF-8.
	// A combining mark does not join it.
	ctl bool
}

// layout returns the glyphs of the line b, with tabs of the width tab. It
// stops after the glyph that reaches the column stop, so that a long line
// costs only what the screen shows. A negative stop lays out the whole
// line.
func layout(b []byte, tab int, stop int) []glyph {
	var gs []glyph
	col := 0
	add := func(g glyph) {
		g.col = col
		gs = append(gs, g)
		col += g.w
	}
	for off := 0; off < len(b); {
		if stop >= 0 && col > stop {
			break
		}
		c := b[off]
		switch {
		case c == '\t':
			w := tab - col%tab
			add(glyph{s: strings.Repeat(" ", w), w: w, off: off, n: 1, ctl: true})
			off++
			continue
		case c < 0x20:
			add(glyph{s: "^" + string(rune(c+'@')), w: 2, off: off, n: 1, ctl: true})
			off++
			continue
		case c == 0x7f:
			add(glyph{s: "^?", w: 2, off: off, n: 1, ctl: true})
			off++
			continue
		case c < 0x80:
			add(glyph{s: string(rune(c)), w: 1, off: off, n: 1})
			off++
			continue
		}
		r, n := utf8.DecodeRune(b[off:])
		switch {
		case r == utf8.RuneError && n == 1:
			// A byte that is not UTF-8 stays in the text as it is.
			add(glyph{s: "�", w: 1, off: off, n: 1, ctl: true})
		case r < 0xa0:
			// a control character of C1
			add(glyph{s: "~" + string(rune(r-0x80+'@')), w: 2, off: off, n: n, ctl: true})
		default:
			w := runeWidth(r)
			if w > 0 {
				add(glyph{s: string(r), w: w, off: off, n: n})
				break
			}
			if k := len(gs); k > 0 && !gs[k-1].ctl && gs[k-1].off+gs[k-1].n == off {
				gs[k-1].s += string(r)
				gs[k-1].n += n
				break
			}
			// A mark with no character before it takes a column of its
			// own, on a space.
			add(glyph{s: " " + string(r), w: 1, off: off, n: n})
		}
		off += n
	}
	return gs
}

// columnOf returns the column of the offset off in the line b.
func columnOf(b []byte, tab, off int) int {
	col := 0
	for _, g := range layout(b[:min(max(off, 0), len(b))], tab, -1) {
		col = g.col + g.w
	}
	return col
}

// offsetOf returns the offset in the line b of the glyph that holds the
// column col, or the length of b when col is past its end.
func offsetOf(b []byte, tab, col int) int {
	for _, g := range layout(b, tab, col) {
		if g.col+g.w > col {
			return g.off
		}
	}
	return len(b)
}

// width returns the columns of the string s, as the text of a prompt.
func width(s string) int {
	w := 0
	for _, g := range layout([]byte(s), 8, -1) {
		w += g.w
	}
	return w
}
