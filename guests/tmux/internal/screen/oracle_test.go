package screen

import (
	"encoding/hex"
	"fmt"
	"math/rand/v2"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/xo/hail/guests/tmux/internal/char"
	"github.com/xo/hail/guests/tmux/internal/char/tmuxtest"
	"github.com/xo/hail/guests/tmux/internal/colour"
	"github.com/xo/hail/guests/tmux/internal/grid"
	"github.com/xo/hail/guests/tmux/internal/oracletest"
)

func flag(b bool) int {
	if b {
		return 1
	}
	return 0
}

// walk gives every number of the screen to emit, in the order of
// test/oracle/screen.c. part is called before each part.
func (s *Screen) walk(emit func(...int), part func(string)) {
	p := &s.pending
	emit(s.X, s.Y, s.Upper, s.Lower, int(s.Mode), int(s.DefaultMode), int(s.CursorStyle), int(s.DefaultCursorStyle),
		int(s.DefaultCursorColour), s.savedX, s.savedY, len(s.titles))
	for i := range len(s.Title) {
		emit(int(s.Title[i]))
	}
	emit(int(s.Progress.State), s.Progress.Percent)
	for x := range s.SX() {
		emit(flag(s.HasTab(x)))
	}
	emit(p.start, p.end, p.scrolled)
	if p.scrolled != 0 {
		emit(int(p.scroll), p.upper, p.lower, int(p.bg))
		if p.scroll != scrollUp {
			emit(p.scrollY)
		}
	}
	for y, l := range p.lines {
		part(fmt.Sprintf("/items %d: ", y))
		for i := range l.items {
			it := &l.items[i]
			emit(int(it.kind), it.x, it.used, flag(it.wrapped))
			switch c := &it.cell; it.kind {
			case itemClear:
				emit(int(it.bg))
			case itemText:
				emit(int(c.Attr), int(c.Flags), int(c.FG), int(c.BG), int(c.US), int(c.Link))
				for _, b := range l.text[it.x : it.x+it.used] {
					emit(int(b))
				}
			}
		}
	}
	part("/grid ")
	walkGrid(s.Grid, emit, part)
	part("/saved ")
	if s.saved != nil {
		walkGrid(s.saved, emit, part)
	}
}

func walkGrid(g *grid.Grid, emit func(...int), part func(string)) {
	emit(g.SX, g.SY, g.HSize, g.HScrolled, g.HLimit, flag(g.History), int(g.ScrollAdded), int(g.ScrollCollected),
		int(g.ScrollGeneration), int(g.ResizeGeneration))
	for y := range g.Rows() {
		part(fmt.Sprintf("/%d: ", y))
		l := g.Line(y)
		emit(l.Used(), l.Size(), l.LongAlloc(), int(l.Flags), int(l.OSC133.PromptCol))
		for x := range l.Size() {
			_, extended, _ := l.Peek(x)
			emit(flag(extended) * int(grid.FlagExtended))
			c := g.Cell(x, y)
			emit(int(c.Data.Width))
			for _, b := range c.Data.Bytes[:c.Data.Size] {
				emit(int(b))
			}
			emit(int(c.Attr), int(c.Flags), int(c.FG), int(c.BG), int(c.US), int(c.Link))
		}
	}
}

func (s *Screen) hash() string {
	h := uint64(14695981039346656037)
	s.walk(func(list ...int) {
		for _, v := range list {
			h = (h ^ uint64(uint32(v))) * 1099511628211
		}
	}, func(string) {})
	return fmt.Sprintf("%x", h)
}

func (s *Screen) dump() string {
	var b strings.Builder
	s.walk(func(list ...int) {
		for _, v := range list {
			fmt.Fprintf(&b, "%x ", uint32(v))
		}
	}, func(p string) { b.WriteString(p) })
	return b.String()
}

