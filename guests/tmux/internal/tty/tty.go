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

// This file translates the parts of tty.c of tmux that start and stop a
// terminal, and its output (D107).

// Package tty drives the terminal of a client: it knows what the terminal can
// do, reads its keys and draws on it.
//
// A TTY writes into a buffer. The server sends that to the terminal, because
// the client can be on another machine. The server also puts the terminal into
// the raw mode, and gives the TTY what it reads from it. The TTY knows neither
// clients nor panes. It asks its [Host], and what it draws comes in a
// [screen.Command] or in a screen.
//
// One goroutine owns the terminals of a server (D102).
package tty

import (
	"math"
	"slices"
	"strconv"
	"time"

	"github.com/xo/hail/guests/tmux/internal/char"
	"github.com/xo/hail/guests/tmux/internal/colour"
	"github.com/xo/hail/guests/tmux/internal/feature"
	"github.com/xo/hail/guests/tmux/internal/grid"
	"github.com/xo/hail/guests/tmux/internal/key"
	"github.com/xo/hail/guests/tmux/internal/screen"
)

const (
	// blockTime is the time between two looks at a terminal that is too slow,
	// and graceTime the time that it has before the first one.
	blockTime = 100 * time.Millisecond
	graceTime = 10 * time.Millisecond

	// queryTime is the time that a terminal has for its answers.
	queryTime = 5 * time.Second
	// requestTime is the number of seconds between two times of the same
	// questions.
	requestTime = 30

	kittyQuery  = "\x1b_Gi=31,s=1,v=1,a=q,t=d,f=24,o=z;eJxjYGAAAAADAAE=\x1b\\"
	colourQuery = "\x1b]10;?\x1b\\\x1b]11;?\x1b\\"
)

// unknown is a place or a line that the TTY does not know. It is UINT_MAX in C,
// and the arithmetic of C depends on its overflow.
const unknown = math.MaxUint32

// Flags is the state of a terminal. The numbers are those of tmux.h.
type Flags uint32

// The flags of a terminal.
const (
	// FlagNoCursor hides the cursor, and FlagFreeze stops the commands of the
	// panes. The server sets them while it draws.
	FlagNoCursor Flags = 0x1
	FlagFreeze   Flags = 0x2
	// FlagTimer says that a part of a sequence waits for its end.
	FlagTimer Flags = 0x4
	// FlagNoBlock says that the output must not go away.
	FlagNoBlock Flags = 0x8
	FlagStarted Flags = 0x10
	FlagOpened  Flags = 0x20
	// FlagClipboardQuery says that the server asked for the clipboard.
	FlagClipboardQuery Flags = 0x40
	// FlagBlock says that the terminal is too slow and its output goes away.
	FlagBlock             Flags = 0x80
	FlagHaveDA            Flags = 0x100
	FlagHaveXDA           Flags = 0x200
	FlagSyncing           Flags = 0x400
	FlagHaveDA2           Flags = 0x800
	FlagSizeQuery         Flags = 0x1000
	FlagWaitForeground    Flags = 0x2000
	FlagWaitBackground    Flags = 0x4000
	FlagHaveSync          Flags = 0x10000
	FlagHaveKittyGraphics Flags = 0x20000
	FlagPixelQuery        Flags = 0x40000
	// FlagSizeApply says that the answer changes the size of the client.
	FlagSizeApply Flags = 0x80000
	// FlagGrace says that the terminal has a short time to catch up.
	FlagGrace Flags = 0x100000
	// FlagNoBackoff is the option disable-backoff.
	FlagNoBackoff         Flags = 0x200000
	FlagHaveProgramStatus Flags = 0x400000

	allRequests = FlagHaveDA | FlagHaveDA2 | FlagHaveXDA | FlagHaveSync | FlagHaveKittyGraphics | FlagHaveProgramStatus
)

