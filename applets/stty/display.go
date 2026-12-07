package stty

import (
	"fmt"
	"strconv"

	"github.com/xo/hail/applet"
)

// defaultWidth is the width of a listing when stty knows no other.
const defaultWidth = 80

// lister writes items between spaces, and starts a new line before an item
// that would pass the width.
type lister struct {
	st    *state
	width int
	col   int
}

// item writes the item s.
func (l *lister) item(s string) {
	if l.col > 0 {
		if l.col+1+len(s) > l.width {
			l.st.out.WriteString("\n")
			l.col = 0
		} else {
			l.st.out.WriteString(" ")
			l.col++
		}
	}
	l.st.out.WriteString(s)
	l.col += len(s)
}

// end ends the line, if it holds an item.
func (l *lister) end() {
	if l.col > 0 {
		l.st.out.WriteString("\n")
		l.col = 0
	}
}

// width returns the width of a listing: the columns of the terminal of the
// standard output, or COLUMNS, or 80.
func (st *state) width() int {
	if ws, err := st.terms.Size(st.inv.Stdout); err == nil && ws.Cols > 0 {
		return int(ws.Cols)
	}
	if v, ok := st.inv.Env.Lookup("COLUMNS"); ok {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			return n
		}
	}
	return defaultWidth
}

// display writes the settings t: every one when all is true, and otherwise
// the speed, the line discipline and the settings that differ from those of
// sane.
func (st *state) display(t applet.Termios, all bool) {
	l := &lister{st: st, width: st.width()}
	l.item(writeSpeed(nil, inputSpeed(t), outputSpeed(t), true))
	if all {
		if ws, err := st.terms.Size(st.f); err == nil {
			l.item(fmt.Sprintf("rows %d; columns %d;", ws.Rows, ws.Cols))
		}
	}
	l.item(fmt.Sprintf("line = %d;", t.Line))
	l.end()
	for _, c := range chars {
		if all || t.Cc[c.index] != c.def {
			l.item(fmt.Sprintf("%s = %s;", c.name, charText(t.Cc[c.index])))
		}
	}
	if all || t.Lflag&icanon == 0 {
		l.item(fmt.Sprintf("min = %d; time = %d;", t.Cc[vmin], t.Cc[vtime]))
	}
	l.end()
	for i := range modes {
		m := &modes[i]
		if i > 0 && m.kind != modes[i-1].kind {
			l.end()
		}
		if m.marks&alias != 0 {
			continue
		}
		set := m.isSet(&t)
		switch {
		case all && set:
			l.item(m.name)
		case all && m.marks&rev != 0:
			l.item("-" + m.name)
		case all:
		case set && m.marks&saneOff != 0:
			l.item(m.name)
		case !set && m.marks&saneOn != 0 && m.marks&rev != 0:
			l.item("-" + m.name)
		}
	}
	l.end()
}

// charText returns the control character c as stty prints it: <undef> for
// none, ^X for a control character, ^? for DEL, and M- before a character
// past 127.
func charText(c uint8) string {
	if c == 0 {
		return "<undef>"
	}
	s := ""
	if c >= 0x80 {
		s, c = "M-", c-0x80
	}
	switch {
	case c < 0x20:
		return s + "^" + string(rune(c+'@'))
	case c == 0x7f:
		return s + "^?"
	}
	return s + string(rune(c))
}