// host does the same as the functions of test/oracle/screen.c, and writes each
// call to log.
type host struct {
	log strings.Builder

	width, height, xoff, yoff int
	paneX, paneY              int
	// cover is what covers the pane, when it is not empty.
	coverX, coverY, coverW, coverH int

	active, prompt, overlay, noScroll, redraw bool
	clear, alternate                          bool
	trip, dim                                 int
	fg, bg                                    colour.Colour

	moved  bool
	timers [2]bool
	// visit is called for each command.
	visit func(*Command)
}

func (h *host) printf(format string, args ...any) { fmt.Fprintf(&h.log, format, args...) }

func cellText(c *grid.Cell) string {
	return fmt.Sprintf("%x:%d:%d:%d:%d:%d:%d:%d", c.Data.Bytes[:c.Data.Size], c.Data.Width, c.Attr, c.Flags, c.FG, c.BG, c.US, c.Link)
}

func (h *host) Draw(c *Command) {
	if h.visit != nil {
		h.visit(c)
	}
	if c.Op == OpSyncStart {
		h.printf("sync:%d ", flag(c.Sync))
		return
	}
	name := [...]string{
		"", "cell", "cells", "redrawline", "insertcharacter", "deletecharacter", "clearcharacter", "insertline",
		"deleteline", "reverseindex", "scrollup", "scrolldown", "clearendofscreen", "clearstartofscreen",
		"clearscreen", "alignmenttest", "setselection", "rawstring",
	}[c.Op]
	h.printf("%s:%d%d%d%d:%d:%d:%d:%d:%d:%d:%d:%d:%d", name, flag(c.Wrapped), flag(c.Invalidate), flag(c.Obscured),
		flag(c.InvisiblePanes), c.X, c.Y, c.Upper, c.Lower, c.SX, c.SY, c.Style.FG, c.Style.BG, c.Style.Dim)
	switch c.Op {
	case OpRedrawLine, OpInsertCharacter, OpDeleteCharacter, OpClearCharacter, OpInsertLine, OpDeleteLine, OpScrollUp, OpScrollDown:
		h.printf(":n%d", c.N)
	}
	switch c.Op {
	case OpInsertCharacter, OpDeleteCharacter, OpClearCharacter, OpInsertLine, OpDeleteLine, OpReverseIndex, OpScrollUp,
		OpScrollDown, OpClearEndOfScreen, OpClearStartOfScreen, OpClearScreen:
		h.printf(":b%d", c.Background)
	case OpCell, OpCells:
		h.printf(":%s", cellText(c.Cell))
	case OpSetSelection:
		h.printf(":=%x", c.Clipboard)
	}
	switch c.Op {
	case OpCells, OpRawString, OpSetSelection:
		h.printf(":=%x", c.Text)
	}
	h.printf(" ")
	switch c.Op {
	case OpInsertLine, OpDeleteLine, OpReverseIndex, OpScrollUp, OpScrollDown:
		if h.noScroll {
			c.Redraw(c.Upper, c.Lower-c.Upper+1)
		}
	}
	if h.trip > 0 {
		if h.trip--; h.trip == 0 {
			h.redraw = true
		}
	}
}

func (h *host) Style() Style { return Style{FG: h.fg, BG: h.bg, Dim: h.dim} }

func (h *host) Visible(x, y, n int) []Span {
	start, end := max(x+h.xoff, 0), min(x+h.xoff+n, h.width)
	y += h.yoff
	if y < 0 || y >= h.height {
		return nil
	}
	var list []Span
	add := func(from, to int) {
		if from < to {
			list = append(list, Span{from - h.xoff, to - from})
		}
	}
	if h.coverW != 0 && y >= h.coverY && y < h.coverY+h.coverH {
		add(start, min(end, h.coverX))
		add(max(start, h.coverX+h.coverW), end)
	} else {
		add(start, end)
	}
	return list
}

func (h *host) AwaitsRedraw() bool { return h.redraw }
func (h *host) Redraw()            { h.redraw = true }
func (h *host) RedrawScrollbar()   { h.printf("scrollbar ") }

