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
	"errors"
	"io"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/xo/hail/regex"

	"github.com/xo/hail/guests/tmux/internal/colour"
	"github.com/xo/hail/guests/tmux/internal/fnmatch"
	"github.com/xo/hail/guests/tmux/internal/grid"
	"github.com/xo/hail/guests/tmux/internal/image"
	"github.com/xo/hail/guests/tmux/internal/input"
	"github.com/xo/hail/guests/tmux/internal/key"
	"github.com/xo/hail/guests/tmux/internal/options"
	"github.com/xo/hail/guests/tmux/internal/pty"
	"github.com/xo/hail/guests/tmux/internal/screen"
	"github.com/xo/hail/guests/tmux/internal/style"
)

type paneFlags uint32

const (
	paneRedraw paneFlags = 1 << iota
	paneRedrawScrollbar
	paneFocused
	paneVisible
	paneZoomed
	paneAlwaysOnTop
	paneChanged
	paneExited
	paneStatusReady
	paneStatusDrawn
	paneEmpty
	paneStyleChanged
	paneThemeChanged
	paneUnseenChanges
	paneInputOff
	paneActivity
	paneUtmp
	paneDestroyed
	paneCaptureKeys
	paneCloseOnCancel
	paneCloseOnClick
	paneDrop
)

// The values of the option pane-scrollbars.
const (
	scrollbarsOff = iota
	scrollbarsModal
	scrollbarsOn
	scrollbarsAutoHide
)

// The values of the option pane-scrollbars-position.
const (
	scrollbarsRight = iota
	scrollbarsLeft
)

// The values of the option pane-border-lines that matter here.
const paneLinesNone = 6

// pane is a rectangle of a window with a program in it.
type pane struct {
	id          uint32
	window      *window
	options     *options.Set
	activePoint uint64
	flags       paneFlags

	x, y, width, height int

	// args is the command, shell the shell that runs it, and cwd the directory
	// that the user asked for.
	args       []string
	shell, cwd string

	terminal *pty.Terminal
	pid      int
	ttyName  string
	// status is how the program ended, with paneStatusReady.
	status pty.Status
	diedAt time.Time
	reader *source
	writer *stream

	// input is the output of the program from the place inputStart on. The
	// parser has seen it up to parsed, and the command of pipe-pane up to
	// piped.
	input                     []byte
	inputStart, parsed, piped uint64
	parser                    *input.Parser
	pipe                      *pipe

	base    *screen.Screen
	view    *screen.Pane
	palette *colour.Palette
	modes   []mode

	resizes                     []paneResize
	resizeTimer, scrollbarTimer *timer
	screenTimers                [2]*timer // by screen.Timer

	scrollbarStyle        style.Style
	scrollbarShown        bool // of a scrollbar that hides
	scrollbarHover        bool
	sliderY, sliderHeight int

	cachedCell, cachedActiveCell grid.Cell
	cachedDim, cachedActiveDim   int
	// scenes counts the clients that draw the pane.
	scenes int

	// controlFG and controlBG are the colors that a client in control mode
	// gave.
	controlFG, controlBG colour.Colour
	lastTheme            colour.Theme

	borderStatus borderStatus
	spans        []screen.Span // the last result of Visible
	program      programStatus
	prompt       *panePrompt
	promptX      int
	search       paneSearch
	// waitItem is the command that waits for the end of the program.
	waitItem *item
	editor   *editor

	lastCommand shellCommand
	// outputs counts the pieces of output, and outputAt is the time of the last.
	outputs  uint64
	outputAt time.Time
}

// programStatus is what a program says about itself.
type programStatus = input.ProgramStatus

// paneSearch is the last search in the copy mode.
type paneSearch struct {
	text  string
	regex bool
}

func (p *pane) srv() *server { return p.window.srv }

func (p *pane) logf(format string, args ...any) {
	p.srv().log.Printf("%%%d "+format, append([]any{p.id}, args...)...)
}

func (s *server) searchPane(id uint32) (int, bool) {
	return slices.BinarySearchFunc(s.panes, id, func(p *pane, id uint32) int { return int(int64(p.id) - int64(id)) })
}

