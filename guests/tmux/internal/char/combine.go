/*
 * Copyright (c) 2023 Nicholas Marriott <nicholas.marriott@gmail.com>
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

// This file translates utf8-combined.c of tmux (D107).

package char

import (
	"bytes"
	"strings"
)

const (
	joiner       = "\u200d"
	variation    = "\ufe0f"
	hangulFiller = "\u3164"
)

// HasJoiner reports whether d ends with a zero width joiner.
func (d *Data) HasJoiner() bool {
	return bytes.HasSuffix(d.bytes(), []byte(joiner))
}

// IsJoiner reports whether d is a zero width joiner, U+200D.
func (d *Data) IsJoiner() bool {
	return d.Is(joiner)
}

// IsVariation reports whether d is the variation selector U+FE0F.
func (d *Data) IsVariation() bool {
	return d.Is(variation)
}

// IsHangulFiller reports whether d is the filler of Hangul, U+3164.
func (d *Data) IsHangulFiller() bool {
	return d.Is(hangulFiller)
}

// ShouldCombine reports whether add goes into the cell that holds d, because
// the two are the regional indicators of a flag, or an emoji and its skin
// tone. tmux tests for the skin tone in d and for the emoji in add.
func (d *Data) ShouldCombine(add *Data) bool {
	if d.Size < 4 || d.Bytes[0] != 0xf0 || d.Bytes[1] != 0x9f || d.Bytes[2] != 0x87 && d.Bytes[2] != 0x8f {
		return false
	}
	w, ok := d.Rune()
	if !ok {
		return false
	}
	a, ok := add.Rune()
	if !ok {
		return false
	}
	if isRegional(a) && isRegional(w) {
		return d.regionals() == 1 && add.regionals() == 1
	}
	return w >= 0x1f3fb && w <= 0x1f3ff && InRanges(a, modifierBases)
}

func isRegional(r rune) bool {
	return r >= 0x1f1e6 && r <= 0x1f1ff
}

func (d *Data) regionals() int {
	n := 0
	for b := d.bytes(); len(b) >= 4; b = b[1:] {
		if b[0] == 0xf0 && b[1] == 0x9f && b[2] == 0x87 && b[3] >= 0xa6 && b[3] <= 0xbf {
			n++
		}
	}
	return n
}

func isIndicLinker(r rune) bool {
	switch r {
	case 0x094d, 0x09cd, 0x0acd, 0x0b4d, 0x0c4d, 0x0d4d:
		return true
	}
	return false
}

// firstIndic returns the first codepoint of d when it is from U+0900 to
// U+0D7F.
func (d *Data) firstIndic() (rune, bool) {
	if d.Size < 3 || d.Bytes[0] != 0xe0 || d.Bytes[1] < 0xa4 || d.Bytes[1] > 0xb5 {
		return 0, false
	}
	return d.Rune()
}

// isIndicLetter reports whether d starts with a base character of an Indic
// script.
func (d *Data) isIndicLetter() bool {
	r, ok := d.firstIndic()
	return ok && !isIndicLinker(r) && !InRanges(r, indicExtends) && !InRanges(r, indicSpacingMarks)
}

// isConjunct reports whether r is a consonant that forms a conjunct with d,
// which is the rule GB9c of UAX 29.
func (d *Data) isConjunct(r rune) bool {
	if !InRanges(r, indicConsonants) {
		return false
	}
	r, i := d.next(0)
	if i == 0 || !InRanges(r, indicConsonants) {
		return false
	}
	linked := false
	for i < int(d.Size) {
		r, n := d.next(i)
		if n == 0 {
			return false
		}
		i += n
		switch {
		case InRanges(r, indicConsonants):
			if !linked {
				return false
			}
			linked = false
		case isIndicLinker(r):
			linked = true
		case !InRanges(r, indicExtends):
			return false
		}
	}
	return linked
}

// StartsCluster reports whether a character after d can go into the same cell
// because of the option unicode-cluster-width.
func (t *Table) StartsCluster(d *Data) bool {
	return t.cluster != ClusterSeparate && d.isIndicLetter()
}

// Join reports whether next goes into the cell that holds d, and returns the
// width of the cell after that.
func (t *Table) Join(d, next *Data) (int, bool) {
	if t.cluster == ClusterSeparate {
		return 0, false
	}
	r, ok := next.firstIndic()
	if !ok || !d.isConjunct(r) && (!InRanges(r, indicSpacingMarks) || !d.isIndicLetter()) {
		return 0, false
	}
	if d.Width == 1 && t.cluster == ClusterWide {
		return 2, true
	}
	return int(d.Width), true
}

// add puts the bytes of next at the end of d.
func (d *Data) add(next *Data, width int) {
	copy(d.Bytes[d.Size:], next.bytes())
	d.Size += next.Size
	d.Have = d.Size
	d.Width = uint8(width)
}

// JoinCluster moves the characters at the start of s that share the cell of d
// into d, and returns the rest of s.
func (t *Table) JoinCluster(d *Data, s string) string {
	if !t.StartsCluster(d) {
		return s
	}
	for rest := s; ; {
		next, n := t.Read(rest)
		if n == 0 {
			return s
		}
		rest = rest[n:]
		w, joined := t.Join(d, &next)
		if !joined {
			if next.Width != 0 || next.IsVariation() {
				return s
			}
			w = int(d.Width)
		}
		if int(d.Size)+n > Size {
			if joined {
				return s
			}
			// A mark that does not fit has no cell of its own.
			s = rest
			continue
		}
		d.add(&next, w)
		s = rest
	}
}

// CellWidth returns how many characters at the start of s make one cell, and
// the width of that cell. Both are 0 when s is empty.
func (t *Table) CellWidth(s []Data) (n, width int) {
	if len(s) == 0 {
		return 0, 0
	}
	if len(s) == 1 || !t.StartsCluster(&s[0]) {
		return 1, int(s[0].Width)
	}
	cell := s[0]
	for n = 1; n < len(s); n++ {
		if int(cell.Size)+int(s[n].Size) > Size {
			break
		}
		w, joined := t.Join(&cell, &s[n])
		if !joined {
			if s[n].Width != 0 || s[n].IsVariation() {
				break
			}
			w = int(cell.Width)
		}
		cell.add(&s[n], w)
	}
	return n, int(cell.Width)
}

// StringWidth returns the number of columns of s.
func (t *Table) StringWidth(s []Data) int {
	total := 0
	for len(s) > 0 {
		n, w := t.CellWidth(s)
		total += w
		s = s[n:]
	}
	return total
}

// Jamo says how a letter of Hangul goes with the character before it.
type Jamo uint8

const (
	// NotJamo says that the character is not a letter of Hangul that
	// composes.
	NotJamo Jamo = iota
	// Choseong is a first consonant, which starts a syllable.
	Choseong
	// Composable is a letter that joins the character before it.
	Composable
	// NotComposable is a letter that the character before it does not take.
	NotComposable
)

type jamoClass uint8

const (
	noJamo jamoClass = iota
	choseong
	jungseong
	jongseong
)

func classOf(r rune) jamoClass {
	switch {
	case r >= 0x1100 && r <= 0x115f, r >= 0xa960 && r <= 0xa97c:
		return choseong
	case r >= 0x1160 && r <= 0x11a7, r >= 0xd7b0 && r <= 0xd7c6:
		return jungseong
	case r >= 0x11a8 && r <= 0x11ff, r >= 0xd7cb && r <= 0xd7fb:
		return jongseong
	}
	return noJamo
}

// Jamo returns how d goes with last, the character before it.
func (d *Data) Jamo(last *Data) Jamo {
	if d.Size != 3 {
		return NotJamo
	}
	r, _ := d.Rune()
	class := classOf(r)
	switch class {
	case noJamo:
		return NotJamo
	case choseong:
		return Choseong
	}
	if last.Size < 3 {
		return NotComposable
	}
	end, _ := readRune(string(last.bytes()[last.Size-3:]))
	if classOf(end) == class-1 {
		return Composable
	}
	return NotComposable
}

// Has reports whether d is one of the characters of the set s.
func (d *Data) Has(s string) bool {
	want := d.String()
	for s != "" {
		_, n := readRune(s)
		n = max(n, 1)
		if s[:n] == want {
			return true
		}
		s = s[n:]
	}
	return false
}

// Split returns the characters of s. A byte that is not part of a character is
// one of its own.
func (t *Table) Split(s string) []Data {
	list := make([]Data, 0, len(s))
	for s != "" {
		d, n := t.Read(s)
		if n == 0 {
			d, n = OneByte(s[0]), 1
		}
		list = append(list, d)
		s = s[n:]
	}
	return list
}

// Merge returns the bytes of all characters of list.
func Merge(list []Data) string {
	var b strings.Builder
	for i := range list {
		b.Write(list[i].bytes())
	}
	return b.String()
}
