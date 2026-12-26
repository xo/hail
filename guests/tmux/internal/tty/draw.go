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

// This file translates the commands of tty.c of tmux that draw a change of a
// pane, and the offset of the window on the client (D107).

package tty

import (
	"fmt"

	"github.com/xo/hail/guests/tmux/internal/char"
	"github.com/xo/hail/guests/tmux/internal/colour"
	"github.com/xo/hail/guests/tmux/internal/feature"
	"github.com/xo/hail/guests/tmux/internal/grid"
	"github.com/xo/hail/guests/tmux/internal/screen"
)

// View is the part of a window that a client shows. Bigger says that the window
// is larger than the client.
type View struct {
	X, Y, SX, SY int
	Bigger       bool
}

// Point is a place in a window.
type Point struct{ X, Y int }

// Window is what [TTY.UpdateView] needs of a window.
type Window struct {
	SX, SY int
	// Cursor is the cursor of the active pane, or nil when it does not show.
	Cursor *Point
	// Pan is the place that the user moved the view to, or nil. UpdateView
	// keeps it in the window. The server forgets it when the view is not
	// Bigger.
	Pan *Point
}

// UpdateView finds the part of the window that the client shows. lines and side
// are the rows and the columns that the status takes. It reports whether the
// place or the size changed, and then the server draws the window and the status
// again (tty_update_client_offset).
func (t *TTY) UpdateView(w Window, lines, side int) bool {
	// A status that is larger than the terminal makes a very large number, as
	// in C.
	sx, sy := uint32(t.SX-side), uint32(t.SY-lines)
	wx, wy := uint32(w.SX), uint32(w.SY)
	v := View{SX: int(sx), SY: int(sy), Bigger: true}
	switch {
	case sx >= wx && sy >= wy:
		v = View{SX: w.SX, SY: w.SY}
	case w.Pan != nil:
		w.Pan.X = min(w.Pan.X, max(w.SX-v.SX, 0))
		w.Pan.Y = min(w.Pan.Y, max(w.SY-v.SY, 0))
		v.X, v.Y = w.Pan.X, w.Pan.Y
	case w.Cursor != nil:
		// The cursor is in the middle of the columns, but at the last row.
		x, y := uint32(w.Cursor.X), uint32(w.Cursor.Y)
		v.X = int(follow(x, x-sx/2, sx, wx))
		v.Y = int(follow(y, y-sy+1, sy, wy))
	}
	old := t.View
	t.View = v
	old.Bigger = v.Bigger
	return old != v
}

// follow returns the start of a view of n columns or rows of a window, which
// shows the cursor at c. want is the start where there is enough space.
func follow(c, want, n, window uint32) uint32 {
	switch {
	case c < n || n > window:
		// C tmux shows a place outside of the window when a cursor above it
		// makes c very large, and does not draw all changes there.
		return 0
	case c > window-n:
		return window - n
	}
	return want
}

// Place is where a pane is on a client.
type Place struct {
	// X and Y are the place of the pane in the window. Top and Left are the
	// rows and the columns of the status above and to the left of the window.
	X, Y      int
	Top, Left int
}

// drawing is a command for one terminal. The numbers can overflow, as in C.
type drawing struct {
	*screen.Command
	style Style

	// xoff and yoff are the place of the pane on the terminal, before the
	// offset of the window. rxoff and ryoff are its place in the window.
	xoff, yoff, rxoff, ryoff uint32
	// wox, woy, wsx and wsy are the part of the window that shows.
	wox, woy, wsx, wsy uint32
	bigger             bool

	sx, sy, x, y, upper, lower, n uint32
}

