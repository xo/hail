package less

import (
	"bufio"
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/regex"
)

// null is a position that holds no line, such as a row past the end of the
// input.
const null int64 = -1

// pager is a run of less on a terminal.
//
// The screen has rows rows. The last row holds the prompt, and the rows
// above it the input. table holds the position in the input of the start
// of each row of the input, and in its last entry the position just after
// the bottom row, or null for a row that holds no line. A position is an
// offset in the data of the current doc. Each move of the screen draws as
// little as it can: it scrolls the terminal and draws the new rows, as less
// does, so that the bytes that the terminal gets are those of less.
type pager struct {
	ctx context.Context
	inv *applet.Invocation
	o   *options
	// filter starts a program for each file, or is nil.
	filter Filter
	out    *bufio.Writer
	crlf   *crlf
	tc     *caps
	kb     *keyboard
	mode   lineMode

	rows, cols int

	// names holds the files of the command line, and cur the index of
	// the current one. stdin keeps the standard input, which cannot be
	// read again.
	names []string
	docs  []*doc
	cur   int
	d     *doc
	stdin *doc
	// help holds the file that was shown before the help, while the help
	// shows.
	help *doc

	table []int64
	// firstTime is true until the first screen is drawn, and squished
	// says that the first screen was shorter than the screen.
	firstTime, squished bool
	// trashed says that the screen must be drawn again before the next
	// prompt, as after a message.
	trashed bool
	// forwPrompt says that the last move drew rows forward, so that the
	// cursor is on the prompt line already.
	forwPrompt bool
	// newFile says that the next prompt is the first one of a file.
	newFile bool
	// plusOption says that the first screen came from a command of +cmd
	// or -p.
	plusOption bool
	// shift is the count of columns of the input left of the screen.
	shift int

	// tiSent and ksSent say what the start of the screen wrote.
	tiSent, ksSent, initDone bool

	// window is the count of rows of f and b, and half that of d and u.
	window, half int

	// re is the pattern of the last search, and reText its text. invert
	// is true for a search for lines that do not match. hiliteOff is set
	// by ESC-u.
	re *regex.Regexp
	// reErr is the error of a search with re that did not end.
	reErr     error
	reText    string
	invert    bool
	literal   bool
	hiliteOff bool
	// forwardSearch says that the last search went forward.
	forwardSearch bool
	// lastBell is the second of the clock of the last bell at either end.
	lastBell int64
	// deferred says that the screen of a new file waits to be drawn.
	deferred bool
	// found is the match of the last search, for -g.
	found [2]int64

	// marks holds the marks of m, and lastMark the position before the
	// last jump.
	marks    map[byte]int64
	lastMark int64

	// pending holds keys that the next commands read before the
	// keyboard: the commands of +cmd, and a key after a message.
	pending []byte
	// stop is true when less must end, with the result res.
	stop bool
	res  applet.Result
	// cache holds the rows of the last line that layout split.
	cache struct {
		d     *doc
		start int64
		rows  []row
		ok    bool
	}
}

// The indexes of the table of positions.
func (p *pager) bottom() int       { return p.rows - 2 }
func (p *pager) bottomPlus() int   { return p.rows - 1 }
func (p *pager) puts(s string)     { p.out.WriteString(s) }
func (p *pager) lowerLeft()        { p.puts(p.tc.goTo(p.rows-1, 0)) }
func (p *pager) clearEOL()         { p.puts(p.tc.el) }
func (p *pager) clearBot()         { p.puts(p.tc.cr); p.clearEOL() }
func (p *pager) standout(s string) { p.puts(p.tc.so + p.mode.printable(s) + p.tc.se) }

// bell rings the bell, unless -Q.
func (p *pager) bell() {
	if p.o.quiet < 2 {
		p.puts(p.tc.bel)
	}
}

// eofBell rings the bell for a move past either end, unless -q or -Q. As
// less does, it rings at most once in a second of the clock.
func (p *pager) eofBell() {
	now := p.inv.Now().Unix()
	if now == p.lastBell {
		return
	}
	p.lastBell = now
	if p.o.quiet == 0 {
		p.puts(p.tc.bel)
	}
}

