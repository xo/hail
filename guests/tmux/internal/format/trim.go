/*
 * Copyright (c) 2019 Nicholas Marriott <nicholas.marriott@gmail.com>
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

// This file translates the parts of format-draw.c of tmux that measure and trim
// a text with styles (D107).

package format

import (
	"strings"

	"github.com/xo/hail/guests/tmux/internal/char"
	"github.com/xo/hail/guests/tmux/internal/grid"
	"github.com/xo/hail/guests/tmux/internal/style"
)

// hashes counts the # at the start of a text, and returns the columns that they
// take and the rest of the text. When a style starts after them, the rest is
// the style with its #.
func hashes(text string) (n, width int, rest string) {
	rest = strings.TrimLeft(text, "#")
	n = len(text) - len(rest)
	if !strings.HasPrefix(rest, "[") {
		// Two of them stand for one.
		return n, (n + 1) / 2, rest
	}
	if n%2 != 0 {
		rest = text[n-1:]
	}
	return n, n / 2, rest
}

// styleSize returns the size of the style #[...] at the start of a text, or -1
// when it has no end.
func styleSize(text string) int {
	n := Skip(text[2:], "]")
	if n < 0 {
		return -1
	}
	return n + 3
}

func startsStyle(text string) bool { return strings.HasPrefix(text, "#[") }

// place is where a text goes: the alignment, and whether it is in a list. The
// characters of one cluster share a cell only when they go to the same place.
type place struct {
	chars *char.Table
	style style.Style
}

func newPlace(chars *char.Table) place {
	return place{chars: chars, style: style.NewDefault()}
}

// apply applies a style without its #[ and ]. It reports whether the text after
// it starts a new line or goes to another place.
func (p *place) apply(text string) bool {
	if p.chars.Cluster() == char.ClusterSeparate {
		return false
	}
	next := p.style
	next.NewLine = false
	base := grid.DefaultCell()
	if !next.Parse(&base, text) {
		return false
	}

	old := p.style
	// Outside the list, the focus and the markers mean nothing.
	if !next.NewLine && old.List == style.ListOff && next.List != style.ListOn {
		next.List = style.ListOff
	}
	p.style = next
	before, after := list(old.List), list(next.List)
	if next.NewLine || before != after {
		return true
	}
	return after == style.ListOff && align(old.Align) != align(next.Align)
}

// list takes the focus as a part of the list.
func list(l style.List) style.List {
	if l == style.ListFocus {
		return style.ListOn
	}
	return l
}

// align takes no alignment as the left one.
func align(a style.Align) style.Align {
	if a == style.AlignDefault {
		return style.AlignLeft
	}
	return a
}

// join moves the characters at the start of a text that share the cell of d
// into d, and returns the rest. Styles between them do not matter when the text
// after them goes to the same place.
func (p *place) join(d *char.Data, text string) string {
	if !p.chars.StartsCluster(d) {
		return text
	}
	text = p.chars.JoinCluster(d, text)
	for startsStyle(text) {
		next, rest := *p, text
		for startsStyle(rest) {
			n := styleSize(rest)
			if n < 0 || next.apply(rest[2:n-1]) {
				return text
			}
			rest = rest[n:]
		}
		joined := p.chars.JoinCluster(d, rest)
		if len(joined) == len(rest) {
			return text
		}
		*p = next
		text = joined
	}
	return text
}

// stylesOf returns the styles in a cluster that is left out.
func stylesOf(cluster string) string {
	out := ""
	for i := 0; i < len(cluster); {
		if !startsStyle(cluster[i:]) {
			i++
			continue
		}
		n := styleSize(cluster[i:])
		if n < 0 {
			break
		}
		out += cluster[i : i+n]
		i += n
	}
	return out
}

func printable(c byte) bool { return c > 0x1f && c < 0x7f }

// Width returns the number of columns of a text. A style takes none. The result
// is 0 when a style has no end.
func Width(chars *char.Table, text string) int {
	width := 0
	p := newPlace(chars)
	for text != "" {
		if text[0] == '#' {
			_, w, rest := hashes(text)
			width += w
			text = rest
			if startsStyle(text) {
				n := styleSize(text)
				if n < 0 {
					return 0
				}
				p.apply(text[2 : n-1])
				text = text[n:]
			}
			continue
		}
		if d, n := chars.Read(text); n > 0 {
			text = p.join(&d, text[n:])
			width += int(d.Width)
			continue
		}
		if printable(text[0]) {
			width++
		}
		text = text[1:]
	}
	return width
}

// TrimLeft returns the first columns of a text, up to a limit, with the styles
// before its end.
func TrimLeft(chars *char.Table, text string, limit int) string {
	return trim(chars, text, func(width, w int) int {
		return min(w, limit-width)
	}, limit)
}

// TrimRight returns the last columns of a text, up to a limit, with every style
// of the text.
func TrimRight(chars *char.Table, text string, limit int) string {
	total := Width(chars, text)
	if total <= limit {
		return text
	}
	skip := total - limit
	return trim(chars, text, func(width, w int) int {
		return min(w, width+w-skip)
	}, -1)
}

// trim copies a text. For a part that starts at a column and takes some more,
// keep returns how many of these stay. A character stays when all of it does on
// the left, and when it starts after the part that is left out on the right. The
// copy ends at the column limit, unless that is negative.
func trim(chars *char.Table, text string, keep func(width, w int) int, limit int) string {
	out := make([]byte, 0, len(text))
	width := 0
	p := newPlace(chars)
	for text != "" && (limit < 0 || width < limit) {
		if text[0] == '#' {
			n, w, rest := hashes(text)
			if left := keep(width, w); left > 0 {
				size := 2 * left
				if n == 1 {
					size = 1
				}
				// C writes two of them for the last of an odd number.
				out = append(out, strings.Repeat("#", size)...)
			}
			if limit >= 0 {
				w = min(w, limit-width)
			}
			width += w
			text = rest
			if startsStyle(text) {
				n := styleSize(text)
				if n < 0 {
					break
				}
				p.apply(text[2 : n-1])
				out = append(out, text[:n]...)
				text = text[n:]
			}
			continue
		}
		if d, n := chars.Read(text); n > 0 {
			rest := p.join(&d, text[n:])
			part := text[:len(text)-len(rest)]
			if w := int(d.Width); keep(width, w) < w {
				part = stylesOf(part)
			}
			out = append(out, part...)
			width += int(d.Width)
			text = rest
			continue
		}
		if c := text[0]; printable(c) {
			if keep(width, 1) > 0 {
				out = append(out, c)
			}
			width++
		}
		text = text[1:]
	}
	return string(out)
}