// Draw draws a change of a pane. The server calls it for each client that shows
// the pane.
func (t *TTY) Draw(c *screen.Command, p Place) {
	if t.term == nil {
		return
	}
	d := &drawing{
		Command: c,
		style:   Style{Style: c.Style},
		xoff:    uint32(p.X + p.Left), yoff: uint32(p.Y + p.Top),
		rxoff: uint32(p.X), ryoff: uint32(p.Y),
		wox: uint32(t.View.X), woy: uint32(t.View.Y),
		wsx: uint32(t.View.SX), wsy: uint32(t.View.SY),
		bigger: t.View.Bigger,
		sx:     uint32(c.SX), sy: uint32(c.SY), x: uint32(c.X), y: uint32(c.Y),
		upper: uint32(c.Upper), lower: uint32(c.Lower), n: uint32(c.N),
	}
	if c.Screen != nil {
		d.style.Links = c.Screen.Links
	}
	switch c.Op {
	case screen.OpSyncStart:
		if c.Sync {
			t.SyncStart()
		}
	case screen.OpCell:
		t.drawCell(d)
	case screen.OpCells:
		t.drawCells(d)
	case screen.OpRedrawLine:
		if i, x, y, n, ok := d.clampLine(d.x, d.y, d.n); ok {
			t.DrawLine(d.Screen, int(d.x+i), int(d.y), int(n), int(x), int(y), &d.style)
		}
	case screen.OpInsertCharacter:
		t.moveCharacters(d, CapICH, CapICH1)
	case screen.OpDeleteCharacter:
		t.moveCharacters(d, CapDCH, CapDCH1)
	case screen.OpClearCharacter:
		t.clearPaneLine(d, d.x, d.y, d.n)
	case screen.OpInsertLine:
		t.moveLines(d, CapIL, CapIL1)
	case screen.OpDeleteLine:
		t.moveLines(d, CapDL, CapDL1)
	case screen.OpReverseIndex:
		if d.y == d.upper {
			t.scrollDown(d, true)
		}
	case screen.OpScrollUp:
		t.scrollUp(d)
	case screen.OpScrollDown:
		t.scrollDown(d, false)
	case screen.OpClearEndOfScreen:
		t.startClear(d)
		t.clearPaneArea(d, 0, d.y+1, d.sx, d.sy-d.y-1)
		t.clearPaneLine(d, d.x, d.y, d.sx-d.x)
	case screen.OpClearStartOfScreen:
		t.startClear(d)
		t.clearPaneArea(d, 0, 0, d.sx, d.y)
		t.clearPaneLine(d, 0, d.y, d.x+1)
	case screen.OpClearScreen:
		t.startClear(d)
		t.clearPaneArea(d, 0, 0, d.sx, d.sy)
	case screen.OpAlignmentTest:
		t.drawAlignmentTest(d)
	case screen.OpSetSelection:
		t.SetSelection(c.Clipboard, c.Text)
	case screen.OpRawString:
		t.PassThrough(c.Text)
	}
}

// PassThrough sends s, after which the state of the terminal is not known. The
// output does not go away when the terminal is slow.
func (t *TTY) PassThrough(s []byte) {
	t.Flags |= FlagNoBlock
	t.add(s)
	t.Invalidate()
}

// isFullWidth reports whether the pane is as wide as the terminal.
func (t *TTY) isFullWidth(d *drawing) bool { return d.xoff == 0 && d.sx >= uint32(t.SX) }

// needsFakeBCE reports whether an erase must write spaces, because the terminal
// does not erase with the colour of the background (tty_fake_bce).
func (t *TTY) needsFakeBCE(style *Style, bg colour.Colour) bool {
	return !t.term.Flag(CapBCE) && (!bg.IsDefault() || !style.BG.IsDefault())
}

// isVisible reports whether a part of an area of the pane shows.
func (d *drawing) isVisible(x, y, nx, ny uint32) bool {
	if !d.bigger {
		return true
	}
	x += d.rxoff
	y += d.ryoff
	return x+nx > d.wox && x < d.wox+d.wsx && y+ny > d.woy && y < d.woy+d.wsy
}

// clamp cuts n columns from x to those that show. off is the place of the pane
// on the terminal, roff its place in the window, and wo and ws the part of the
// window that shows. It returns how much it cut at the start, the place on the
// terminal and the new size. The same goes for rows.
func clamp(x, n, off, roff, wo, ws uint32) (cut, at, size uint32) {
	from := roff + x
	switch {
	case from >= wo && from+n <= wo+ws:
		return 0, off + x - wo, n
	case from < wo && from+n > wo+ws:
		return wo - from, off - roff, ws
	case from < wo:
		return wo - from, off - roff, n - (wo - from)
	}
	return 0, off + x - wo, wo + ws - from
}

// clampLine cuts a part of a line of the pane to what shows. i is the number of
// columns that go away at the start, and x and y the place on the terminal.
func (d *drawing) clampLine(px, py, nx uint32) (i, x, y, n uint32, ok bool) {
	if !d.isVisible(px, py, nx, 1) {
		return 0, 0, 0, 0, false
	}
	// C compares with a sign here, for a pane that starts before the window.
	from := int32(d.rxoff + px)
	left := from < int32(d.wox)
	right := uint32(from)+nx > d.wox+d.wsx
	switch {
	case !left && !right:
		x, n = d.xoff+px-d.wox, nx
	case left && right:
		i, x, n = d.wox-uint32(from), d.xoff-d.rxoff, d.wsx
	case left:
		i, x = d.wox-uint32(from), d.xoff-d.rxoff
		n = nx - i
	default:
		x, n = d.xoff+px-d.wox, d.wox+d.wsx-uint32(from)
	}
	// C tmux ends here with an error when n is larger than nx.
	return i, x, d.yoff + py - d.woy, n, n <= nx
}