// posClear empties the table.
func (p *pager) posClear() {
	for i := range p.table {
		p.table[i] = null
	}
}

// addForw puts pos at the bottom of the table, and moves the other entries
// up.
func (p *pager) addForw(pos int64) {
	copy(p.table, p.table[1:])
	p.table[p.rows-1] = pos
}

// addBack puts pos at the top of the table, and moves the other entries
// down.
func (p *pager) addBack(pos int64) {
	copy(p.table[1:], p.table[:p.rows-1])
	p.table[0] = pos
}

// emptyLines reports whether the rows from s to e hold no line.
func (p *pager) emptyLines(s, e int) bool {
	for i := s; i <= e; i++ {
		if p.table[i] != null {
			return false
		}
	}
	return true
}

// onscreen returns the row that shows pos, or -1.
func (p *pager) onscreen(pos int64) int {
	if pos < p.table[0] {
		return -1
	}
	for i := 1; i < p.rows; i++ {
		if pos < p.table[i] {
			return i - 1
		}
	}
	return -1
}

// size returns the size of the current input, and whether it is known.
func (p *pager) size() (int64, bool) {
	return p.d.size()
}

// eofDisplayed reports whether the screen shows the end of the input.
func (p *pager) eofDisplayed() bool {
	pos := p.table[p.bottomPlus()]
	if pos == null {
		return true
	}
	n, ok := p.size()
	return ok && pos >= n
}

// lineRows returns the rows of the line that starts at start, and the
// offsets of the line's end and of the next line.
func (p *pager) lineRows(start int64) []row {
	if c := &p.cache; c.ok && c.d == p.d && c.start == start {
		return c.rows
	}
	end, _ := p.d.lineEnd(start)
	ps := p.mode.pieces(p.d.data[start:end])
	rows := p.mode.layout(ps, p.textWidth(), p.o.chop || p.shift > 0, p.shift)
	p.cache.d, p.cache.start, p.cache.rows, p.cache.ok = p.d, start, rows, true
	return rows
}

// textWidth returns the columns of a row that the input takes, after the
// line number of -N.
func (p *pager) textWidth() int {
	if p.o.lineNumbers {
		return max(p.cols-p.o.numWidth-1, 1)
	}
	return p.cols
}

// rowAt returns the line that holds the position pos, the index of the row
// of that line that starts at pos, and the rows of the line.
func (p *pager) rowAt(pos int64) (start int64, k int, rows []row) {
	start = p.d.lineStart(pos)
	rows = p.lineRows(start)
	k = 0
	for i, r := range rows {
		if start+int64(r.start) <= pos {
			k = i
		}
	}
	return start, k, rows
}

// nextLine returns the start of the line after the line that starts at
// start, and after the blank lines that follow a blank line with -s.
func (p *pager) nextLine(start int64) int64 {
	_, next := p.d.lineEnd(start)
	if p.o.squeeze && p.d.blank(start) {
		for !p.d.atEnd(next) && p.d.blank(next) {
			_, next = p.d.lineEnd(next)
		}
	}
	return next
}

// forwLine returns the position of the row after the row at pos, and the
// row at pos, or null and no row at the end of the input.
func (p *pager) forwLine(pos int64) (int64, *drawn) {
	if pos == null || p.d.atEnd(pos) {
		return null, nil
	}
	start, k, rows := p.rowAt(pos)
	r := &drawn{start: start, row: rows[k]}
	if k+1 < len(rows) {
		return start + int64(rows[k+1].start), r
	}
	return p.nextLine(start), r
}

// backLine returns the position of the row before the row at pos, or null
// at the start of the input.
func (p *pager) backLine(pos int64) int64 {
	if pos == null || pos <= 0 {
		return null
	}
	start := p.d.lineStart(pos)
	if start < pos {
		_, k, rows := p.rowAt(pos)
		if k > 0 {
			return start + int64(rows[k-1].start)
		}
		return start
	}
	prev := p.d.lineStart(pos - 1)
	if p.o.squeeze && p.d.blank(prev) {
		for prev > 0 {
			q := p.d.lineStart(prev - 1)
			if !p.d.blank(q) {
				break
			}
			prev = q
		}
	}
	rows := p.lineRows(prev)
	return prev + int64(rows[len(rows)-1].start)
}

