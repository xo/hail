package nano

import (
	"bytes"
	"strings"
	"unicode/utf8"
)

// This file decodes the bytes of the terminal into keys (EDITOR.md, "The
// keys"): text in UTF-8, the control keys, the sequences of the arrows and
// the function keys, Alt as Escape and a key, and bracketed paste.

// key is one key. A key of text has the name "" and its bytes in text. Any
// other key has a name: "^A" to "^Z" and "^@", "^\\", "^]", "^^", "^_" for
// the control keys, "M-a" for Alt with a key, and a word for the other
// keys, such as "up", "pgdn" and "enter". A paste has the name "paste"
// and its bytes in text.
type key struct {
	name string
	text []byte
}

// The names of the keys that are not control keys or Alt keys.
const (
	keyEnter   = "enter"
	keyTab     = "tab"
	keyBack    = "bs"
	keyEsc     = "esc"
	keyUp      = "up"
	keyDown    = "down"
	keyLeft    = "left"
	keyRight   = "right"
	keyHome    = "home"
	keyEnd     = "end"
	keyPgUp    = "pgup"
	keyPgDn    = "pgdn"
	keyDelete  = "delete"
	keyInsert  = "insert"
	keyF1      = "f1"
	keyPaste   = "paste"
	keyUnknown = "unknown"
)

// pasteEnd ends a bracketed paste.
const pasteEnd = "\x1b[201~"

// maxSequence is the most bytes of a sequence of the terminal. A longer
// one is not a key.
const maxSequence = 32

// The keys of the sequences after CSI, by their parameter and their last
// byte, without the modifiers, such as Ctrl in "1;5A".
var csiKeys = map[string]string{
	"A": keyUp, "B": keyDown, "C": keyRight, "D": keyLeft,
	"H": keyHome, "F": keyEnd,
	"1~": keyHome, "7~": keyHome, "4~": keyEnd, "8~": keyEnd,
	"2~": keyInsert, "3~": keyDelete, "5~": keyPgUp, "6~": keyPgDn,
	"11~": keyF1, "P": keyF1,
}

// The keys of the sequences after SS3, as a terminal sends them in the
// mode of the keypad.
var ss3Keys = map[byte]string{
	'A': keyUp, 'B': keyDown, 'C': keyRight, 'D': keyLeft,
	'H': keyHome, 'F': keyEnd, 'P': keyF1, 'M': keyEnter,
}

// decodeKey decodes the first key of b. It returns the count of its bytes,
// or 0 when b holds only the start of a key and more bytes can come. When
// final is true, no more bytes come soon, and a start of a key is a key of
// its own, such as Escape alone. b is not empty.
func decodeKey(b []byte, final bool) (key, int) {
	c := b[0]
	switch {
	case c == 0x1b:
		return decodeEscape(b, final)
	case c == '\r' || c == '\n':
		return key{name: keyEnter}, 1
	case c == '\t':
		return key{name: keyTab}, 1
	case c == 0x7f || c == 0x08:
		return key{name: keyBack}, 1
	case c == 0:
		return key{name: "^@"}, 1
	case c < 0x20:
		return key{name: "^" + string(rune(c+'@'))}, 1
	case c < 0x80:
		return key{text: b[:1]}, 1
	}
	if !utf8.FullRune(b) && !final {
		return key{}, 0
	}
	_, n := utf8.DecodeRune(b)
	return key{text: b[:n]}, n
}

// decodeEscape decodes a key that starts with Escape.
func decodeEscape(b []byte, final bool) (key, int) {
	if len(b) == 1 {
		if final {
			return key{name: keyEsc}, 1
		}
		return key{}, 0
	}
	switch b[1] {
	case '[':
		return decodeCSI(b, final)
	case 'O':
		if len(b) == 2 {
			if final {
				return key{name: "M-o"}, 2
			}
			return key{}, 0
		}
		if name, ok := ss3Keys[b[2]]; ok {
			return key{name: name}, 3
		}
		return key{name: keyUnknown}, 3
	case 0x1b:
		// Escape twice is Escape, and the second one starts the next key.
		return key{name: keyEsc}, 1
	}
	c := b[1]
	if c < 0x20 || c == 0x7f {
		return key{name: keyUnknown}, 2
	}
	if c >= 0x80 {
		if !utf8.FullRune(b[1:]) && !final {
			return key{}, 0
		}
		_, n := utf8.DecodeRune(b[1:])
		return key{name: keyUnknown}, 1 + n
	}
	if c >= 'A' && c <= 'Z' {
		c += 'a' - 'A'
	}
	return key{name: "M-" + string(rune(c))}, 2
}

// decodeCSI decodes a sequence that starts with Escape and [.
func decodeCSI(b []byte, final bool) (key, int) {
	i := 2
	for i < len(b) && i < maxSequence && b[i] >= 0x20 && b[i] <= 0x3f {
		i++
	}
	switch {
	case i >= maxSequence:
		return key{name: keyUnknown}, i
	case i == len(b):
		if final {
			if i == 2 {
				return key{name: "M-["}, 2
			}
			return key{name: keyUnknown}, i
		}
		return key{}, 0
	case b[i] < 0x40 || b[i] > 0x7e:
		// not a sequence: Alt and [, and the rest comes as keys
		return key{name: "M-["}, 2
	}
	params := string(b[2:i])
	last := b[i]
	n := i + 1
	if params == "200" && last == '~' {
		return key{name: keyPaste}, n
	}
	// Leave out the modifiers, as in "1;5A" and "3;2~".
	if p, _, ok := strings.Cut(params, ";"); ok {
		params = p
		if params == "1" && last != '~' {
			params = ""
		}
	}
	if name, ok := csiKeys[params+string(last)]; ok {
		return key{name: name}, n
	}
	return key{name: keyUnknown}, n
}

// pasteText returns the bytes of a bracketed paste at the start of b, and
// the count of bytes that it takes, with the end of the paste. done is true
// when b holds the end. Without the end, it keeps back the bytes at the
// end of b that can start the end of the paste, unless final is true.
func pasteText(b []byte, final bool) (text []byte, n int, done bool) {
	if i := bytes.Index(b, []byte(pasteEnd)); i >= 0 {
		return b[:i], i + len(pasteEnd), true
	}
	keep := 0
	if !final {
		for k := min(len(pasteEnd)-1, len(b)); k > 0; k-- {
			if bytes.HasSuffix(b, []byte(pasteEnd[:k])) {
				keep = k
				break
			}
		}
	}
	return b[:len(b)-keep], len(b) - keep, false
}