func (h *host) Damage(x, y, sx, sy int) {
	x0, y0 := h.xoff+x, h.yoff+y
	x1, y1 := x0+sx, y0+sy
	x0, y0 = max(x0, 0), max(y0, 0)
	if x1 > x0 && y1 > y0 {
		h.printf("damage:%d:%d:%d:%d ", x0, y0, x1-x0, y1-y0)
	}
}
func (h *host) DamageScroll(x, y, sx, sy int) { h.printf("damagescroll:%d:%d:%d:%d ", x, y, sx, sy) }
func (h *host) IsDamaged() bool               { return false }
func (h *host) IsActive() bool                { return h.active }

func (h *host) IsObscured() bool {
	return h.coverW != 0 && h.coverX < h.xoff+h.paneX && h.coverX+h.coverW > h.xoff &&
		h.coverY < h.yoff+h.paneY && h.coverY+h.coverH > h.yoff ||
		h.xoff < 0 || h.yoff < 0 || h.xoff+h.paneX > h.width || h.yoff+h.paneY > h.height
}
func (h *host) HasPrompt() bool           { return h.prompt }
func (h *host) HasScrollbarOverlay() bool { return h.overlay }
func (h *host) ScrollOnClear() bool       { return h.clear }
func (h *host) AlternateScreen() bool     { return h.alternate }
func (h *host) AlternateChanged(bool)     { h.printf("alternate ") }

func (h *host) CursorMoved() {
	if !h.moved {
		h.moved = true
		h.printf("moved ")
	}
}

func (h *host) StartTimer(t Timer, d time.Duration) {
	h.timers[t] = true
	h.printf("start:%d:%d ", t, d.Milliseconds())
}

func (h *host) StopTimer(t Timer) {
	if h.timers[t] {
		h.timers[t] = false
		h.printf("stop:%d ", t)
	}
}

// driver makes the same random operations for the port and for the program
// test/oracle/screen.c.
type driver struct {
	*rand.Rand
	shared  *Shared
	host    *host
	pane    *Pane
	screens [3]*Screen
	cur     int
	w       *Writer
	cell    grid.Cell
	lines   []string
	got     []string
	// stop is the operation after which the test wants the state, or -1.
	stop  int
	state string
}

func newShared() *Shared {
	return &Shared{Pool: grid.NewPool(char.NewTable(), time.Unix(1000000000, 0)), Links: grid.NewLinkPool()}
}

func newDriver(src rand.Source, stop int) *driver {
	d := &driver{Rand: rand.New(src), shared: newShared(), host: &host{}, stop: stop, cell: grid.DefaultCell()}
	h := d.host
	h.clear, h.alternate, h.active = true, true, true
	h.fg, h.bg = colour.Default, colour.Default
	d.option()
	sx, sy, limit := 2+d.IntN(20), 1+d.IntN(8), 0
	if d.IntN(4) > 0 {
		limit = 1 + d.IntN(20)
	}
	h.paneX, h.paneY = sx, sy
	for i := range d.screens {
		n := limit
		if i == 1 {
			n = 0
		}
		d.screens[i] = d.shared.New(sx, sy, n)
	}
	d.pane = NewPane(d.screens[0], h)
	d.do("new", sx, sy, limit)
	d.window()
	return d
}

func (d *driver) screen() *Screen { return d.screens[d.cur] }

// do adds an operation that the port did.
func (d *driver) do(op string, args ...any) {
	line := op
	for _, a := range args {
		switch a := a.(type) {
		case bool:
			line += fmt.Sprint(" ", flag(a))
		case string:
			line += " =" + hex.EncodeToString([]byte(a))
		case *grid.Cell:
			line += " c" + cellText(a)
		case int, colour.Colour, Mode, BoxLines, ProgressState:
			line += fmt.Sprintf(" %d", a)
		}
	}
	h := d.host
	got := h.log.String()
	h.log.Reset()
	d.lines = append(d.lines, line)
	d.got = append(d.got, fmt.Sprintf("%sredraw:%d %s", got, flag(h.redraw), d.hash()))
	if len(d.lines)-1 == d.stop {
		d.state = d.screen().dump()
	}
}

func (d *driver) hash() string {
	if d.screens[0] == nil {
		return ""
	}
	return d.screen().hash()
}