// drawPaneLine draws a line of the pane again.
func (t *TTY) drawPaneLine(d *drawing, y uint32) {
	if !d.bigger {
		t.DrawLine(d.Screen, 0, int(y), int(d.sx), int(d.xoff), int(d.yoff+y), &d.style)
		return
	}
	if i, x, ty, n, ok := d.clampLine(0, y, d.sx); ok {
		t.DrawLine(d.Screen, int(i), int(y), int(n), int(x), int(ty), &d.style)
	}
}

// drawRegion draws the scroll region again, for a change that the terminal
// cannot do. A large region is drawn later, because more changes often follow.
func (t *TTY) drawRegion(d *drawing) {
	if d.lower-d.upper >= d.sy/2 || d.Obscured {
		d.Redraw(int(d.upper), int(d.lower-d.upper+1))
		return
	}
	for y := d.upper; y <= d.lower; y++ {
		t.drawPaneLine(d, y)
	}
}

// DefaultAttributes sets the default style with the background bg.
func (t *TTY) DefaultAttributes(bg colour.Colour, style *Style) {
	c := grid.DefaultCell()
	c.BG = bg
	t.Attributes(&c, style)
}

// repeat writes a capability with a number, or one without it n times.
func (t *TTY) repeat(many, one Cap, n uint32) {
	if t.term.Has(many) {
		t.put1(many, int(int32(n)))
		return
	}
	for range n {
		t.put(one)
	}
}

func (t *TTY) moveCharacters(d *drawing, many, one Cap) {
	if d.bigger || !t.isFullWidth(d) || t.needsFakeBCE(&d.style, d.Background) || !t.term.Has(many) && !t.term.Has(one) {
		t.drawPaneLine(d, d.y)
		return
	}
	t.DefaultAttributes(d.Background, &d.style)
	t.cursorPane(d, d.x, d.y)
	t.repeat(many, one, d.n)
}

func (t *TTY) moveLines(d *drawing, many, one Cap) {
	if d.bigger || !t.isFullWidth(d) || t.needsFakeBCE(&d.style, d.Background) ||
		!t.term.Has(CapCSR) || !t.term.Has(one) || d.sx == 1 || d.sy == 1 {
		t.drawRegion(d)
		return
	}
	t.DefaultAttributes(d.Background, &d.style)
	t.regionPane(d, d.upper, d.lower)
	t.MarginOff()
	t.cursorPane(d, d.x, d.y)
	t.repeat(many, one, d.n)
	t.ForgetCursor()
}

// startScroll gets the terminal ready to scroll the region of the pane. It
// reports false when the terminal cannot, and draws the region again.
func (t *TTY) startScroll(d *drawing, down bool) bool {
	failed := d.bigger || !t.isFullWidth(d) && !t.hasMargins() || t.needsFakeBCE(&d.style, colour.Default) ||
		!t.term.Has(CapCSR) || down && !t.term.Has(CapRI) && !t.term.Has(CapRIN) || d.sx == 1 || d.sy == 1
	t.host.Scrolled(d.Command, failed)
	if failed {
		t.drawRegion(d)
		return false
	}
	t.DefaultAttributes(d.Background, &d.style)
	t.regionPane(d, d.upper, d.lower)
	t.marginPane(d)
	return true
}

func (t *TTY) scrollImages(d *drawing, n int) {
	if t.Images != nil {
		t.Images.Scroll(int(d.xoff), int(d.yoff+d.upper), int(d.sx), int(d.lower-d.upper+1), n)
	}
}

// scrollDown moves the region down by n lines. With index, it is a reverse
// index, which moves one line.
func (t *TTY) scrollDown(d *drawing, index bool) {
	if !t.startScroll(d, true) {
		return
	}
	t.cursorPane(d, d.x, d.upper)
	n := d.n
	if index {
		n = 1
	}
	if t.term.Has(CapRIN) && (!index || !t.term.Has(CapRI)) {
		t.put1(CapRIN, int(int32(n)))
	} else {
		for range n {
			t.put(CapRI)
		}
	}
	t.scrollImages(d, -int(n))
}

