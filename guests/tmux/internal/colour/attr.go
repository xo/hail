/*
 * Copyright (c) 2009 Joshua Elsasser <josh@elsasser.org>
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

// This file translates attributes.c of tmux (D107).

package colour

import "strings"

// Attr is a set of attributes of a cell, such as bold.
type Attr uint16

// The attributes. A cell with one above 0xff takes more space in a grid.
const (
	AttrBright Attr = 1 << iota
	AttrDim
	AttrUnderscore
	AttrBlink
	AttrReverse
	AttrHidden
	AttrItalics
	// AttrCharset selects the alternative character set.
	AttrCharset
	AttrStrikethrough
	// AttrUnderscore2 to AttrUnderscore5 are the double, curly, dotted and
	// dashed underscore.
	AttrUnderscore2
	AttrUnderscore3
	AttrUnderscore4
	AttrUnderscore5
	AttrOverline
	// AttrNone is the word noattr of a style.
	AttrNone

	// AttrAllUnderscore is every kind of underscore.
	AttrAllUnderscore = AttrUnderscore | AttrUnderscore2 | AttrUnderscore3 | AttrUnderscore4 | AttrUnderscore5
	// AttrSeparateReset holds the attributes that SGR can end on their own.
	AttrSeparateReset = AttrBright | AttrDim | AttrAllUnderscore | AttrBlink | AttrReverse | AttrHidden |
		AttrItalics | AttrStrikethrough
)

// attrNames holds the names in the order in which String writes them.
var attrNames = []struct {
	name string
	attr Attr
}{
	{"acs", AttrCharset},
	{"bright", AttrBright},
	{"dim", AttrDim},
	{"underscore", AttrUnderscore},
	{"blink", AttrBlink},
	{"reverse", AttrReverse},
	{"hidden", AttrHidden},
	{"italics", AttrItalics},
	{"strikethrough", AttrStrikethrough},
	{"double-underscore", AttrUnderscore2},
	{"curly-underscore", AttrUnderscore3},
	{"dotted-underscore", AttrUnderscore4},
	{"dashed-underscore", AttrUnderscore5},
	{"overline", AttrOverline},
	{"noattr", AttrNone},
}

// String returns the names of a with commas between them, or none.
func (a Attr) String() string {
	if a == 0 {
		return "none"
	}
	var names []string
	for _, n := range attrNames {
		if a&n.attr != 0 {
			names = append(names, n.name)
		}
	}
	return strings.Join(names, ",")
}

// ParseAttr returns the attributes that s names. A space, a comma or a bar
// separates two names. It reports false when s is not a list of names.
func ParseAttr(s string) (Attr, bool) {
	const separators = " ,|"
	if s == "" || strings.IndexByte(separators, s[0]) >= 0 || strings.IndexByte(separators, s[len(s)-1]) >= 0 {
		return 0, false
	}
	if equalFold(s, "default") || equalFold(s, "none") {
		return 0, true
	}
	var a Attr
	for name := range strings.FieldsFuncSeq(s, func(r rune) bool { return strings.ContainsRune(separators, r) }) {
		one, ok := attrByName(name)
		if !ok {
			return 0, false
		}
		a |= one
	}
	return a, true
}

func attrByName(name string) (Attr, bool) {
	if equalFold(name, "bold") {
		return AttrBright, true
	}
	for _, n := range attrNames {
		// tmux writes noattr here and does not read it. A style reads it.
		if n.attr != AttrNone && equalFold(name, n.name) {
			return n.attr, true
		}
	}
	return 0, false
}