func (s *server) findPane(id uint32) *pane {
	if i, ok := s.searchPane(id); ok {
		return s.panes[i]
	}
	return nil
}

// paneByID returns the pane that %NUMBER names, or nil.
func (s *server) paneByID(text string) *pane {
	id, ok := parseID('%', text)
	if !ok {
		return nil
	}
	return s.findPane(id)
}

func (w *window) newPane(width, height, history int) *pane {
	s := w.srv
	p := &pane{
		id: s.nextPane, window: w, options: w.options.NewChild(), flags: paneStyleChanged,
		width: width, height: height, lastCommand: shellCommand{status: -1}, controlFG: colour.None, controlBG: colour.None,
		base: s.screens.New(width, height, history), palette: colour.NewPalette(),
	}
	s.nextPane++
	s.panes = append(s.panes, p) // the numbers only grow
	p.scrollbarStyle = p.options.ScrollbarStyle(s.expandSimple)
	p.palette.SetDefaults(p.options.Colours("pane-colours"))
	p.view = screen.NewPane(p.base, p)
	p.borderStatus.init(s)
	p.updateCursor()
	if s.hostName != "" {
		p.base.SetTitle(s.hostName, false)
	}
	return p
}

// exited reports whether the pane has no program that takes input.
func (p *pane) exited() bool { return p.terminal == nil || p.flags&paneExited != 0 }

// attachTerminal lets the server read and write the terminal of the program.
func (p *pane) attachTerminal(t *pty.Terminal) {
	s := p.srv()
	p.terminal, p.pid, p.ttyName = t, t.PID(), t.Name()
	p.writer = s.newStream(t, nil, func(err error) { p.logf("writing: %v", err) })
	p.reader = s.newSource(t, p.received, func(err error) {
		if !errors.Is(err, io.EOF) {
			p.logf("reading: %v", err)
		}
		p.flags |= paneExited
		p.checkEnd()
	})
	pid := p.pid // Wait forgets the number
	go func() {
		status, err := t.Wait()
		s.post(func() {
			if err != nil {
				s.log.Printf("waiting for a program: %v", err)
			}
			p.programEnded(t, pid, status)
		})
	}()
}

// detachTerminal closes the terminal. The program gets SIGHUP.
func (p *pane) detachTerminal() {
	if p.terminal == nil {
		return
	}
	p.removeUtmp()
	p.reader.close()
	p.writer.close()
	if err := p.terminal.Close(); err != nil {
		p.logf("closing: %v", err)
	}
	p.terminal, p.reader, p.writer = nil, nil, nil
}

func (p *pane) programEnded(t *pty.Terminal, pid int, status pty.Status) {
	if p.terminal != t {
		if p.flags&paneDestroyed != 0 || p.terminal != nil || p.pid != pid {
			return // it is a program of before
		}
	}
	p.status = status
	p.flags |= paneStatusReady | paneExited
	p.logf("program ended: %v", status)
	p.checkEnd()
}

// checkEnd closes the pane when its program ended and all of its output is
// read.
func (p *pane) checkEnd() {
	if p.canEnd() {
		p.srv().destroyPane(p, true)
	}
}

func (p *pane) canEnd() bool {
	if p.pipe.isBusy() || p.terminal != nil && !p.reader.atEnd && (p.terminal.Pending() || p.reader.hasUnread()) ||
		p.flags&paneExited == 0 {
		return false
	}
	// These want to know the exit status.
	return p.waitItem == nil && p.editor == nil || p.flags&paneStatusReady != 0
}

// checkLeftover closes a pane whose program ended and left another one, which
// keeps the terminal open. The end of the output does not come then.
func (p *pane) checkLeftover() {
	if p.flags&paneStatusReady == 0 || p.terminal == nil {
		return
	}
	if p.canEnd() {
		p.srv().destroyPane(p, true)
		return
	}
	p.srv().after(10*time.Millisecond, func() {}) // the loop comes here again
}