// Host is the client of the server that has the terminal.
type Host interface {
	// Attached reports whether the client has a session. Keys go away when it
	// has none.
	Attached() bool
	// AwaitsReply reports whether a pane waits for an answer of the terminal
	// (input_requests of a client).
	AwaitsReply() bool
	// Handle takes an event. It can put a key into a queue, and the event does
	// not change after the call.
	Handle(e Event)
	// Redraw draws the whole client later (CLIENT_ALLREDRAWFLAGS).
	Redraw()
	// OutputReady says that the terminal has output. After it, the server calls
	// [TTY.Sent] once.
	OutputReady()
	// Scrolled says whether the terminal moved the lines for a command that
	// scrolls, or draws the region again (redraw_scroll_result).
	Scrolled(c *screen.Command, failed bool)
}

// Event is something that the terminal sent.
type Event interface{ event() }

// The events.
type (
	// KeyEvent is a key or an event of the mouse. Data holds its bytes. The
	// server fills in the parts of Mouse that depend on the layout.
	KeyEvent struct {
		Key   key.Code
		Mouse key.MouseEvent
		Data  []byte
	}
	// FocusEvent comes before the KeyEvent with the same meaning.
	FocusEvent struct{ In bool }
	// ClipboardEvent is the clipboard. Clip is its letter, or 0. With Paste, the
	// server asked with [TTY.QueryClipboard], and Data becomes a paste buffer
	// too.
	ClipboardEvent struct {
		Clip  byte
		Data  []byte
		Paste bool
	}
	// PaletteEvent is one of the 256 colours.
	PaletteEvent struct {
		Index  int
		Colour colour.Colour
	}
	// BackgroundEvent says that BG changed. The server finds the colours of the
	// theme again (server_client_update_theme_colours).
	BackgroundEvent struct{}
	// ColoursEvent says that the terminal told a colour
	// (session_theme_changed).
	ColoursEvent struct{}
	// SizeEvent is the size that [TTY.QuerySize] asked for
	// (server_client_size_changed).
	SizeEvent struct{ SX, SY int }
	// PixelsEvent says that the size of a cell in pixels can be new
	// (recalculate_sizes).
	PixelsEvent struct{}
	// ProgramStatusEvent says that the terminal shows the program status, which
	// the server then sets with [TTY.SetProgramStatus].
	ProgramStatusEvent struct{}
)

func (KeyEvent) event()           {}
func (FocusEvent) event()         {}
func (ClipboardEvent) event()     {}
func (PaletteEvent) event()       {}
func (BackgroundEvent) event()    {}
func (ColoursEvent) event()       {}
func (SizeEvent) event()          {}
func (PixelsEvent) event()        {}
func (ProgramStatusEvent) event() {}

// Timer is a timer that runs. After Stop, its function does not run.
type Timer interface{ Stop() }

// Images shows the images of a grid on one terminal (struct image_backend). It
// chooses the way that the features of the terminal allow.
type Images interface {
	// Update chooses again, and reports whether the choice changed
	// (image_tty_update).
	Update() bool
	// MapCell returns the cell that shows a part of an image at the column x
	// and the row y, which counts from the start of the history. It returns c
	// where there is none. After the end of a line, empty points to the number
	// of empty cells, which it can change (image_map_cell).
	MapCell(g *grid.Grid, x, y int, c *grid.Cell, empty *int) *grid.Cell
	// HasAt reports whether an image shows there (image_grid_get_at).
	HasAt(g *grid.Grid, x, y int) bool
	// Scroll follows the terminal, which moved an area up by n lines
	// (image_scroll).
	Scroll(x, y, sx, sy, n int)
	// SizeChanged forgets what the terminal has (image_tty_size_changed).
	SizeChanged()
	// Free forgets it too. With send, it removes the images from the terminal
	// (image_tty_free).
	Free(send bool)
}

// Config is what a TTY gets from the server.
type Config struct {
	Host    Host
	Options *Options
	Chars   *char.Table
	// Erase is the character of the backspace key in the settings of the
	// terminal (VERASE), or 0 when there is none.
	Erase byte
	Now   func() time.Time
	// After calls fn after d, on the goroutine that owns the TTY.
	After func(d time.Duration, fn func()) Timer
	// Log takes a line for the log, or is nil.
	Log func(format string, args ...any)
}

