package nano

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"time"
	"unicode/utf8"

	"github.com/xo/hail/applet"
)

// This file holds the editor: its state, its loop of events and the keys
// of the text (EDITOR.md, "The loop"). The editor runs one loop and starts
// no goroutine. Each turn draws the screen when no key waits, and then
// waits for the next event of the session of the terminal.

// ending says why the editor ends without a key that quits.
type ending int

// The reasons to end.
const (
	endNone ending = iota
	// endHangup is a hang up of the terminal, or a terminal that cannot
	// be written.
	endHangup
	// endSignal is the end of the context, by a signal.
	endSignal
)

// action is the kind of the last key, so that a run of keys of one kind
// makes one change of the undo, and a run of ^K cuts lines into one piece
// of text.
type action int

// The actions.
const (
	actOther action = iota
	actType
	actBack
	actDelete
	actCut
	actCopy
	actPaste
)

// editor is the state of one run of the editor.
type editor struct {
	ctx  context.Context
	inv  *applet.Invocation
	o    *options
	sess *applet.Session
	// tty is the terminal that the editor opened for its keys, or nil.
	tty io.Closer
	// searchErr is the error of a line in the last search that did not end.
	searchErr error
	out       *bufio.Writer
	scr       *screen

	t *text
	// eol is the line end that Enter types: that of the first line of
	// the file.
	eol []byte
	// name is the name of the file, or "" for a new buffer that has no
	// name. stamp is what the editor knows of the file on the disk.
	name  string
	stamp stamp
	// saved is the state of the text that the file holds.
	saved int

	// line and col are the place of the cursor: the line, and the offset
	// in it. want is the column that the moves up and down keep. top is
	// the first line on the screen, and center asks the next frame to put
	// the cursor in the middle of the screen when it is not on it.
	line, col, want, top int
	center               bool
	// mark is the offset of the mark, or -1. hl is a span that the screen
	// shows in reverse video, as the match that replace asks about, or
	// nil.
	mark int
	hl   []int

	// cut holds the text of ^K and M-6, and last the kind of the last
	// key.
	cut  []byte
	last action

	// msg is the message of the status line.
	msg string
	// prompt is the prompt that the status line shows, or nil.
	prompt *prompt
	// help is the screen of help, or nil.
	help *helpScreen

	// The last search: its text, and whether it reads case, reads a
	// regular expression, and runs back.
	pattern                   string
	matchCase, regexp, goBack bool
	replaceText               string

	// in holds the bytes of the terminal that are not keys yet. final
	// says that no more bytes came in the time of an Escape. pasting is
	// true inside a bracketed paste, and pasted after the first part of
	// it.
	in              []byte
	final           bool
	pasting, pasted bool

	rows, cols int
	end        ending
	quit       bool
}

// open opens the session of the terminal and takes the screen.
func (e *editor) open() error {
	inv := e.inv
	if !inv.IsTerminal(1) {
		return errors.New("the standard output is not a terminal")
	}
	var in any
	if inv.IsTerminal(0) {
		in = inv.Stdin
	} else if f, err := inv.Open("/dev/tty"); err == nil {
		in, e.tty = f, f
	} else {
		return errors.New("no terminal to read the keys from")
	}
	sess, err := inv.OpenSession(in, inv.Stdout)
	switch {
	case errors.Is(err, errors.ErrUnsupported):
		return errors.New("this system gives no terminal, and the editor needs one")
	case err != nil:
		return fmt.Errorf("opening the terminal: %w", err)
	}
	e.sess = sess
	// Flow is off, so that ^S and ^Q reach the editor, as in GNU nano.
	if err := sess.SetMode(applet.Mode{Suspend: !e.o.restricted}); err != nil {
		return fmt.Errorf("setting the mode of the terminal: %w", err)
	}
	e.rows, e.cols = 24, 80
	if ws, err := sess.Size(); err == nil && ws.Rows > 0 && ws.Cols > 0 {
		e.rows, e.cols = int(ws.Rows), int(ws.Cols)
	}
	e.out = bufio.NewWriterSize(inv.Stdout, 32<<10)
	e.scr = newScreen(loadCaps(inv), e.out, e.rows, e.cols)
	e.scr.enter()
	e.place()
	return nil
}