// received takes output of the program.
func (p *pane) received(b []byte) {
	s := p.srv()
	p.input = append(p.input, b...)
	if p.pipe != nil {
		p.pipe.write(p.newInput(p.piped))
		p.piped = p.inputEnd()
	}
	p.logf("has %d bytes", len(p.input))
	for _, c := range s.clients {
		if c.session != nil && c.flags&clientControl != 0 {
			c.control.paneOutput(p)
		}
	}
	p.parse()
}

func (p *pane) inputEnd() uint64 { return p.inputStart + uint64(len(p.input)) }

// newInput returns the output of the program from a place on.
func (p *pane) newInput(from uint64) []byte { return p.input[from-p.inputStart:] }

// parse draws the output that the parser did not see.
func (p *pane) parse() {
	b := p.newInput(p.parsed)
	if len(b) == 0 {
		return
	}
	// The parser can end the pane.
	p.parsed = p.inputEnd()
	p.srv().busy = true
	p.parser.Parse(b)
}

// send writes input for the program.
func (p *pane) send(b []byte) {
	if p.writer != nil {
		p.writer.Write(b) //nolint:errcheck // a stream takes all
	}
}

// finishWait lets the command go on that waited for the program.
func (p *pane) finishWait() {
	it := p.waitItem
	if it == nil {
		return
	}
	p.waitItem = nil
	if c := it.client; c != nil && c.session == nil {
		c.exitStatus = p.exitStatus()
	}
	it.proceed()
}

// exitStatus returns the status of the program as a shell has it. A program
// that lost its terminal ended by SIGHUP.
func (p *pane) exitStatus() int {
	if p.flags&paneStatusReady == 0 {
		return 128 + int(syscall.SIGHUP)
	}
	return shellStatus(p.status)
}

func shellStatus(st pty.Status) int {
	if st.Signal != 0 {
		return 128 + st.Signal
	}
	return int(st.Code)
}

func (p *pane) destroy() {
	s := p.srv()
	p.finishWait()
	p.editor.finish(p)
	if i, ok := s.searchPane(p.id); ok {
		s.panes = slices.Delete(slices.Clone(s.panes), i, i+1)
	}
	p.flags |= paneDestroyed
	p.clearProgram(true)
	p.clearPrompt()
	for _, m := range p.modes {
		m.free()
	}
	p.modes = nil
	p.view.Shown = p.base
	p.view.Close()
	p.detachTerminal()
	if p.parser != nil {
		p.parser.Close()
	}
	p.pipe.close()
	for _, t := range []*timer{p.resizeTimer, p.scrollbarTimer} {
		t.stop()
	}
	p.resizes = nil
	s.dropMonitors(p.options)
	p.base.Free()
}

// resize changes the size of the pane and tells its program later.
func (p *pane) resize(width, height int) {
	if width == p.width && height == p.height {
		return
	}
	s := p.srv()
	p.view.FlushBatch()
	p.view.StopSync()
	r := paneResize{width, height, p.width, p.height}
	p.resizes = append(p.resizes, r)
	p.width, p.height = width, height
	p.base.Resize(width, height, p.base.SavedGrid() == nil)
	if width > r.oldWidth {
		image.ResizeWidth(p.base.Grid, width)
	}
	if len(p.modes) > 0 {
		p.modes[0].resize(width, height)
	}
	e := &payload{target: targetOfPane(p, 0)}
	e.setPane("pane", p)
	e.setWindow("window", p.window)
	e.setInt("width", width)
	e.setInt("height", height)
	e.setInt("old_width", r.oldWidth)
	e.setInt("old_height", r.oldHeight)
	s.fire("pane-resized", e)
}

func (p *pane) isFloating() bool { return p.window.layout.IsFloating(p) }

func (p *pane) isFloatingUnzoomed() bool { return p.flags&paneZoomed == 0 && p.isFloating() }

// floatsWhenShown is isFloating for a pane that a zoom can hide.
func (p *pane) floatsWhenShown() bool { return p.window.layout.IsFloatingOrHidden(p) }

// hasCell reports whether the layout shows the pane.
func (p *pane) hasCell() bool { return p.window.layout.Cell(p) != nil }

