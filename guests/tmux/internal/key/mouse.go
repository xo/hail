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

// This file translates the part of input-keys.c of tmux for the mouse, and has
// the numbers of the mouse from tmux.h (D107).

package key

import "strconv"

// Buttons is the button of an event of the mouse with its modifiers, as a
// terminal sends it.
type Buttons uint32

// The masks for the parts of [Buttons].
const (
	MouseButtons   Buttons = 195
	MouseShift     Buttons = 4
	MouseMeta      Buttons = 8
	MouseCtrl      Buttons = 16
	MouseDrag      Buttons = 32
	MouseModifiers         = MouseShift | MouseMeta | MouseCtrl
)

// The buttons, which [Buttons.Button] returns.
const (
	Button1   Buttons = 0
	Button2   Buttons = 1
	Button3   Buttons = 2
	WheelUp   Buttons = 64
	WheelDown Buttons = 65
	Button6   Buttons = 66
	Button7   Buttons = 67
	Button8   Buttons = 128
	Button9   Buttons = 129
	Button10  Buttons = 130
	Button11  Buttons = 131

	buttonRelease Buttons = 3
)

// Button returns the button without its modifiers.
func (b Buttons) Button() Buttons {
	return b & MouseButtons
}

// IsWheel reports whether the event is a turn of the wheel.
func (b Buttons) IsWheel() bool {
	return b.Button() == WheelUp || b.Button() == WheelDown
}

// IsDrag reports whether the mouse moved.
func (b Buttons) IsDrag() bool {
	return b&MouseDrag != 0
}

// IsRelease reports whether no button is down.
func (b Buttons) IsRelease() bool {
	return b.Button() == buttonRelease
}

// The limits of the mouse encodings.
const (
	// MouseMax is the largest byte of the first encoding.
	MouseMax = 0xff
	// MouseUTF8Max is the largest number of the encoding of UTF-8.
	MouseUTF8Max = 0x7ff
	// MouseButtonOffset is added to a button.
	MouseButtonOffset = 0x20
	// MousePositionOffset is added to a column or a row that starts at 0.
	MousePositionOffset = 0x21
)

// MouseEvent is an event of the mouse.
type MouseEvent struct {
	Valid  bool
	Ignore bool

	Key Code

	// StatusAt is the first row of the status line, or -1.
	StatusAt    int
	StatusLines uint32
	// SideAt is the first column of the side status, or -1.
	SideAt    int
	SideWidth uint32

	// X, Y and B are the place and the buttons of this event.
	X, Y uint32
	B    Buttons

	// LastX, LastY and LastB are those of the event before it.
	LastX, LastY uint32
	LastB        Buttons

	// OffsetX and OffsetY are the offset of the window on the client.
	OffsetX, OffsetY uint32

	// Session, Window and Pane are identifiers, or -1.
	Session, Window, Pane int

	// SGRType is the last character of the event in the encoding SGR, which is
	// M or m. It is a space when the terminal used another encoding.
	SGRType byte
	SGRB    Buttons
}

// AppendMouse appends to dst what a program in a pane with the modes mode gets
// for the event m at the column x and the row y of the pane, which start at 0.
// It returns false, and appends nothing, when the program does not get the
// event.
func AppendMouse(dst []byte, m *MouseEvent, x, y uint32, mode Mode) ([]byte, bool) {
	if m.B.IsDrag() && mode&MotionMouseModes == 0 || mode&AllMouseModes == 0 {
		return dst, false
	}

	// Only the mode for all events reports a move without a button. The encoding
	// SGR says that a button went up with its last character. In another
	// encoding, two releases in a row are a move.
	sgr := m.SGRType != ' '
	if mode&ModeMouseAll == 0 {
		if sgr && m.SGRB.IsDrag() && m.SGRB.IsRelease() ||
			!sgr && m.B.IsDrag() && m.B.IsRelease() && m.LastB.IsRelease() {
			return dst, false
		}
	}

	// An event in the first encoding cannot become one of SGR, because it does
	// not say which button went up.
	switch {
	case sgr && mode&ModeMouseSGR != 0:
		dst = append(dst, "\x1b[<"...)
		dst = strconv.AppendUint(dst, uint64(m.SGRB), 10)
		dst = append(dst, ';')
		dst = strconv.AppendUint(dst, uint64(x+1), 10)
		dst = append(dst, ';')
		dst = strconv.AppendUint(dst, uint64(y+1), 10)
		return append(dst, m.SGRType), true
	case mode&ModeMouseUTF8 != 0:
		if m.B > MouseUTF8Max-MouseButtonOffset ||
			x > MouseUTF8Max-MousePositionOffset ||
			y > MouseUTF8Max-MousePositionOffset {
			return dst, false
		}
		dst = append(dst, "\x1b[M"...)
		dst = appendSplit(dst, uint32(m.B)+MouseButtonOffset)
		dst = appendSplit(dst, x+MousePositionOffset)
		return appendSplit(dst, y+MousePositionOffset), true
	}
	if m.B+MouseButtonOffset > MouseMax {
		return dst, false
	}
	dst = append(dst, "\x1b[M"...)
	return append(dst, byte(m.B+MouseButtonOffset),
		byte(min(x+MousePositionOffset, MouseMax)),
		byte(min(y+MousePositionOffset, MouseMax))), true
}

// appendSplit appends a number below 0x800 as one or two bytes of UTF-8.
func appendSplit(dst []byte, n uint32) []byte {
	if n > 0x7f {
		return append(dst, byte(n>>6)|0xc0, byte(n&0x3f)|0x80)
	}
	return append(dst, byte(n))
}
