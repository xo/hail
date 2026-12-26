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

// This file translates key-string.c of tmux (D107).

package key

import (
	"strconv"
	"strings"
	"unicode/utf8"
)

// names holds the names of the keys that are not of the mouse. The first name
// of a key is the one that [Code.Text] gives.
var names = [...]struct {
	name string
	code Code
}{
	{"F1", F1 | ImpliedMeta},
	{"F2", F2 | ImpliedMeta},
	{"F3", F3 | ImpliedMeta},
	{"F4", F4 | ImpliedMeta},
	{"F5", F5 | ImpliedMeta},
	{"F6", F6 | ImpliedMeta},
	{"F7", F7 | ImpliedMeta},
	{"F8", F8 | ImpliedMeta},
	{"F9", F9 | ImpliedMeta},
	{"F10", F10 | ImpliedMeta},
	{"F11", F11 | ImpliedMeta},
	{"F12", F12 | ImpliedMeta},
	{"IC", Insert | ImpliedMeta},
	{"Insert", Insert | ImpliedMeta},
	{"DC", Delete | ImpliedMeta},
	{"Delete", Delete | ImpliedMeta},
	{"Home", Home | ImpliedMeta},
	{"End", End | ImpliedMeta},
	{"NPage", PageDown | ImpliedMeta},
	{"PageDown", PageDown | ImpliedMeta},
	{"PgDn", PageDown | ImpliedMeta},
	{"PPage", PageUp | ImpliedMeta},
	{"PageUp", PageUp | ImpliedMeta},
	{"PgUp", PageUp | ImpliedMeta},
	{"BTab", BackTab},
	{"Space", ' '},
	{"BSpace", Backspace},

	// Only Tab, Enter and Escape of these are keys. The others have a name so
	// that a log shows them.
	{"[NUL]", C0NUL},
	{"[SOH]", C0SOH},
	{"[STX]", C0STX},
	{"[ETX]", C0ETX},
	{"[EOT]", C0EOT},
	{"[ENQ]", C0ENQ},
	{"[ASC]", C0ASC},
	{"[BEL]", C0BEL},
	{"[BS]", C0BS},
	{"Tab", C0HT},
	{"[LF]", C0LF},
	{"[VT]", C0VT},
	{"[FF]", C0FF},
	{"Enter", C0CR},
	{"[SO]", C0SO},
	{"[SI]", C0SI},
	{"[DLE]", C0DLE},
	{"[DC1]", C0DC1},
	{"[DC2]", C0DC2},
	{"[DC3]", C0DC3},
	{"[DC4]", C0DC4},
	{"[NAK]", C0NAK},
	{"[SYN]", C0SYN},
	{"[ETB]", C0ETB},
	{"[CAN]", C0CAN},
	{"[EM]", C0EM},
	{"[SUB]", C0SUB},
	{"Escape", C0ESC},
	{"[FS]", C0FS},
	{"[GS]", C0GS},
	{"[RS]", C0RS},
	{"[US]", C0US},

	{"Up", Up | Cursor | ImpliedMeta},
	{"Down", Down | Cursor | ImpliedMeta},
	{"Left", Left | Cursor | ImpliedMeta},
	{"Right", Right | Cursor | ImpliedMeta},

	{"KP/", KPSlash | Keypad},
	{"KP*", KPStar | Keypad},
	{"KP-", KPMinus | Keypad},
	{"KP7", KPSeven | Keypad},
	{"KP8", KPEight | Keypad},
	{"KP9", KPNine | Keypad},
	{"KP+", KPPlus | Keypad},
	{"KP4", KPFour | Keypad},
	{"KP5", KPFive | Keypad},
	{"KP6", KPSix | Keypad},
	{"KP1", KPOne | Keypad},
	{"KP2", KPTwo | Keypad},
	{"KP3", KPThree | Keypad},
	{"KPEnter", KPEnter | Keypad},
	{"KP0", KPZero | Keypad},
	{"KP.", KPPeriod | Keypad},
}