func (d *driver) one(n int) bool { return d.IntN(n) == 0 }

func (d *driver) option() {
	h := d.host
	d.shared.ExtendedKeysAlways, d.shared.VariationWide = d.one(4), d.one(2)
	h.clear, h.alternate = d.one(2), !d.one(5)
	wide, cluster := d.one(5), d.IntN(3)
	d.shared.Pool.Chars.Configure(char.Settings{AmbiguousWide: wide, Cluster: char.ClusterWidth(cluster)})
	if d.pane != nil {
		d.do("option", d.shared.ExtendedKeysAlways, d.shared.VariationWide, h.clear, h.alternate, wide, cluster)
	} else {
		d.lines = append(d.lines, fmt.Sprintf("option %d %d %d %d %d %d", flag(d.shared.ExtendedKeysAlways),
			flag(d.shared.VariationWide), flag(h.clear), flag(h.alternate), flag(wide), cluster))
		d.got = append(d.got, "")
	}
}

func (d *driver) window() {
	h := d.host
	h.xoff, h.yoff = 0, 0
	h.width, h.height = h.paneX, h.paneY
	if d.one(3) {
		h.xoff, h.yoff = d.IntN(6)-2, d.IntN(4)-1
		h.width, h.height = max(1, h.paneX+d.IntN(9)-3), max(1, h.paneY+d.IntN(5)-1)
	}
	d.do("window", h.width, h.height, h.xoff, h.yoff)
	h.coverW = 0
	if d.one(3) {
		h.coverX, h.coverY, h.coverW, h.coverH = d.IntN(h.width+1), d.IntN(h.height+1), 1+d.IntN(8), 1+d.IntN(3)
	}
	d.do("cover", h.coverX, h.coverY, h.coverW, h.coverH)
}

func (d *driver) hostState() {
	h := d.host
	h.active, h.prompt, h.overlay, h.noScroll, h.redraw = !d.one(4), d.one(8), d.one(8), d.one(4), d.one(10)
	h.trip, h.fg, h.bg, h.dim = 0, colour.Default, colour.Default, 0
	if d.one(8) {
		h.trip = 1 + d.IntN(5)
	}
	if d.one(3) {
		h.fg, h.bg, h.dim = d.colour(), d.colour(), d.IntN(100)
	}
	d.do("state", h.active, h.prompt, h.overlay, h.noScroll, h.redraw, h.trip, h.fg, h.bg, h.dim)
}

func (d *driver) colour() colour.Colour {
	switch d.IntN(10) {
	case 0:
		return colour.Colour(d.IntN(8))
	case 1:
		return colour.Colour(d.IntN(3)) | colour.Flag256
	case 2:
		return colour.RGB(1, uint8(d.IntN(2)), 3)
	case 3:
		return colour.Terminal
	}
	return colour.Default
}

// style changes the cell that the texts use.
func (d *driver) style() {
	c := grid.DefaultCell()
	if d.one(2) {
		c.FG, c.BG = d.colour(), d.colour()
	}
	if d.one(5) {
		c.US = d.colour()
	}
	if d.one(3) {
		c.Attr = grid.Attr(1 << d.IntN(15))
	}
	if d.one(8) {
		c.Link = uint32(d.IntN(3))
	}
	if d.one(20) {
		c.Flags = []grid.CellFlags{grid.FlagSelected, grid.FlagNoPalette, grid.FlagNoErase, grid.FlagPadding}[d.IntN(4)]
	}
	d.cell = c
}

// The characters combine with each other in every way that tmux knows.
var characters = []string{
	"a", "b", "a", "é", "世", "界", "\u0301", "\u200d", "\ufe0f", "👍", "🏽", "🇩", "🇪", "❤", "\u3164", "\u1100",
	"\u1161", "\u11a8", "☺", "क", "\u094d", "ष", "👩", "💻", "─", "\u200b", "가",
}