// close leaves the screen and gives the terminal back its mode.
func (e *editor) close() {
	if e.scr != nil {
		_ = e.scr.leave()
	}
	if e.sess != nil {
		_ = e.sess.Close()
	}
	if e.tty != nil {
		_ = e.tty.Close()
	}
}

// finish returns the result of the run. After a hang up or a signal, it
// first writes a text that is not saved to NAME.save.
func (e *editor) finish() applet.Result {
	if e.end == endNone {
		return applet.Exit(0)
	}
	if e.modified() {
		e.close()
		e.scr, e.sess, e.tty = nil, nil, nil
		if p, err := e.emergency(); err != nil {
			e.inv.Errorf("cannot save the text: %s", applet.ErrorText(err))
		} else {
			e.inv.Errorf("the text was written to %s", p)
		}
	}
	if e.end == endSignal {
		return applet.Canceled(e.ctx)
	}
	return applet.Exit(1)
}

// modified reports whether the text differs from what the file holds.
func (e *editor) modified() bool {
	return e.t.State() != e.saved
}

// place moves the cursor to the place of +LINE,COLUMN.
func (e *editor) place() {
	if e.o.line == 0 && e.o.col == 0 {
		return
	}
	e.goTo(e.o.line, e.o.col)
}

// goTo moves the cursor to the line line and the column col, from 1. A
// negative number counts from the end, and 0 keeps the line or goes to
// the first column.
func (e *editor) goTo(line, col int) {
	n := e.t.Lines()
	switch {
	case line < 0:
		line = n + line + 1
	case line == 0:
		line = e.line + 1
	}
	line = min(max(line, 1), n) - 1
	b, _ := e.t.Line(line)
	switch {
	case col < 0:
		col = columnOf(b, e.o.tab, len(b)) + col + 2
	case col == 0:
		col = 1
	}
	e.line = line
	e.col = offsetOf(b, e.o.tab, max(col-1, 0))
	e.want = columnOf(b, e.o.tab, e.col)
	e.center = true
}

// loop runs the keys until the editor ends.
func (e *editor) loop() {
	for e.end == endNone && !e.quit {
		k := e.readKey()
		if e.end != endNone {
			return
		}
		e.handle(k)
	}
}

// readKey returns the next key. It draws the screen when no key waits. It
// returns an empty key when the editor must end.
func (e *editor) readKey() key {
	for e.end == endNone {
		if len(e.in) > 0 {
			if e.pasting {
				text, n, done := pasteText(e.in, e.final)
				e.consume(n)
				if done {
					e.pasting = false
				}
				if len(text) > 0 {
					k := key{name: keyPaste, text: append([]byte(nil), text...)}
					if e.pasted {
						k.name = keyPaste + "+"
					}
					e.pasted = true
					return k
				}
				if n == 0 {
					e.wait(applet.EscapeWait)
				}
				continue
			}
			k, n := decodeKey(e.in, e.final)
			if n > 0 {
				k.text = append([]byte(nil), k.text...)
				e.consume(n)
				if k.name == keyPaste {
					e.pasting, e.pasted = true, false
					continue
				}
				return k
			}
			e.wait(applet.EscapeWait)
			continue
		}
		e.final = false
		e.draw()
		if e.end != endNone {
			break
		}
		e.wait(-1)
	}
	return key{}
}

// consume takes n bytes of the input.
func (e *editor) consume(n int) {
	e.in = e.in[n:]
	if len(e.in) == 0 {
		e.in = e.in[:0:0]
		e.final = false
	}
}

// wait waits for the next event of the terminal, for at most d, and acts
// on it.
func (e *editor) wait(d time.Duration) {
	ev, err := e.sess.Next(e.ctx, d)
	if err != nil {
		if e.ctx.Err() != nil {
			e.end = endSignal
		} else {
			e.end = endHangup
		}
		return
	}
	switch ev.Kind {
	case applet.EventInput:
		e.in = append(e.in, ev.Input...)
	case applet.EventTimeout:
		e.final = true
	case applet.EventResize:
		e.resize(ev.Size)
	case applet.EventStop:
		if e.scr.leave() != nil {
			e.end = endHangup
		}
	case applet.EventResume:
		e.scr.enter()
	case applet.EventHangup:
		e.end = endHangup
	}
}

