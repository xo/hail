/* $OpenBSD: window-copy.c,v 1.460 2026/12/21 09:31:36 nicm Exp $ */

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

package server

import (
	"strings"

	"github.com/xo/hail/guests/tmux/internal/cmdlang"
	"github.com/xo/hail/guests/tmux/internal/key"
)

// copyAction is what the server does after a command of the mode.
type copyAction uint8

const (
	copyNothing copyAction = iota
	// copyMoved draws only the first line, for the position.
	copyMoved
	copyRedraw
	copyCancel
)

// copyClear says when a command that is no search removes the marks of the
// search.
type copyClear uint8

const (
	clearAlways copyClear = iota
	clearNever
	// clearEmacs is for commands that keep the marks with the keys of vi.
	clearEmacs
)

// copyCall is one call of a command of the mode.
type copyCall struct {
	mode *copyMode
	// args are the arguments of the command, and sent those of send-keys.
	args, sent *cmdlang.Args
	mouse      *key.MouseEvent
	client     *client
	session    *session
	link       *link
}

// expand expands an argument as a format.
func (c *copyCall) expand(text string) string {
	p := c.mode.pane
	return p.srv().expandFor(text, c.client, c.session, c.link, p)
}

// expandAt expands the argument at i. The result is empty without one.
func (c *copyCall) expandAt(i int) string {
	if text, ok := c.args.Text(i); ok && text != "" {
		return c.expand(text)
	}
	return ""
}

// separators returns the option word-separators.
func (c *copyCall) separators() string {
	o := c.mode.pane.srv().sessionOptions
	if c.session != nil {
		o = c.session.options
	}
	return o.Text("word-separators")
}

// target returns where a copy goes. The argument at i is the prefix.
func (c *copyCall) target(i int) copyTarget {
	return copyTarget{prefix: c.expandAt(i), buffer: !c.args.Has('P'), clipboard: !c.args.Has('C')}
}

// searchText returns the text to search for, or false when there is none.
func (c *copyCall) searchText() (string, bool) {
	text, _ := c.args.Text(0)
	if text != "" && c.sent.Has('F') {
		p := c.mode.pane
		text = p.srv().expandFor(text, nil, nil, nil, p)
	}
	return text, text != ""
}

// isDragging reports whether the user holds a button of the mouse.
func (c *copyCall) isDragging() bool { return c.client != nil && c.client.mouse.drag != 0 }

// copyCommand is a command of send-keys -X.
type copyCommand struct {
	name string
	spec cmdlang.ArgSpec
	// readOnly says that a client that is read-only can run it.
	readOnly bool
	clear    copyClear
	run      func(m *copyMode, c *copyCall) copyAction
}

// command runs a command of send-keys -X. A wrong name or argument does
// nothing, as in C.
func (m *copyMode) command(c *client, ses *session, l *link, args *cmdlang.Args, ev *key.MouseEvent) {
	name, ok := args.Text(0)
	if !ok {
		return
	}
	if ev != nil && ev.Valid && !ev.B.IsWheel() {
		m.pane.srv().followMouse(ev)
	}

	action, whenClear := copyMoved, clearNever
	if cmd := findCopyCommand(name); cmd != nil {
		if c != nil && c.flags&clientReadOnly != 0 && !cmd.readOnly {
			c.showMessage(message{delay: -1, ignoreStyles: true}, "client is read-only")
			return
		}
		if own, err := cmdlang.ParseArgs(&cmd.spec, args.Values()); err == nil {
			whenClear = cmd.clear
			action = cmd.run(m, &copyCall{mode: m, args: own, sent: args, mouse: ev, client: c, session: ses, link: l})
		}
	}

	if !strings.HasPrefix(name, "search-") && m.search.marks != nil {
		if whenClear == clearAlways || whenClear == clearEmacs && !m.viKeys() {
			m.clearMarks()
			m.search.origin.set = false
		}
		if action == copyMoved {
			action = copyRedraw
		}
	}
	m.prefix = 1

	switch action {
	case copyCancel:
		m.pane.resetMode()
	case copyRedraw:
		m.redraw()
	case copyMoved:
		m.redrawLines(0, 1)
	}
}

func findCopyCommand(name string) *copyCommand {
	for i := range copyCommands {
		if copyCommands[i].name == name {
			return &copyCommands[i]
		}
	}
	return nil
}