func (t *TTY) scrollUp(d *drawing) {
	if !t.startScroll(d, false) {
		return
	}
	if d.n == 1 || !t.term.Has(CapINDN) {
		// Some terminals add spaces when the cursor is on the right without
		// margins.
		x := uint32(0)
		if t.hasMargins() {
			x = t.rright
		}
		t.cursor(x, t.rlower)
		for range d.n {
			t.putc('\n')
		}
	} else {
		y := t.cy
		if y == unknown {
			y = 0
		}
		t.cursor(0, y)
		t.put1(CapINDN, int(int32(d.n)))
	}
	t.scrollImages(d, int(d.n))
}

// startClear gets the terminal ready to erase a part of the pane.
func (t *TTY) startClear(d *drawing) {
	t.DefaultAttributes(d.Background, &d.style)
	t.regionPane(d, 0, d.sy-1)
	t.MarginOff()
}

// ClearLine erases n columns from x in the row y, with the style of c. With
// wrapped, the line goes on from the one before.
func (t *TTY) ClearLine(c *grid.Cell, x, y, n int, wrapped bool, style *Style) {
	if n == 0 {
		return
	}
	if style == nil {
		s := DefaultStyle()
		style = &s
	}
	t.Attributes(c, style)

	// A sequence keeps the background, but not the other attributes.
	const fewest = 10
	if !wrapped && n >= fewest && t.cell.Attr == 0 && t.cell.Link == 0 && !t.needsFakeBCE(style, c.BG) {
		switch {
		case uint32(x)+uint32(n) >= uint32(t.SX) && t.term.Has(CapEL):
			t.Cursor(x, y)
			t.put(CapEL)
			return
		case x == 0 && t.term.Has(CapEL1):
			t.Cursor(x+n-1, y)
			t.put(CapEL1)
			return
		case t.term.Has(CapECH):
			t.Cursor(x, y)
			t.put1(CapECH, n)
			return
		}
	}
	if x != 0 || !wrapped {
		t.Cursor(x, y)
	}
	t.PutSpaces(n)
}

func (t *TTY) clearPaneLine(d *drawing, x, y, n uint32) {
	if _, x, y, n, ok := d.clampLine(x, y, n); ok {
		c := grid.DefaultCell()
		c.BG = d.Background
		t.ClearLine(&c, int(x), int(y), int(n), false, &d.style)
	}
}

func (t *TTY) clearPaneArea(d *drawing, x, y, nx, ny uint32) {
	if !d.isVisible(x, y, nx, ny) {
		return
	}
	_, tx, tnx := clamp(x, nx, d.xoff, d.rxoff, d.wox, d.wsx)
	_, ty, tny := clamp(y, ny, d.yoff, d.ryoff, d.woy, d.wsy)
	// C tmux ends here with an error.
	if tnx <= nx && tny <= ny {
		t.clearArea(d, tx, ty, tnx, tny)
	}
}

// clearArea erases an area of the terminal with the shortest way that it has.
func (t *TTY) clearArea(d *drawing, x, y, nx, ny uint32) {
	if nx == 0 || ny == 0 {
		return
	}
	if !t.needsFakeBCE(&d.style, d.Background) {
		full := x == 0 && x+nx >= uint32(t.SX)
		canScroll := ny > 2 && t.term.Has(CapCSR) && t.term.Has(CapINDN)
		switch {
		case full && y+ny >= uint32(t.SY) && t.term.Has(CapED):
			t.cursor(0, y)
			t.put(CapED)
			return
		case t.term.flags&feature.RectFill != 0 && !d.Background.IsDefault():
			// This one does not work with the default colour.
			t.Puts(fmt.Sprintf("\x1b[32;%d;%d;%d;%d$x", y+1, x+1, y+ny, x+nx))
			return
		case full && canScroll:
			t.region(y, y+ny-1)
			t.MarginOff()
			t.put1(CapINDN, int(ny))
			return
		case nx > 2 && canScroll && t.hasMargins():
			t.region(y, y+ny-1)
			t.margin(x, x+nx-1)
			t.put1(CapINDN, int(ny))
			return
		}
	}
	c := grid.DefaultCell()
	c.BG = d.Background
	for i := range ny {
		t.ClearLine(&c, int(x), int(y+i), int(nx), false, &d.style)
	}
}

