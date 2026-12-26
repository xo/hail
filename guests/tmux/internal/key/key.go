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

// This file has the key codes and the modes from tmux.h of tmux (D107).

// Package key has the keys of tmux: their codes, their names, and the bytes
// that a program in a pane gets for each of them.
//
// A code has the same number as in C tmux, because a format and a script can
// show it.
package key

import "strconv"

// Code is a key with its modifiers and flags. The low 32 bits are a packed
// character (see [Chars]), or a number whose meaning depends on the type.
type Code uint64

// The modifiers of a key.
const (
	Meta  Code = 0x00100000000000
	Ctrl  Code = 0x00200000000000
	Shift Code = 0x00400000000000
)

// The flags of a key.
const (
	// Literal marks a byte that goes to the pane as it is.
	Literal Code = 0x01000000000000
	// Keypad marks a key of the numeric keypad.
	Keypad Code = 0x02000000000000
	// Cursor marks an arrow key.
	Cursor Code = 0x04000000000000
	// ImpliedMeta marks a key whose sequence holds the modifier Meta, so that
	// no escape goes before it.
	ImpliedMeta Code = 0x08000000000000
	// BuildModifiers marks a sequence with a place for the modifiers.
	BuildModifiers Code = 0x10000000000000
	// VI marks a key of the vi mode.
	VI Code = 0x20000000000000
	// Sent marks a key that a command sent.
	Sent Code = 0x40000000000000
	// Paste marks a key that is part of a paste.
	Paste Code = 0x80000000000000
)

// The masks for the parts of a code.
const (
	MaskType      Code = 0x0000ff00000000
	MaskModifiers Code = 0x00ff0000000000
	MaskFlags     Code = 0xff000000000000
	MaskKey       Code = 0x0000ffffffffff
)

// MaxUser is the highest number of a user key.
const MaxUser = 1000

// ClickTimeout is the longest time between the clicks of a double click, in
// milliseconds.
const ClickTimeout = 300

// Type is the kind of a key, which is the third part of its code.
type Type uint8

// The types of a key.
const (
	TypeUnicode Type = iota
	TypeUser
	TypeFunction
	TypeMouseMove
	TypeMouseDown
	TypeMouseUp
	TypeMouseDrag
	TypeMouseDragEnd
	TypeWheelDown
	TypeWheelUp
	TypeSecondClick
	TypeDoubleClick
	TypeTripleClick
	// TypeNone is the number after the last type.
	TypeNone
)

// typeShift is the place of the type in a code.
const typeShift = 32

// The control characters of C0.
const (
	C0NUL Code = iota
	C0SOH
	C0STX
	C0ETX
	C0EOT
	C0ENQ
	C0ASC
	C0BEL
	C0BS
	C0HT
	C0LF
	C0VT
	C0FF
	C0CR
	C0SO
	C0SI
	C0DLE
	C0DC1
	C0DC2
	C0DC3
	C0DC4
	C0NAK
	C0SYN
	C0ETB
	C0CAN
	C0EM
	C0SUB
	C0ESC
	C0FS
	C0GS
	C0RS
	C0US
)

// User is the user key 0. The others follow it.
const User = Code(TypeUser) << typeShift

// The keys that are not a character.
const (
	None Code = Code(TypeFunction)<<typeShift + iota
	Unknown

	FocusIn
	FocusOut

	// Any stands for each key that a key table does not have.
	Any

	PasteStart
	PasteEnd

	Backspace

	F1
	F2
	F3
	F4
	F5
	F6
	F7
	F8
	F9
	F10
	F11
	F12
	Insert
	Delete
	Home
	End
	PageDown
	PageUp
	BackTab

	Up
	Down
	Left
	Right

	KPSlash
	KPStar
	KPMinus
	KPSeven
	KPEight
	KPNine
	KPPlus
	KPFour
	KPFive
	KPSix
	KPOne
	KPTwo
	KPThree
	KPEnter
	KPZero
	KPPeriod

	ReportDarkTheme
	ReportLightTheme

	// These are answers of a terminal, and no binding gets them.
	ReportClipboard
	ReportSync
	ReportKittyGraphics
	ReportDA
	ReportDA2
	ReportXDA
	ReportColours
	ReportPalette
	ReportWindowSize
	ReportProgramStatus

	// Mouse is an event of the mouse without a class.
	Mouse
	// Dragging is an event while a drag is in progress.
	Dragging
	// DoubleClick is the end of the time for a third click.
	DoubleClick
)

// Location is the place of the mouse in a mouse key.
type Location uint8