func (p *pane) isVisible() bool { return p.window.flags&windowZoomed == 0 || p.hasCell() }

// area is a rectangle of a window.
type area struct{ x, y, width, height int }

// fullArea returns the area of the pane with its scrollbar and without its
// border.
func (p *pane) fullArea() area {
	a := area{p.x, p.y, p.width, p.height}
	if p.scrollbarReserve() {
		bar := p.scrollbarStyle.Width + p.scrollbarStyle.Pad
		if a.width += bar; p.window.scrollbarsPosition == scrollbarsLeft {
			a.x -= bar
		}
	}
	return a
}

// contains reports whether a place belongs to the pane or to its border.
func (p *pane) contains(x, y int) bool {
	if !p.isVisible() {
		return false
	}
	a := p.fullArea()
	left, top, right, bottom := a.x, a.y, a.x+a.width, a.y+a.height
	if p.isFloatingUnzoomed() {
		if p.borderLines() == paneLinesNone {
			right--
			bottom--
		} else {
			left--
			top--
		}
	}
	return x >= left && x <= right && y >= top && y <= bottom
}

// overlaps reports whether the floating pane, with its border, covers a cell of
// o.
func (p *pane) overlaps(o *pane) bool {
	if !p.isFloating() {
		return false
	}
	a, b := p.fullArea(), o.fullArea()
	if p.borderLines() != paneLinesNone {
		a = area{a.x - 1, a.y - 1, a.width + 2, a.height + 2}
	}
	return a.x < b.x+b.width && a.x+a.width > b.x && a.y < b.y+b.height && a.y+a.height > b.y
}

// borderLines returns the option pane-border-lines. A tiled pane has the one of
// its window.
func (p *pane) borderLines() int {
	o := p.options
	if !p.isFloatingUnzoomed() {
		o = p.window.options
	}
	return int(o.Number("pane-border-lines"))
}

// paneStatus returns where the status line of the pane is.
func (p *pane) paneStatus() int {
	if len(p.modes) > 0 && p.modes[0].base().hideStatus && p.flags&paneZoomed != 0 {
		return paneStatusOff
	}
	if !p.isFloatingUnzoomed() {
		return p.window.paneStatus()
	}
	if p.borderLines() == paneLinesNone {
		return paneStatusOff
	}
	switch n := int(p.options.Number("pane-border-status")); n {
	case paneStatusTopFloating:
		return paneStatusTop
	case paneStatusBottomFloating:
		return paneStatusBottom
	default:
		return n
	}
}

// updateFocus tells the program and the hooks when the pane gets or loses the
// focus. The pane can be nil.
func (p *pane) updateFocus() {
	if p == nil || p.flags&paneExited != 0 {
		return
	}
	s, w := p.srv(), p.window
	focused := p == w.active && w.menu == nil && slices.ContainsFunc(s.clients, func(c *client) bool {
		return c.session != nil && c.session.attached != 0 && c.flags&clientFocused != 0 &&
			c.session.current.window == w
	})
	if focused == (p.flags&paneFocused != 0) {
		return
	}
	p.send(key.AppendFocus(nil, focused, key.Mode(p.base.Mode)))
	if focused {
		s.firePane("pane-focus-in", p)
		p.flags |= paneFocused
	} else {
		s.firePane("pane-focus-out", p)
		p.flags &^= paneFocused
	}
}

// raise moves the pane before the others of its kind.
func (p *pane) raise() {
	w := p.window
	if p.hasCell() && !p.isFloating() {
		return
	}
	old := slices.Index(w.front, p)
	front := slices.DeleteFunc(slices.Clone(w.front), func(o *pane) bool { return o == p })
	at := 0
	for at < len(front) {
		o := front[at]
		if o != w.modal &&
			(o.flags&paneAlwaysOnTop == 0 || p.flags&paneAlwaysOnTop != 0 || !o.floatsWhenShown()) {
			break
		}
		at++
	}
	w.front = slices.Insert(front, at, p)
	if at == old {
		return
	}
	p.redrawFloating(area{p.x, p.y, p.width, p.height})
	w.invalidateScene()
}

