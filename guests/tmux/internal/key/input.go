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

// This file translates input-keys.c of tmux (D107).

package key

import (
	"bytes"
	"strconv"
	"unicode/utf8"
)

// Format is the form of an extended key, from the option extended-keys-format.
type Format uint8

// The forms of an extended key. The numbers are those of the option.
const (
	// FormatCSIu is the form ESC [ key ; modifier u.
	FormatCSIu Format = iota
	// FormatXterm is the form ESC [ 27 ; modifier ; key ~, the default.
	FormatXterm
)

// Options holds the options that change what a pane gets for a key.
type Options struct {
	// Extended is the option extended-keys-format.
	Extended Format
	// Backspace is the option backspace. Its default is 0x7f.
	Backspace Code
}

// Append appends to dst what a program in a pane with the modes mode gets for
// the key c. It returns false when the key has no form in these modes. A mouse
// key gives nothing, because it needs an event (see [AppendMouse]).
//
// As in C tmux, dst can have an escape more when the result is false.
func Append(dst []byte, c Code, mode Mode, o Options, chars Chars) ([]byte, bool) {
	c &^= Sent
	switch {
	case c.IsMouse():
		return dst, true
	case c&Literal != 0:
		return append(dst, byte(c)), true
	case c.Base() == Backspace:
		if c&MaskModifiers == 0 {
			return appendBackspace(dst, o.Backspace), true
		}
		c = o.Backspace | c&(MaskFlags|MaskModifiers)
	}

	if c.Base() == BackTab {
		if mode&ModeKeysExtended2 != 0 {
			c = C0HT | c&^MaskKey | Shift
		} else {
			c &^= MaskModifiers | ImpliedMeta
		}
	}

	if c == c.Base() {
		switch {
		case c == C0HT, c == C0CR, c == C0ESC, c >= ' ' && c <= 0x7f:
			return append(dst, byte(c)), true
		case c.IsUnicode():
			return append(dst, chars.Unpack(uint32(c))...), true
		}
	}

	if mode&ModeKeypad == 0 {
		c &^= Keypad
	}
	if mode&ModeKeypadCursor == 0 {
		c &^= Cursor
	}
	if seq, ok := find(c); ok {
		if c.IsPaste() && mode&ModeBracketPaste == 0 {
			return dst, true
		}
		if c&Meta != 0 && c&ImpliedMeta == 0 {
			dst = append(dst, '\x1b')
		}
		if seq.modifier == 0 {
			return append(dst, seq.text...), true
		}
		// The modifier goes before the last character.
		last := len(seq.text) - 1
		dst = append(dst, seq.text[:last]...)
		return append(dst, seq.modifier, seq.text[last]), true
	}

	if c.IsUser() || c.IsSpecial() || c.IsMouse() {
		return dst, true
	}

	switch mode & ExtendedKeyModes {
	case ModeKeysExtended2:
		return appendExtended(dst, c, o.Extended, chars)
	case ModeKeysExtended:
		if inMode1(c) {
			var ok bool
			if dst, ok = appendVT10x(dst, c, chars); ok {
				return dst, true
			}
		}
		return appendExtended(dst, c, o.Extended, chars)
	}
	return appendVT10x(dst, c, chars)
}

// appendBackspace appends the byte for a backspace without modifiers.
func appendBackspace(dst []byte, option Code) []byte {
	b := byte(0xff)
	switch option & MaskModifiers {
	case 0:
		b = byte(option)
	case Ctrl:
		switch k := option.Base(); {
		case k == '?':
			b = 0x7f
		case k >= '@' && k <= '_':
			b = byte(k - 0x40)
		case k >= 'a' && k <= 'z':
			b = byte(k - 0x60)
		}
	}
	if b == 0xff {
		return dst
	}
	return append(dst, b)
}

// sequence is what a pane gets for a key of the terminal. With a modifier, the
// digit goes before the last character of the text.
type sequence struct {
	text     string
	modifier byte
}

// find finds the sequence of a key. When the key has none, it tries again
// without the modifier or the flag that the caller can express in another way.
func find(c Code) (sequence, bool) {
	seq, ok := lookup(c)
	if !ok && c&Meta != 0 && c&ImpliedMeta == 0 {
		seq, ok = lookup(c &^ Meta)
	}
	if !ok && c&Cursor != 0 {
		seq, ok = lookup(c &^ Cursor)
	}
	if !ok && c&Keypad != 0 {
		seq, ok = lookup(c &^ Keypad)
	}
	return seq, ok
}

