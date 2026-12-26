/*
 * Copyright (c) 2007 Nicholas Marriott <nicholas.marriott@gmail.com>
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

// This file translates the structs and constants of a grid in tmux.h of tmux
// (D107).

package grid

import (
	"strings"

	"github.com/xo/hail/guests/tmux/internal/char"
	"github.com/xo/hail/guests/tmux/internal/colour"
)

// Attr is a set of attributes of a cell.
type Attr = colour.Attr

// The attributes of a cell. The package colour describes them.
const (
	AttrBright        = colour.AttrBright
	AttrDim           = colour.AttrDim
	AttrUnderscore    = colour.AttrUnderscore
	AttrBlink         = colour.AttrBlink
	AttrReverse       = colour.AttrReverse
	AttrHidden        = colour.AttrHidden
	AttrItalics       = colour.AttrItalics
	AttrCharset       = colour.AttrCharset
	AttrStrikethrough = colour.AttrStrikethrough
	AttrUnderscore2   = colour.AttrUnderscore2
	AttrUnderscore3   = colour.AttrUnderscore3
	AttrUnderscore4   = colour.AttrUnderscore4
	AttrUnderscore5   = colour.AttrUnderscore5
	AttrOverline      = colour.AttrOverline
	AttrNone          = colour.AttrNone
	AttrAllUnderscore = colour.AttrAllUnderscore
	AttrSeparateReset = colour.AttrSeparateReset
)

// CellFlags is a set of flags of a cell.
type CellFlags uint16

// The flags of a cell.
const (
	// FlagFG256 and FlagBG256 say that a compact cell has one of the 256
	// colours. A [Cell] does not have them.
	FlagFG256 CellFlags = 1 << iota
	FlagBG256
	// FlagPadding marks the columns after the first of a wide character.
	FlagPadding
	// FlagExtended says that the grid keeps the cell in its long form. A Cell
	// does not have it.
	FlagExtended
	FlagSelected
	// FlagNoPalette says that the palette of the pane does not change the
	// colours.
	FlagNoPalette
	// FlagCleared marks a cell that was erased and not written.
	FlagCleared
	// FlagTab marks a tab, whose width is the one of the cell.
	FlagTab
	FlagNoErase
)

// LineFlags is a set of flags of a line.
type LineFlags uint16

// The flags of a line.
const (
	// LineWrapped says that the text goes on in the next line.
	LineWrapped LineFlags = 1 << iota
	// LineExtended says that the line has a cell in the long form.
	LineExtended
	// LineDead marks a line that a reflow used up.
	LineDead
	// The next five mark the places of OSC 133 in the line.
	LineStartPrompt
	LineSecondPrompt
	LineStartCommand
	LineStartOutput
	LineEndOutput
	// LineHyperlink says that the line had a hyperlink.
	LineHyperlink
	// LineEndOutputStatus says that the program gave a status at the end.
	LineEndOutputStatus
	// LineNeedsCompact says that long cells can be without an owner.
	LineNeedsCompact

	// LineOSC133 is every flag of OSC 133.
	LineOSC133 = LineStartPrompt | LineSecondPrompt | LineStartCommand | LineStartOutput | LineEndOutput |
		LineEndOutputStatus
)

// StringFlags says how [Grid.StringCells] writes the cells.
type StringFlags uint8

// The flags of StringCells.
const (
	// StringWithSequences writes the colours and attributes as SGR.
	StringWithSequences StringFlags = 1 << iota
	// StringEscapeSequences writes a control character as \ and its number.
	StringEscapeSequences
	// StringTrimSpaces removes the spaces at the end.
	StringTrimSpaces
	// StringUsedOnly is for the callers. The grid does not read it.
	StringUsedOnly
	// StringEmptyCells writes the cells after the last used one too.
	StringEmptyCells
)

// The kinds of a cell of a border, which are places in [CellBorders]. The
// letters give the directions in which the line goes on: up, down, left and
// right.
const (
	CellInside = iota
	CellUD
	CellLR
	CellRD
	CellLD
	CellRU
	CellLU
	CellLRD
	CellLRU
	CellURD
	CellULD
	CellLRUD
	CellNone
	CellScrollbar
)

const (
	// CellBorders holds the character of the alternative set for each kind.
	CellBorders = " xqlkmjwvtun~"
	// SimpleBorders holds a character of ASCII for each kind.
	SimpleBorders = " |-+++++++++."
	// PaddedBorders holds a space for each kind.
	PaddedBorders = "             "
)

// Whitespace holds the characters between two words.
const Whitespace = "\t "

// Cell is one cell of a grid in full.
type Cell struct {
	Data  char.Data
	Attr  Attr
	Flags CellFlags
	// FG, BG and US are the colours of the text, the background and the
	// underscore.
	FG, BG, US colour.Colour
	// Link is the number of a hyperlink in a [Links], or 0.
	Link uint32
}

// DefaultCell returns the cell that a grid has where nothing was written.
func DefaultCell() Cell {
	return Cell{Data: char.OneByte(' '), FG: colour.Default, BG: colour.Default, US: colour.Default}
}

// paddingCell returns the only kind of cell without a width.
func paddingCell() Cell {
	c := DefaultCell()
	c.Data = paddingData()
	c.Flags = FlagPadding
	return c
}

func paddingData() char.Data {
	return char.Data{Bytes: [char.Size]byte{'!'}}
}

// SetTab makes c a tab of this width, which is at most [char.Size].
func (c *Cell) SetTab(width int) {
	c.Flags |= FlagTab
	c.Flags &^= FlagPadding
	c.Data = char.Data{Have: uint8(width), Size: uint8(width), Width: uint8(width)}
	for i := range min(width, char.Size) {
		c.Data.Bytes[i] = ' '
	}
}

// LooksEqual reports whether the two cells have the same style.
func (c *Cell) LooksEqual(o *Cell) bool {
	return c.FG == o.FG && c.BG == o.BG && c.US == o.US && c.Attr == o.Attr && c.Link == o.Link &&
		c.Flags&^FlagCleared == o.Flags&^FlagCleared
}

// Equal reports whether the two cells have the same style and text.
func (c *Cell) Equal(o *Cell) bool {
	return c.LooksEqual(o) && c.Data.Width == o.Data.Width && c.Data.Size == o.Data.Size && c.Data.String() == o.Data.String()
}

// OSC133 holds the columns of the marks of OSC 133 in a line. The flags of the
// line say which ones it has.
type OSC133 struct {
	PromptCol, CommandCol, OutputStartCol, OutputEndCol uint16
	// ExitStatus is the status of the command, with LineEndOutputStatus.
	ExitStatus uint8
}

// flagName is a flag and its name in the logs of tmux.
type flagName struct {
	flag uint16
	name string
}

func flagString(flags uint16, names []flagName) string {
	var list []string
	for _, n := range names {
		if flags&n.flag != 0 {
			list = append(list, n.name)
		}
	}
	if len(list) == 0 {
		return "NONE"
	}
	return strings.Join(list, ",")
}

var lineFlagNames = []flagName{
	{uint16(LineWrapped), "WRAPPED"},
	{uint16(LineExtended), "EXTENDED"},
	{uint16(LineNeedsCompact), "NEEDS_COMPACT"},
	{uint16(LineDead), "DEAD"},
	{uint16(LineStartPrompt), "START_PROMPT"},
	{uint16(LineSecondPrompt), "SECOND_PROMPT"},
	{uint16(LineStartCommand), "START_COMMAND"},
	{uint16(LineStartOutput), "START_OUTPUT"},
	{uint16(LineEndOutput), "END_OUTPUT"},
	{uint16(LineEndOutputStatus), "END_OUTPUT_STATUS"},
	{uint16(LineHyperlink), "HYPERLINK"},
}

// String returns the names of the flags, or NONE.
func (f LineFlags) String() string {
	return flagString(uint16(f), lineFlagNames)
}

var cellFlagNames = []flagName{
	{uint16(FlagFG256), "FG256"},
	{uint16(FlagBG256), "BG256"},
	{uint16(FlagPadding), "PADDING"},
	{uint16(FlagExtended), "EXTENDED"},
	{uint16(FlagSelected), "SELECTED"},
	{uint16(FlagCleared), "CLEARED"},
	{uint16(FlagTab), "TAB"},
	{uint16(FlagNoPalette), "NOPALETTE"},
	{uint16(FlagNoErase), "NOERASE"},
}

// String returns the names of the flags, or NONE.
func (f CellFlags) String() string {
	return flagString(uint16(f), cellFlagNames)
}

var attrNames = []flagName{
	{uint16(AttrCharset), "CHARSET"},
	{uint16(AttrBright), "BRIGHT"},
	{uint16(AttrDim), "DIM"},
	{uint16(AttrUnderscore), "UNDERSCORE"},
	{uint16(AttrBlink), "BLINK"},
	{uint16(AttrReverse), "REVERSE"},
	{uint16(AttrHidden), "HIDDEN"},
	{uint16(AttrItalics), "ITALICS"},
	{uint16(AttrStrikethrough), "STRIKETHROUGH"},
	{uint16(AttrUnderscore2), "UNDERSCORE_2"},
	{uint16(AttrUnderscore3), "UNDERSCORE_3"},
	{uint16(AttrUnderscore4), "UNDERSCORE_4"},
	{uint16(AttrUnderscore5), "UNDERSCORE_5"},
	{uint16(AttrOverline), "OVERLINE"},
}

// AttrNames returns the names of the attributes in the form of the flags. The
// names of a style are in [Attr.String].
func AttrNames(a Attr) string {
	return flagString(uint16(a), attrNames)
}