// lower moves the pane behind the others of its kind.
func (p *pane) lower() {
	w := p.window
	if p == w.modal {
		return
	}
	front := slices.DeleteFunc(slices.Clone(w.front), func(o *pane) bool { return o == p })
	at := 0
	for at < len(front) {
		o := front[at]
		if o != w.modal && (!o.floatsWhenShown() ||
			p.flags&paneAlwaysOnTop != 0 && o.flags&paneAlwaysOnTop == 0) {
			break
		}
		at++
	}
	w.front = slices.Insert(front, at, p)
	p.flags |= paneRedraw
	w.invalidateScene()
}

// neighborInFront returns the next floating pane of the same kind, before or
// behind the pane, or nil.
func (p *pane) neighborInFront(forward bool) *pane {
	w := p.window
	step := 1
	if forward {
		step = -1
	}
	for i := slices.Index(w.front, p) + step; i >= 0 && i < len(w.front); i += step {
		o := w.front[i]
		if !o.hasCell() {
			continue
		}
		if o.isFloating() && o.kindInFront() == p.kindInFront() {
			return o
		}
		return nil
	}
	return nil
}

func (p *pane) kindInFront() int {
	switch {
	case p == p.window.modal:
		return 0
	case p.flags&paneAlwaysOnTop != 0:
		return 1
	}
	return 2
}

// redrawFloating draws the old and the new area of a floating pane again.
func (p *pane) redrawFloating(old area) {
	p.damageFloating(old)
	p.damageFloating(area{p.x, p.y, p.width, p.height})
	p.window.redrawStatus()
}

func (p *pane) damageFloating(a area) {
	left, right := a.x-1, a.x+a.width
	if p.scrollbarReserve() {
		bar := p.scrollbarStyle.Width + p.scrollbarStyle.Pad
		if p.window.scrollbarsPosition == scrollbarsLeft {
			left -= bar
		} else {
			right += bar
		}
	}
	left, top := max(left, 0), max(a.y-1, 0)
	if bottom := a.y + a.height; right >= left && bottom >= top {
		p.window.damageArea(area{left, top, right - left + 1, bottom - top + 1})
	}
}

// printableFlags returns the letters for the state of the pane.
func (p *pane) printableFlags() string {
	w := p.window
	var b strings.Builder
	add := func(ok bool, c byte) {
		if ok {
			b.WriteByte(c)
		}
	}
	add(p == w.active, '*')
	add(len(w.last) > 0 && p == w.last[0], '-')
	add(p.flags&paneZoomed != 0, 'Z')
	add(p.isFloating(), 'F')
	add(p.flags&paneAlwaysOnTop != 0, 'A')
	add(p == w.modal, 'O')
	return b.String()
}

// synchronized calls fn for each other pane that gets the same input.
func (p *pane) synchronized(fn func(*pane)) {
	if !p.options.Flag("synchronize-panes") {
		return
	}
	for _, o := range slices.Clone(p.window.panes) {
		if o != p && len(o.modes) == 0 && o.terminal != nil && o.flags&paneInputOff == 0 && o.isVisible() &&
			o.options.Flag("synchronize-panes") {
			fn(o)
		}
	}
}

// paste writes a pasted text to the program. A program that did not ask for the
// marks of a paste does not get them.
func (p *pane) paste(k key.Code, b []byte) {
	if len(p.modes) > 0 || p.terminal == nil || p.flags&paneInputOff != 0 {
		return
	}
	put := func(o *pane) {
		if !k.IsPaste() || o.view.Shown.Mode&screen.ModeBracketPaste != 0 {
			o.send(b)
		}
	}
	put(p)
	p.synchronized(put)
}

// key gives a key to the mode of the pane or to its program. The client can be
// nil.
func (p *pane) key(c *client, ses *session, l *link, k key.Code, m *key.MouseEvent) bool {
	if k.IsMouse() && m == nil {
		return false
	}
	if len(p.modes) > 0 {
		// No mode uses a move of the mouse.
		if k.Type() != key.TypeMouseMove && c != nil {
			p.modes[0].key(c, ses, l, k&^key.MaskFlags, m)
		}
		return true
	}
	if p.terminal == nil || p.flags&paneInputOff != 0 {
		return true
	}
	if !p.sendKey(k, m) {
		return false
	}
	if !k.IsMouse() {
		p.synchronized(func(o *pane) { o.sendKey(k, nil) })
	}
	return true
}