// drawn is a row to draw, and the start of its line.
type drawn struct {
	start int64
	row   row
}

// putRow writes the row r, or a row past the end when r is nil, and the
// end of the row.
func (p *pager) putRow(r *drawn) {
	p.puts(p.rowText(r))
}

// rowText returns the bytes of the row r with the end of the row.
func (p *pager) rowText(r *drawn) string {
	var b strings.Builder
	if r == nil {
		if p.o.tilde {
			b.WriteString(p.tc.md + "~" + p.tc.me)
		}
		b.WriteString("\n")
		return b.String()
	}
	if p.o.lineNumbers {
		n := strconv.Itoa(p.d.lineNumber(r.start))
		if pad := p.o.numWidth - len(n); pad > 0 {
			b.WriteString(strings.Repeat(" ", pad))
		}
		b.WriteString(p.tc.md + n + p.tc.me + " ")
	}
	hl := p.hilites(r.start)
	var cur attr
	for _, pc := range r.row.pieces {
		a := pc.attr
		for _, h := range hl {
			if pc.off >= h[0] && pc.off < h[1] {
				a |= attrHilite
			}
		}
		if a != cur {
			p.setAttr(&b, cur, a)
			cur = a
		}
		b.WriteString(pc.text)
	}
	p.setAttr(&b, cur, 0)
	if p.o.raw == 'R' {
		b.WriteString("\x1b[m")
	}
	switch {
	case !r.row.full || !p.tc.am || !r.row.more && p.tc.xenl || p.o.raw == 'r':
		b.WriteString("\n")
	case p.tc.xenl && p.forwPrompt:
		// The terminal waits at the margin. A space wraps the cursor, and
		// a backspace takes it back to the start of the next row. A row
		// that a backward move draws needs neither, as in less.
		b.WriteString(" \b")
	}
	return b.String()
}

// setAttr writes the strings that change the attributes from to to.
func (p *pager) setAttr(b *strings.Builder, from, to attr) {
	stand := func(a attr) bool { return a&(attrStand|attrHilite) != 0 }
	if from&attrBold != 0 && to&attrBold == 0 {
		b.WriteString(p.tc.me)
		from = 0
	}
	if from&attrUnder != 0 && to&attrUnder == 0 {
		b.WriteString(p.tc.ue)
		from &^= attrUnder
	}
	if stand(from) && !stand(to) {
		b.WriteString(p.tc.se)
		from &^= attrStand | attrHilite
	}
	if to&attrBold != 0 && from&attrBold == 0 {
		b.WriteString(p.tc.md)
	}
	if to&attrUnder != 0 && from&attrUnder == 0 {
		b.WriteString(p.tc.us)
	}
	if stand(to) && !stand(from) {
		b.WriteString(p.tc.so)
	}
}

// hilites returns the matches of the search in the line that starts at
// start, as offsets in the line.
func (p *pager) hilites(start int64) [][2]int {
	if p.re == nil || p.hiliteOff || p.o.hilite == 2 {
		return nil
	}
	end, _ := p.d.lineEnd(start)
	if p.o.hilite == 1 {
		if p.found[0] < start || p.found[0] >= end {
			return nil
		}
		return [][2]int{{int(p.found[0] - start), int(p.found[1] - start)}}
	}
	text, idx := p.mode.plain(p.d.data[start:end])
	var out [][2]int
	// A line that the expression did not decide shows no matches. The search
	// itself shows the error.
	matches, _ := p.re.FindAll(string(text), -1)
	for _, m := range matches {
		if m[0] == m[1] {
			continue
		}
		to := idx[m[1]-1] + 1
		out = append(out, [2]int{idx[m[0]], to})
	}
	return out
}

// squishCheck draws the screen again when the first screen was short.
func (p *pager) squishCheck() {
	if p.squished {
		p.squished = false
		p.repaint()
	}
}