func lookup(c Code) (sequence, bool) {
	var s string
	if m := modifierDigit(c &^ MaskKey); m != 0 {
		s = modifiedSequence(c.Base())
		return sequence{s, m}, s != ""
	}
	s = plainSequence(c)
	return sequence{text: s}, s != ""
}

// modifierDigit returns the digit of xterm for a set of modifiers, or 0. Meta
// must have the flag [ImpliedMeta], because the sequence holds it.
func modifierDigit(m Code) byte {
	switch m {
	case Shift:
		return '2'
	case Meta | ImpliedMeta:
		return '3'
	case Shift | Meta | ImpliedMeta:
		return '4'
	case Ctrl:
		return '5'
	case Shift | Ctrl:
		return '6'
	case Meta | ImpliedMeta | Ctrl:
		return '7'
	case Shift | Meta | ImpliedMeta | Ctrl:
		return '8'
	}
	return 0
}

// plainSequence returns the sequence of a key without modifiers.
func plainSequence(c Code) string {
	switch c {
	case PasteStart, PasteStart | ImpliedMeta:
		return "\x1b[200~"
	case PasteEnd, PasteEnd | ImpliedMeta:
		return "\x1b[201~"

	case F1:
		return "\x1bOP"
	case F2:
		return "\x1bOQ"
	case F3:
		return "\x1bOR"
	case F4:
		return "\x1bOS"
	case F5:
		return "\x1b[15~"
	case F6:
		return "\x1b[17~"
	case F7:
		return "\x1b[18~"
	case F8:
		return "\x1b[19~"
	case F9:
		return "\x1b[20~"
	case F10:
		return "\x1b[21~"
	case F11:
		return "\x1b[23~"
	case F12:
		return "\x1b[24~"
	case Insert:
		return "\x1b[2~"
	case Delete:
		return "\x1b[3~"
	case Home:
		return "\x1b[1~"
	case End:
		return "\x1b[4~"
	case PageDown:
		return "\x1b[6~"
	case PageUp:
		return "\x1b[5~"
	case BackTab:
		return "\x1b[Z"

	case Up | Cursor:
		return "\x1bOA"
	case Down | Cursor:
		return "\x1bOB"
	case Right | Cursor:
		return "\x1bOC"
	case Left | Cursor:
		return "\x1bOD"
	case Up:
		return "\x1b[A"
	case Down:
		return "\x1b[B"
	case Right:
		return "\x1b[C"
	case Left:
		return "\x1b[D"

	case KPSlash | Keypad:
		return "\x1bOo"
	case KPStar | Keypad:
		return "\x1bOj"
	case KPMinus | Keypad:
		return "\x1bOm"
	case KPSeven | Keypad:
		return "\x1bOw"
	case KPEight | Keypad:
		return "\x1bOx"
	case KPNine | Keypad:
		return "\x1bOy"
	case KPPlus | Keypad:
		return "\x1bOk"
	case KPFour | Keypad:
		return "\x1bOt"
	case KPFive | Keypad:
		return "\x1bOu"
	case KPSix | Keypad:
		return "\x1bOv"
	case KPOne | Keypad:
		return "\x1bOq"
	case KPTwo | Keypad:
		return "\x1bOr"
	case KPThree | Keypad:
		return "\x1bOs"
	case KPEnter | Keypad:
		return "\x1bOM"
	case KPZero | Keypad:
		return "\x1bOp"
	case KPPeriod | Keypad:
		return "\x1bOn"
	case KPSlash:
		return "/"
	case KPStar:
		return "*"
	case KPMinus:
		return "-"
	case KPSeven:
		return "7"
	case KPEight:
		return "8"
	case KPNine:
		return "9"
	case KPPlus:
		return "+"
	case KPFour:
		return "4"
	case KPFive:
		return "5"
	case KPSix:
		return "6"
	case KPOne:
		return "1"
	case KPTwo:
		return "2"
	case KPThree:
		return "3"
	case KPEnter:
		return "\n"
	case KPZero:
		return "0"
	case KPPeriod:
		return "."
	}
	return ""
}

