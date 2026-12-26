package btop

import (
	"strconv"
	"strings"
	"unicode/utf8"
)

// event is a key or an act of the mouse.
type event struct {
	// key is the character, or a name such as "enter", "up" or "ctrl-r".
	// An act of the mouse has the key "click", "wheelup" or "wheeldown".
	key string
	// x and y are the place of the mouse, from 0.
	x, y int
}

// names holds the names of the sequences after ESC [ and ESC O.
var names = map[string]string{
	"[A": "up", "[B": "down", "[C": "right", "[D": "left", "OA": "up", "OB": "down", "OC": "right", "OD": "left",
	"[H": "home", "[F": "end", "OH": "home", "OF": "end", "[1~": "home", "[4~": "end", "[7~": "home", "[8~": "end",
	"[3~": "delete", "[5~": "pageup", "[6~": "pagedown", "[Z": "backtab",
	"OP": "f1", "OQ": "f2", "[11~": "f1", "[12~": "f2", "[[A": "f1", "[[B": "f2", "[P": "f1", "[Q": "f2",
}

// controls holds the names of the control characters.
var controls = map[byte]string{'\r': "enter", '\n': "enter", '\t': "tab", 0x7f: "backspace", '\b': "backspace", 0x1b: "escape"}

// maxSequence is the longest sequence of a key.
const maxSequence = 32

// decode takes the first event from b, and returns how many bytes it has. It
// returns 0 when b holds only the start of a sequence, unless last says that
// no more comes.
func decode(b []byte, last bool) (event, int) {
	if len(b) == 0 {
		return event{}, 0
	}
	if b[0] != 0x1b {
		if n, ok := controls[b[0]]; ok {
			return event{key: n}, 1
		}
		if b[0] < ' ' {
			return event{key: "ctrl-" + string(rune('a'+b[0]-1))}, 1
		}
		if !utf8.FullRune(b) && !last {
			return event{}, 0
		}
		r, n := utf8.DecodeRune(b)
		if r == utf8.RuneError {
			return event{}, n
		}
		return event{key: string(r)}, n
	}
	if len(b) == 1 {
		if last {
			return event{key: "escape"}, 1
		}
		return event{}, 0
	}
	if b[1] != '[' && b[1] != 'O' {
		// Escape and then another key.
		return event{key: "escape"}, 1
	}
	// A sequence ends with a letter or with ~.
	for i := 2; i < len(b) && i < maxSequence; i++ {
		c := b[i]
		if i == 2 && c == '[' || c < 0x40 {
			continue
		}
		s := string(b[1 : i+1])
		if strings.HasPrefix(s, "[<") {
			return mouse(s[2:]), i + 1
		}
		return event{key: names[s]}, i + 1
	}
	if len(b) >= maxSequence {
		return event{}, maxSequence
	}
	if last {
		return event{key: "escape"}, 1
	}
	return event{}, 0
}

// mouse reads an act of the mouse in the form of SGR: B;X;Y and then M for a
// press or m for a release.
func mouse(s string) event {
	f := strings.Split(s[:len(s)-1], ";")
	if len(f) != 3 || s[len(s)-1] != 'M' {
		return event{}
	}
	var n [3]int
	for i, v := range f {
		var err error
		if n[i], err = strconv.Atoi(v); err != nil {
			return event{}
		}
	}
	ev := event{x: n[1] - 1, y: n[2] - 1}
	switch n[0] {
	case 0:
		ev.key = "click"
	case 64:
		ev.key = "wheelup"
	case 65:
		ev.key = "wheeldown"
	}
	return ev
}
