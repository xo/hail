package btop

import (
	"math"
	"strconv"
	"strings"
)

// rect is a part of the screen.
type rect struct {
	x, y, w, h int
}

// The least size of each box, as in btop.
const (
	cpuMinW, cpuMinH   = 60, 8
	memMinW, memMinH   = 36, 10
	netMinW, netMinH   = 36, 6
	procMinW, procMinH = 44, 16
)

// layout holds the places of the boxes. A box that does not show has no
// width.
type layout struct {
	cpu, mem, net, proc rect
}

// needs returns the least size of the screen for the boxes that show.
func (u *ui) needs() (w, h int) {
	var left, right int
	if u.cfg.shown("mem") {
		w, left = memMinW, memMinH
	}
	if u.cfg.shown("net") {
		w, left = max(w, netMinW), left+netMinH
	}
	if u.cfg.shown("proc") {
		w, right = w+procMinW, procMinH
	}
	h = max(left, right)
	if u.cfg.shown("cpu") {
		w, h = max(w, cpuMinW), h+cpuMinH
	}
	return w, h
}

// place returns the places of the boxes on the screen.
func (u *ui) place() layout {
	const cpuPart, netPart, leftPart = 32, 30, 45
	var l layout
	cpu, mem, net, proc := u.cfg.shown("cpu"), u.cfg.shown("mem"), u.cfg.shown("net"), u.cfg.shown("proc")
	y, h := 0, u.cv.h
	if cpu {
		l.cpu = rect{0, 0, u.cv.w, u.cv.h}
		if mem || net || proc {
			l.cpu.h = max((u.cv.h*cpuPart+99)/100, cpuMinH)
			h -= l.cpu.h
			if u.cfg.on("cpu_bottom") {
				l.cpu.y = h
			} else {
				y = l.cpu.h
			}
		}
	}
	x, w := 0, u.cv.w
	if proc {
		l.proc = rect{0, y, u.cv.w, h}
		if mem || net {
			w = int(math.Round(float64(u.cv.w) * leftPart / 100))
			l.proc.x, l.proc.w = w, u.cv.w-w
			if u.cfg.on("proc_left") {
				l.proc.x, x = 0, u.cv.w-w
			}
		}
	}
	netH := h
	if mem {
		netH = 0
		if net {
			netH = max(int(math.Round(float64(u.cv.h)*netPart/100)), netMinH)
		}
		l.mem = rect{x, y, w, h - netH}
	}
	if net {
		l.net = rect{x, y + h - netH, w, netH}
		if mem && u.cfg.on("mem_below_net") {
			l.net.y, l.mem.y = y, y+netH
		}
	}
	return l
}

// The lines of a box. The first four are the corners.
type lines struct {
	topLeft, topRight, bottomLeft, bottomRight rune
}

var (
	roundLines  = lines{'╭', '╮', '╰', '╯'}
	squareLines = lines{'┌', '┐', '└', '┘'}
)

// lines returns the corners of the boxes.
func (u *ui) lines() lines {
	if u.tty || !u.cfg.on("rounded_corners") {
		return squareLines
	}
	return roundLines
}

// one returns the style of the color name of the theme.
func (u *ui) one(name string) style {
	return style{fg: u.theme.one[name]}
}

// title returns the style of titles.
func (u *ui) title() style {
	return style{fg: u.theme.one["title"], attr: bold}
}

// box draws the border of r in the style st, clears what is inside, and
// writes the title.
func (u *ui) box(r rect, st style, title string) {
	c, l := &u.cv, u.lines()
	for y := r.y; y < r.y+r.h; y++ {
		for x := r.x; x < r.x+r.w; x++ {
			switch {
			case y == r.y || y == r.y+r.h-1:
				c.set(x, y, '─', st)
			case x == r.x || x == r.x+r.w-1:
				c.set(x, y, '│', st)
			default:
				c.set(x, y, ' ', c.base)
			}
		}
	}
	c.set(r.x, r.y, l.topLeft, st)
	c.set(r.x+r.w-1, r.y, l.topRight, st)
	c.set(r.x, r.y+r.h-1, l.bottomLeft, st)
	c.set(r.x+r.w-1, r.y+r.h-1, l.bottomRight, st)
	if title != "" {
		u.tag(r.x+2, r.y, false, st, tag{text: title, hot: -1})
	}
}