// moves returns a command that calls fn as often as the prefix says.
func (m *copyMode) moves(fn func()) copyAction {
	for range m.prefix {
		fn()
	}
	return copyMoved
}

func (m *copyMode) cmdBeginSelection(c *copyCall) copyAction {
	if c.mouse != nil {
		if c.client != nil {
			c.client.startCopyDrag(c.mouse)
		}
		return copyMoved
	}
	m.sel.lines, m.sel.unit = linesNone, unitChar
	m.startSelection()
	return copyRedraw
}

// toRow moves the cursor to the start of a row of the screen.
func (m *copyMode) toRow(y int) copyAction {
	m.cx, m.cy = 0, y
	m.updateSelection(true, false)
	return copyRedraw
}

// centre moves the cursor on the screen.
func (m *copyMode) centre(x, y int) copyAction {
	m.setCursor(x, y, false)
	m.updateSelection(true, false)
	return copyRedraw
}

// copyLines copies the text from the cursor to the end of a line, or whole
// lines, as many as the prefix says.
func (m *copyMode) copyLines(c *copyCall, whole, pipe, cancel bool) copyAction {
	var to copyTarget
	var command string
	if pipe {
		to = c.target(1)
		if c.session != nil {
			command = c.expandAt(0)
		}
	} else {
		to = c.target(0)
	}

	x, y, oy := m.cx, m.cy, m.oy
	if whole {
		m.sel.unit = unitChar
		m.startOfLine()
	}
	m.startSelection()
	for range m.prefix - 1 {
		m.cursorDown(false)
	}
	m.endOfLine()
	if c.session != nil {
		if pipe {
			m.copyAndPipe(c, command, to)
		} else {
			m.copySelected(to)
		}
		if cancel {
			return copyCancel
		}
	}
	m.clearSelection()
	m.cx, m.cy, m.oy = x, y, oy
	return copyRedraw
}

func (m *copyMode) copyAndPipe(c *copyCall, command string, to copyTarget) {
	if text, ok := m.pipeSelected(c.session, command); ok {
		m.copyText(text, to)
	}
}

func (m *copyMode) cmdCopySelection(c *copyCall) copyAction {
	to := c.target(0)
	if c.session != nil {
		m.copySelected(to)
	}
	return copyNothing
}

func (m *copyMode) cmdCopyPipe(c *copyCall) copyAction {
	to, command := c.target(1), ""
	if c.session != nil {
		command = c.expandAt(0)
	}
	m.copyAndPipe(c, command, to)
	return copyNothing
}

func (m *copyMode) cmdPipe(c *copyCall) copyAction {
	command := ""
	if c.session != nil {
		command = c.expandAt(0)
	}
	m.pipeSelected(c.session, command)
	return copyMoved
}

func (m *copyMode) cmdAppendSelection(c *copyCall) copyAction {
	if c.session != nil {
		m.appendSelected()
	}
	return copyNothing
}

// cmdOutput copies the output of a command, sends it to a pipe, or does both.
func (m *copyMode) cmdOutput(c *copyCall, copies, pipes bool) copyAction {
	var to copyTarget
	switch {
	case copies && pipes:
		to = c.target(1)
	case copies:
		to = c.target(0)
	}
	if c.session != nil {
		var command string
		if pipes {
			command = c.expandAt(0)
		}
		if text := m.output(c.args.Has('a')); text != nil {
			if pipes {
				m.pipe(c.session, command, text)
			}
			if copies {
				m.copyText(text, to)
			}
		}
	}
	m.clearSelection()
	return copyRedraw
}

// after removes the selection when a command ran, and then does action.
func (m *copyMode) after(_, action copyAction) copyAction {
	m.clearSelection()
	return action
}

// open shows a text in an editor.
func (c *copyCall) open(text []byte) {
	c.client.startEditor(text, c.expandAt(0), func([]byte, bool) {})
}

func (m *copyMode) cmdOpenSelection(c *copyCall) copyAction {
	if c.client != nil && (m.screen.HasSelection() || m.sel.lines != linesNone) {
		if text, ok := m.selected(); ok {
			c.open(text)
		}
	}
	return copyNothing
}

