/*
 * Copyright (c) 2007 Nicholas Marriott <nicholas.marriott@gmail.com>
 * Copyright (c) 2014 Tiago Cunha <tcunha@users.sourceforge.net>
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

// This file translates style.c of tmux (D107).

// Package style holds the styles of tmux: the colours and attributes of a text,
// and where a status line puts it. An option or a format writes a style as
// words such as fg=red,bold,align=centre.
package style

import (
	"strconv"
	"strings"

	"github.com/xo/hail/guests/tmux/internal/char"
	"github.com/xo/hail/guests/tmux/internal/cmdlang"
	"github.com/xo/hail/guests/tmux/internal/colour"
	"github.com/xo/hail/guests/tmux/internal/grid"
)

const (
	// maxURI is the largest size of the address of a link.
	maxURI = 4096
	// maxWord is the largest size of one word of a style.
	maxWord = maxURI + 31
	// maxRangeString is the largest size of the text of a user range.
	maxRangeString = 15
	// maxColumns is the largest width and padding.
	maxColumns = 1000

	delimiters = " ,\n"
)

// Align is the place of a text in a status line.
type Align uint8

// The places of a text.
const (
	AlignDefault Align = iota
	AlignLeft
	AlignCentre
	AlignRight
	AlignAbsoluteCentre
)

// List says how a text belongs to the list of a status line, which scrolls
// when it is too long.
type List uint8

// The parts of a list.
const (
	ListOff List = iota
	ListOn
	// ListFocus is the part that stays visible.
	ListFocus
	// ListLeftMarker and ListRightMarker are the texts that show that the
	// list goes on.
	ListLeftMarker
	ListRightMarker
)

// RangeType says what a click of the mouse on a text means.
type RangeType uint8

// The types of a range.
const (
	RangeNone RangeType = iota
	RangeLeft
	RangeRight
	RangePane
	RangeWindow
	RangeSession
	RangeUser
	RangeControl
)

// DefaultType says what a style does to the default style of a format.
type DefaultType uint8

// The changes to the default style.
const (
	DefaultBase DefaultType = iota
	DefaultPush
	DefaultPop
	DefaultSet
)

// Unset is the Width and the Pad of a style that does not give one.
const Unset = -1

// Style is a style. [New] makes one. The zero value is not a default style.
type Style struct {
	// Cell has the colours, the attributes and the flags. Its character is
	// for the scrollbars.
	Cell grid.Cell
	// Link is the address of a hyperlink, or empty.
	Link string

	// Fill is the colour of the rest of the line, or [colour.Default].
	Fill colour.Colour
	// Dim takes light from the colours, by a percentage.
	Dim int
	// Ignore makes a format show the styles after it as text.
	Ignore bool
	// NewLine ends the line of a status line at the side.
	NewLine bool

	Align   Align
	List    List
	Default DefaultType

	Range RangeType
	// RangeArgument is the number of the pane, the window, the session or
	// the control.
	RangeArgument uint32
	// RangeString is the text of a range of the user.
	RangeString string

	// Width is a number of columns, or a percentage with WidthPercent.
	Width        int
	WidthPercent bool
	// Pad is a number of columns.
	Pad int
}

// New returns the style that has the look of a cell and nothing else.
func New(c *grid.Cell) Style {
	return Style{Cell: *c, Fill: colour.Default, Width: Unset, Pad: Unset}
}

// NewDefault returns the default style.
func NewDefault() Style {
	c := grid.DefaultCell()
	return New(&c)
}

// Parse adds the words of a text to the style. The word default, and a colour
// default, take the look of base. When Parse reports false, the text has a word
// that is not valid and the style stays as it was.
func (s *Style) Parse(base *grid.Cell, text string) bool {
	next := *s
	for {
		text = strings.TrimLeft(text, delimiters)
		if text == "" {
			break
		}
		word := text
		if i := strings.IndexAny(text, delimiters); i >= 0 {
			word = text[:i]
		}
		text = text[len(word):]
		if len(word) > maxWord || !next.parseWord(base, word) {
			return false
		}
	}
	*s = next
	return true
}

// parseWord adds one word to the style.
func (s *Style) parseWord(base *grid.Cell, word string) bool {
	name := lower(word)
	switch name {
	case "default":
		s.Cell.FG, s.Cell.BG, s.Cell.US = base.FG, base.BG, base.US
		s.Cell.Attr, s.Cell.Flags = base.Attr, base.Flags
		s.Link = ""
		return true
	case "ignore":
		s.Ignore = true
		return true
	case "noignore":
		s.Ignore = false
		return true
	case "push-default":
		s.Default = DefaultPush
		return true
	case "pop-default":
		s.Default = DefaultPop
		return true
	case "set-default":
		s.Default = DefaultSet
		return true
	case "nl":
		s.NewLine = true
		return true
	case "nolist":
		s.List = ListOff
		return true
	case "norange":
		s.setRange(RangeNone, 0, "")
		return true
	case "noalign":
		s.Align = AlignDefault
		return true
	case "none":
		s.Cell.Attr = 0
		return true
	}

	key, value, ok := strings.Cut(word, "=")
	key = lower(key)
	if ok && value == "" {
		// Only a link can be empty.
		if key == "link" {
			s.Link = ""
			return true
		}
		return false
	}
	if ok {
		switch key {
		case "list":
			return s.parseList(lower(value))
		case "range":
			return s.parseRange(value)
		case "align":
			return s.parseAlign(lower(value))
		case "fill":
			return parseColour(&s.Fill, colour.Default, value)
		case "fg":
			return parseColour(&s.Cell.FG, base.FG, value)
		case "bg":
			return parseColour(&s.Cell.BG, base.BG, value)
		case "us":
			return parseColour(&s.Cell.US, base.US, value)
		case "dim":
			n, ok := parseNumber(strings.TrimSuffix(value, "%"), 100)
			if ok {
				s.Dim = int(n)
			}
			return ok
		case "width":
			return s.parseWidth(value)
		case "pad":
			n, ok := parseNumber(value, maxColumns)
			if ok {
				s.Pad = int(n)
			}
			return ok
		case "link":
			s.Link = link(value)
			return true
		}
	}

	if len(word) > 2 && strings.HasPrefix(name, "no") {
		// Unlike the other words, these two are in lower case only.
		switch word[2:] {
		case "link":
			s.Link = ""
			return true
		case "attr":
			s.Cell.Attr |= colour.AttrNone
			return true
		}
		attr, ok := colour.ParseAttr(word[2:])
		s.Cell.Attr &^= attr
		return ok
	}
	attr, ok := colour.ParseAttr(word)
	s.Cell.Attr |= attr
	return ok
}

func (s *Style) parseList(value string) bool {
	for i, name := range listNames {
		if name != "" && value == name {
			s.List = List(i)
			return true
		}
	}
	return false
}

func (s *Style) parseAlign(value string) bool {
	for i, name := range alignNames {
		if name != "" && value == name {
			s.Align = Align(i)
			return true
		}
	}
	return false
}

func (s *Style) parseWidth(value string) bool {
	// A percent sign alone is not a percentage, and not a number either.
	number, percent := strings.CutSuffix(value, "%")
	limit := int64(maxColumns)
	if percent {
		limit = 100
	}
	n, ok := parseNumber(number, limit)
	if ok {
		s.Width, s.WidthPercent = int(n), percent
	}
	return ok
}

// parseRange reads the value of range=. Like C tmux, it ignores a type that it
// does not know.
func (s *Style) parseRange(value string) bool {
	name, argument, ok := strings.Cut(value, "|")
	if ok && argument == "" {
		return false
	}
	var t RangeType
	switch lower(name) {
	case "left", "right":
		if ok {
			return false
		}
		t = RangeLeft
		if lower(name) == "right" {
			t = RangeRight
		}
		s.setRange(t, 0, "")
		return true
	case "user":
		if ok {
			s.setRange(RangeUser, 0, argument[:min(len(argument), maxRangeString)])
		}
		return ok
	case "control":
		n, ok := parseNumber(argument, 9)
		if ok {
			s.setRange(RangeControl, n, "")
		}
		return ok
	case "window":
		t = RangeWindow
	case "pane":
		t = RangePane
		argument, ok = strings.CutPrefix(argument, "%")
	case "session":
		t = RangeSession
		argument, ok = strings.CutPrefix(argument, "$")
	default:
		return true
	}
	if !ok {
		return false
	}
	n, ok := parseNumber(argument, 1<<32-1)
	if ok {
		s.setRange(t, n, "")
	}
	return ok
}

func (s *Style) setRange(t RangeType, argument uint32, text string) {
	s.Range, s.RangeArgument, s.RangeString = t, argument, text
}

// ParseColour makes s the style that has the look of base and one colour of the
// text, which an option for a colour has. An empty text is no colour. It
// reports false when there is no such colour.
func (s *Style) ParseColour(base *grid.Cell, text string) bool {
	*s = New(base)
	if text == "" {
		s.Cell.FG = colour.None
		return true
	}
	return parseColour(&s.Cell.FG, base.FG, text)
}

// parseColour sets c to the colour that a text names, or to base for the
// default colour.
func parseColour(c *colour.Colour, base colour.Colour, text string) bool {
	n, ok := colour.Parse(text)
	switch {
	case !ok:
		return false
	case n == colour.Default:
		n = base
	}
	*c = n
	return true
}

func parseNumber(s string, limit int64) (uint32, bool) {
	n, err := cmdlang.ParseNumber(s, 0, limit)
	return uint32(n), err == nil
}

// link returns the address of a link as tmux keeps it, or nothing when it is
// too long.
func link(uri string) string {
	uri = char.Escape(uri, char.VisOctal|char.VisCStyle)
	if len(uri) > maxURI {
		return ""
	}
	return uri
}

// lower changes only the letters of ASCII, as C does in a locale of UTF-8.
func lower(s string) string {
	b := []byte(s)
	for i, c := range b {
		if c >= 'A' && c <= 'Z' {
			b[i] = c + 'a' - 'A'
		}
	}
	return string(b)
}

var (
	listNames    = [...]string{"", "on", "focus", "left-marker", "right-marker"}
	alignNames   = [...]string{"", "left", "centre", "right", "absolute-centre"}
	defaultNames = [...]string{"", "push-default", "pop-default", "set-default"}
)

// String returns the style as Parse reads it, or default. Three words are
// missing from it, as in C tmux: ignore, nl and the range of a control.
func (s *Style) String() string {
	var words []string
	add := func(name, value string) { words = append(words, name+"="+value) }
	if s.List != ListOff {
		add("list", listNames[s.List])
	}
	if s.Range != RangeNone {
		add("range", s.rangeText())
	}
	if s.Align != AlignDefault {
		add("align", alignNames[s.Align])
	}
	if s.Default != DefaultBase {
		words = append(words, defaultNames[s.Default])
	}
	if s.Fill != colour.Default {
		add("fill", s.Fill.String())
	}
	if s.Dim != 0 {
		add("dim", strconv.Itoa(s.Dim)+"%")
	}
	if s.Cell.FG != colour.Default {
		add("fg", s.Cell.FG.String())
	}
	if s.Cell.BG != colour.Default {
		add("bg", s.Cell.BG.String())
	}
	if s.Cell.US != colour.Default {
		add("us", s.Cell.US.String())
	}
	if s.Cell.Attr != 0 {
		words = append(words, s.Cell.Attr.String())
	}
	if s.Width >= 0 {
		width := strconv.Itoa(s.Width)
		if s.WidthPercent {
			width += "%"
		}
		add("width", width)
	}
	if s.Pad >= 0 {
		add("pad", strconv.Itoa(s.Pad))
	}
	if s.Link != "" {
		add("link", s.Link)
	}
	if len(words) == 0 {
		return "default"
	}
	return strings.Join(words, ",")
}

func (s *Style) rangeText() string {
	n := strconv.FormatUint(uint64(s.RangeArgument), 10)
	switch s.Range {
	case RangeLeft:
		return "left"
	case RangeRight:
		return "right"
	case RangePane:
		return "pane|%" + n
	case RangeWindow:
		return "window|" + n
	case RangeSession:
		return "session|$" + n
	case RangeUser:
		return "user|" + s.RangeString
	}
	// C has no text for a control and prints what is left from the list.
	return listNames[s.List]
}

// AddTo puts the colours that the style has, and its attributes, on a cell.
func (s *Style) AddTo(c *grid.Cell) {
	if s.Cell.FG != colour.Default {
		c.FG = s.Cell.FG
	}
	if s.Cell.BG != colour.Default {
		c.BG = s.Cell.BG
	}
	if s.Cell.US != colour.Default {
		c.US = s.Cell.US
	}
	c.Attr |= s.Cell.Attr
}

// The width and the padding of a scrollbar without one of its own.
const (
	scrollbarWidth = 1
	scrollbarPad   = 0
)

// Scrollbar returns the style of the scrollbar of a pane, from the option
// pane-scrollbars-style and its default. A format in them is expanded already.
// A value that is not valid counts as the default.
func Scrollbar(fallback, value string) Style {
	base := grid.DefaultCell()
	s := New(&base)
	s.Parse(&base, fallback)
	if !s.Parse(&base, value) {
		s.Parse(&base, fallback)
	}
	if s.Width < 1 {
		s.Width = scrollbarWidth
	}
	if s.Pad < 0 {
		s.Pad = scrollbarPad
	}
	s.Cell.Data = char.OneByte(' ')
	return s
}

// Range is a part of a line that the mouse can click.
type Range struct {
	Type     RangeType
	Argument uint32
	String   string

	// Start is the first column, and End the one after the last.
	Start, End int
	// Row is the row in an area with more than one.
	Row int
}

// Ranges are the ranges of a line or an area, in the order in which they were
// made.
type Ranges []Range

// At returns the first range at a column of a line.
func (r Ranges) At(x int) (Range, bool) {
	for _, one := range r {
		if x >= one.Start && x < one.End {
			return one, true
		}
	}
	return Range{}, false
}

// AtRow returns the first range at a column and a row of an area.
func (r Ranges) AtRow(x, y int) (Range, bool) {
	for _, one := range r {
		if x >= one.Start && x < one.End && y == one.Row {
			return one, true
		}
	}
	return Range{}, false
}
