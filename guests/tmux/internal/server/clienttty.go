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

// This file translates the parts of tty.c of tmux that belong to the client.

package server

import (
	"errors"
	"os"
	"slices"
	"time"

	"github.com/xo/hail/guests/tmux/internal/colour"
	"github.com/xo/hail/guests/tmux/internal/feature"
	"github.com/xo/hail/guests/tmux/internal/key"
	"github.com/xo/hail/guests/tmux/internal/proto"
	"github.com/xo/hail/guests/tmux/internal/screen"
	"github.com/xo/hail/guests/tmux/internal/term"
	"github.com/xo/hail/guests/tmux/internal/tty"
)

// progressBar is the progress that a terminal shows.
type progressBar = screen.Progress

// clientTTY is the terminal of a client: the file, its modes and the driver.
type clientTTY struct {
	device terminalDevice // nil for a client without a terminal
	client *client
	tty    *tty.TTY
	images *terminalImages

	hasTitle, hasPath bool

	scene *scene
	// drawing is the pane of the command that the driver draws now.
	drawing *pane
	scroll  scrollResult
	// askedAt is the time of the last question of a pane without an answer.
	askedAt time.Time
}

func newClientTTY(c *client) *clientTTY {
	t := &clientTTY{client: c}
	t.tty = t.newTTY(0)
	t.setSize(80, 24)
	return t
}

// newTTY returns the driver of a terminal. erase is the character of its
// backspace key.
func (t *clientTTY) newTTY(erase byte) *tty.TTY {
	c, s := t.client, t.client.srv
	return tty.New(tty.Config{
		Host: t, Options: s.terminalOptions, Chars: s.chars, Erase: erase, Now: time.Now,
		After: func(d time.Duration, fn func()) tty.Timer { return stoppableTimer{s.after(d, fn)} },
		Log:   c.logf,
	}, tty.Features{On: c.features, UTF8: c.flags&clientUTF8 != 0})
}

// stoppableTimer shows a timer of the server to the driver.
type stoppableTimer struct{ t *timer }

// Stop stops the timer.
func (t stoppableTimer) Stop() { t.t.stop() }

// updateTerminalOptions gives the options of the server to the terminals.
func (s *server) updateTerminalOptions() {
	s.updateImageLimits()
	if s.terminalOptions == nil {
		s.terminalOptions = &tty.Options{}
	}
	o := s.options
	*s.terminalOptions = tty.Options{
		Overrides:       o.Texts("terminal-overrides"),
		Features:        o.Texts("terminal-features"),
		DefaultTerminal: o.Text("default-terminal"),
		UserKeys:        map[int]string{},
		EscapeTime:      int(o.Number("escape-time")),
		ClearOnAttach:   o.Flag("clear-on-attach"),
		ExtendedKeys:    o.Number("extended-keys") != 0,
		FocusEvents:     o.Flag("focus-events"),
		DisableBackoff:  o.Flag("disable-backoff"),
	}
	if e := o.Get("user-keys"); e != nil {
		for name, v := range e.Items() {
			if n, ok := parseNumber(name); ok {
				s.terminalOptions.UserKeys[int(n)] = v.Text
			}
		}
	}
}

// adopt takes the file that the client gave. It returns false when the file is
// not a terminal, and then the caller still owns it.
func (t *clientTTY) adopt(f *os.File) bool {
	modes, err := term.Get(f)
	if err != nil {
		return false
	}
	d, err := newTerminalFile(t.client.srv, f, modes, t.read, t.flush)
	if err != nil {
		t.client.logf("taking the terminal: %v", err)
		return false
	}
	_ = f.Close() // the device has a descriptor of its own
	t.use(d)
	return true
}

// adoptRemote takes a terminal that the client keeps.
func (t *clientTTY) adoptRemote(size proto.ConsoleSize) {
	t.use(&remoteTerminal{client: t.client, shape: term.Size(size), readable: t.read, writable: t.flush})
}

func (t *clientTTY) use(d terminalDevice) {
	t.device = d
	t.tty = t.newTTY(d.erase())
	t.tty.SetSize(80, 24, 0, 0)
	t.readSize()
}

// hasDevice reports whether the client has a terminal, open or not.
func (t *clientTTY) hasDevice() bool { return t.device != nil }

func (t *clientTTY) size() (width, height int) { return t.tty.SX, t.tty.SY }
func (t *clientTTY) pixels() (x, y int)        { return t.tty.XPixel, t.tty.YPixel }

// setSize sets the size in cells, and keeps the size of a cell.
func (t *clientTTY) setSize(width, height int) {
	t.tty.SetSize(width, height, t.tty.XPixel, t.tty.YPixel)
}