// TTY is the terminal of a client.
type TTY struct {
	// Features are those of the client.
	Features Features
	// Images shows the images, or is nil. The server sets it before Open.
	Images Images
	Flags  Flags

	// SX and SY are the size, and XPixel and YPixel the size of a cell.
	SX, SY, XPixel, YPixel int

	// Mode is the mode that the terminal has.
	Mode screen.Mode

	// FG and BG are the default colours that the terminal told, or
	// [colour.None].
	FG, BG colour.Colour
	// Theme is what the terminal said about its theme, and ThemeColours holds
	// the colours of the theme. The server sets both.
	Theme        colour.Theme
	ThemeColours [colour.ThemeCount]colour.Colour

	// Type is the name and the version that the terminal told, or empty.
	Type string

	// View is the part of the window that the client shows.
	View View

	// BracketPaste says that a paste goes on, and AssumePaste that the server
	// believes so because the keys come fast. PasteTime is its start.
	BracketPaste, AssumePaste bool
	PasteTime                 time.Time

	// MouseX, MouseY and MouseB are the last event of the mouse.
	// MouseModifiers is -1 when the server must set the pointer again.
	MouseX, MouseY uint32
	MouseB         key.Buttons
	MouseModifiers int

	// BytesWritten and BytesDiscarded count the output.
	BytesWritten, BytesDiscarded uint64

	config Config
	host   Host
	term   *Term
	keys   *keyNode

	cx, cy         uint32
	rupper, rlower uint32
	rleft, rright  uint32

	cursorStyle  screen.CursorStyle
	cursorColour colour.Colour
	pointer      string
	// status is the last program status.
	status string

	// cell is the style that the terminal has, and last the one that the last
	// cell asked for.
	cell, last grid.Cell

	in []byte
	// unfinished is the size of input without the end of an answer.
	unfinished int
	// searched is what unfinished was before the last input, and added is the
	// size of that input.
	searched, added int
	// out is the output, and sent the number of bytes of it that are sent.
	out  []byte
	sent int
	// raw collects the output while the terminal stops.
	raw []byte
	// waiting says that the host knows about the output.
	waiting bool
	// redraw is the number of bytes of the last redraw that are not sent.
	redraw     int
	syncOffset int
	discarded  int
	// requested is the time of the last questions in seconds.
	requested int64

	keyTimer, blockTimer, startTimer, clipboardTimer Timer
}

// New returns a TTY that is not open.
func New(c Config, features Features) *TTY {
	t := &TTY{
		Features:     features,
		FG:           colour.None,
		BG:           colour.None,
		config:       c,
		host:         c.Host,
		cursorColour: colour.None,
		cell:         grid.DefaultCell(),
		last:         grid.DefaultCell(),
	}
	for i := range t.ThemeColours {
		t.ThemeColours[i] = colour.Default
	}
	return t
}

// Term returns the description of the terminal, or nil before Open.
func (t *TTY) Term() *Term { return t.term }

func (t *TTY) log(format string, args ...any) {
	if t.config.Log != nil {
		t.config.Log(format, args...)
	}
}

// restart starts the timer again with a new time.
func (t *TTY) restart(p *Timer, d time.Duration, fn func()) {
	t.stopTimer(p)
	*p = t.config.After(d, fn)
}

func (t *TTY) stopTimer(p *Timer) {
	if *p != nil {
		(*p).Stop()
		*p = nil
	}
}

// Open starts the terminal. The arguments are those of [NewTerm].
func (t *TTY) Open(name string, caps []string, colorterm string) error {
	term, err := NewTerm(name, caps, colorterm, t.config.Options, &t.Features)
	if err != nil {
		t.Close()
		return err
	}
	t.term = term
	t.Flags |= FlagOpened
	if t.Images != nil {
		t.Images.Update()
	}
	t.Flags &^= FlagNoCursor | FlagFreeze | FlagBlock | FlagTimer | FlagGrace | FlagNoBackoff
	if t.config.Options.DisableBackoff {
		t.Flags |= FlagNoBackoff
	}
	t.in, t.out, t.sent, t.waiting = nil, nil, 0, false
	t.Start()
	t.BuildKeys()
	return nil
}