func (m *copyMode) cmdOpenOutput(c *copyCall) copyAction {
	if c.client != nil {
		if text := m.output(c.args.Has('a')); text != nil {
			c.open(text)
		}
	}
	return copyNothing
}

func (m *copyMode) cmdEndOfLine(*copyCall) copyAction {
	m.endOfLine()
	// The next move up or down follows the ends of the lines.
	if !m.inRectangle() {
		m.lastX, m.lastLimit = m.cx, m.cx
	}
	return copyMoved
}

func (m *copyMode) cmdCursorDownAndCancel(*copyCall) copyAction {
	old := m.cy
	m.moves(func() { m.cursorDown(false) })
	if old == m.cy && m.oy == 0 {
		return copyCancel
	}
	return copyMoved
}

func (m *copyMode) pagesDown(half, exit bool) copyAction {
	for range m.prefix {
		if m.pageDown(half, exit) {
			return copyCancel
		}
	}
	return copyMoved
}

// scrollOnly scrolls by n lines, without the cursor, when there is a selection
// that the mouse does not drag. The ends of the selection then stay.
func (m *copyMode) scrollOnly(c *copyCall, down bool) bool {
	if !m.screen.HasSelection() || c.isDragging() {
		return false
	}
	m.sel.drag, m.sel.lines = dragNone, linesNone
	if down {
		m.scrollUp(m.prefix)
	} else {
		m.scrollDown(m.prefix)
	}
	return true
}

func (m *copyMode) cmdScrollUp(c *copyCall) copyAction {
	if m.oy == m.history() || m.scrollOnly(c, false) {
		return copyNothing
	}
	return m.moves(func() { m.cursorUp(true) })
}

func (m *copyMode) cmdScrollDown(c *copyCall) copyAction {
	switch {
	case m.oy == 0:
		if m.atEnd(m.scrollExit) {
			return copyCancel
		}
		return copyNothing
	case m.scrollOnly(c, true):
		return copyNothing
	}
	m.moves(func() { m.cursorDown(true) })
	if m.atEnd(m.scrollExit) {
		return copyCancel
	}
	return copyMoved
}

func (m *copyMode) cmdScrollDownAndCancel(c *copyCall) copyAction {
	if m.scrollOnly(c, true) {
		return copyNothing
	}
	m.moves(func() { m.cursorDown(true) })
	if m.oy == 0 {
		return copyCancel
	}
	return copyMoved
}

func (m *copyMode) cmdScrollToMouse(c *copyCall) copyAction {
	// C ends with a fault without a client or an event.
	if c.client != nil && c.mouse != nil {
		y := int(c.mouse.Y) + c.client.windowOffset().y
		m.pane.dragSlider(c.client.mouse.slider, y, c.args.Has('e'))
		if m.pane.copyMode() != m {
			return copyNothing // the mode ended
		}
	}
	return copyMoved
}

func (m *copyMode) cmdSelectionMode(c *copyCall) copyAction {
	unit := unitChar
	if name, ok := c.args.Text(0); ok {
		if unit, ok = parseCopyUnit(name); !ok {
			return copyMoved
		}
	}
	return m.setUnit(unit, c.separators())
}

// jumpCommand jumps to the character that the user gave.
func (m *copyMode) jumpCommand(c *copyCall, kind copyJumpKind) copyAction {
	text, _ := c.args.Text(0)
	if text == "" {
		return copyMoved
	}
	m.jump.kind = kind
	m.jump.char = m.pane.srv().chars.Split(text)[0]
	return m.moves(func() { m.jumpTo(kind) })
}

func (m *copyMode) searchCommand(c *copyCall, kind copySearchKind, isRegex bool) copyAction {
	if text, ok := c.searchText(); ok {
		m.searchAs(text, kind, isRegex)
	}
	return copyMoved
}

func (m *copyMode) incrementalCommand(c *copyCall, kind copySearchKind, isRegex bool) copyAction {
	text, _ := c.args.Text(0)
	return m.searchIncremental(text, kind, isRegex)
}

func (m *copyMode) cmdSearchReverse(*copyCall) copyAction {
	switch m.search.kind {
	case searchUp:
		m.searchAgain(searchDown)
	case searchDown:
		m.searchAgain(searchUp)
	}
	return copyMoved
}

func (m *copyMode) cmdGotoLine(c *copyCall) copyAction {
	if text, _ := c.args.Text(0); text != "" {
		m.gotoLine(text)
	}
	return copyMoved
}