func (d *driver) character() grid.Cell {
	c := d.cell
	switch n := d.IntN(10); {
	case n < 4:
		c.Data = char.OneByte(byte('a' + d.IntN(3)))
	case n < 9:
		s := characters[d.IntN(len(characters))]
		data, size := d.shared.Pool.Chars.Read(s)
		if size == 0 {
			data = char.OneByte(s[0])
		}
		c.Data = data
	default:
		c.SetTab(1 + d.IntN(8))
	}
	return c
}

func (d *driver) text() string {
	var b strings.Builder
	for range d.IntN(12) {
		switch d.IntN(12) {
		case 0:
			b.WriteByte("\n\t\x01\x7f\x05"[d.IntN(5)])
		case 1:
			b.WriteString([]string{"\xff", "\xe4\xb8", "\xc3", "\xe4a"}[d.IntN(4)])
		case 2, 3, 4:
			b.WriteString(characters[d.IntN(len(characters))])
		case 5, 6:
			b.WriteByte(' ')
		default:
			b.WriteByte(byte('a' + d.IntN(4)))
		}
	}
	return b.String()
}

func (d *driver) answer(format string, args ...any) { d.host.printf(format+" ", args...) }

// outside does an operation while no writer is open.
func (d *driver) outside() {
	s, h, p := d.screen(), d.host, d.pane
	sx, sy := s.SX(), s.SY()
	switch d.IntN(30) {
	case 0:
		d.window()
	case 1, 2:
		d.hostState()
	case 3:
		if d.one(4) {
			d.option()
		}
	case 4:
		shown := d.one(2)
		p.Shown = p.Base
		if shown {
			p.Shown = d.screens[1]
		}
		d.do("shown", shown)
	case 5, 6:
		t := d.IntN(3)
		if t == 2 {
			h.moved = false
		} else if h.timers[t] {
			h.timers[t] = false
			p.Expire(Timer(t))
		}
		d.do("expire", t)
	case 7, 8:
		p.StartSync()
		d.do("startsync")
	case 9:
		p.StopSync()
		d.do("stopsync")
	case 10:
		p.FlushBatch()
		d.do("flushbatch")
	case 11:
		p.ClearPending()
		d.do("clearpending")
	case 12, 13:
		if d.one(2) {
			sx = 2 + d.IntN(20)
		}
		if d.one(2) {
			sy = 1 + d.IntN(8)
		}
		reflow, eat, cursor := d.one(2), d.one(2), d.one(2)
		for _, s := range d.screens {
			s.ResizeCursor(sx, sy, reflow, eat, cursor)
		}
		h.paneX, h.paneY = sx, sy
		d.do("resize", sx, sy, reflow, eat, cursor)
	case 14, 15:
		sel := Selection{StartX: d.IntN(sx), StartY: d.IntN(sy), EndX: d.IntN(sx + 1), EndY: d.IntN(sy), Rectangle: d.one(2), Emacs: d.one(2)}
		d.style()
		sel.Cell = d.cell
		clip, offset := 0, 0
		if d.one(3) {
			clip, offset = d.IntN(4), d.IntN(4)
		}
		s.SetSelection(sel)
		s.SetSelectionOffset(clip, offset)
		d.do("select", sel.StartX, sel.StartY, sel.EndX, sel.EndY, sel.Rectangle, sel.Emacs, clip, offset, &sel.Cell)
	case 16:
		s.HideSelection()
		d.do("hide")
	case 17, 18, 19:
		s.ClearSelection()
		d.do("unselect")
	case 20:
		if d.one(5) {
			s.Reinit()
			d.do("reinit")
		}
	case 21:
		title, untrusted := d.text()+[]string{"", "#(x)", "\\", "##(", "\r"}[d.IntN(5)], d.one(2)
		d.answer("%d", flag(s.SetTitle(title, untrusted)))
		d.do("title", untrusted, title)
	case 22:
		s.PushTitle()
		d.do("push")
	case 23:
		s.PopTitle()
		d.do("pop")
	case 24:
		x, on := d.IntN(sx), d.one(2)
		s.SetTab(x, on)
		d.do("tab", x, on)
	case 25:
		style, option, copyStyle, isCopy := d.IntN(9), d.IntN(7), d.IntN(8), d.one(2)
		s.SetCursorStyle(style)
		s.SetDefaultCursor(option, colour.None)
		if isCopy {
			s.SetCopyCursor(copyStyle, nil)
		}
		d.do("cursorstyle", style, option, copyStyle, isCopy)
	case 26:
		state, n := ProgressState(d.IntN(5)), d.IntN(100)-10
		s.SetProgress(state, n)
		d.do("progress", state, n)
	case 27:
		l := s.Grid.Line(s.Grid.HSize + s.Y)
		l.Flags |= grid.LineStartPrompt
		l.OSC133.PromptCol = uint16(s.X)
		d.do("mark", s.X)
	case 28:
		m := Mode(d.Uint32()) & (1<<21 - 1)
		d.answer("%s", m)
		d.do("mode", m)
	case 29:
		text := d.text()
		d.answer("%d", d.shared.TextWidth(text))
		d.do("strlen", text)
	}
}