// readSize asks the system for the size.
func (t *clientTTY) readSize() {
	if t.device == nil {
		return
	}
	var ws *tty.WindowSize
	if size, err := t.device.size(); err == nil {
		w := tty.WindowSize(size)
		ws = &w
	}
	t.tty.Resize(ws)
	width, height := t.size()
	t.client.logf("size %dx%d", width, height)
}

// takeFeatures gives the client the features that the terminal has now.
func (t *clientTTY) takeFeatures() {
	t.client.features = t.tty.Features.On
	if t.tty.Features.UTF8 {
		t.client.flags |= clientUTF8
	}
}

// open starts the terminal of a client that attaches.
func (t *clientTTY) open() error {
	c := t.client
	t.tty.Features.On = c.features
	t.tty.Features.UTF8 = c.flags&clientUTF8 != 0
	e, _ := c.environ.Find("COLORTERM")
	if t.images == nil {
		t.images = newTerminalImages(t)
	}
	t.tty.Images = t.images
	t.setRaw()
	err := t.tty.Open(c.term, c.termCaps, e.Value)
	t.takeFeatures()
	if err != nil {
		t.restoreModes()
		return err //nolint:wrapcheck // the user reads its text
	}
	s := c.srv
	s.terminals = slices.Insert(s.terminals, 0, t)
	t.started()
	return nil
}

// setRaw puts the terminal into the raw mode and lets the server read it.
func (t *clientTTY) setRaw() {
	if err := t.device.setRaw(); err != nil {
		t.client.logf("starting the terminal: %v", err)
	}
	t.device.waitReadable()
}

func (t *clientTTY) restoreModes() {
	if err := errors.Join(t.device.restore(), t.device.release()); err != nil {
		t.client.logf("stopping the terminal: %v", err)
	}
}

// started forgets a drag of the mouse from before the start.
func (t *clientTTY) started() {
	m := &t.client.mouse
	x, y := m.x, m.y
	m.reset()
	m.x, m.y = x, y
}

// start takes the terminal back after stop.
func (t *clientTTY) start() {
	if t.device == nil || !t.isOpen() {
		return
	}
	t.setRaw()
	t.tty.Start()
	t.started()
}

// stop gives the terminal back to the program that had it before.
func (t *clientTTY) stop() {
	if !t.isStarted() {
		return
	}
	// A terminal that is gone must not end the server.
	size, err := t.device.size()
	if err == nil {
		err = t.device.restore()
	}
	if err != nil {
		t.client.logf("stopping the terminal: %v", err)
		t.tty.Stop(-1)
		return
	}
	t.device.writeNow(t.tty.Stop(size.Rows))
	if err := t.device.release(); err != nil {
		t.client.logf("stopping the terminal: %v", err)
	}
}

// close stops the terminal and forgets what it can do.
func (t *clientTTY) close() {
	if t.device != nil {
		t.stop()
	}
	t.tty.Close()
	s := t.client.srv
	s.terminals = slices.DeleteFunc(s.terminals, func(o *clientTTY) bool { return o == t })
}

// free is for a client that goes away.
func (t *clientTTY) free() {
	t.close()
	t.images.close()
	t.images = nil
	if t.device != nil {
		t.device.close()
		t.device = nil
	}
}

// clearForLock clears the terminal for the lock command.
func (t *clientTTY) clearForLock() {
	if !t.isOpen() || t.device == nil {
		return
	}
	for _, c := range []tty.Cap{tty.CapSMCUP, tty.CapCLEAR, tty.CapE3} {
		t.device.writeNow([]byte(t.tty.Term().String(c)))
	}
}

// read takes what the user typed and what the terminal answers.
func (t *clientTTY) read() {
	if !t.isStarted() {
		return // start looks again
	}
	b := make([]byte, 4096)
	n, again, err := t.device.read(b)
	switch {
	case again:
	case n <= 0 || err != nil:
		t.client.logf("the terminal closed: %v", err)
		t.client.lost()
		return
	default:
		t.client.logf("read %d bytes", n)
		t.client.srv.busy = true
		t.tty.Input(b[:n])
		t.takeFeatures()
	}
	if t.isStarted() {
		t.device.waitReadable()
	}
}

// flush writes the output that waits.
func (t *clientTTY) flush() {
	if !t.isStarted() || t.device == nil {
		return
	}
	b := t.tty.Output()
	n, again, err := t.device.write(b)
	switch {
	case err != nil:
		// The end of the input ends the client.
		t.client.logf("writing: %v", err)
		t.tty.Sent(-1)
	case again:
		t.device.waitWritable()
	default:
		t.client.logf("wrote %d bytes (of %d)", n, len(b))
		t.tty.Sent(n)
	}
}

func (t *clientTTY) isOpen() bool    { return t.tty.Flags&tty.FlagOpened != 0 }
func (t *clientTTY) isStarted() bool { return t.tty.Flags&tty.FlagStarted != 0 }
func (t *clientTTY) isBusy() bool    { return t.tty.IsBusy() }