// forw draws n rows forward from the position pos. With force it goes on
// past the end of the input with empty rows. With onlyLast it draws only
// the last screen of a long move. nblank empty rows come first.
func (p *pager) forw(n int, pos int64, force, onlyLast bool, nblank int) {
	p.squishCheck()
	repaint := onlyLast && n > p.rows-1
	if !repaint {
		if p.o.clearScreen && n >= p.rows-1 && !p.isSize(pos) {
			p.posClear()
			p.addForw(pos)
			force = true
			p.puts(p.tc.clear)
			p.puts(p.tc.home)
		}
		if pos != p.table[p.bottomPlus()] || p.emptyLines(0, p.rows-1) {
			p.posClear()
			p.addForw(pos)
			force = true
			if p.o.clearScreen {
				p.puts(p.tc.clear)
				p.puts(p.tc.home)
			} else if !p.firstTime {
				p.puts("...skipping...\n")
			}
		}
	}
	nlines := 0
	for ; n > 0; n-- {
		var r *drawn
		if nblank > 0 {
			nblank--
			if nblank == 0 {
				pos = 0
			} else {
				pos = null
			}
		} else {
			var next int64
			next, r = p.forwLine(pos)
			if next == null {
				if !force && p.table[0] != null {
					break
				}
				if !p.emptyLines(0, 0) && !p.emptyLines(1, 1) && p.emptyLines(2, p.rows-1) {
					break
				}
			}
			pos = next
		}
		p.addForw(pos)
		nlines++
		if repaint {
			continue
		}
		if p.firstTime && pos == null && !p.o.clearScreen && !p.plusOption {
			p.squished = true
			continue
		}
		p.forwPrompt = true
		p.putRow(r)
	}
	switch {
	case nlines == 0:
		p.eofBell()
	case repaint:
		p.repaint()
	}
	p.firstTime = false
}

// isSize reports whether pos is the end of an input of a known size.
func (p *pager) isSize(pos int64) bool {
	n, ok := p.size()
	return ok && pos == n
}

// back draws n rows backward from the position pos, each at the top of the
// screen.
func (p *pager) back(n int, pos int64, force, onlyLast bool) {
	p.squishCheck()
	repaint := (onlyLast && n > p.rows-1) || p.tc.ri == "" || (p.o.clearScreen && n > p.rows-2)
	nlines := 0
	for ; n > 0; n-- {
		pos = p.backLine(pos)
		if pos == null && !force {
			break
		}
		p.addBack(pos)
		nlines++
		if !repaint {
			p.puts(p.tc.home)
			p.puts(p.tc.ri)
			var r *drawn
			if pos != null {
				_, r = p.forwLine(pos)
			}
			p.putRow(r)
		}
	}
	switch {
	case nlines == 0:
		p.eofBell()
	case repaint:
		p.repaint()
	default:
		p.lowerLeft()
	}
}

// sindex returns the row of the screen of the line sline, from 1, and from
// the bottom when it is negative.
func (p *pager) sindex(sline int) int {
	if sline < 0 {
		sline += p.rows
	}
	return min(max(sline, 1), p.rows) - 1
}

// jumpLoc puts the row at pos on the row of the screen sline, from 1. It
// rings the bell when the screen stays and bell is true.
func (p *pager) jumpLoc(pos int64, sline int, bell bool) {
	sindex := p.sindex(sline)
	if nline := p.onscreen(pos); nline >= 0 {
		nline -= sindex
		switch {
		case nline > 0:
			p.forw(nline, p.table[p.bottomPlus()], true, false, 0)
		case nline < 0:
			p.back(-nline, p.table[0], true, false)
		case bell:
			p.eofBell()
		}
		return
	}
	tpos, bpos := p.table[0], p.table[p.bottomPlus()]
	if tpos == null || pos >= tpos {
		// The line is after the screen. Go back from it to find the
		// position of the top row.
		nline := 0
		for ; nline < sindex; nline++ {
			if bpos != null && pos <= bpos {
				p.forw(p.rows-1-sindex+nline, bpos, true, false, 0)
				return
			}
			q := p.backLine(pos)
			if q == null {
				break
			}
			pos = q
		}
		p.squished = false
		p.trashed = false
		p.forw(p.rows-1, pos, true, false, sindex-nline)
		return
	}
	// The line is before the screen. Go forward from it to find the
	// position after the bottom row.
	for nline := sindex; nline < p.rows-1; nline++ {
		next, _ := p.forwLine(pos)
		if next == null {
			break
		}
		pos = next
		// A screen that ends just before the top row is drawn anew, as
		// in less.
		if pos >= tpos && nline+1 < p.rows-1 {
			p.back(nline+1, tpos, true, false)
			return
		}
	}
	if !p.o.clearScreen {
		p.puts(p.tc.clear)
	} else {
		p.puts(p.tc.home)
	}
	p.trashed = false
	p.addBack(pos)
	p.back(p.rows-1, pos, true, false)
}