func (m *copyMode) cmdRefreshNow(*copyCall) copyAction {
	if !m.canRefresh() {
		return copyNothing
	}
	m.refresh()
	m.pane.flags &^= paneUnseenChanges
	return copyRedraw
}

// The arguments of the commands.
var (
	copyNoArgs     = cmdlang.ArgSpec{}
	copyOneArg     = cmdlang.ArgSpec{Min: 1, Max: 1}
	copyMaybeArg   = cmdlang.ArgSpec{Max: 1}
	copyBufferArgs = cmdlang.ArgSpec{Flags: "CP", Max: 1}
	copyPipeArgs   = cmdlang.ArgSpec{Flags: "CP", Max: 2}
)

// copyCommands holds the commands.
var copyCommands = []copyCommand{
	{"append-selection", copyNoArgs, false, clearAlways, func(m *copyMode, c *copyCall) copyAction {
		return m.after(m.cmdAppendSelection(c), copyRedraw)
	}},
	{"append-selection-and-cancel", copyNoArgs, false, clearAlways, func(m *copyMode, c *copyCall) copyAction {
		return m.after(m.cmdAppendSelection(c), copyCancel)
	}},
	{"back-to-indentation", copyNoArgs, true, clearAlways, func(m *copyMode, _ *copyCall) copyAction {
		m.backToIndentation()
		return copyMoved
	}},
	{"begin-selection", copyNoArgs, false, clearAlways, (*copyMode).cmdBeginSelection},
	{"bottom-line", copyNoArgs, true, clearEmacs, func(m *copyMode, _ *copyCall) copyAction {
		return m.toRow(m.screen.SY() - 1)
	}},
	{"cancel", copyNoArgs, true, clearAlways, func(_ *copyMode, _ *copyCall) copyAction {
		return copyCancel
	}},
	{"clear-selection", copyNoArgs, false, clearAlways, func(m *copyMode, _ *copyCall) copyAction {
		return m.after(copyNothing, copyRedraw)
	}},
	{"copy-end-of-line", copyBufferArgs, false, clearAlways, func(m *copyMode, c *copyCall) copyAction {
		return m.copyLines(c, false, false, false)
	}},
	{"copy-end-of-line-and-cancel", copyBufferArgs, false, clearAlways, func(m *copyMode, c *copyCall) copyAction {
		return m.copyLines(c, false, false, true)
	}},
	{"copy-pipe-end-of-line", copyPipeArgs, false, clearAlways, func(m *copyMode, c *copyCall) copyAction {
		return m.copyLines(c, false, true, false)
	}},
	{"copy-pipe-end-of-line-and-cancel", copyPipeArgs, false, clearAlways, func(m *copyMode, c *copyCall) copyAction {
		return m.copyLines(c, false, true, true)
	}},
	{"copy-line", copyBufferArgs, false, clearAlways, func(m *copyMode, c *copyCall) copyAction {
		return m.copyLines(c, true, false, false)
	}},
	{"copy-line-and-cancel", copyBufferArgs, false, clearAlways, func(m *copyMode, c *copyCall) copyAction {
		return m.copyLines(c, true, false, true)
	}},
	{"copy-pipe-line", copyPipeArgs, false, clearAlways, func(m *copyMode, c *copyCall) copyAction {
		return m.copyLines(c, true, true, false)
	}},
	{"copy-pipe-line-and-cancel", copyPipeArgs, false, clearAlways, func(m *copyMode, c *copyCall) copyAction {
		return m.copyLines(c, true, true, true)
	}},
	{"copy-pipe-no-clear", copyPipeArgs, false, clearNever, (*copyMode).cmdCopyPipe},
	{"copy-pipe", copyPipeArgs, false, clearAlways, func(m *copyMode, c *copyCall) copyAction {
		return m.after(m.cmdCopyPipe(c), copyRedraw)
	}},
	{"copy-pipe-and-cancel", copyPipeArgs, false, clearAlways, func(m *copyMode, c *copyCall) copyAction {
		return m.after(m.cmdCopyPipe(c), copyCancel)
	}},
	{"copy-pipe-output", cmdlang.ArgSpec{Flags: "aCP", Max: 2}, false, clearAlways, func(m *copyMode, c *copyCall) copyAction {
		return m.cmdOutput(c, true, true)
	}},
	{"copy-output", cmdlang.ArgSpec{Flags: "aCP", Max: 1}, false, clearAlways, func(m *copyMode, c *copyCall) copyAction {
		return m.cmdOutput(c, true, false)
	}},
	{"copy-selection-no-clear", copyBufferArgs, false, clearNever, (*copyMode).cmdCopySelection},
	{"copy-selection", copyBufferArgs, false, clearAlways, func(m *copyMode, c *copyCall) copyAction {
		return m.after(m.cmdCopySelection(c), copyRedraw)
	}},
	{"copy-selection-and-cancel", copyBufferArgs, false, clearAlways, func(m *copyMode, c *copyCall) copyAction {
		return m.after(m.cmdCopySelection(c), copyCancel)
	}},
	{"cursor-down", copyNoArgs, true, clearEmacs, func(m *copyMode, _ *copyCall) copyAction {
		return m.moves(func() { m.cursorDown(false) })
	}},
	{"cursor-down-and-cancel", copyNoArgs, true, clearAlways, (*copyMode).cmdCursorDownAndCancel},
	{"cursor-left", copyNoArgs, true, clearEmacs, func(m *copyMode, _ *copyCall) copyAction {
		return m.moves(m.cursorLeft)
	}},
	{"cursor-right", copyNoArgs, true, clearEmacs, func(m *copyMode, _ *copyCall) copyAction {
		return m.moves(m.cursorRight)
	}},
	{"cursor-up", copyNoArgs, true, clearEmacs, func(m *copyMode, _ *copyCall) copyAction {
		return m.moves(func() { m.cursorUp(false) })
	}},
	{"cursor-centre-vertical", copyNoArgs, true, clearEmacs, func(m *copyMode, _ *copyCall) copyAction {
		return m.centre(m.cx, m.pane.height/2)
	}},
	{"cursor-centre-horizontal", copyNoArgs, true, clearEmacs, func(m *copyMode, _ *copyCall) copyAction {
		return m.centre(m.pane.width/2, m.cy)
	}},
	{"end-of-line", copyNoArgs, true, clearEmacs, (*copyMode).cmdEndOfLine},
	{"goto-line", copyOneArg, true, clearEmacs, (*copyMode).cmdGotoLine},
	{"halfpage-down", copyNoArgs, true, clearEmacs, func(m *copyMode, _ *copyCall) copyAction {
		return m.pagesDown(true, m.scrollExit)
	}},
	{"halfpage-down-and-cancel", copyNoArgs, true, clearAlways, func(m *copyMode, _ *copyCall) copyAction {
		return m.pagesDown(true, true)
	}},
	{"halfpage-up", copyNoArgs, true, clearEmacs, func(m *copyMode, _ *copyCall) copyAction {
		return m.moves(func() { m.pageUp(true) })
	}},
	{"history-bottom", copyNoArgs, true, clearEmacs, func(m *copyMode, _ *copyCall) copyAction {
		m.historyBottom()
		return copyRedraw
	}},
	{"history-top", copyNoArgs, true, clearEmacs, func(m *copyMode, _ *copyCall) copyAction {
		m.historyTop()
		return copyRedraw
	}},
	{"jump-again", copyNoArgs, false, clearEmacs, func(m *copyMode, _ *copyCall) copyAction {
		return m.moves(func() { m.jumpTo(m.jump.kind) })
	}},
	{"jump-backward", copyOneArg, false, clearEmacs, func(m *copyMode, c *copyCall) copyAction {
		return m.jumpCommand(c, jumpBackward)
	}},
	{"jump-forward", copyOneArg, false, clearEmacs, func(m *copyMode, c *copyCall) copyAction {
		return m.jumpCommand(c, jumpForward)
	}},
	{"jump-reverse", copyNoArgs, false, clearEmacs, func(m *copyMode, _ *copyCall) copyAction {
		return m.moves(func() { m.jumpTo(m.jump.kind.reverse()) })
	}},
	{"jump-to-backward", copyOneArg, false, clearEmacs, func(m *copyMode, c *copyCall) copyAction {
		return m.jumpCommand(c, jumpToBackward)
	}},
	{"jump-to-forward", copyOneArg, false, clearEmacs, func(m *copyMode, c *copyCall) copyAction {
		return m.jumpCommand(c, jumpToForward)
	}},
	{"jump-to-mark", copyNoArgs, true, clearAlways, func(m *copyMode, _ *copyCall) copyAction {
		m.jumpToMark()
		return copyMoved
	}},
	{"keep-column-on", copyNoArgs, true, clearNever, func(m *copyMode, _ *copyCall) copyAction {
		m.setKeepColumn(true)
		return copyNothing
	}},
	{"keep-column-off", copyNoArgs, true, clearNever, func(m *copyMode, _ *copyCall) copyAction {
		m.setKeepColumn(false)
		return copyNothing
	}},
	{"keep-column-toggle", copyNoArgs, true, clearNever, func(m *copyMode, _ *copyCall) copyAction {
		m.setKeepColumn(!m.keepColumn)
		return copyNothing
	}},
	{"line-numbers-on", copyNoArgs, true, clearNever, func(m *copyMode, _ *copyCall) copyAction {
		m.setLineNumbers(true, true)
		return copyNothing
	}},
	{"line-numbers-off", copyNoArgs, true, clearNever, func(m *copyMode, _ *copyCall) copyAction {
		m.setLineNumbers(false, false)
		return copyNothing
	}},
	{"line-numbers-toggle", copyNoArgs, true, clearNever, func(m *copyMode, _ *copyCall) copyAction {
		m.setLineNumbers(!m.numbersActive(), true)
		return copyNothing
	}},
	{"next-prompt", cmdlang.ArgSpec{Flags: "o"}, true, clearAlways, func(m *copyMode, c *copyCall) copyAction {
		return m.moves(func() { m.movePrompt(true, c.args.Has('o')) })
	}},
	{"previous-prompt", cmdlang.ArgSpec{Flags: "o"}, true, clearAlways, func(m *copyMode, c *copyCall) copyAction {
		return m.moves(func() { m.movePrompt(false, c.args.Has('o')) })
	}},
	{"middle-line", copyNoArgs, true, clearEmacs, func(m *copyMode, _ *copyCall) copyAction {
		return m.toRow((m.screen.SY() - 1) / 2)
	}},
	{"next-matching-bracket", copyNoArgs, true, clearAlways, func(m *copyMode, _ *copyCall) copyAction {
		m.repeat(m.nextBracket)
		return copyMoved
	}},
	{"next-paragraph", copyNoArgs, true, clearEmacs, func(m *copyMode, _ *copyCall) copyAction {
		return m.moves(m.nextParagraph)
	}},
	{"next-space", copyNoArgs, true, clearEmacs, func(m *copyMode, _ *copyCall) copyAction {
		return m.moves(func() { m.nextWord("") })
	}},
	{"next-space-end", copyNoArgs, true, clearEmacs, func(m *copyMode, _ *copyCall) copyAction {
		return m.moves(func() { m.nextWordEnd("", false) })
	}},
	{"next-word", copyNoArgs, true, clearEmacs, func(m *copyMode, c *copyCall) copyAction {
		return m.moves(func() { m.nextWord(c.separators()) })
	}},
	{"next-word-end", copyNoArgs, true, clearEmacs, func(m *copyMode, c *copyCall) copyAction {
		return m.moves(func() { m.nextWordEnd(c.separators(), false) })
	}},
	{"other-end", copyNoArgs, false, clearEmacs, func(m *copyMode, _ *copyCall) copyAction {
		m.sel.unit = unitChar
		if m.prefix%2 != 0 {
			m.otherEnd()
		}
		return copyMoved
	}},
	{"open-output", cmdlang.ArgSpec{Flags: "a", Max: 1}, false, clearNever, (*copyMode).cmdOpenOutput},
	{"open-selection", copyMaybeArg, false, clearNever, (*copyMode).cmdOpenSelection},
	{"page-down", copyNoArgs, true, clearEmacs, func(m *copyMode, _ *copyCall) copyAction {
		return m.pagesDown(false, m.scrollExit)
	}},
	{"page-down-and-cancel", copyNoArgs, true, clearAlways, func(m *copyMode, _ *copyCall) copyAction {
		return m.pagesDown(false, true)
	}},
	{"page-up", copyNoArgs, true, clearEmacs, func(m *copyMode, _ *copyCall) copyAction {
		return m.moves(func() { m.pageUp(false) })
	}},
	{"pipe-no-clear", copyMaybeArg, false, clearNever, (*copyMode).cmdPipe},
	{"pipe", copyMaybeArg, false, clearAlways, func(m *copyMode, c *copyCall) copyAction {
		return m.after(m.cmdPipe(c), copyRedraw)
	}},
	{"pipe-and-cancel", copyMaybeArg, false, clearAlways, func(m *copyMode, c *copyCall) copyAction {
		return m.after(m.cmdPipe(c), copyCancel)
	}},
	{"pipe-output", cmdlang.ArgSpec{Flags: "a", Max: 1}, false, clearAlways, func(m *copyMode, c *copyCall) copyAction {
		return m.cmdOutput(c, false, true)
	}},
	{"pipe-selection", copyMaybeArg, false, clearAlways, func(m *copyMode, c *copyCall) copyAction {
		return m.after(m.cmdPipe(c), copyRedraw)
	}},
	{"previous-matching-bracket", copyNoArgs, true, clearAlways, func(m *copyMode, _ *copyCall) copyAction {
		m.repeat(m.previousBracket)
		return copyMoved
	}},
	{"previous-paragraph", copyNoArgs, true, clearEmacs, func(m *copyMode, _ *copyCall) copyAction {
		return m.moves(m.previousParagraph)
	}},
	{"previous-space", copyNoArgs, true, clearEmacs, func(m *copyMode, _ *copyCall) copyAction {
		return m.moves(func() { m.previousWord("", true) })
	}},
	{"previous-word", copyNoArgs, true, clearEmacs, func(m *copyMode, c *copyCall) copyAction {
		return m.moves(func() { m.previousWord(c.separators(), true) })
	}},
	{"recentre-top-bottom", copyNoArgs, true, clearAlways, func(m *copyMode, _ *copyCall) copyAction {
		m.recentreTopBottom()
		return copyRedraw
	}},
	{"rectangle-on", copyNoArgs, false, clearAlways, func(m *copyMode, _ *copyCall) copyAction {
		m.setRectangle(true)
		return copyMoved
	}},
	{"rectangle-off", copyNoArgs, false, clearAlways, func(m *copyMode, _ *copyCall) copyAction {
		m.setRectangle(false)
		return copyMoved
	}},
	{"rectangle-toggle", copyNoArgs, false, clearAlways, func(m *copyMode, _ *copyCall) copyAction {
		m.setRectangle(!m.sel.rectangle)
		return copyMoved
	}},
	{"refresh-now", copyNoArgs, true, clearNever, (*copyMode).cmdRefreshNow},
	{"refresh-on", copyNoArgs, true, clearNever, func(m *copyMode, _ *copyCall) copyAction {
		m.setRefresh(true)
		return copyMoved
	}},
	{"refresh-off", copyNoArgs, true, clearNever, func(m *copyMode, _ *copyCall) copyAction {
		m.setRefresh(false)
		return copyMoved
	}},
	{"refresh-toggle", copyNoArgs, true, clearNever, func(m *copyMode, _ *copyCall) copyAction {
		m.setRefresh(!m.refreshing)
		return copyMoved
	}},
	{"scroll-bottom", copyNoArgs, true, clearAlways, func(m *copyMode, _ *copyCall) copyAction {
		m.moveLineTo(m.screen.SY() - 1)
		return copyRedraw
	}},
	{"scroll-down", copyNoArgs, true, clearEmacs, (*copyMode).cmdScrollDown},
	{"scroll-down-and-cancel", copyNoArgs, true, clearAlways, (*copyMode).cmdScrollDownAndCancel},
	{"scroll-exit-on", copyNoArgs, false, clearAlways, func(m *copyMode, _ *copyCall) copyAction {
		m.scrollExit = true
		return copyMoved
	}},
	{"scroll-exit-off", copyNoArgs, false, clearAlways, func(m *copyMode, _ *copyCall) copyAction {
		m.scrollExit = false
		return copyMoved
	}},
	{"scroll-exit-toggle", copyNoArgs, false, clearAlways, func(m *copyMode, _ *copyCall) copyAction {
		m.scrollExit = !m.scrollExit
		return copyMoved
	}},
	{"scroll-middle", copyNoArgs, true, clearAlways, func(m *copyMode, _ *copyCall) copyAction {
		m.moveLineTo((m.screen.SY() - 1) / 2)
		return copyRedraw
	}},
	{"scroll-to-mouse", cmdlang.ArgSpec{Flags: "e"}, true, clearEmacs, (*copyMode).cmdScrollToMouse},
	{"scroll-top", copyNoArgs, true, clearAlways, func(m *copyMode, _ *copyCall) copyAction {
		m.moveLineTo(0)
		return copyRedraw
	}},
	{"scroll-up", copyNoArgs, true, clearEmacs, (*copyMode).cmdScrollUp},
	{"search-again", copyNoArgs, false, clearAlways, func(m *copyMode, _ *copyCall) copyAction {
		m.searchAgain(m.search.kind)
		return copyMoved
	}},
	{"search-backward", copyMaybeArg, false, clearAlways, func(m *copyMode, c *copyCall) copyAction {
		return m.searchCommand(c, searchUp, true)
	}},
	{"search-backward-text", copyMaybeArg, false, clearAlways, func(m *copyMode, c *copyCall) copyAction {
		return m.searchCommand(c, searchUp, false)
	}},
	{"search-backward-incremental", copyOneArg, false, clearAlways, func(m *copyMode, c *copyCall) copyAction {
		return m.incrementalCommand(c, searchUp, false)
	}},
	{"search-backward-incremental-regex", copyOneArg, false, clearAlways, func(m *copyMode, c *copyCall) copyAction {
		return m.incrementalCommand(c, searchUp, true)
	}},
	{"search-forward", copyMaybeArg, false, clearAlways, func(m *copyMode, c *copyCall) copyAction {
		return m.searchCommand(c, searchDown, true)
	}},
	{"search-forward-text", copyMaybeArg, false, clearAlways, func(m *copyMode, c *copyCall) copyAction {
		return m.searchCommand(c, searchDown, false)
	}},
	{"search-forward-incremental", copyOneArg, false, clearAlways, func(m *copyMode, c *copyCall) copyAction {
		return m.incrementalCommand(c, searchDown, false)
	}},
	{"search-forward-incremental-regex", copyOneArg, false, clearAlways, func(m *copyMode, c *copyCall) copyAction {
		return m.incrementalCommand(c, searchDown, true)
	}},
	{"search-reset", copyNoArgs, false, clearAlways, func(m *copyMode, _ *copyCall) copyAction {
		m.search.origin.set = false
		return copyNothing
	}},
	{"search-reverse", copyNoArgs, false, clearAlways, (*copyMode).cmdSearchReverse},
	{"select-output", cmdlang.ArgSpec{Flags: "a"}, false, clearAlways, func(m *copyMode, c *copyCall) copyAction {
		return m.selectOutput(c.args.Has('a'))
	}},
	{"select-line", copyNoArgs, false, clearAlways, func(m *copyMode, _ *copyCall) copyAction {
		m.selectLine(m.prefix)
		return copyRedraw
	}},
	{"select-word", copyNoArgs, false, clearAlways, func(m *copyMode, c *copyCall) copyAction {
		m.selectWord(c.separators())
		return copyRedraw
	}},
	{"selection-mode", copyMaybeArg, false, clearAlways, (*copyMode).cmdSelectionMode},
	{"set-mark", copyNoArgs, true, clearAlways, func(m *copyMode, _ *copyCall) copyAction {
		m.markX, m.markY, m.showMark = m.cx, m.row(), true
		return copyRedraw
	}},
	{"start-of-line", copyNoArgs, true, clearEmacs, func(m *copyMode, _ *copyCall) copyAction {
		m.startOfLine()
		return copyMoved
	}},
	{"stop-selection", copyNoArgs, false, clearAlways, func(m *copyMode, _ *copyCall) copyAction {
		m.sel.drag, m.sel.lines, m.sel.unit = dragNone, linesNone, unitChar
		return copyMoved
	}},
	{"toggle-position", copyNoArgs, true, clearNever, func(m *copyMode, _ *copyCall) copyAction {
		m.hidePosition = !m.hidePosition
		return copyRedraw
	}},
	{"top-line", copyNoArgs, true, clearEmacs, func(m *copyMode, _ *copyCall) copyAction {
		return m.toRow(0)
	}},
}