func (d *driver) start() {
	d.cur = [...]int{0, 0, 0, 0, 1, 2}[d.IntN(6)]
	d.do("screen", d.cur)
	s, input := d.screen(), !d.one(3)
	switch {
	case d.cur != 2 && !d.one(6):
		d.w = d.pane.Writer(s)
		d.w.Input = input
		d.do("start", input)
	default:
		d.w = NewWriter(s)
		d.w.Input = input
		d.do("plain", input)
	}
}

// count returns a count for an operation, which is sometimes too large.
func (d *driver) count() int {
	if d.one(12) {
		return 1000
	}
	return d.IntN(6)
}

func (d *driver) add() {
	w := d.w
	switch d.IntN(4) {
	case 0:
		c := d.character()
		w.Add(&c)
		d.do("add", &c)
	default:
		text := strings.Repeat("abc", d.IntN(8))
		if d.one(5) {
			text += "\x01x"
		}
		n := w.AddText(&d.cell, []byte(text))
		d.answer("%d", n)
		d.do("addtext", &d.cell, text)
		if n == 0 {
			c := d.cell
			c.Data = char.OneByte('z')
			w.Add(&c)
			d.do("add", &c)
		}
	}
}

func (d *driver) step() {
	if d.w == nil {
		if d.one(2) {
			d.start()
		} else {
			d.outside()
		}
		return
	}
	w := d.w
	if d.one(3) {
		d.add()
		return
	}
	// The parser ends the text before anything else.
	w.End()
	d.do("end")
	if d.one(10) {
		w.Stop()
		d.w = nil
		d.do("stop")
		return
	}
	switch d.IntN(4) {
	case 0:
		d.style()
	case 1:
		d.draw()
	case 2:
		d.move()
	case 3:
		d.erase()
	}
}

// move does an operation that moves the cursor or changes a mode.
func (d *driver) move() {
	w, s := d.w, d.screen()
	n := d.count()
	switch d.IntN(16) {
	case 0:
		w.CursorUp(n)
		d.do("up", n)
	case 1:
		w.CursorDown(n)
		d.do("down", n)
	case 2:
		w.CursorRight(n)
		d.do("right", n)
	case 3:
		w.CursorLeft(n)
		d.do("left", n)
	case 4:
		w.Backspace()
		d.do("backspace")
	case 5, 6, 7:
		x, y, origin := d.IntN(s.SX()+2)-1, d.IntN(s.SY()+2)-1, d.one(2)
		w.MoveCursor(x, y, origin)
		d.do("move", x, y, origin)
	case 8:
		w.CarriageReturn()
		d.do("return")
	case 9:
		upper, lower := d.IntN(s.SY()), d.IntN(s.SY()+1)
		w.SetScrollRegion(upper, lower)
		d.do("region", upper, lower)
	case 10, 11:
		m := []Mode{ModeInsert, ModeWrap, ModeOrigin, ModeCRLF}[d.IntN(4)]
		if d.one(2) {
			w.SetMode(m)
			d.do("setmode", m)
		} else {
			w.ClearMode(m)
			d.do("clearmode", m)
		}
	case 12:
		w.SetMode(ModeWrap)
		d.do("setmode", ModeWrap)
		w.ClearMode(ModeInsert)
		d.do("clearmode", ModeInsert)
	case 13:
		w.EndSync()
		d.do("endsync")
	case 14:
		d.pane.StartSync()
		d.do("startsync")
	case 15:
		cursor := d.one(2)
		if d.one(2) {
			w.AlternateOn(&d.cell, cursor)
			d.do("alternateon", &d.cell, cursor)
		} else {
			c := grid.DefaultCell()
			w.AlternateOff(&c, cursor)
			d.answer("%s", cellText(&c))
			d.do("alternateoff", cursor)
		}
	}
}