// resize takes the new size ws of the window.
func (e *editor) resize(ws applet.WinSize) {
	if ws.Rows == 0 || ws.Cols == 0 {
		if s, err := e.sess.Size(); err == nil {
			ws = s
		}
	}
	if ws.Rows == 0 || ws.Cols == 0 {
		return
	}
	e.rows, e.cols = int(ws.Rows), int(ws.Cols)
	e.scr.resize(e.rows, e.cols)
}

// handle acts on the key k.
func (e *editor) handle(k key) {
	e.msg = ""
	last := e.last
	e.last = actOther
	if k.name == "" {
		e.typeText(k.text, last == actType)
		return
	}
	switch k.name {
	case keyPaste, keyPaste + "+":
		e.paste(k.text, k.name != keyPaste)
	case keyEnter:
		e.typeText(e.eol, false)
	case keyTab:
		e.tab(last == actType)
	case keyBack, "^H":
		e.backspace(last == actBack)
	case keyDelete, "^D":
		e.deleteChar(last == actDelete)
	case keyUp, "^P":
		e.moveLines(-1)
	case keyDown, "^N":
		e.moveLines(1)
	case keyLeft, "^B":
		e.left()
	case keyRight, "^F":
		e.right()
	case keyHome, "^A":
		e.setCol(0)
	case keyEnd, "^E":
		b, _ := e.t.Line(e.line)
		e.setCol(len(b))
	case keyPgUp, "^Y":
		e.page(-1)
	case keyPgDn, "^V":
		e.page(1)
	case "M-\\":
		e.line = 0
		e.setCol(0)
		e.center = true
	case "M-/":
		e.line = e.t.Lines() - 1
		b, _ := e.t.Line(e.line)
		e.setCol(len(b))
		e.center = true
	case "^K":
		e.cutText(last == actCut)
	case "M-6":
		e.copyText(last == actCopy)
	case "^U":
		e.pasteCut()
	case "^^", "M-a":
		e.toggleMark()
	case "M-u":
		e.undo()
	case "M-e":
		e.redo()
	case "^C":
		e.msg = e.position(true)
	case "^L":
		e.scr.prev = nil
	case "^G", keyF1:
		e.showHelp()
	case "^X":
		e.exit()
	case "^O":
		e.writeOut(true)
	case "^S":
		e.writeOut(e.name == "")
	case "^R":
		e.insertFile()
	case "^W":
		e.search(false)
	case "^Q":
		e.search(true)
	case "M-w":
		e.findAgain(false)
	case "M-q":
		e.findAgain(true)
	case "^\\", "M-r":
		e.replace()
	case "^_", "M-g":
		e.goToPrompt()
	case "^Z":
		// Only the restricted mode gives ^Z as a key.
		e.msg = "Suspension is not allowed"
	case keyEsc, keyInsert:
	default:
		e.msg = "Unknown key"
	}
}

// offset returns the offset of the cursor in the text.
func (e *editor) offset() int {
	return e.t.LineStart(e.line) + e.col
}

// setOffset moves the cursor to the offset off of the text.
func (e *editor) setOffset(off int) {
	off = min(max(off, 0), e.t.Len())
	e.line = e.t.LineOf(off)
	b, _ := e.t.Line(e.line)
	e.setCol(min(off-e.t.LineStart(e.line), len(b)))
}

// setCol moves the cursor to the offset col of its line, and keeps its
// column for the moves up and down.
func (e *editor) setCol(col int) {
	b, _ := e.t.Line(e.line)
	e.col = min(max(col, 0), len(b))
	e.want = columnOf(b, e.o.tab, e.col)
}

// moveLines moves the cursor n lines down, or up for a negative n, to the
// column that it keeps.
func (e *editor) moveLines(n int) {
	line := min(max(e.line+n, 0), e.t.Lines()-1)
	if line == e.line {
		return
	}
	e.line = line
	b, _ := e.t.Line(line)
	// A column inside a wide character or a tab goes to its start.
	e.col = offsetOf(b, e.o.tab, e.want)
}

// page moves the screen and the cursor by a page, down for 1 and up for -1.
func (e *editor) page(dir int) {
	n := max(e.textRows()-2, 1) * dir
	last := e.t.Lines() - 1
	e.top = min(max(e.top+n, 0), last)
	e.moveLines(n)
}