// repaint draws the screen again from its top row.
func (p *pager) repaint() {
	pos := p.table[0]
	p.posClear()
	if pos == null {
		pos = 0
	}
	p.jumpLoc(pos, 1, false)
}

// repaintTrashed clears the screen and draws it again from its top row.
func (p *pager) repaintTrashed() {
	p.trashed = false
	save := p.o.clearScreen
	p.o.clearScreen = true
	p.repaint()
	p.o.clearScreen = save
}

// forward moves n rows forward. With force it goes past the end of the
// input. onlyLast draws only the last screen of a long move.
func (p *pager) forward(n int, force, onlyLast bool) {
	if p.o.quitAtEOF > 0 && p.eofDisplayed() && p.help == nil {
		if !p.editNext(1) {
			p.quit(0)
		}
		return
	}
	pos := p.table[p.bottomPlus()]
	if pos == null && (!force || p.emptyLines(2, p.rows-1)) {
		p.eofBell()
		return
	}
	p.forw(n, pos, force, onlyLast, 0)
}

// backward moves n rows backward.
func (p *pager) backward(n int, force, onlyLast bool) {
	pos := p.table[0]
	if pos == null && (!force || p.table[p.bottom()] == 0) {
		p.eofBell()
		return
	}
	p.back(n, pos, force, onlyLast)
}

// jumpForw puts the last line of the input on the bottom row.
func (p *pager) jumpForw() {
	p.posClear()
	p.jumpEnd(p.d.lastLine())
}

// jumpForwBuffered shows the end of what less read of the input, as F
// does, without a wait for more.
func (p *pager) jumpForwBuffered() {
	p.posClear()
	p.jumpEnd(p.d.bufferedLastLine())
}

// jumpEnd puts the line at pos on the bottom row, or shows the empty
// input when ok is false.
func (p *pager) jumpEnd(pos int64, ok bool) {
	if !ok {
		p.jumpLoc(0, p.rows-1, false)
		return
	}
	// The last row of the last line goes on the bottom row.
	rows := p.lineRows(pos)
	p.jumpLoc(pos+int64(rows[len(rows)-1].start), p.rows-1, false)
}

// jumpLine puts the line n, from 1, on the target row.
func (p *pager) jumpLine(n int) {
	pos, ok := p.d.lineOffset(max(n, 1))
	if !ok {
		p.jumpForw()
		return
	}
	p.jumpLoc(pos, p.o.jumpTarget, true)
}

// jumpPercent puts the line at n percent of the input on the target row.
func (p *pager) jumpPercent(n int) {
	if _, ok := p.size(); !ok {
		p.clearBot()
		p.standout("Determining length of file... (interrupt to abort)")
		if !p.flush() {
			return
		}
		for p.d.readMore() {
		}
		p.clearBot()
	}
	size, ok := p.size()
	if !ok {
		p.message("Don't know length of file")
		return
	}
	pos := size * int64(min(max(n, 0), 100)) / 100
	if pos >= size && size > 0 {
		pos = size - 1
	}
	p.jumpLoc(p.d.lineStart(pos), p.o.jumpTarget, true)
}

// prompt writes the prompt at the bottom of the screen.
func (p *pager) prompt() {
	if !p.forwPrompt {
		p.clearBot()
	}
	p.forwPrompt = false
	text := p.mode.printable(p.promptText())
	if text == "" {
		p.puts(":")
	} else {
		if len(text) > p.cols-1 && p.cols > 1 {
			text = text[len(text)-(p.cols-1):]
		}
		p.standout(text)
	}
	p.clearEOL()
	p.newFile = false
}

