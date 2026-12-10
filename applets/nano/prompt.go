package nano

import (
	"unicode/utf8"
)

// This file holds the prompts of the status line: a line of text that the
// user types, as the name of a file or the text of a search, and a
// question that takes one key.

// maxPrompt is the most bytes that a prompt takes.
const maxPrompt = 4096

// prompt is a prompt on the status line.
type prompt struct {
	// label comes before the text, as "Search: ".
	label string
	text  []byte
	// pos is the offset of the cursor in text.
	pos int
	// keys are the lines of help keys under it.
	keys [2][]shortcut
}

// draw draws the prompt p on the row row of the screen s, in reverse video,
// and returns the column of the cursor. A text too long for the row shows
// its part around the cursor.
func (p *prompt) draw(s *screen, row int) int {
	s.fill(row, 0, true)
	x := s.put(row, 0, p.label, true)
	room := s.cols - x - 1
	gs := layout(p.text, 8, -1)
	cur := 0
	for _, g := range gs {
		if g.off >= p.pos {
			break
		}
		cur = g.col + g.w
	}
	start := 0
	if room > 0 && cur > room {
		start = cur - room
	}
	for _, g := range gs {
		c := g.col - start
		if c < 0 {
			continue
		}
		if x+c+g.w > s.cols {
			break
		}
		s.putGlyph(row, x+c, g, true)
	}
	return min(x+cur-start, max(s.cols-1, 0))
}

// ask shows the prompt label with the text text, and returns the text when
// the user types Enter. It returns false when the user cancels with ^C or
// the editor must end. The function extra sees each key first, and takes
// it when it returns true, as a search takes M-C.
func (e *editor) ask(label, text string, keys [2][]shortcut, extra func(p *prompt, k key) bool) (string, bool) {
	p := &prompt{label: label, text: []byte(text), pos: len(text), keys: keys}
	e.prompt = p
	defer func() { e.prompt = nil }()
	for {
		k := e.readKey()
		if e.end != endNone {
			return "", false
		}
		e.msg = ""
		if extra != nil && extra(p, k) {
			continue
		}
		switch k.name {
		case "":
			p.insert(k.text)
		case keyPaste, keyPaste + "+":
			var b []byte
			for _, c := range k.text {
				if c != '\r' && c != '\n' {
					b = append(b, c)
				}
			}
			p.insert(b)
		case keyTab:
			p.insert([]byte{'\t'})
		case keyEnter:
			return string(p.text), true
		case "^C":
			e.msg = "Cancelled"
			return "", false
		case keyBack, "^H":
			if p.pos > 0 {
				_, n := utf8.DecodeLastRune(p.text[:p.pos])
				p.text = append(p.text[:p.pos-n], p.text[p.pos:]...)
				p.pos -= n
			}
		case keyDelete, "^D":
			if p.pos < len(p.text) {
				_, n := utf8.DecodeRune(p.text[p.pos:])
				p.text = append(p.text[:p.pos], p.text[p.pos+n:]...)
			}
		case keyLeft, "^B":
			if p.pos > 0 {
				_, n := utf8.DecodeLastRune(p.text[:p.pos])
				p.pos -= n
			}
		case keyRight, "^F":
			if p.pos < len(p.text) {
				_, n := utf8.DecodeRune(p.text[p.pos:])
				p.pos += n
			}
		case keyHome, "^A":
			p.pos = 0
		case keyEnd, "^E":
			p.pos = len(p.text)
		case "^U":
			p.text, p.pos = p.text[:0], 0
		}
	}
}

// insert types the bytes b at the cursor of the prompt, up to its limit.
func (p *prompt) insert(b []byte) {
	if len(p.text)+len(b) > maxPrompt {
		return
	}
	p.text = append(p.text[:p.pos], append(append([]byte(nil), b...), p.text[p.pos:]...)...)
	p.pos += len(b)
}

// askYesNo asks the question q, and returns 'y', 'n', 'a' for all when all
// is true, or 0 when the user cancels or the editor must end.
func (e *editor) askYesNo(q string, all bool) byte {
	keys := yesNoKeys
	if all {
		keys = allKeys
	}
	e.prompt = &prompt{label: q, keys: keys}
	defer func() { e.prompt = nil }()
	for {
		k := e.readKey()
		if e.end != endNone {
			return 0
		}
		if k.name == "^C" {
			e.msg = "Cancelled"
			return 0
		}
		if k.name != "" || len(k.text) != 1 {
			continue
		}
		switch k.text[0] {
		case 'y', 'Y':
			return 'y'
		case 'n', 'N':
			return 'n'
		case 'a', 'A':
			if all {
				return 'a'
			}
		}
	}
}