// left moves the cursor one character to the left, or to the end of the
// line before.
func (e *editor) left() {
	if e.col == 0 {
		if e.line > 0 {
			e.line--
			b, _ := e.t.Line(e.line)
			e.setCol(len(b))
		}
		return
	}
	b, _ := e.t.Line(e.line)
	gs := layout(b[:e.col], e.o.tab, -1)
	e.setCol(gs[len(gs)-1].off)
}

// right moves the cursor one character to the right, or to the start of
// the next line.
func (e *editor) right() {
	b, _ := e.t.Line(e.line)
	if e.col >= len(b) {
		if e.line < e.t.Lines()-1 {
			e.line++
			e.setCol(0)
		}
		return
	}
	gs := layout(b[e.col:], e.o.tab, 0)
	e.setCol(e.col + gs[0].n)
}

// canEdit reports whether the editor can change the text, and says why
// not on the status line.
func (e *editor) canEdit() bool {
	if e.o.view {
		e.msg = "Key is invalid in view mode"
		return false
	}
	return true
}

// change deletes del bytes at the offset off and inserts ins, and puts the
// cursor at the offset after. With merge, the change joins the last one
// in the undo. It reports false when the text would pass the limit.
func (e *editor) change(off, del int, ins []byte, merge bool, after int) bool {
	if e.o.limit > 0 && len(e.t.orig)+len(e.t.add)+len(ins) > e.o.limit {
		e.msg = "The text would pass the limit of " + sizeText(e.o.limit) + " of the editor in the shell"
		return false
	}
	e.t.Replace(off, del, ins, merge, e.offset(), after)
	if e.mark >= 0 {
		switch {
		case e.mark >= off+del:
			e.mark += len(ins) - del
		case e.mark > off:
			e.mark = off
		}
	}
	e.setOffset(after)
	return true
}

// typeText types the bytes b at the cursor.
func (e *editor) typeText(b []byte, merge bool) {
	if !e.canEdit() {
		return
	}
	off := e.offset()
	if e.change(off, 0, b, merge, off+len(b)) {
		e.last = actType
	}
}

// tab types a tab, or the spaces to the next stop with -E.
func (e *editor) tab(merge bool) {
	if !e.o.tabSpaces {
		e.typeText([]byte{'\t'}, merge)
		return
	}
	b, _ := e.t.Line(e.line)
	col := columnOf(b, e.o.tab, e.col)
	n := e.o.tab - col%e.o.tab
	sp := make([]byte, n)
	for i := range sp {
		sp[i] = ' '
	}
	e.typeText(sp, merge)
}

// paste types the text of a bracketed paste, with each line end of the
// terminal made the line end of the file. more says that it continues the
// paste before it, so that one paste is one change of the undo.
func (e *editor) paste(b []byte, more bool) {
	if !e.canEdit() {
		return
	}
	var out []byte
	for i := 0; i < len(b); i++ {
		switch {
		case b[i] == '\r' && i+1 < len(b) && b[i+1] == '\n':
			out = append(out, e.eol...)
			i++
		case b[i] == '\r' || b[i] == '\n':
			out = append(out, e.eol...)
		default:
			out = append(out, b[i])
		}
	}
	off := e.offset()
	if e.change(off, 0, out, more, off+len(out)) {
		e.last = actPaste
	}
}

// backspace deletes the character before the cursor, or joins the line
// with the line before.
func (e *editor) backspace(merge bool) {
	if !e.canEdit() {
		return
	}
	off := e.offset()
	if e.col == 0 {
		if e.line == 0 {
			return
		}
		prev := e.t.LineStart(e.line - 1)
		b, _ := e.t.Line(e.line - 1)
		end := prev + len(b)
		if e.change(end, off-end, nil, merge, end) {
			e.last = actBack
		}
		return
	}
	b, _ := e.t.Line(e.line)
	_, n := utf8.DecodeLastRune(b[:e.col])
	if e.change(off-n, n, nil, merge, off-n) {
		e.last = actBack
	}
}

// deleteChar deletes the character under the cursor, or joins the line
// with the next line.
func (e *editor) deleteChar(merge bool) {
	if !e.canEdit() {
		return
	}
	off := e.offset()
	b, eolLen := e.t.Line(e.line)
	n := eolLen
	if e.col < len(b) {
		_, n = utf8.DecodeRune(b[e.col:])
	}
	if n == 0 {
		return
	}
	if e.change(off, n, nil, merge, off) {
		e.last = actDelete
	}
}