// sendKey writes the bytes of a key. It returns false when the key has none.
func (p *pane) sendKey(k key.Code, m *key.MouseEvent) bool {
	mode := key.Mode(p.view.Shown.Mode)
	if k.IsMouse() {
		if m == nil || m.Ignore {
			return true
		}
		if m.Pane != -1 && uint32(m.Pane) == p.id && p.isVisible() {
			if x, y, ok := p.mouseAt(m, false); ok {
				if b, ok := key.AppendMouse(nil, m, uint32(x), uint32(y), mode); ok {
					p.send(b)
				}
			}
		}
		return true
	}
	b, ok := key.Append(nil, k, mode, p.srv().keyOptions(), keyChars{p.srv().chars})
	if ok {
		p.send(b)
	}
	return ok
}

// updateVisible fires the events of a pane that a client starts or stops to
// draw. It returns true when it fired one.
func (p *pane) updateVisible() bool {
	visible := p.scenes != 0
	if p.flags&paneDestroyed != 0 || visible == (p.flags&paneVisible != 0) {
		return false
	}
	if visible {
		p.flags |= paneVisible
		p.srv().firePane("pane-visible", p)
	} else {
		p.flags &^= paneVisible
		p.srv().firePane("pane-invisible", p)
	}
	return true
}

// searchText returns the number of the first row of the screen that has a text,
// or 0.
func (p *pane) searchText(text string, isRegex, fold bool) int {
	match := func(line string) bool { return fnmatch.Match("*"+text+"*", line, fold) }
	if isRegex {
		flags := regex.Extended | regex.UTF8
		if fold {
			flags |= regex.ICase
		}
		re, err := regex.Compile(text, flags)
		if err != nil {
			return 0
		}
		re.Limit(maxSearchSteps)
		match = func(line string) bool {
			ok, err := re.Match(line)
			if err != nil {
				p.logf("searching for '%s': %v", text, err)
			}
			return ok
		}
	}
	v := p.base.Grid.View()
	for y := range p.base.SY() {
		if match(strings.TrimRight(v.StringCells(0, y, p.base.SX()), " \t\n\v\f\r")) {
			return y + 1
		}
	}
	return 0
}

// setProgram replaces what the program says about itself.
func (p *pane) setProgram(st programStatus) {
	p.program = st
	if p.flags&paneDestroyed != 0 {
		return
	}
	for _, c := range p.srv().clients {
		if c.session != nil && c.session.current != nil && c.session.current.window.active == p {
			c.tty.setProgramStatus(p)
		}
	}
}

// clearProgram forgets the status of the program. Without all, it keeps a
// status that says how the work ended.
func (p *pane) clearProgram(all bool) {
	st := p.program.State
	if st == "" || !all && (st == "done" || st == "error") {
		return
	}
	p.setProgram(programStatus{})
}

// startInput draws what the client of a command sends, in a pane without a
// program. It returns false when there is nothing to wait for.
func (p *pane) startInput(it *item) (bool, error) {
	if p.flags&paneEmpty == 0 {
		return false, errors.New("pane is not empty")
	}
	c := it.client
	if c == nil || c.flags&(clientDead|clientExited) != 0 || c.session != nil {
		return false, nil
	}
	s, id := p.srv(), p.id
	gone := func() {
		c.exitStatus = 1
		c.flags |= clientExit
	}
	f := s.readFile(c, "-", func(f *file) {
		if p := s.findPane(id); p != nil {
			s.busy = true
			p.parser.Parse(f.data)
		} else {
			gone()
			f.cancel()
		}
		f.data = nil
	}, nil)
	if f == nil {
		it.proceed()
		return true, nil
	}
	f.finished = func(*file, error) {
		if s.findPane(id) == nil {
			gone()
		}
		it.proceed()
	}
	return true, nil
}