// specialNames holds the names that [Parse] does not read, but for None and
// Any.
var specialNames = [...]struct {
	name string
	code Code
}{
	{"None", None},
	{"Unknown", Unknown},
	{"Any", Any},
	{"FocusIn", FocusIn},
	{"FocusOut", FocusOut},
	{"PasteStart", PasteStart},
	{"PasteEnd", PasteEnd},
	{"ReportDarkTheme", ReportDarkTheme},
	{"ReportLightTheme", ReportLightTheme},
	{"Mouse", Mouse},
	{"Dragging", Dragging},
	{"MouseMovePane", MouseKey(TypeMouseMove, 0, LocationPane)},
	{"MouseMoveStatus", MouseKey(TypeMouseMove, 0, LocationStatus)},
	{"MouseMoveStatusLeft", MouseKey(TypeMouseMove, 0, LocationStatusLeft)},
	{"MouseMoveStatusRight", MouseKey(TypeMouseMove, 0, LocationStatusRight)},
	{"MouseMoveBorder", MouseKey(TypeMouseMove, 0, LocationBorder)},
}

// typeNames holds the first part of the name of a mouse key. A name with a
// button has the number of the button after it.
var typeNames = [TypeNone]string{
	TypeMouseMove:    "MouseMove",
	TypeMouseDown:    "MouseDown",
	TypeMouseUp:      "MouseUp",
	TypeMouseDrag:    "MouseDrag",
	TypeMouseDragEnd: "MouseDragEnd",
	TypeWheelDown:    "WheelDown",
	TypeWheelUp:      "WheelUp",
	TypeSecondClick:  "SecondClick",
	TypeDoubleClick:  "DoubleClick",
	TypeTripleClick:  "TripleClick",
}

// locationNames holds the last part of the name of a mouse key.
var locationNames = [LocationNowhere]string{
	LocationPane:               "Pane",
	LocationStatus:             "Status",
	LocationStatusLeft:         "StatusLeft",
	LocationStatusRight:        "StatusRight",
	LocationStatusDefault:      "StatusDefault",
	LocationSideStatusBorder:   "SideStatusBorder",
	LocationBorder:             "Border",
	LocationScrollbarUp:        "ScrollbarUp",
	LocationScrollbarSlider:    "ScrollbarSlider",
	LocationScrollbarDown:      "ScrollbarDown",
	LocationEmpty:              "Empty",
	LocationControl0:           "Control0",
	LocationControl1:           "Control1",
	LocationControl2:           "Control2",
	LocationControl3:           "Control3",
	LocationControl4:           "Control4",
	LocationControl5:           "Control5",
	LocationControl6:           "Control6",
	LocationControl7:           "Control7",
	LocationControl8:           "Control8",
	LocationControl9:           "Control9",
	LocationSideStatus:         "SideStatus",
	LocationSideStatusLeft:     "SideStatusLeft",
	LocationSideStatusRight:    "SideStatusRight",
	LocationSideStatusDefault:  "SideStatusDefault",
	LocationSideStatusControl0: "SideStatusControl0",
	LocationSideStatusControl1: "SideStatusControl1",
	LocationSideStatusControl2: "SideStatusControl2",
	LocationSideStatusControl3: "SideStatusControl3",
	LocationSideStatusControl4: "SideStatusControl4",
	LocationSideStatusControl5: "SideStatusControl5",
	LocationSideStatusControl6: "SideStatusControl6",
	LocationSideStatusControl7: "SideStatusControl7",
	LocationSideStatusControl8: "SideStatusControl8",
	LocationSideStatusControl9: "SideStatusControl9",
}