// region returns the span between the mark and the cursor.
func (e *editor) region() (int, int) {
	off := e.offset()
	return min(off, e.mark), max(off, e.mark)
}

// cutText cuts the marked region, or the line of the cursor. A run of ^K
// adds each line to the text that the run cut.
func (e *editor) cutText(more bool) {
	if !e.canEdit() {
		return
	}
	if e.mark >= 0 {
		lo, hi := e.region()
		e.mark = -1
		e.cut = e.t.Slice(lo, hi)
		e.change(lo, hi-lo, nil, false, lo)
		return
	}
	start := e.t.LineStart(e.line)
	end := e.t.LineStart(e.line + 1)
	if e.line == e.t.Lines()-1 {
		end = e.t.Len()
	}
	if start == end {
		e.msg = "Nothing was cut"
		return
	}
	data := e.t.Slice(start, end)
	if more {
		e.cut = append(e.cut, data...)
	} else {
		e.cut = data
	}
	if e.change(start, end-start, nil, more, start) {
		e.last = actCut
	}
}

// copyText copies the marked region, or the line of the cursor and moves
// to the next line. A run of M-6 adds each line to the text that the run
// copied.
func (e *editor) copyText(more bool) {
	if e.mark >= 0 {
		lo, hi := e.region()
		e.mark = -1
		e.cut = e.t.Slice(lo, hi)
		return
	}
	start := e.t.LineStart(e.line)
	end := e.t.LineStart(e.line + 1)
	if e.line == e.t.Lines()-1 {
		end = e.t.Len()
	}
	data := e.t.Slice(start, end)
	if more {
		e.cut = append(e.cut, data...)
	} else {
		e.cut = data
	}
	e.last = actCopy
	if e.line < e.t.Lines()-1 {
		e.line++
		e.setCol(0)
	}
}

// pasteCut types the text of the last cut or copy.
func (e *editor) pasteCut() {
	if len(e.cut) == 0 {
		e.msg = "The cut buffer is empty"
		return
	}
	e.typeText(e.cut, false)
	e.last = actOther
}

// toggleMark sets the mark at the cursor, or takes it away.
func (e *editor) toggleMark() {
	if e.mark >= 0 {
		e.mark = -1
		e.msg = "Mark Unset"
		return
	}
	e.mark = e.offset()
	e.msg = "Mark Set"
}

// undo takes back the last change.
func (e *editor) undo() {
	if !e.canEdit() {
		return
	}
	off, ok := e.t.Undo()
	if !ok {
		e.msg = "Nothing to undo"
		return
	}
	e.mark = -1
	e.setOffset(off)
	e.center = true
	e.msg = "Undid a change"
}

// redo makes again the last change that undo took back.
func (e *editor) redo() {
	if !e.canEdit() {
		return
	}
	off, ok := e.t.Redo()
	if !ok {
		e.msg = "Nothing to redo"
		return
	}
	e.mark = -1
	e.setOffset(off)
	e.center = true
	e.msg = "Redid a change"
}

// position returns the place of the cursor, as ^C shows it. With chars,
// it also counts the characters, which reads the whole text.
func (e *editor) position(chars bool) string {
	lines := e.t.Lines()
	b, _ := e.t.Line(e.line)
	col := columnOf(b, e.o.tab, e.col) + 1
	cols := columnOf(b, e.o.tab, len(b)) + 1
	s := fmt.Sprintf("line %d/%d (%d%%), col %d/%d (%d%%)", e.line+1, lines, percent(e.line+1, lines), col, cols, percent(col, cols))
	if !chars {
		return s
	}
	all := e.t.Bytes()
	cur := utf8.RuneCount(all[:e.offset()]) + 1
	total := utf8.RuneCount(all) + 1
	return s + fmt.Sprintf(", char %d/%d (%d%%)", cur, total, percent(cur, total))
}

// percent returns n of total in percent.
func percent(n, total int) int {
	if total <= 0 {
		return 0
	}
	return n * 100 / total
}

// exit ends the editor, and asks first to save a text that changed.
func (e *editor) exit() {
	if e.o.view || !e.modified() {
		e.quit = true
		return
	}
	switch e.askYesNo("Save modified buffer? ", false) {
	case 'y':
		if e.writeOut(true) {
			e.quit = true
		}
	case 'n':
		e.quit = true
	}
}