// updateCursor sets the cursor that the options ask for.
func (p *pane) updateCursor() {
	if p.inCopyMode() || p.inViewMode() {
		o := p.window.options
		c, ok := colour.Parse(o.Text("copy-mode-cursor-colour"))
		var use *colour.Colour
		if ok {
			use = &c
		}
		p.view.Shown.SetCopyCursor(int(o.Number("copy-mode-cursor-style")), use)
		return
	}
	c, ok := colour.Parse(p.options.Text("cursor-colour"))
	if !ok {
		c = colour.None
	}
	p.view.Shown.SetDefaultCursor(int(p.options.Number("cursor-style")), c)
}

// The colors of the pane.

// shownBy returns the first attached client with the window for which fn is
// true.
func (w *window) shownBy(fn func(*client) bool) *client {
	for _, c := range w.srv.clients {
		if c.flags&clientUnattached == 0 && c.session != nil && c.session.has(w) && fn(c) {
			return c
		}
	}
	return nil
}

func (s *server) hasControlClient() bool {
	return slices.ContainsFunc(s.clients, func(c *client) bool { return c.flags&clientControl != 0 })
}

// controlColours returns the colors that a client in control mode gave, or None.
func (p *pane) controlColours() (fg, bg colour.Colour) {
	if !p.srv().hasControlClient() {
		return colour.None, colour.None
	}
	return p.controlFG, p.controlBG
}

// background returns the background of the pane or of a terminal that shows it,
// or None.
func (p *pane) background() colour.Colour {
	if _, bg := p.controlColours(); bg != colour.None {
		return bg
	}
	if bg := p.defaultStyle().BG; !bg.IsDefault() {
		return bg
	}
	if c := p.window.shownBy(func(c *client) bool { return c.tty.background() != colour.None }); c != nil {
		return c.tty.background()
	}
	return colour.None
}

// foreground returns the foreground of a terminal that shows the pane, or None.
func (p *pane) foreground() colour.Colour {
	if c := p.window.shownBy(func(c *client) bool { return c.tty.foreground() != colour.None }); c != nil {
		return c.tty.foreground()
	}
	return colour.None
}

// theme returns whether the pane is light or dark.
func (p *pane) theme() colour.Theme {
	if p == nil {
		return colour.ThemeUnknown
	}
	light := p.window.shownBy(func(c *client) bool { return c.theme == colour.ThemeLight }) != nil
	dark := p.window.shownBy(func(c *client) bool { return c.theme == colour.ThemeDark }) != nil
	switch {
	case dark && !light:
		return colour.ThemeDark
	case light && !dark:
		return colour.ThemeLight
	}
	return p.background().Theme()
}

// sendTheme tells the program that the theme changed, when it asked for it.
func (p *pane) sendTheme() {
	if p.exited() || p.flags&paneThemeChanged == 0 || p.view.Shown.Mode&screen.ModeThemeUpdates == 0 {
		return
	}
	theme := p.theme()
	if theme == p.lastTheme {
		return
	}
	p.lastTheme = theme
	p.flags &^= paneThemeChanged
	switch theme {
	case colour.ThemeLight:
		p.send([]byte("\x1b[?997;2n"))
	case colour.ThemeDark:
		p.send([]byte("\x1b[?997;1n"))
	}
}

// The scrollbar.

// hasScrollbar reports whether the pane can show a scrollbar now.
func (p *pane) hasScrollbar() bool {
	w := p.window
	if p.base.IsAlternate() || w.flags&windowZoomed != 0 && w.active != nil && len(w.active.modes) > 0 &&
		w.active.modes[0].base().hideScrollbars {
		return false
	}
	switch w.scrollbars {
	case scrollbarsOn, scrollbarsAutoHide:
		return true
	case scrollbarsModal:
		return p.inCopyMode() || p.inViewMode()
	}
	return false
}

// scrollbarReserve reports whether the scrollbar has columns of its own.
func (p *pane) scrollbarReserve() bool {
	return p.window.scrollbars == scrollbarsOn && p.hasScrollbar()
}