// hasMouseName reports whether a key table can name the mouse key with these
// parts.
func hasMouseName(t Type, button uint8, l Location) bool {
	if l >= LocationNowhere {
		return false
	}
	switch t {
	case TypeMouseMove:
		return button == 0 && (l == LocationSideStatusBorder || l >= LocationSideStatus)
	case TypeWheelDown, TypeWheelUp:
		return button == 0
	case TypeMouseDown, TypeMouseUp, TypeMouseDrag, TypeMouseDragEnd,
		TypeSecondClick, TypeDoubleClick, TypeTripleClick:
		return button >= 1 && button <= 3 || button >= 6 && button <= 11
	}
	return false
}

// foldEqual compares two texts as strcasecmp does, which folds only ASCII.
func foldEqual(a, b string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range len(a) {
		if lower(a[i]) != lower(b[i]) {
			return false
		}
	}
	return true
}

func lower(c byte) byte {
	if c >= 'A' && c <= 'Z' {
		return c + 'a' - 'A'
	}
	return c
}

// Parse returns the key that s names, or [Unknown]. The name can have
// modifiers before it, such as C-M-a or ^a, and can be a character, the name of
// a key, or the number of a character such as 0xe9.
func Parse(s string, chars Chars) Code {
	switch {
	case foldEqual(s, "None"):
		return None
	case foldEqual(s, "Any"):
		return Any
	}

	if hex, ok := strings.CutPrefix(s, "0x"); ok {
		return parseHex(hex, chars)
	}

	var modifiers Code
	if len(s) > 1 && s[0] == '^' {
		if len(s) == 2 {
			return Code(lower(s[1])) | Ctrl
		}
		modifiers |= Ctrl
		s = s[1:]
	}
	for len(s) > 1 && s[1] == '-' {
		switch s[0] {
		case 'C', 'c':
			modifiers |= Ctrl
		case 'M', 'm':
			modifiers |= Meta
		case 'S', 's':
			modifiers |= Shift
		default:
			return Unknown
		}
		s = s[2:]
	}

	switch {
	case s == "":
		return Unknown
	case len(s) == 1 && s[0] < utf8.RuneSelf:
		if s[0] < ' ' {
			return Unknown
		}
		return Code(s[0]) | modifiers
	case s[0] >= 0xc2 && s[0] <= 0xf4:
		if r, n := utf8.DecodeRuneInString(s); n != len(s) || r == utf8.RuneError && n == 1 {
			return Unknown
		}
		c, ok := chars.Pack(s)
		if !ok {
			return Unknown
		}
		return Code(c) | modifiers
	}

	c := parseName(s)
	if c == Unknown {
		return Unknown
	}
	if modifiers&Meta == 0 {
		c &^= ImpliedMeta
	}
	return c | modifiers
}

// parseHex reads the number of a character.
func parseHex(s string, chars Chars) Code {
	n, _, ok := scanUint(s, 16)
	switch {
	case !ok:
		return Unknown
	case n < ' ':
		return Code(n)
	case n > utf8.MaxRune || !utf8.ValidRune(rune(n)):
		return Unknown
	}
	c, ok := chars.Pack(string(rune(n)))
	if !ok {
		return Unknown
	}
	return Code(c)
}

// parseName finds a name in the tables, or a user key.
func parseName(s string) Code {
	for i := range names {
		if foldEqual(s, names[i].name) {
			return names[i].code
		}
	}
	if c := parseMouse(s); c != Unknown {
		return c
	}
	if number, ok := strings.CutPrefix(s, "User"); ok {
		n, rest, ok := scanUint(number, 10)
		if ok && rest == "" && n <= MaxUser {
			return User + Code(n)
		}
	}
	return Unknown
}

func parseMouse(s string) Code {
	for t := TypeMouseMove; t < TypeNone; t++ {
		n := len(typeNames[t])
		if len(s) < n || !foldEqual(s[:n], typeNames[t]) {
			continue
		}
		rest, button := s[n:], 0
		for rest != "" && rest[0] >= '0' && rest[0] <= '9' && button <= 11 {
			// No name has a button 0, or a zero before the button.
			if button == 0 && rest[0] == '0' {
				return Unknown
			}
			button = button*10 + int(rest[0]-'0')
			rest = rest[1:]
		}
		if button > 11 {
			return Unknown
		}
		for l := range LocationNowhere {
			if foldEqual(rest, locationNames[l]) && hasMouseName(t, uint8(button), l) {
				return MouseKey(t, uint8(button), l)
			}
		}
	}
	return Unknown
}