func (d *driver) erase() {
	w, n, bg := d.w, d.count(), d.colour()
	list := []struct {
		name string
		f    func(int, colour.Colour)
	}{
		{"insertcharacter", w.InsertCharacter},
		{"deletecharacter", w.DeleteCharacter},
		{"clearcharacter", w.ClearCharacter},
		{"insertline", w.InsertLine},
		{"deleteline", w.DeleteLine},
		{"insertline", w.InsertLine},
		{"deleteline", w.DeleteLine},
		{"scrollup", w.ScrollUp},
		{"scrolldown", w.ScrollDown},
	}
	short := []struct {
		name string
		f    func(colour.Colour)
	}{
		{"clearline", w.ClearLine},
		{"clearendofline", w.ClearEndOfLine},
		{"clearstartofline", w.ClearStartOfLine},
		{"reverseindex", w.ReverseIndex},
		{"clearendofscreen", w.ClearEndOfScreen},
		{"clearstartofscreen", w.ClearStartOfScreen},
		{"clearscreen", w.ClearScreen},
	}
	switch i := d.IntN(len(list) + len(short) + 6); {
	case i < len(list):
		list[i].f(n, bg)
		d.do(list[i].name, n, bg)
	case i < len(list)+len(short):
		e := short[i-len(list)]
		e.f(bg)
		d.do(e.name, bg)
	case i == len(list)+len(short) && d.one(4):
		w.Reset()
		d.do("reset")
	case i == len(list)+len(short)+1 && d.one(3):
		w.ClearHistory()
		d.do("clearhistory")
	default:
		wrapped := d.one(4)
		w.Linefeed(wrapped, bg)
		d.do("linefeed", wrapped, bg)
	}
}

// draw does an operation that writes cells.
func (d *driver) draw() {
	w, s := d.w, d.screen()
	sx, sy := s.SX(), s.SY()
	c := &d.cell
	switch d.IntN(14) {
	case 0, 1, 2, 3, 4:
		c := d.character()
		w.Cell(&c)
		d.do("cell", &c)
	case 5:
		limit, text := d.IntN(sx+1)-1, d.text()
		w.PutsLimit(limit, c, text)
		d.do("puts", limit, c, text)
	case 6:
		w.MoveCursor(0, d.IntN(sy), false)
		d.do("move", s.X, s.Y, false)
		width, lines, more, text := 2+d.IntN(sx-1), 1+d.IntN(sy-s.Y), d.one(2), d.text()
		d.answer("%d", flag(w.Text(0, width, lines, more, c, text)))
		d.do("text", 0, width, lines, more, c, text)
	case 7, 8:
		from := d.IntN(3)
		src := d.screens[from]
		w.MoveCursor(d.IntN(sx), d.IntN(sy), false)
		d.do("move", s.X, s.Y, false)
		nx, ny := 1+d.IntN(sx-s.X), 1+d.IntN(sy-s.Y)
		if d.one(3) {
			w.Preview(src, nx, ny)
			d.do("preview", from, nx, ny)
			return
		}
		x, y := d.IntN(sx), d.IntN(src.Grid.Rows())
		w.Copy(src, x, y, nx, ny)
		d.do("copy", from, x, y, nx, ny)
	case 9:
		d.lineOrBox(c)
	case 10:
		w.AlignmentTest()
		d.do("alignment")
	case 11:
		w.FullRedraw()
		d.do("fullredraw")
	case 12:
		w.Flush()
		d.do("flush")
	case 13:
		text, invisible := d.text(), d.one(2)
		if d.one(2) {
			w.SetSelection("p", []byte(text))
			d.do("setselection", text)
			return
		}
		w.RawString([]byte(text), invisible)
		d.do("rawstring", invisible, text)
	}
}

