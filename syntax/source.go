package syntax

// This file ports src/source.rs of brush-parser.

import "strconv"

// Position is a position in the text of a script.
type Position struct {
	// Offset is the offset in bytes from the start of the text, from 0.
	Offset int
	// Line is the line, from 1.
	Line int
	// Column is the column, from 1. It counts characters, not bytes.
	Column int
}

// String returns the position as "line,column".
func (p Position) String() string {
	return strconv.Itoa(p.Line) + "," + strconv.Itoa(p.Column)
}

// Add returns the position moved by off.
func (p Position) Add(off PositionOffset) Position {
	col := off.Column + 1
	if off.Line == 0 {
		col = p.Column + off.Column
	}
	return Position{
		Offset: p.Offset + off.Offset,
		Line:   p.Line + off.Line,
		Column: col,
	}
}

// PositionOffset is the distance between two positions.
type PositionOffset struct {
	// Offset is the distance in bytes.
	Offset int
	// Line is the distance in lines.
	Line int
	// Column is the distance in columns.
	Column int
}

// Span is a stretch of the text of a script. End is the position after the
// last character.
type Span struct {
	Start Position
	End   Position
}

// Len returns the length of the span in bytes.
func (s Span) Len() int {
	return s.End.Offset - s.Start.Offset
}

// spanWithin returns the span from the start of start to the end of end.
func spanWithin(start, end Span) Span {
	return Span{Start: start.Start, End: end.End}
}