func (t *TTY) drawAlignmentTest(d *drawing) {
	if d.bigger {
		d.Redraw(0, int(d.sy))
		return
	}
	c := grid.DefaultCell()
	t.Attributes(&c, &d.style)
	t.regionPane(d, 0, d.sy-1)
	t.MarginOff()
	for y := range d.sy {
		t.cursorPane(d, 0, y)
		for range d.sx {
			t.putc('E')
		}
	}
}

func (t *TTY) drawCell(d *drawing) {
	if !d.isVisible(d.x, d.y, 1, 1) {
		return
	}
	if d.xoff+d.x-d.wox > uint32(t.SX)-1 && d.y == d.lower && t.isFullWidth(d) {
		t.regionPane(d, d.upper, d.lower)
	}
	t.MarginOff()
	if d.Invalidate {
		t.ForgetCursor()
	}
	if !t.willWrap(d) {
		t.cursorPane(d, d.x, d.y)
	}
	t.DrawCell(d.Cell, &d.style)
	if d.Invalidate {
		t.ForgetCursor()
	}
}

func (t *TTY) drawCells(d *drawing) {
	n := uint32(len(d.Text))
	if !d.isVisible(d.x, d.y, n, 1) {
		return
	}
	if at := d.rxoff + d.x; d.bigger && (at < d.wox || at+n > d.wox+d.wsx) {
		if t.willWrap(d) {
			d.Redraw(int(d.y), 1)
		} else {
			t.drawPaneLine(d, d.y)
		}
		return
	}
	t.MarginOff()
	if !t.willWrap(d) {
		t.cursorPane(d, d.x, d.y)
	}
	t.Attributes(d.Cell, &d.style)
	t.putn(d.Text, len(d.Text))
}

// DrawCell writes a cell at the cursor.
func (t *TTY) DrawCell(c *grid.Cell, style *Style) {
	if t.term.flags&feature.NoWrap != 0 && t.cy == uint32(t.SY)-1 && t.cx == uint32(t.SX)-1 || c.Flags&grid.FlagPadding != 0 {
		return
	}
	shown := t.fitCharacter(c)
	t.Attributes(&shown, style)
	if shown.Data.Size != 1 {
		t.putn(shown.Data.Bytes[:shown.Data.Size], int(shown.Data.Width))
		return
	}
	// This way also draws the characters of the alternative set.
	if b := shown.Data.Bytes[0]; b >= 0x20 && b != 0x7f {
		t.putc(b)
	}
}

// fitCharacter returns c with a character that the terminal can show
// (tty_check_codeset).
func (t *TTY) fitCharacter(c *grid.Cell) grid.Cell {
	fit := *c
	d := &fit.Data
	if d.Size == 1 && d.Bytes[0] < 0x7f || c.Flags&grid.FlagTab != 0 || t.Features.UTF8 {
		return fit
	}
	if acs, ok := fromUTF8[d.String()]; ok && d.Width == 1 {
		*d = char.OneByte(acs)
		fit.Attr |= grid.AttrCharset
		return fit
	}
	d.Size = min(d.Width, uint8(len(d.Bytes)))
	for i := range d.Bytes[:d.Size] {
		d.Bytes[i] = '_'
	}
	return fit
}

// regionPane sets the scroll region to rows of the pane.
func (t *TTY) regionPane(d *drawing, upper, lower uint32) {
	t.region(d.yoff+upper-d.woy, d.yoff+lower-d.woy)
}

// marginPane sets the margins to the columns of the pane that show.
func (t *TTY) marginPane(d *drawing) {
	limit := func(n uint32) uint32 { return uint32(min(max(int32(n), 0), int32(d.wsx))) }
	side := d.xoff - d.rxoff
	t.margin(side+limit(d.rxoff-d.wox), side+limit(d.rxoff+d.sx-1-d.wox))
}

// willWrap reports whether the terminal goes to the place of the command on its
// own with the next character. A program that copies text from the terminal then
// sees one line.
func (t *TTY) willWrap(d *drawing) bool {
	return d.Wrapped && t.isFullWidth(d) && t.term.flags&feature.NoWrap == 0 && d.xoff+d.x == 0 &&
		d.yoff+d.y == t.cy+1 && t.cx >= uint32(t.SX) && t.cy != t.rlower
}

// cursorPane moves the cursor to a place in the pane.
func (t *TTY) cursorPane(d *drawing, x, y uint32) {
	t.cursor(d.xoff+x-d.wox, d.yoff+y-d.woy)
}