func (t *clientTTY) has(c tty.Cap) bool { return t.isOpen() && t.tty.Term().Has(c) }

func (t *clientTTY) background() colour.Colour { return t.tty.BG }
func (t *clientTTY) foreground() colour.Colour { return t.tty.FG }
func (t *clientTTY) mode() screen.Mode         { return t.tty.Mode }
func (t *clientTTY) pendingOutput() int        { return len(t.tty.Output()) }

// setTheme gives the colors of the theme to the terminal.
func (t *clientTTY) setTheme(theme colour.Theme, colours [colour.ThemeCount]colour.Colour) {
	t.tty.Theme, t.tty.ThemeColours = theme, colours
}

const drawFlags = tty.FlagBlock | tty.FlagFreeze | tty.FlagNoCursor

// beginRedraw lets the server draw even when the terminal is slow, without a
// cursor. The result puts everything back.
func (t *clientTTY) beginRedraw() func() {
	d := t.tty
	flags, mode := d.Flags&drawFlags, d.Mode
	d.Flags = d.Flags&^drawFlags | tty.FlagNoCursor
	return func() {
		d.Flags = d.Flags&^tty.FlagNoCursor | flags&tty.FlagNoCursor
		if t.isOpen() {
			d.UpdateMode(mode, nil)
		}
		d.Flags = d.Flags&^drawFlags | flags
		d.RedrawDone()
	}
}

// ignoreBlock lets output through to a terminal that is slow, until the result
// is called.
func (t *clientTTY) ignoreBlock() func() {
	flags := t.tty.Flags & tty.FlagBlock
	t.tty.Flags &^= tty.FlagBlock
	return func() { t.tty.Flags |= flags }
}

func (t *clientTTY) invalidate()               { t.tty.Invalidate() }
func (t *clientTTY) repeatRequests(now bool)   { t.tty.RepeatRequests(now) }
func (t *clientTTY) sendRequests()             { t.tty.SendRequests() }
func (t *clientTTY) startSync()                { t.whenOpen((*tty.TTY).SyncStart) }
func (t *clientTTY) endSync()                  { t.whenOpen((*tty.TTY).SyncEnd) }
func (t *clientTTY) buildKeys()                { t.whenOpen((*tty.TTY).BuildKeys) }
func (t *clientTTY) reset()                    { t.whenOpen((*tty.TTY).Reset) }
func (t *clientTTY) resetPointer()             { t.whenOpen((*tty.TTY).ResetPointer) }
func (t *clientTTY) resetRegion()              { t.whenOpen(func(d *tty.TTY) { d.RegionOff(); d.MarginOff() }) }
func (t *clientTTY) setPointer(shape string)   { t.whenOpen(func(d *tty.TTY) { d.SetPointer(shape) }) }
func (t *clientTTY) bell()                     { t.whenOpen(func(d *tty.TTY) { d.Puts(d.Term().String(tty.CapBEL)) }) }
func (t *clientTTY) moveCursor(x, y int)       { t.whenOpen(func(d *tty.TTY) { d.Cursor(x, y) }) }
func (t *clientTTY) setTitle(title string)     { t.whenOpen(func(d *tty.TTY) { d.SetTitle(title) }) }
func (t *clientTTY) setPath(path string)       { t.whenOpen(func(d *tty.TTY) { d.SetPath(path) }) }
func (t *clientTTY) setProgress(p progressBar) { t.whenOpen(func(d *tty.TTY) { d.SetProgress(p) }) }
func (t *clientTTY) setSelection(clip string, data []byte) {
	t.whenOpen(func(d *tty.TTY) { d.SetSelection(clip, data) })
}

func (t *clientTTY) askPalette(n int) {
	t.askedAt = time.Now()
	t.whenOpen(func(d *tty.TTY) { d.RequestPalette(n) })
}

func (t *clientTTY) askClipboard() {
	t.askedAt = time.Now()
	t.whenOpen((*tty.TTY).RequestClipboard)
}

// queryClipboard asks for the clipboard of the terminal for a new buffer, and
// querySize for its size.
func (t *clientTTY) queryClipboard() { t.whenOpen((*tty.TTY).QueryClipboard) }
func (t *clientTTY) querySize()      { t.whenOpen((*tty.TTY).QuerySize) }

func (t *clientTTY) updateMode(m screen.Mode, s *screen.Screen) {
	t.whenOpen(func(d *tty.TTY) { d.UpdateMode(m, s) })
}

func (t *clientTTY) whenOpen(fn func(*tty.TTY)) {
	if t.isOpen() {
		fn(t.tty)
	}
}