// Start takes the terminal, which is in the raw mode already. The server also
// calls it when a client comes back after [TTY.Stop].
func (t *TTY) Start() {
	if t.term == nil {
		return
	}
	bottom := t.SY - 1
	if t.config.Options.ClearOnAttach {
		t.put(CapSMCUP)
		t.put(CapCLEAR)
	} else {
		// What is on the screen goes into the history of the terminal.
		t.put2(CapCSR, 0, bottom)
		t.put2(CapCUP, 0, bottom)
		switch {
		case t.term.Has(CapINDN):
			t.put1(CapINDN, t.SY+1)
		case t.term.Has(CapIND):
			for range t.SY + 1 {
				t.put(CapIND)
			}
		default:
			t.put(CapCLEAR)
		}
	}
	t.put(CapSMKX)
	t.put(CapENACS)
	t.put(CapCNORM)
	if t.term.Has(CapKMOUS) {
		t.Puts("\x1b[?1000l\x1b[?1002l\x1b[?1003l")
		t.Puts("\x1b[?1006l\x1b[?1005l")
	}
	t.put(CapENBP)
	if t.isVT100() {
		t.Puts("\x1b[?2031h\x1b[?996n")
	}
	t.startQueries()

	t.Flags |= FlagStarted
	t.Invalidate()
	if t.cursorColour != colour.None {
		t.forceCursorColour(colour.None)
	}
	t.MouseModifiers = -1
}

func (t *TTY) isVT100() bool { return t.term.flags&feature.LikeVT100 != 0 }

// startQueries starts the time that the terminal has for its answers.
func (t *TTY) startQueries() {
	t.restart(&t.startTimer, queryTime, func() {
		t.startTimer = nil
		if t.Flags&(FlagHaveDA|FlagHaveDA2|FlagHaveXDA) == 0 {
			t.UpdateFeatures()
		}
		t.Flags |= allRequests
		t.Flags &^= FlagWaitBackground | FlagWaitForeground | FlagSizeQuery | FlagPixelQuery | FlagSizeApply
	})
}

// SendRequests asks the terminal what it is. The server calls it after the
// client has its session.
func (t *TTY) SendRequests() {
	if t.Flags&FlagStarted == 0 {
		return
	}
	t.requested = t.config.Now().Unix()
	if !t.isVT100() {
		t.Flags |= allRequests
		return
	}
	have := t.Flags
	ask := func(f Flags, s string) {
		if have&f == 0 {
			t.Puts(s)
		}
	}
	ask(FlagHaveDA2, "\x1b[>c")
	ask(FlagHaveXDA, "\x1b[>q")
	ask(FlagHaveSync, "\x1b[?2026$p")
	ask(FlagHaveProgramStatus, "\x1b]7501;?\x1b\\")
	if t.term.Flag(CapXT) {
		ask(FlagHaveKittyGraphics, kittyQuery)
	} else {
		t.Flags |= FlagHaveKittyGraphics
	}
	t.Puts(colourQuery)
	t.Flags |= FlagWaitBackground | FlagWaitForeground
	// Every terminal answers this one, so it comes last.
	ask(FlagHaveDA, "\x1b[c")
}

// RepeatRequests asks for the colours again, but not soon after the last time
// unless force is set.
func (t *TTY) RepeatRequests(force bool) {
	if t.Flags&FlagStarted == 0 {
		return
	}
	now := t.config.Now().Unix()
	if !force && uint32(now-t.requested) <= requestTime {
		return
	}
	t.requested = now
	if t.isVT100() {
		t.Puts(colourQuery)
		t.Flags |= FlagWaitBackground | FlagWaitForeground
	}
	t.startQueries()
}

