/*
 * Copyright (c) 2010 Nicholas Marriott <nicholas.marriott@gmail.com>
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

// This file translates tty-acs.c of tmux (D107).

package tty

import (
	"unicode/utf8"

	"github.com/xo/hail/guests/tmux/internal/char"
	"github.com/xo/hail/guests/tmux/internal/grid"
)

// toUTF8 holds the UTF-8 for each character of the alternative set.
var toUTF8 = map[byte]string{
	'+': "→",
	',': "←",
	'-': "↑",
	'.': "↓",
	'0': "▮",
	'`': "◆",
	'a': "▒",
	'b': "␉",
	'c': "␌",
	'd': "␍",
	'e': "␊",
	'f': "°",
	'g': "±",
	'h': "␤",
	'i': "␋",
	'j': "┘",
	'k': "┐",
	'l': "┌",
	'm': "└",
	'n': "┼",
	'o': "⎺",
	'p': "⎻",
	'q': "─",
	'r': "⎼",
	's': "⎽",
	't': "├",
	'u': "┤",
	'v': "┴",
	'w': "┬",
	'x': "│",
	'y': "≤",
	'z': "≥",
	'{': "π",
	'|': "≠",
	'}': "£",
	'~': "·",
}

// fromUTF8 holds the character of the alternative set that is nearest to one of
// UTF-8.
var fromUTF8 = map[string]byte{
	"·": '~',
	"─": 'q',
	"━": 'q',
	"│": 'x',
	"┃": 'x',
	"┌": 'l',
	"┏": 'k',
	"┐": 'k',
	"┓": 'l',
	"└": 'm',
	"┗": 'm',
	"┘": 'j',
	"┛": 'j',
	"├": 't',
	"┣": 't',
	"┤": 'u',
	"┫": 'u',
	"┳": 'w',
	"┴": 'v',
	"┻": 'v',
	"┼": 'n',
	"╋": 'n',
	"═": 'q',
	"║": 'x',
	"╔": 'l',
	"╗": 'k',
	"╚": 'm',
	"╝": 'j',
	"╠": 't',
	"╣": 'u',
	"╦": 'w',
	"╩": 'v',
	"╬": 'n',
}

// Borders holds a character for each kind of a cell of a border, as
// [grid.CellBorders] does. The first one stands for no character.
type Borders string

// The borders of UTF-8.
const (
	DoubleBorders  Borders = " ║═╔╗╚╝╦╩╠╣╬·"
	HeavyBorders   Borders = " ┃━┏┓┗┛┳┻┣┫╋·"
	RoundedBorders Borders = " │─╭╮╰╯┳┻├┤╋·"
)

// Data returns the character for a kind such as [grid.CellLR].
func (b Borders) Data(kind int) char.Data {
	if kind <= grid.CellInside {
		return char.Data{}
	}
	for _, r := range b {
		if kind == 0 {
			d := char.Data{Width: 1}
			n := utf8.EncodeRune(d.Bytes[:], r)
			d.Size = uint8(n)
			return d
		}
		kind--
	}
	return char.Data{}
}

// needsACS is NeedsACS for an open terminal. The capability U8 is 0 for a terminal that
// cannot do both.
func (t *TTY) needsACS() bool {
	return t.config.Chars.AmbiguousWide() || t.term.Has(CapU8) && t.term.Number(CapU8) == 0 || !t.Features.UTF8
}

// NeedsACS reports whether the terminal draws lines with its alternative
// character set and not with UTF-8.
func (t *TTY) NeedsACS() bool { return t.term != nil && t.needsACS() }

// ACS returns what draws the character ch of the alternative set. The result is
// empty when there is nothing. A nil t gives the UTF-8.
func (t *TTY) ACS(ch byte) string {
	if t == nil || !t.needsACS() {
		return toUTF8[ch]
	}
	if c := t.term.acs[ch]; c != 0 {
		return string([]byte{c})
	}
	return ""
}