func (d *driver) lineOrBox(c *grid.Cell) {
	w, s := d.w, d.screen()
	lines, a, b := BoxLines(d.IntN(8)-1), d.one(2), d.one(2)
	switch d.IntN(4) {
	case 0:
		n := 2 + d.IntN(s.SX())
		w.HLine(n, a, b, lines, c)
		d.do("hline", n, a, b, lines, c)
	case 1:
		n := 2 + d.IntN(s.SY())
		w.VLine(n, a, b, nil)
		d.do("vline", n, a, b)
	case 2:
		nx, ny, title := 2+d.IntN(s.SX()), 2+d.IntN(s.SY()), []string{"", "abc"}[d.IntN(2)]
		w.Box(nx, ny, lines, c, title)
		d.do("box", nx, ny, lines, c, title)
	case 3:
		m := Menu{Title: "title", Items: []MenuItem{{Name: "one"}, {Name: "-off", Separator: a}, {Name: "thé"}}, Width: 5, ItemWidth: 3}
		choice := d.IntN(4) - 1
		border := grid.DefaultCell()
		border.FG = d.colour()
		w.Menu(&m, choice, &MenuStyle{Lines: lines, Item: *c, Border: border, Choice: d.screen().savedCell})
		d.do("menu", choice, lines, 5, 3, a, c, &border, &d.screen().savedCell)
	}
}

func runs() (seeds, steps int) {
	if n, err := strconv.Atoi(os.Getenv("SCREEN_SEEDS")); err == nil {
		return n, 400
	}
	if testing.Short() {
		return 100, 300
	}
	return 600, 400
}

func TestScreensAgreeWithC(t *testing.T) {
	t.Parallel()
	bin := tmuxtest.Build(t, "screen")
	seeds, steps := runs()
	first, _ := strconv.Atoi(os.Getenv("SCREEN_FIRST"))
	bad, total := 0, 0
	var lines, got []string
	var ends []int
	for seed := first; seed < first+seeds; seed++ {
		d := newDriver(rand.NewPCG(uint64(seed), 1), -1)
		for len(d.lines) < steps {
			d.step()
		}
		lines, got = append(lines, d.lines...), append(got, d.got...)
		ends = append(ends, len(lines))
		total += len(d.lines)
	}
	want := oracletest.Ask(t, bin, nil, lines)
	from := 0
	for i, end := range ends {
		for n := from; n < end; n++ {
			if want[n] == got[n] || strings.HasPrefix(lines[n], "option") && got[n] == "" {
				continue
			}
			bad++
			if bad <= 5 {
				explain(t, bin, uint64(first+i), n-from, want[n], got[n])
			}
			break
		}
		from = end
	}
	if bad > 0 {
		t.Errorf("%d of %d seeds differ", bad, seeds)
	}
	t.Logf("%d operations", total)
}

// explain shows the first difference of a run.
func explain(t *testing.T, bin string, seed uint64, i int, want, got string) {
	t.Helper()
	d := newDriver(rand.NewPCG(seed, 1), i)
	for len(d.lines) <= i {
		d.step()
	}
	t.Errorf("seed %d, operation %d, %s:\nexpected: %s\n     got: %s", seed, i, d.lines[i], want, got)
	t.Logf("the operations before:\n%s", strings.Join(d.lines[max(i-12, 0):i], "\n"))
	answers := oracletest.Ask(t, bin, nil, append(append([]string{}, d.lines[:i+1]...), "dump"))
	a, b := strings.Split(answers[i+1], "/"), strings.Split(d.state, "/")
	for n := range min(len(a), len(b)) {
		if a[n] != b[n] {
			t.Logf("expected %s\n     got %s", a[n], b[n])
		}
	}
}