// Stop gives the terminal back. It returns what the server writes to the
// terminal at once, before the output that waits. rows is the number of rows
// that the terminal has now, or negative when it is gone. The server resets the
// mode of the terminal before it writes.
func (t *TTY) Stop(rows int) []byte {
	if t.Flags&FlagStarted == 0 {
		return nil
	}
	pointer := t.pointer
	t.pointer, t.status = "", ""
	t.stopTimer(&t.startTimer)
	t.stopTimer(&t.clipboardTimer)
	t.stopTimer(&t.blockTimer)
	t.Flags &^= FlagStarted | FlagSizeQuery | FlagPixelQuery | FlagSizeApply | FlagBlock | FlagGrace
	t.waiting = false
	if rows < 0 {
		return nil
	}

	raw := func(c Cap) { t.Raw(t.term.String(c)) }
	clearScreen := t.config.Options.ClearOnAttach
	if t.term.flags&feature.ProgramStatus != 0 {
		t.Raw(clearStatus)
	}
	t.Raw(t.term.Expand(CapCSR, 0, rows-1))
	if t.needsACS() {
		raw(CapRMACS)
	}
	raw(CapSGR0)
	raw(CapRMKX)
	if clearScreen {
		raw(CapCLEAR)
	}
	if t.cursorStyle != screen.CursorDefault {
		if t.term.Has(CapSE) {
			raw(CapSE)
		} else {
			t.Raw(t.term.Expand(CapSS, 0))
		}
	}
	if t.cursorColour != colour.None {
		raw(CapCR)
	}
	raw(CapCNORM)
	if t.term.Has(CapKMOUS) {
		t.Raw("\x1b[?1000l\x1b[?1002l\x1b[?1003l")
		t.Raw("\x1b[?1006l\x1b[?1005l")
	}
	if pointer != "" {
		t.Raw(t.term.Expand(CapSPT, ""))
	}
	raw(CapDSBP)
	raw(CapDSESC)
	raw(CapDSFCS)
	raw(CapDSEKS)
	if t.Images != nil {
		t.Images.Free(true)
	}
	if t.hasMargins() {
		raw(CapDSMG)
	}
	if clearScreen {
		raw(CapRMCUP)
	} else {
		raw(CapCLEAR)
	}
	if t.isVT100() {
		t.Raw("\x1b[?2031l")
	}
	b := t.raw
	t.raw = nil
	return b
}

// Close forgets the terminal. The server calls [TTY.Stop] first.
func (t *TTY) Close() {
	t.stopTimer(&t.keyTimer)
	t.Stop(-1)
	t.Flags &^= FlagHaveProgramStatus
	if t.Images != nil {
		t.Images.Free(false)
	}
	t.in, t.out, t.sent = nil, nil, 0
	t.term, t.keys = nil, nil
	t.Flags &^= FlagOpened | FlagTimer
}

// UpdateFeatures applies the features that the client got since the last time.
func (t *TTY) UpdateFeatures() {
	if t.term == nil {
		return
	}
	changed := t.term.applyFeatures()
	if changed {
		t.term.applyOverrides()
	}
	if t.Images != nil && t.Images.Update() {
		changed = true
	}
	if t.hasMargins() {
		t.put(CapENMG)
	}
	if t.config.Options.ExtendedKeys {
		t.put(CapENEKS)
	}
	if t.config.Options.FocusEvents {
		t.put(CapENFCS)
	}
	t.put(CapENESC)
	if changed {
		t.host.Redraw()
		t.Invalidate()
	}
}

// WindowSize is what the system tells about the size of a terminal. XPixel and
// YPixel are the size of the whole terminal.
type WindowSize struct{ Cols, Rows, XPixel, YPixel int }

// Resize takes the size of the terminal. A nil size is one that the system does
// not know.
func (t *TTY) Resize(ws *WindowSize) {
	sx, sy, x, y := 80, 24, 0, 0
	if ws != nil {
		if ws.Cols != 0 {
			sx, x = ws.Cols, ws.XPixel/ws.Cols
		}
		if ws.Rows != 0 {
			sy, y = ws.Rows, ws.YPixel/ws.Rows
		}
		if (x == 0 || y == 0) && t.Flags&FlagStarted != 0 && t.Flags&(FlagSizeQuery|FlagPixelQuery) == 0 && t.isVT100() {
			t.sendSizeQuery()
		}
	}
	t.SetSize(sx, sy, x, y)
	t.Invalidate()
}

// SetSize sets the size, and the size of a cell in pixels. It reports whether
// one of them changed.
func (t *TTY) SetSize(sx, sy, xpixel, ypixel int) bool {
	if t.SX == sx && t.SY == sy && t.XPixel == xpixel && t.YPixel == ypixel {
		return false
	}
	t.SX, t.SY, t.XPixel, t.YPixel = sx, sy, xpixel, ypixel
	if t.Images != nil {
		t.Images.SizeChanged()
	}
	return true
}