// scanUint reads a number at the start of s as %u and %x of sscanf do: spaces
// and a sign can go before it, and the result is the low 32 bits. It returns
// the text after the number.
func scanUint(s string, base uint64) (n uint32, rest string, ok bool) {
	s = strings.TrimLeft(s, " \t\n\v\f\r")
	negative := false
	if s != "" && (s[0] == '+' || s[0] == '-') {
		negative = s[0] == '-'
		s = s[1:]
	}
	if base == 16 && len(s) > 1 && s[0] == '0' && lower(s[1]) == 'x' {
		s = s[2:]
	}
	var v uint64
	overflow := false
	for ; s != ""; s = s[1:] {
		var d uint64
		switch c := lower(s[0]); {
		case c >= '0' && c <= '9':
			d = uint64(c - '0')
		case base == 16 && c >= 'a' && c <= 'f':
			d = uint64(c-'a') + 10
		default:
			d = base
		}
		if d == base {
			break
		}
		ok = true
		if v > (1<<64-1-d)/base {
			overflow = true
		}
		v = v*base + d
	}
	switch {
	case overflow:
		return 1<<32 - 1, s, ok
	case negative:
		v = -v
	}
	return uint32(v), s, ok
}

// Text returns the name of the key with its modifiers before it, such as C-M-a.
// With flags, the letters of the flags follow in brackets.
func (c Code) Text(chars Chars, flags bool) string {
	s := c.name(chars)
	if !flags || c&MaskFlags == 0 {
		return s
	}
	var b strings.Builder
	b.WriteString(s)
	b.WriteByte('[')
	for _, f := range [...]struct {
		flag   Code
		letter byte
	}{
		{Literal, 'L'},
		{Keypad, 'K'},
		{Cursor, 'C'},
		{ImpliedMeta, 'I'},
		{BuildModifiers, 'B'},
		{Sent, 'S'},
		{Paste, 'P'},
	} {
		if c&f.flag != 0 {
			b.WriteByte(f.letter)
		}
	}
	b.WriteByte(']')
	return b.String()
}

func (c Code) name(chars Chars) string {
	if c&Literal != 0 {
		return beforeNUL(string([]byte{byte(c)}))
	}
	prefix := ""
	if c&Ctrl != 0 {
		prefix += "C-"
	}
	if c&Meta != 0 {
		prefix += "M-"
	}
	if c&Shift != 0 {
		prefix += "S-"
	}

	k := c.Base()
	for i := range specialNames {
		if k == specialNames[i].code {
			return prefix + specialNames[i].name
		}
	}
	if k.IsUser() {
		return prefix + "User" + strconv.FormatUint(uint64(k-User), 10)
	}
	for i := range names {
		if k == names[i].code.Base() {
			return prefix + names[i].name
		}
	}
	if t, b, l := k.Type(), k.Button(), k.Location(); hasMouseName(t, b, l) && k == MouseKey(t, b, l) {
		button := ""
		if b != 0 {
			button = strconv.Itoa(int(b))
		}
		return prefix + typeNames[t] + button + locationNames[l]
	}
	switch {
	case k.IsUnicode():
		return prefix + beforeNUL(chars.Unpack(uint32(k)))
	case k == 0x7f:
		return prefix + "C-?"
	case k > 0x7f:
		return "Invalid#" + strconv.FormatUint(uint64(c), 16)
	}
	return prefix + string(rune(k))
}

// beforeNUL returns s up to its first NUL, where a text of C ends.
func beforeNUL(s string) string {
	s, _, _ = strings.Cut(s, "\x00")
	return s
}