// modifiedSequence returns the sequence of a key with modifiers.
func modifiedSequence(c Code) string {
	switch c {
	case F1:
		return "\x1b[1;P"
	case F2:
		return "\x1b[1;Q"
	case F3:
		return "\x1b[1;R"
	case F4:
		return "\x1b[1;S"
	case F5:
		return "\x1b[15;~"
	case F6:
		return "\x1b[17;~"
	case F7:
		return "\x1b[18;~"
	case F8:
		return "\x1b[19;~"
	case F9:
		return "\x1b[20;~"
	case F10:
		return "\x1b[21;~"
	case F11:
		return "\x1b[23;~"
	case F12:
		return "\x1b[24;~"
	case Up:
		return "\x1b[1;A"
	case Down:
		return "\x1b[1;B"
	case Right:
		return "\x1b[1;C"
	case Left:
		return "\x1b[1;D"
	case Home:
		return "\x1b[1;H"
	case End:
		return "\x1b[1;F"
	case PageUp:
		return "\x1b[5;~"
	case PageDown:
		return "\x1b[6;~"
	case Insert:
		return "\x1b[2;~"
	case Delete:
		return "\x1b[3;~"
	}
	return ""
}

// appendExtended appends a key with its modifiers in one of the two forms of an
// extended key.
func appendExtended(dst []byte, c Code, f Format, chars Chars) ([]byte, bool) {
	m := c & MaskModifiers
	if m&Meta != 0 {
		m |= ImpliedMeta
	}
	digit := modifierDigit(m)
	if digit == 0 {
		return dst, false
	}

	n := uint64(c.Base())
	if c.IsUnicode() {
		r, size := utf8.DecodeRuneInString(chars.Unpack(uint32(c)))
		if r == utf8.RuneError && size <= 1 {
			return dst, false
		}
		n = uint64(r)
	}

	if f == FormatXterm {
		dst = append(dst, "\x1b[27;"...)
		dst = append(dst, digit, ';')
		dst = strconv.AppendUint(dst, n, 10)
		return append(dst, '~'), true
	}
	dst = append(dst, "\x1b["...)
	dst = strconv.AppendUint(dst, n, 10)
	return append(dst, ';', digit, 'u'), true
}

// The keys that Ctrl changes in the standard mode, and what they become. The
// last pair is the end of the text in C, which a key with a low byte of 0
// matches.
const (
	ctrlFrom = "1!9(0)=+;:'\",<.>/-8? 2\x00"
	ctrlTo   = "119900=+;;'',,..\x1f\x1f\x7f\x7f\x00\x00\x00"
)

// appendVT10x appends a key as an old terminal sends it. That form has no Shift,
// and no modifier for a character outside ASCII but the escape of Meta.
func appendVT10x(dst []byte, c Code, chars Chars) ([]byte, bool) {
	if c&Meta != 0 {
		dst = append(dst, '\x1b')
	}
	if c.IsUnicode() {
		return append(dst, chars.Unpack(uint32(c))...), true
	}

	// Ctrl changes nothing in these three, because they are control characters.
	k := c.Base()
	if k == C0CR || k == C0LF || k == C0HT {
		c &^= Ctrl
	}
	if c&Ctrl != 0 {
		// C compares only the low byte of the key here.
		i := bytes.IndexByte([]byte(ctrlFrom), byte(k))
		switch {
		case i >= 0:
			c = Code(ctrlTo[i])
		case k >= '3' && k <= '7':
			c = k - 0x18
		case k >= '@' && k <= '~':
			c = k & 0x1f
		default:
			return dst, false
		}
	}
	return append(dst, byte(c&0x7f)), true
}

// inMode1 reports whether a key keeps its standard form in the first of the two
// extended modes, for programs that do not know extended keys. The rules are
// those of https://invisible-island.net/xterm/modified-keys-us-pc105.html.
func inMode1(c Code) bool {
	if c&(Ctrl|Meta) == Meta {
		return true
	}
	k := c.Base()
	return c&Ctrl != 0 && (k == ' ' || k == '/' || k == '@' || k == '^' ||
		k >= '2' && k <= '8' || k >= '@' && k <= '~')
}

// AppendFocus appends the report that a pane got the focus or lost it, when the
// program in the pane asked for it with [ModeFocus].
func AppendFocus(dst []byte, focused bool, mode Mode) []byte {
	switch {
	case mode&ModeFocus == 0:
		return dst
	case focused:
		return append(dst, "\x1b[I"...)
	}
	return append(dst, "\x1b[O"...)
}