// tag is a word in the border of a box.
type tag struct {
	text string
	// hot is the column of the letter that is the key, or -1.
	hot int
	// key is what a click on the word gives.
	key string
	// off says that the word does nothing now.
	off bool
}

// width returns the columns of the tag in the border.
func (t tag) width() int {
	return width(t.text) + 2
}

// tag writes t in a border whose style is st, from the column x on, and
// returns the column after it.
func (u *ui) tag(x, y int, bottom bool, st style, t tag) int {
	open, end := '┐', '┌'
	if bottom {
		open, end = '┘', '└'
	}
	c := &u.cv
	c.set(x, y, open, st)
	text := u.title()
	if t.off {
		text = u.one("inactive_fg")
	}
	w := width(t.text)
	c.put(x+1, y, w, t.text, text)
	if t.hot >= 0 && !t.off {
		c.put(x+1+t.hot, y, 1, string([]rune(t.text)[t.hot]), style{fg: u.theme.one["hi_fg"], attr: bold})
	}
	c.set(x+1+w, y, end, st)
	if t.key != "" {
		c.zone(x+1, y, w, 1, t.key)
	}
	return x + w + 2
}

// tagsRight writes the tags that fit between the columns from and to, up to
// the column to, and returns the column where they start. The last tags are
// the most important.
func (u *ui) tagsRight(from, to, y int, bottom bool, st style, tags ...tag) int {
	x := to
	for i := len(tags) - 1; i >= 0; i-- {
		w := tags[i].width()
		if x-w < from {
			break
		}
		x -= w
		u.tag(x, y, bottom, st, tags[i])
	}
	return x
}

// tagsLeft writes the tags that fit from the column from on, and returns the
// column after them.
func (u *ui) tagsLeft(from, to, y int, bottom bool, st style, tags ...tag) int {
	for _, t := range tags {
		if from+t.width() > to {
			break
		}
		from = u.tag(from, y, bottom, st, t)
	}
	return from
}

// number returns the number of a box as its title shows it.
func (u *ui) number(n int) string {
	if u.tty {
		return strconv.Itoa(n)
	}
	return string([]rune("¹²³⁴")[n-1])
}

// boxTitle returns the title of the box name with the number n.
func (u *ui) boxTitle(n int, name string) tag {
	return tag{text: u.number(n) + name, hot: 0, key: strconv.Itoa(n)}
}

// drawBoxes draws the frame, without the menus.
func (u *ui) drawBoxes() {
	c := &u.cv
	if len(strings.Fields(u.cfg.text("shown_boxes"))) == 0 || !(u.cfg.shown("cpu") || u.cfg.shown("mem") || u.cfg.shown("net") || u.cfg.shown("proc")) {
		u.centered([]string{"No boxes shown!", "", "Press 1, 2, 3 or 4 to show", "cpu, mem, net or proc.", "", "Esc shows the menu, and q quits."})
		return
	}
	if w, h := u.needs(); c.w < w || c.h < h {
		u.centered([]string{
			"Terminal size too small:", "Width = " + strconv.Itoa(c.w) + " Height = " + strconv.Itoa(c.h), "",
			"Needed for the boxes:", "Width = " + strconv.Itoa(w) + " Height = " + strconv.Itoa(h),
		})
		return
	}
	l := u.place()
	u.at = l
	if l.cpu.w > 0 {
		u.drawCPU(l.cpu)
	}
	if l.mem.w > 0 {
		u.drawMem(l.mem)
	}
	if l.net.w > 0 {
		u.drawNet(l.net)
	}
	if l.proc.w > 0 {
		u.drawProc(l.proc)
	}
}

// centered writes the lines in the middle of the screen.
func (u *ui) centered(text []string) {
	y := max((u.cv.h-len(text))/2, 0)
	for i, s := range text {
		st := u.title()
		if i > 0 {
			st = u.one("main_fg")
		}
		u.cv.put(max((u.cv.w-width(s))/2, 0), y+i, u.cv.w, s, st)
	}
}

// right writes s so that it ends before the column end.
func (u *ui) right(end, y int, s string, st style) {
	w := width(s)
	u.cv.put(end-w, y, w, s, st)
}

// cut returns the start of s in at most w columns, padded to w columns.
func cut(s string, w int) string {
	if n := width(s); n <= w {
		return s + strings.Repeat(" ", w-n)
	}
	n := 0
	for i, r := range s {
		k := width(string(r))
		if n+k > w {
			return s[:i] + strings.Repeat(" ", w-n)
		}
		n += k
	}
	return s
}