func (t *TTY) sendSizeQuery() {
	t.Puts("\x1b[18t\x1b[14t")
	t.Flags |= FlagSizeQuery | FlagPixelQuery
	t.startQueries()
}

// QuerySize asks the terminal for its size. The answer is a [SizeEvent].
func (t *TTY) QuerySize() {
	if t.Flags&FlagStarted != 0 && t.isVT100() && t.Flags&(FlagSizeQuery|FlagPixelQuery) == 0 {
		t.sendSizeQuery()
		t.Flags |= FlagSizeApply
	}
}

// QueryClipboard asks the terminal for its clipboard. The answer is a
// [ClipboardEvent] with Paste.
func (t *TTY) QueryClipboard() {
	if t.Flags&FlagStarted == 0 || t.Flags&FlagClipboardQuery != 0 {
		return
	}
	t.putStrings(CapMS, "", "?")
	t.Flags |= FlagClipboardQuery
	t.restart(&t.clipboardTimer, queryTime, func() {
		t.clipboardTimer = nil
		t.Flags &^= FlagClipboardQuery
	})
}

// RequestClipboard asks for the clipboard for a pane, and RequestPalette for
// one of the 256 colours (input_add_request).
func (t *TTY) RequestClipboard() { t.putStrings(CapMS, "", "?") }

// RequestPalette is described at [TTY.RequestClipboard].
func (t *TTY) RequestPalette(index int) { t.Puts("\x1b]4;" + strconv.Itoa(index) + ";?\x1b\\") }

// Output returns the output that waits. It is good until the next call.
func (t *TTY) Output() []byte { return t.out[t.sent:] }

// Sent says that n bytes of the output are sent, or with a negative n that this
// failed. When there is more, the host hears of it again.
func (t *TTY) Sent(n int) {
	t.waiting = false
	if n < 0 || t.Flags&FlagStarted == 0 {
		return
	}
	n = min(n, len(t.out)-t.sent)
	if t.sent += n; t.sent == len(t.out) {
		t.out, t.sent = t.out[:0], 0
	} else if t.sent > 1<<16 && t.sent > len(t.out)/2 {
		t.out = slices.Delete(t.out, 0, t.sent)
		t.sent = 0
	}
	if t.redraw > 0 {
		t.redraw -= min(n, t.redraw)
	} else if t.checkBlock(false) {
		return
	}
	if len(t.Output()) != 0 {
		t.waiting = true
		t.host.OutputReady()
	}
}

// checkBlock drops the output when the terminal is too slow for it. It reports
// whether the output goes away.
func (t *TTY) checkBlock(expired bool) bool {
	size := len(t.Output())
	if size == 0 {
		t.Flags &^= FlagNoBlock
	}
	if t.Flags&(FlagNoBlock|FlagNoBackoff) != 0 || size < 1+t.SX*t.SY*8 || t.redraw > 0 {
		if t.Flags&FlagGrace != 0 {
			t.Flags &^= FlagGrace
			t.stopTimer(&t.blockTimer)
		}
		return false
	}
	if t.Flags&FlagBlock != 0 {
		return true
	}
	if !expired {
		if t.Flags&FlagGrace == 0 {
			t.Flags |= FlagGrace
			t.restart(&t.blockTimer, graceTime, t.expireBlock)
		}
		return false
	}
	t.log("terminal cannot keep up, %d discarded", size)
	t.Flags |= FlagBlock
	t.out, t.sent, t.status = nil, 0, ""
	t.BytesDiscarded += uint64(size)
	t.discarded = 0
	t.restart(&t.blockTimer, blockTime, t.expireBlock)
	return true
}

func (t *TTY) expireBlock() {
	t.blockTimer = nil
	if t.Flags&FlagGrace != 0 {
		t.Flags &^= FlagGrace
		t.checkBlock(true)
		return
	}
	t.host.Redraw()
	t.BytesDiscarded += uint64(t.discarded)
	if t.discarded < 1+t.SX*t.SY/8 {
		t.Flags &^= FlagBlock
		t.Invalidate()
		return
	}
	t.discarded = 0
	t.restart(&t.blockTimer, blockTime, t.expireBlock)
}

