package nano

import "strings"

// This file holds the screen of help of ^G. Its text is the text of hail,
// and not that of GNU nano.

// helpText is the text of the screen of help. The screen wraps each
// paragraph to its width.
const helpText = `hail nano is a small editor with the keys of GNU nano. The title bar names the file, and says Modified when the text differs from the file. The status line under the text shows messages and prompts. The two lines at the bottom show the most used keys.

In this text, ^ is the Ctrl key, and M- is the Alt key or Escape. For example, ^X is Ctrl and X, and M-U is Alt and U, or Escape and then U.

Moving:
^B, Left: one character left. ^F, Right: one character right.
^P, Up: one line up. ^N, Down: one line down.
^A, Home: the start of the line. ^E, End: the end of the line.
^Y, Page Up: one page up. ^V, Page Down: one page down.
M-\: the first line. M-/: the last line.
^_, M-G: go to a line and a column, as "12" or "12,5".

Editing:
Type to insert text. Enter splits the line. ^H, Backspace deletes the character before the cursor, and ^D, Delete the character under it.
^K: cut the line, or the marked text. A run of ^K cuts the lines into one piece.
M-6: copy the line, or the marked text.
^U: paste the text that ^K or M-6 took.
^^, M-A: set the mark, or take it away. The text from the mark to the cursor is marked.
M-U: undo the last change. M-E: redo it.

Searching:
^W: search forward. ^Q: search back. M-W: find the next match. M-Q: find the match before.
^\, M-R: replace a text, with a question at each match.
In the prompt of a search, M-C reads case, M-R reads a regular expression of POSIX, and M-B runs back.

Files:
^O: write the text to a file. ^S: write it to its file.
^R: insert a file at the cursor.
^X: leave the editor. It asks first when the text is not saved.

Other keys:
^C: show the place of the cursor.
^L: draw the screen again.
^G: show this help. ^X closes it.
Ctrl-Z stops the editor, and fg brings it back.

When the terminal hangs up with changes that are not saved, the editor writes the text to NAME.save next to the file, and never over a file that exists.`

// helpScreen is the screen of help, and the first line that it shows.
type helpScreen struct {
	top int
}

// helpLines returns the text of help wrapped to the width w.
func helpLines(w int) []string {
	w = max(w, 8)
	var out []string
	for para := range strings.SplitSeq(helpText, "\n") {
		if para == "" {
			out = append(out, "")
			continue
		}
		line := ""
		for _, word := range strings.Fields(para) {
			switch {
			case line == "":
				line = word
			case width(line)+1+width(word) <= w:
				line += " " + word
			default:
				out = append(out, line)
				line = word
			}
		}
		out = append(out, line)
	}
	return out
}

// draw draws the screen of help.
func (h *helpScreen) draw(e *editor) {
	title, status, help, rows := e.layoutRows()
	s := e.scr
	first := 0
	if title {
		s.fill(0, 0, true)
		s.put(0, max((e.cols-len("hail nano help"))/2, 0), "hail nano help", true)
		first = 1
	}
	if status {
		rows++
	}
	lines := helpLines(e.cols - 1)
	h.top = min(max(h.top, 0), max(len(lines)-rows, 0))
	for r := range rows {
		if h.top+r >= len(lines) {
			break
		}
		s.put(first+r, 0, lines[h.top+r], false)
	}
	if help > 0 {
		e.drawKeys(e.rows-2, helpKeys)
	}
	e.flush(-1, -1)
}

// showHelp shows the screen of help until ^X or ^C.
func (e *editor) showHelp() {
	e.help = &helpScreen{}
	defer func() {
		e.help = nil
		e.scr.prev = nil
	}()
	for {
		k := e.readKey()
		if e.end != endNone {
			return
		}
		page := max(e.textRows()-2, 1)
		switch k.name {
		case "^X", "^C", "^G", keyF1:
			return
		case keyUp, "^P":
			e.help.top--
		case keyDown, "^N":
			e.help.top++
		case keyPgUp, "^Y":
			e.help.top -= page
		case keyPgDn, "^V":
			e.help.top += page
		case keyHome, "M-\\":
			e.help.top = 0
		case keyEnd, "M-/":
			e.help.top = 1 << 30
		}
	}
}