func (p *pane) scrollbarHides() bool {
	return p.window.scrollbars == scrollbarsModal || p.window.scrollbars == scrollbarsAutoHide
}

// scrollbarOverlay reports whether the scrollbar is drawn over the pane.
func (p *pane) scrollbarOverlay() bool { return p.scrollbarHides() && p.hasScrollbar() }

func (p *pane) scrollbarVisible() bool {
	return p.hasScrollbar() && (!p.scrollbarHides() || p.scrollbarShown)
}

func (p *pane) redrawScrollbarLater() {
	switch {
	case !p.scrollbarVisible():
	case p.scrollbarOverlay():
		p.flags |= paneRedraw
	default:
		p.flags |= paneRedrawScrollbar
	}
}

func (p *pane) startScrollbarTimer() {
	if !p.scrollbarHides() || !p.scrollbarShown {
		return
	}
	d := time.Duration(p.window.options.Number("pane-scrollbars-timeout")) * time.Millisecond
	p.scrollbarTimer.stop()
	p.scrollbarTimer = p.srv().after(d, p.hideScrollbar)
}

func (p *pane) showScrollbar(startTimer bool) {
	if !p.scrollbarOverlay() {
		return
	}
	changed := !p.scrollbarShown
	p.scrollbarShown = true
	p.scrollbarTimer.stop()
	if startTimer {
		p.startScrollbarTimer()
	}
	if changed {
		p.scrollbarChanged()
	}
}

func (p *pane) hideScrollbar() {
	p.scrollbarTimer.stop()
	p.scrollbarHover = false
	if p.scrollbarShown {
		p.scrollbarShown = false
		p.scrollbarChanged()
	}
}

func (p *pane) scrollbarChanged() {
	p.window.invalidateScene()
	p.flags |= paneRedraw
	p.window.redrawAll()
}

// direction is a side of a pane.
type direction uint8

const (
	directionUp direction = iota
	directionDown
	directionLeft
	directionRight
)

// neighbor returns the pane on a side of the pane, around the end of the window.
// When there are more, it is the one that was active last.
func (p *pane) neighbor(d direction) *pane {
	if p == nil {
		return nil
	}
	w := p.window
	status := w.paneStatus()
	gap := 1
	if w.bordersSeparate() {
		gap = 2
	}
	a := p.fullArea()
	var edge int
	switch d {
	case directionUp:
		edge = a.y
		switch {
		case status == paneStatusTop && edge == 1, status == paneStatusOff && edge == gap-1:
			edge = w.height + 1
		case status == paneStatusBottom && edge == gap-1:
			edge = w.height + gap - 1
		}
	case directionDown:
		edge = a.y + a.height + gap
		switch {
		case status == paneStatusTop && edge >= w.height:
			edge = 1
		case status == paneStatusBottom && edge >= w.height+gap-2, status == paneStatusOff && edge >= w.height:
			edge = gap - 1
		}
	case directionLeft:
		if edge = a.x; edge == gap-1 {
			edge = w.width + 1
		}
	case directionRight:
		if edge = a.x + a.width + gap; edge >= w.width {
			edge = gap - 1
		}
	}
	from, size := a.x, a.width
	switch d {
	case directionDown:
		from, size = p.x, p.width // C leaves out the scrollbar here
	case directionLeft, directionRight:
		from, size = a.y, a.height
	}
	var best *pane
	for _, o := range w.panes {
		if o == p {
			continue
		}
		b := o.fullArea()
		start, length := b.x, b.width
		var at int
		switch d {
		case directionUp:
			at = b.y + b.height + gap
		case directionDown:
			at = b.y
		case directionLeft:
			at = b.x + b.width + gap
			start, length = b.y, b.height
		case directionRight:
			at = b.x
			start, length = b.y, b.height
		}
		// The place right behind the end counts, as in C.
		if at != edge || !touches(start, start+length-1, from, from+size) {
			continue
		}
		if best == nil || o.activePoint > best.activePoint {
			best = o
		}
	}
	return best
}

func touches(start, end, from, to int) bool {
	return start < from && end > to || start >= from && start <= to || end >= from && end <= to
}