// IsBusy reports whether a redraw must wait, because the terminal has output
// from before the current synchronized update or is too slow.
func (t *TTY) IsBusy() bool {
	n := len(t.Output())
	if t.Flags&FlagSyncing != 0 {
		n = min(n, t.syncOffset)
	}
	return n != 0 || t.Flags&FlagBlock != 0
}

// RedrawDone says that the output that waits is a redraw. The terminal does not
// become too slow because of it.
func (t *TTY) RedrawDone() { t.redraw = len(t.Output()) }

// Raw adds to what Stop returns. Images uses it in Free.
func (t *TTY) Raw(s string) { t.raw = append(t.raw, s...) }

func (t *TTY) add(s []byte) {
	if len(s) == 0 {
		return
	}
	if t.Flags&FlagBlock != 0 {
		t.discarded += len(s)
		return
	}
	t.out = append(t.out, s...)
	t.BytesWritten += uint64(len(s))
	if t.Flags&FlagStarted != 0 && !t.waiting {
		t.waiting = true
		t.host.OutputReady()
	}
}

// Puts writes s as it is.
func (t *TTY) Puts(s string) { t.add([]byte(s)) }

// put writes a capability without parameters, and put1 to put3 one with
// numbers. As in C, a negative number writes nothing.
func (t *TTY) put(c Cap) { t.Puts(t.term.String(c)) }

func (t *TTY) put1(c Cap, a int) {
	if a >= 0 {
		t.Puts(t.term.expand1(c, a))
	}
}

func (t *TTY) put2(c Cap, a, b int) {
	switch {
	case a < 0 || b < 0:
	case c == CapCUP:
		t.Puts(t.term.cup(a, b))
	default:
		t.Puts(t.term.Expand(c, a, b))
	}
}

func (t *TTY) putStrings(c Cap, a, b string) { t.Puts(t.term.Expand(c, a, b)) }

// putc writes one character, and follows the cursor.
func (t *TTY) putc(c byte) {
	prints := c >= 0x20 && c != 0x7f
	sx, noWrap := uint32(t.SX), t.term.flags&feature.NoWrap != 0
	if noWrap && prints && t.cy == uint32(t.SY)-1 && t.cx+1 >= sx {
		return
	}
	acs := ""
	if t.cell.Attr&grid.AttrCharset != 0 {
		acs = t.ACS(c)
	}
	if acs != "" {
		t.Puts(acs)
	} else {
		t.add([]byte{c})
	}
	switch {
	case !prints:
	case t.cx >= sx:
		t.cx = 1
		if t.cy != t.rlower {
			t.cy++
		}
		// The place of the cursor after a wrap depends on the terminal.
		if noWrap {
			t.putCursor()
		}
	default:
		t.cx++
	}
}

func (t *TTY) putCursor() { t.put2(CapCUP, int(int32(t.cy)), int(int32(t.cx))) }

// putn writes a text of a number of columns, and follows the cursor.
func (t *TTY) putn(s []byte, width int) {
	sx := uint32(t.SX)
	if t.term.flags&feature.NoWrap != 0 && t.cy == uint32(t.SY)-1 && uint64(t.cx)+uint64(len(s)) >= uint64(sx) {
		// C reads after the end of the text when the cursor is after the last
		// column.
		s = s[:min(uint64(len(s)), uint64(sx-t.cx-1))]
	}
	t.add(s)
	if t.cx += uint32(width); t.cx > sx {
		if t.cx -= sx; t.cx <= sx {
			t.cy++
		} else {
			t.ForgetCursor()
		}
	}
}

// ForgetCursor says that the place of the cursor is not known.
func (t *TTY) ForgetCursor() { t.cx, t.cy = unknown, unknown }

// PutSpaces writes n spaces.
func (t *TTY) PutSpaces(n int) {
	if n == 1 {
		t.putc(' ')
		return
	}
	const most = 500
	spaces := slices.Repeat([]byte{' '}, min(max(n, 0), most))
	for ; n > 0; n -= most {
		t.putn(spaces[:min(n, most)], min(n, most))
	}
}