// setProgramStatus shows what the program of a pane says about itself. The pane
// can be nil.
func (t *clientTTY) setProgramStatus(p *pane) {
	c := t.client
	if !t.isStarted() || c.session == nil || c.flags&(clientControl|clientUnattached) != 0 {
		return
	}
	if p == nil || p.program.State == "" {
		t.tty.SetProgramStatus(nil)
		return
	}
	st := &tty.ProgramStatus{State: p.program.State, Kind: p.program.Kind}
	if p.program.Name != "" {
		st.App = &p.program.Name
	}
	if p.program.Message != "" {
		st.Message = &p.program.Message
	}
	t.tty.SetProgramStatus(st)
}

// The methods from here on are what the driver asks of the client.

// Attached reports whether the client has a session.
func (t *clientTTY) Attached() bool { return t.client.session != nil }

// AwaitsReply reports whether a pane can still wait for an answer of the
// terminal. The requests go away after this time.
func (t *clientTTY) AwaitsReply() bool {
	return !t.askedAt.IsZero() && time.Since(t.askedAt) < 500*time.Millisecond
}

// Redraw draws the client again.
func (t *clientTTY) Redraw() { t.client.redraw() }

// OutputReady writes the output after the events of this turn.
func (t *clientTTY) OutputReady() { t.client.srv.post(t.flush) }

// Handle takes an event of the terminal.
func (t *clientTTY) Handle(e tty.Event) {
	c := t.client
	switch e := e.(type) {
	case tty.KeyEvent:
		if e.Key&^key.MaskFlags == key.Mouse {
			c.mouse.x, c.mouse.y, c.mouse.modifiers = int(t.tty.MouseX), int(t.tty.MouseY), t.tty.MouseModifiers
		}
		c.handleKey(&keyEvent{client: c, key: e.Key, mouse: e.Mouse, data: e.Data})
	case tty.FocusEvent:
		c.focusChanged(e.In)
	case tty.ClipboardEvent:
		t.askedAt = time.Time{}
		c.requests.Clipboard(e.Clip, e.Data)
		if e.Paste {
			c.srv.addBuffer("", e.Data)
		}
	case tty.PaletteEvent:
		t.askedAt = time.Time{}
		c.requests.Palette(e.Index, e.Colour)
	case tty.BackgroundEvent:
		c.updateThemeColours()
	case tty.ColoursEvent:
		c.session.themeChanged()
	case tty.SizeEvent:
		c.sizeReported(e.SX, e.SY)
	case tty.PixelsEvent:
		c.srv.recalculateSizes()
	case tty.ProgramStatusEvent:
		c.setProgramStatus()
	}
}

// focusChanged says that the terminal got or lost the focus.
func (c *client) focusChanged(in bool) {
	s := c.srv
	w := func() *window {
		if c.session == nil || c.session.current == nil {
			return nil
		}
		return c.session.current.window
	}
	if in {
		c.flags |= clientFocused
		s.fireClient("client-focus-in", c)
		w().updateFocus()
		return
	}
	c.flags &^= clientFocused
	w().updateFocus()
	s.fireClient("client-focus-out", c)
}

// isOwnTerminal reports whether a terminal is the one that the server itself
// runs in.
func (s *server) isOwnTerminal(name string) bool {
	return name == "/dev/tty" || name != "" && slices.ContainsFunc([]*os.File{os.Stdin, os.Stdout, os.Stderr},
		func(f *os.File) bool { return term.Name(f) == name })
}

// The methods from here on are for the formats and for show-messages.

// typeName returns the name and the version that the terminal told.
func (t *clientTTY) typeName() string { return t.tty.Type }

// written and discarded return how many bytes the terminal got, and how many it
// was too slow for.
func (t *clientTTY) written() uint64   { return t.tty.BytesWritten }
func (t *clientTTY) discarded() uint64 { return t.tty.BytesDiscarded }

// colours returns the colors that an open terminal can show.
func (t *clientTTY) colours() colour.Output {
	d := t.tty.Term()
	return colour.Output{
		Has256: d.Flags()&feature.Colours256 != 0, HasRGB: d.Flags()&feature.ColoursRGB != 0,
		Colours: d.Number(tty.CapCOLORS),
	}
}

// hasNamed reports whether the terminal has a capability with a name.
func (t *clientTTY) hasNamed(name string) bool { return t.isOpen() && t.tty.Term().HasName(name) }

// hasFeature reports whether it has a feature with a name.
func (t *clientTTY) hasFeature(name string) bool { return t.isOpen() && t.tty.Term().HasFeature(name) }

// openTerminals returns the open terminals, the newest first.
func (s *server) openTerminals() []*clientTTY { return s.terminals }

// describe returns the name and the flags of an open terminal, and a line for
// each capability.
func (t *clientTTY) describe() (name string, flags uint32, capabilities []string) {
	d := t.tty.Term()
	for c := range tty.NumCaps {
		capabilities = append(capabilities, d.Describe(c))
	}
	return d.Name(), uint32(d.Flags()), capabilities
}
