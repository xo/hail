/*
 * Copyright (c) 2008 Nicholas Marriott <nicholas.marriott@gmail.com>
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

// This file translates the parts of utf8.c of tmux that keep the options of a
// width and the characters of more than three bytes (D107).

package char

import (
	"errors"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/xo/hail/guests/tmux/internal/width"
)

// Char is a character in 32 bits. The low 24 bits hold the bytes of a
// character of up to three bytes, or the number of a longer one in its Table.
// The next 5 bits hold the number of bytes, and the top 3 the width plus one.
type Char uint32

// maxLong is the number of long characters that a Char can name.
const maxLong = 1 << 24

// pack does not limit the size to its 5 bits. A character of 32 bytes then
// changes the width and has the size 0, which is what C tmux does.
func pack(size, width uint8, low uint32) Char {
	return Char(uint32(size)<<24 | (uint32(width)+1)<<29 | low)
}

// One returns the Char of the byte c, which takes one column.
func One(c byte) Char {
	return pack(1, 1, uint32(c))
}

// Is reports whether c is the byte b in one column.
func (c Char) Is(b byte) bool {
	// The two bytes in the middle mean nothing for a character of one byte.
	return c&0xff0000ff == One(b)
}

// Byte returns the byte of a character of one byte in one column.
func (c Char) Byte() (byte, bool) {
	return byte(c), c.Size() == 1 && c.Width() == 1
}

// Size returns the number of bytes.
func (c Char) Size() int {
	return int(c >> 24 & 0x1f)
}

// Width returns the number of columns.
func (c Char) Width() int {
	return int(c>>29) - 1
}

// ClusterWidth is a value of the option unicode-cluster-width.
type ClusterWidth uint8

// The values of unicode-cluster-width, in the order of tmux.
const (
	ClusterNarrow ClusterWidth = iota
	ClusterWide
	ClusterSeparate
)

// Range is a range of codepoints with both of its ends.
type Range struct {
	First, Last rune
}

// InRanges reports whether r is in one of the ranges, which are in order.
func InRanges(r rune, ranges []Range) bool {
	i := sort.Search(len(ranges), func(i int) bool { return ranges[i].Last >= r })
	return i < len(ranges) && ranges[i].First <= r
}

// widthSpan is a range of codepoints for which an option sets the width.
type widthSpan struct {
	first, last rune
	width       uint8
}

// Table is what the characters of one server share: the options that change a
// width, and the characters that do not fit in a Char. One goroutine uses it
// (D102).
type Table struct {
	ambiguousWide bool
	cluster       ClusterWidth
	// widths is in order and no two spans overlap.
	widths []widthSpan

	index map[string]uint32
	long  []string
}

// NewTable returns a table with the default options of tmux.
func NewTable() *Table {
	return &Table{
		cluster: ClusterSeparate,
		widths:  slices.Clone(defaultWidths),
		index:   make(map[string]uint32),
	}
}

// Settings are the options of tmux that change a width.
type Settings struct {
	// AmbiguousWide says that ambiguous-width is 2.
	AmbiguousWide bool
	// Cluster is unicode-cluster-width.
	Cluster ClusterWidth
	// Widths is codepoint-widths. An entry is CHARACTER=WIDTH, U+HEX=WIDTH
	// or U+HEX-U+HEX=WIDTH, and a later entry wins. An entry that is wrong
	// has no effect, as in tmux.
	Widths []string
}

// Configure replaces the options. A Data and a Char keep the width that they
// have.
func (t *Table) Configure(s Settings) {
	t.ambiguousWide, t.cluster = s.AmbiguousWide, s.Cluster
	t.widths = slices.Clone(defaultWidths)
	for _, entry := range s.Widths {
		if span, ok := parseWidth(entry); ok {
			t.setWidth(span)
		}
	}
}

// AmbiguousWide reports whether a character with an ambiguous width takes two
// columns.
func (t *Table) AmbiguousWide() bool {
	return t.ambiguousWide
}

// Cluster returns the option unicode-cluster-width.
func (t *Table) Cluster() ClusterWidth {
	return t.cluster
}

// setWidth puts one span in the place of the parts that it covers.
func (t *Table) setWidth(s widthSpan) {
	i := sort.Search(len(t.widths), func(i int) bool { return t.widths[i].last >= s.first })
	j := i
	for j < len(t.widths) && t.widths[j].first <= s.last {
		j++
	}
	put := make([]widthSpan, 0, 3)
	if i < j && t.widths[i].first < s.first {
		old := t.widths[i]
		put = append(put, widthSpan{old.first, s.first - 1, old.width})
	}
	put = append(put, s)
	if i < j && t.widths[j-1].last > s.last {
		old := t.widths[j-1]
		put = append(put, widthSpan{s.last + 1, old.last, old.width})
	}
	t.widths = slices.Replace(t.widths, i, j, put...)
}

func parseWidth(s string) (widthSpan, bool) {
	name, value, ok := strings.Cut(s, "=")
	if !ok {
		return widthSpan{}, false
	}
	n, ok := parseNumber(value)
	if !ok || n < 0 || n > 2 {
		return widthSpan{}, false
	}
	if hex, ok := strings.CutPrefix(name, "U+"); ok {
		first, rest, ok := parseHex(hex)
		if !ok {
			return widthSpan{}, false
		}
		last := first
		if rest != "" {
			hex, ok := strings.CutPrefix(rest, "-U+")
			if !ok {
				return widthSpan{}, false
			}
			last, rest, ok = parseHex(hex)
			if !ok || rest != "" || last < first {
				return widthSpan{}, false
			}
		}
		return widthSpan{first, last, uint8(n)}, true
	}
	if len(name) == 1 && name[0] < 0x80 {
		return widthSpan{rune(name[0]), rune(name[0]), uint8(n)}, true
	}
	r, size := readRune(name)
	if size == 0 || size != len(name) {
		return widthSpan{}, false
	}
	return widthSpan{r, r, uint8(n)}, true
}

// parseNumber reads a decimal number as strtonum(3) does.
func parseNumber(s string) (int64, bool) {
	n, err := strconv.ParseInt(strings.TrimLeft(s, " \t\n\v\f\r"), 10, 64)
	return n, err == nil
}

// parseHex reads a number from 1 to the largest int from the start of s, as
// strtoull(3) does, and returns the rest of s.
func parseHex(s string) (rune, string, bool) {
	s = strings.TrimLeft(s, " \t\n\v\f\r")
	minus := strings.HasPrefix(s, "-")
	if minus || strings.HasPrefix(s, "+") {
		s = s[1:]
	}
	digits := func(s string) int {
		i := 0
		for i < len(s) && strings.IndexByte("0123456789abcdefABCDEF", s[i]) >= 0 {
			i++
		}
		return i
	}
	if len(s) > 2 && s[0] == '0' && (s[1] == 'x' || s[1] == 'X') && digits(s[2:]) > 0 {
		s = s[2:]
	}
	i := digits(s)
	n, err := strconv.ParseUint(s[:i], 16, 64)
	switch {
	case errors.Is(err, strconv.ErrRange):
		return 0, "", false
	case minus:
		n = -n
	}
	if n == 0 || n > 1<<31-1 {
		return 0, "", false
	}
	return rune(n), s[i:], true
}

// RuneWidth returns the number of columns of r with the options of the table.
func (t *Table) RuneWidth(r rune) int {
	i := sort.Search(len(t.widths), func(i int) bool { return t.widths[i].last >= r })
	if i < len(t.widths) && t.widths[i].first <= r {
		return int(t.widths[i].width)
	}
	w := width.Rune(r)
	if w == 1 && t.ambiguousWide && InRanges(r, ambiguous) {
		return 2
	}
	return w
}

// Pack returns d in 32 bits. It reports false when the table is full, and the
// result is then a space.
func (t *Table) Pack(d *Data) (Char, bool) {
	if d.Width > 2 {
		panic("char: a character has a width of more than two columns")
	}
	switch {
	case d.Size <= 3:
		return pack(d.Size, d.Width, uint32(d.Bytes[2])<<16|uint32(d.Bytes[1])<<8|uint32(d.Bytes[0])), true
	case d.Size <= Size:
		if n, ok := t.index[string(d.bytes())]; ok {
			return pack(d.Size, d.Width, n), true
		}
		if n := len(t.long); n < maxLong {
			s := d.String()
			t.long = append(t.long, s)
			t.index[s] = uint32(n)
			return pack(d.Size, d.Width, uint32(n)), true
		}
	}
	switch d.Width {
	case 0:
		return pack(0, 0, 0), false
	case 1:
		return pack(1, 1, 0x20), false
	}
	return pack(1, 1, 0x2020), false
}

// Unpack returns the character c, which Pack of the same table made. An
// unknown one becomes spaces.
func (t *Table) Unpack(c Char) Data {
	d := Data{Have: uint8(c.Size()), Size: uint8(c.Size()), Width: uint8(c.Width())}
	if d.Size <= 3 {
		d.Bytes[0], d.Bytes[1], d.Bytes[2] = byte(c), byte(c>>8), byte(c>>16)
		return d
	}
	if n := int(c & (maxLong - 1)); n < len(t.long) {
		copy(d.Bytes[:d.Size], t.long[n])
		return d
	}
	for i := range d.Size {
		d.Bytes[i] = ' '
	}
	return d
}