// The locations of the mouse.
const (
	LocationPane Location = iota
	LocationStatus
	LocationStatusLeft
	LocationStatusRight
	LocationStatusDefault
	LocationSideStatusBorder
	LocationBorder
	LocationScrollbarUp
	LocationScrollbarSlider
	LocationScrollbarDown
	LocationEmpty
	// LocationControl0 is the first of the ten controls, which are in order.
	LocationControl0
	LocationControl1
	LocationControl2
	LocationControl3
	LocationControl4
	LocationControl5
	LocationControl6
	LocationControl7
	LocationControl8
	LocationControl9
	LocationSideStatus
	LocationSideStatusLeft
	LocationSideStatusRight
	LocationSideStatusDefault
	// LocationSideStatusControl0 is the first of ten, which are in order.
	LocationSideStatusControl0
	LocationSideStatusControl1
	LocationSideStatusControl2
	LocationSideStatusControl3
	LocationSideStatusControl4
	LocationSideStatusControl5
	LocationSideStatusControl6
	LocationSideStatusControl7
	LocationSideStatusControl8
	LocationSideStatusControl9
	// LocationNowhere is the number after the last location.
	LocationNowhere
)

// buttonShift is the place of the button in the code of a mouse key.
const buttonShift = 8

// MouseKey returns the key for the type t, the button and the location. The
// button is 0 for a type that has none, or 1 to 3 or 6 to 11.
func MouseKey(t Type, button uint8, l Location) Code {
	return Code(t)<<typeShift | Code(button)<<buttonShift | Code(l)
}

// Type returns the type of the key.
func (c Code) Type() Type {
	return Type(c & MaskType >> typeShift)
}

// Base returns the key without its modifiers and flags.
func (c Code) Base() Code {
	return c & MaskKey
}

// Button returns the button of a mouse key.
func (c Code) Button() uint8 {
	return uint8(c >> buttonShift)
}

// Location returns the location of a mouse key.
func (c Code) Location() Location {
	return Location(c)
}

// IsUnicode reports whether the key is a packed character.
func (c Code) IsUnicode() bool {
	return c.Type() == TypeUnicode && c.Base() > 0x7f
}

// IsUser reports whether the key is a user key.
func (c Code) IsUser() bool {
	return c.Type() == TypeUser
}

// IsSpecial reports whether the key is one of the keys from [None] to
// [DoubleClick].
func (c Code) IsSpecial() bool {
	return c.Type() == TypeFunction
}

// IsMouse reports whether the key is a key of the mouse.
func (c Code) IsMouse() bool {
	return c.Base() == Mouse || c.Type() >= TypeMouseMove && c.Type() <= TypeTripleClick
}

// IsPaste reports whether the key is the start or the end of a paste.
func (c Code) IsPaste() bool {
	return c.Base() == PasteStart || c.Base() == PasteEnd
}

// String returns the number of the code, as tmux shows it in its log. Use
// [Code.Text] for the name.
func (c Code) String() string {
	return "0x" + strconv.FormatUint(uint64(c), 16)
}

// Chars packs a character into 32 bits and unpacks it, as utf8_from_data and
// utf8_to_data of tmux do. The packed form holds the width of the character,
// which depends on options. For a character of more than three bytes it holds
// the place of the character in a table of the server.
type Chars interface {
	// Pack packs the character whose bytes are s. It returns false when s is
	// not a character, or when the table is full.
	Pack(s string) (uint32, bool)
	// Unpack returns the bytes of a packed character. When the table does not
	// have it, the bytes are spaces.
	Unpack(c uint32) string
}

// Mode is a set of the modes of a screen.
type Mode uint32

// The modes of a screen.
const (
	ModeCursor Mode = 1 << iota
	ModeInsert
	ModeKeypadCursor
	ModeKeypad
	ModeWrap
	ModeMouseStandard
	ModeMouseButton
	ModeCursorBlinking
	ModeMouseUTF8
	ModeMouseSGR
	ModeBracketPaste
	ModeFocus
	ModeMouseAll
	ModeOrigin
	ModeCRLF
	ModeKeysExtended
	ModeCursorVeryVisible
	ModeCursorBlinkingSet
	ModeKeysExtended2
	ModeThemeUpdates
	ModeSync
)

// The groups of modes.
const (
	AllModes         Mode = 0xffffff
	AllMouseModes         = ModeMouseStandard | ModeMouseButton | ModeMouseAll
	MotionMouseModes      = ModeMouseButton | ModeMouseAll
	CursorModes           = ModeCursor | ModeCursorBlinking | ModeCursorVeryVisible
	ExtendedKeyModes      = ModeKeysExtended | ModeKeysExtended2
)