// promptText returns the text of the prompt, or "" for the prompt ":".
func (p *pager) promptText() string {
	if p.help != nil {
		if p.eofDisplayed() {
			return "HELP -- END -- Press g to see it again, or q when done"
		}
		return "HELP -- Press RETURN for more, or q when done"
	}
	var b strings.Builder
	eof := p.eofDisplayed()
	if p.newFile || p.o.prompt == 'M' {
		if p.d.name != "" {
			b.WriteString(p.d.name + " ")
		}
		if p.newFile && len(p.names) > 1 {
			fmt.Fprintf(&b, "(file %d of %d) ", p.cur+1, len(p.names))
		}
	}
	if p.o.prompt == 'M' {
		b.WriteString(p.position(false))
	}
	switch {
	case eof:
		b.WriteString("(END) ")
		if p.cur+1 < len(p.names) {
			b.WriteString("- Next: " + p.names[p.cur+1])
		}
	case p.o.prompt != 0:
		if n, ok := p.size(); ok && n > 0 {
			fmt.Fprintf(&b, "%d%%", percent(p.bottomPos(), n))
		} else {
			fmt.Fprintf(&b, "byte %d", p.bottomPos())
		}
	}
	return strings.TrimRight(b.String(), " ")
}

// bottomPos returns the position after the bottom row.
func (p *pager) bottomPos() int64 {
	pos := p.table[p.bottomPlus()]
	if pos == null {
		n, _ := p.size()
		return n
	}
	return pos
}

// position returns the lines and the byte of the screen, as = and -M show
// them, with a space at the end.
func (p *pager) position(withByte bool) string {
	var b strings.Builder
	if !p.o.noLineNumbers {
		top, bot := null, null
		for i := 0; i < p.rows-1; i++ {
			if pos := p.table[i]; pos != null && !p.d.atEnd(pos) {
				if top == null {
					top = pos
				}
				bot = pos
			}
		}
		if top != null {
			fmt.Fprintf(&b, "lines %d-%d", p.d.lineNumber(top), p.d.lineNumber(bot))
			if _, ok := p.size(); ok {
				fmt.Fprintf(&b, "/%d", p.d.lineCount())
			}
			b.WriteString(" ")
		}
	}
	if withByte || p.o.noLineNumbers {
		fmt.Fprintf(&b, "byte %d", p.bottomPos())
		if n, ok := p.size(); ok {
			fmt.Fprintf(&b, "/%d", n)
		}
		b.WriteString(" ")
	}
	return b.String()
}

// info shows the message of =.
func (p *pager) info() {
	var b strings.Builder
	if p.d.name != "" {
		b.WriteString(p.d.name + " ")
	}
	if len(p.names) > 1 {
		fmt.Fprintf(&b, "(file %d of %d) ", p.cur+1, len(p.names))
	}
	b.WriteString(p.position(true))
	switch n, ok := p.size(); {
	case p.eofDisplayed():
		b.WriteString("(END)")
	case ok && n > 0:
		fmt.Fprintf(&b, "%d%%", percent(p.bottomPos(), n))
	}
	p.message(strings.TrimRight(b.String(), " "))
}

// message shows text at the bottom of the screen until the next key. A key
// other than RETURN is the next command.
func (p *pager) message(text string) {
	p.squishCheck()
	p.clearBot()
	p.standout(text + "  (press RETURN)")
	c, ok := p.getKey()
	if !ok {
		return
	}
	p.lowerLeft()
	p.clearEOL()
	if c != '\r' && c != '\n' {
		p.pending = append([]byte{c}, p.pending...)
	}
	p.trashed = true
}

// quit ends less with the status status.
func (p *pager) quit(status int) {
	p.stop = true
	p.res = applet.Exit(status)
}

// deinit restores the terminal at the end.
func (p *pager) deinit() {
	p.clearBot()
	if p.ksSent {
		p.puts(p.tc.ke)
	}
	if p.tiSent {
		p.puts(p.tc.te)
	}
}

// percent returns num as a percent of den, rounded as less rounds it.
func percent(num, den int64) int64 {
	return (num*100 + den/2) / den
}
