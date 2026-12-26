package btop

import (
	"math"
	"strconv"
	"strings"
)

// memColors names the gradient of each kind of memory.
var memColors = map[string]string{"Used": "used", "Available": "available", "Cached": "cached", "Free": "free"}

// drawMem draws the box mem, with the disks on its right side.
func (u *ui) drawMem(r rect) {
	st := u.one("mem_box")
	u.box(r, st, "")
	u.tag(r.x+2, r.y, false, st, u.boxTitle(2, "mem"))
	m := r
	if u.cfg.on("show_disks") {
		m.w = (r.w-3+1)/2 + 2
		d := rect{r.x + m.w - 1, r.y, r.w - m.w + 1, r.h}
		for y := d.y + 1; y < d.y+d.h-1; y++ {
			u.cv.set(d.x, y, '│', st)
		}
		u.cv.set(d.x, d.y, '┬', st)
		u.cv.set(d.x, d.y+d.h-1, '┴', st)
		u.tagsLeft(d.x+2, d.x+d.w-1, d.y, false, st, tag{text: "disks", hot: 0, key: "d"})
		u.tagsRight(d.x+10, d.x+d.w-2, d.y, false, st, tag{text: "io", hot: 0, key: "i"})
		u.drawDisks(d)
	} else {
		u.tagsRight(r.x+10, r.x+r.w-2, r.y, false, st, tag{text: "disks", hot: 0, key: "d"})
	}
	u.drawMemory(m)
}

// divider draws a line with a name on the left and a value on the right
// across r in the row y.
func (u *ui) divider(r rect, y int, name, value string, mark style) {
	st := u.one("div_line")
	for x := r.x + 1; x < r.x+r.w-1; x++ {
		u.cv.set(x, y, '─', st)
	}
	edge := u.one("mem_box")
	// The disks share a border with the memory, whose lines can meet.
	join := func(x int, side, other rune) {
		if x < u.cv.w && y < u.cv.h && u.cv.cells[y*u.cv.w+x].r == other {
			side = '┼'
		}
		u.cv.set(x, y, side, edge)
	}
	join(r.x, '├', '┤')
	join(r.x+r.w-1, '┤', '├')
	end := r.x + r.w - 2
	vw := width(value)
	if vw > 0 {
		u.cv.put(end-vw, y, vw, strings.ReplaceAll(value, " ", "─"), mark)
	}
	u.cv.put(r.x+2, y, max(end-vw-r.x-3, 0), name, u.title())
}

// drawMemory draws the kinds of memory.
func (u *ui) drawMemory(r rect) {
	m := &u.c.mem
	un := u.units()
	fg := u.one("main_fg")
	inner := r.h - 2
	u.cv.put(r.x+2, r.y+1, r.w-3, "Total:", u.title())
	u.right(r.x+r.w-2, r.y+1, un.size(m.total), fg)
	var items []*memory
	for i := range m.kinds {
		items = append(items, &m.kinds[i])
	}
	swap := -1
	if u.cfg.on("show_swap") && m.swapTotal > 0 && (!u.cfg.on("swap_disk") || !u.cfg.on("show_disks")) && inner >= 8 {
		swap = len(items)
		items = append(items, &m.swap[0], &m.swap[1])
	}
	rest := inner - 1
	if swap >= 0 {
		rest--
	}
	each := min(max(rest/len(items), 1), 12)
	y, bottom := r.y+2, r.y+r.h-1
	for i, it := range items {
		if i == swap && y < bottom {
			u.divider(r, y, "Swap", un.size(m.swapTotal), fg)
			y++
		}
		if y+each > bottom {
			break
		}
		all := m.total
		if swap >= 0 && i >= swap {
			all = m.swapTotal
		}
		u.drawKind(rect{r.x, y, r.w, each}, it, part(it.v, all), un.size(it.v))
		y += each
	}
	if y < bottom && y > r.y+2 && each > 1 {
		u.divider(r, y, "", "", fg)
	}
}

// drawKind draws one kind of memory in the rows of r.
func (u *ui) drawKind(r rect, it *memory, p float64, value string) {
	colors := u.theme.grads[memColors[it.name]]
	pc := strconv.Itoa(int(math.Round(p))) + "%"
	inner := r.w - 2
	st := style{fg: colors.at(int(p))}
	draw := func(x, y, w, h int) {
		if u.cfg.on("mem_graphs") {
			u.cv.graph(x, y, w, h, graph{hist: &it.hist, top: 100, symbols: u.cfg.symbols("mem", u.tty), colors: colors, clear: true})
		} else {
			u.cv.meter(x, y+h/2, w, p, colors, u.theme.one["meter_bg"])
		}
	}
	switch {
	case r.h == 1:
		name := it.name + ":"
		if width(name)+width(value) > inner-2 {
			name = cut(it.name, 5) + ":"
		}
		u.cv.put(r.x+2, r.y, inner-1, name, u.one("main_fg"))
		u.right(r.x+r.w-2, r.y, value, u.one("main_fg"))
		if w := inner - 11 - 10 - 7; w >= 3 {
			draw(r.x+13, r.y, w, 1)
			u.right(r.x+13+w+5, r.y, pc, st)
		}
	case r.h == 2:
		u.divider(r, r.y, it.name+":", value, u.one("main_fg"))
		draw(r.x+2, r.y+1, inner-6, 1)
		u.right(r.x+r.w-2, r.y+1, pc, st)
	default:
		u.divider(r, r.y, it.name+":", value, u.one("main_fg"))
		draw(r.x+1, r.y+1, inner, r.h-1)
		u.cv.put(r.x+2, r.y+1, 6, " "+pc+" ", st)
	}
}

// diskWide is the width from which the disks have whole words.
const diskWide = 27

// drawDisks draws the disks in the part r of the box mem.
func (u *ui) drawDisks(r rect) {
	s := &u.c.disks
	un := u.units()
	fg := u.one("main_fg")
	wide := r.w-2 >= diskWide
	bottom := r.y + r.h - 1
	inner := r.h - 2
	mode, hasIO := u.cfg.on("io_mode"), u.cfg.on("show_io_stat")
	n := len(s.order)
	swap := u.cfg.on("show_swap") && u.cfg.on("swap_disk") && u.c.mem.swapTotal > 0
	if swap {
		n++
	}
	if n == 0 {
		return
	}
	// Each disk has its name, how busy it is, the space in use and, with
	// enough room, the free space.
	each := 3
	free := n*4 <= inner
	if free {
		each++
	}
	graphs := 1
	if mode {
		combined := u.cfg.on("io_graph_combined")
		graphs = max((inner/n-2)/2, 1)
		if combined {
			graphs = max(inner/n-2, 1)
		}
	}
	// end is the column after the values.
	end := r.x + r.w - 1
	if wide {
		end--
	}
	size := func(v float64) string {
		if wide {
			return un.size(v)
		}
		return un.short(v)
	}
	y := r.y + 1
	bar := func(name string, v, all float64, colors string) {
		if y >= bottom {
			return
		}
		p := part(v, all)
		x := r.x + 2
		if wide {
			u.cv.put(x, y, 11, name+":"+strings.Repeat(" ", max(5-len(name), 0))+padLeft(strconv.Itoa(int(math.Round(p)))+"%", 3), fg)
			u.cv.meter(x+10, y, end-x-10-10, p, u.theme.grads[colors], u.theme.one["meter_bg"])
		} else {
			u.cv.put(x-1, y, 1, name[:1], fg)
			u.cv.meter(x+1, y, end-x-1-4, p, u.theme.grads[colors], u.theme.one["meter_bg"])
		}
		u.right(end, y, size(v), fg)
		y++
	}
	for _, t := range s.order {
		if y >= bottom {
			break
		}
		d := s.list[t]
		// The rates lie in the middle of the line with the name.
		u.divider(r, y, d.name, size(d.total), fg)
		if rates := u.rates(d); rates != "" && wide {
			if x := r.x + (r.w-width(rates))/2; x > r.x+3+width(d.name) && x+width(rates) < r.x+r.w-3-width(size(d.total)) {
				u.cv.put(x, y, width(rates), rates, u.title())
			}
		}
		y++
		if hasIO && d.counted && y < bottom {
			label := " IO "
			if wide {
				label = " IO% "
			} else if v := d.readRate + d.writeRate; v >= 1024 {
				label = cut(un.short(v), 4)
			}
			x := u.cv.put(r.x+1, y, 5, label, fg)
			u.cv.graph(x, y, end-x, 1, graph{hist: &d.busy, top: 100, symbols: u.cfg.symbols("mem", u.tty), colors: u.theme.grads["cpu"]})
			y++
		}
		if mode && d.counted {
			y = u.drawIO(r, d, y, bottom, graphs)
			continue
		}
		bar("Used", d.used, d.total, "used")
		if free {
			bar("Free", d.free, d.total, "free")
		}
	}
	if swap && y < bottom && !mode {
		m := &u.c.mem
		u.divider(r, y, "swap", size(m.swapTotal), fg)
		y++
		bar("Used", m.swap[0].v, m.swapTotal, "used")
		if free {
			bar("Free", m.swap[1].v, m.swapTotal, "free")
		}
	}
}

// padLeft returns s with blanks before it, in w columns.
func padLeft(s string, w int) string {
	return strings.Repeat(" ", max(w-len(s), 0)) + s
}

// rates returns what the disk d reads and writes, or "" while it does not.
func (u *ui) rates(d *disk) string {
	un := u.units()
	s := ""
	if d.readRate >= 1 {
		s = "▲" + un.short(d.readRate)
	}
	if d.writeRate >= 1 {
		if s != "" {
			s += " "
		}
		s += "▼" + un.short(d.writeRate)
	}
	return s
}

// ioTop returns the top of the graphs of the disk d, in bytes: 100 MiB, or
// what the option io_graph_speeds says.
func (u *ui) ioTop(d *disk) float64 {
	for _, f := range strings.Fields(u.cfg.text("io_graph_speeds")) {
		if name, v, ok := cutLast(f, ':'); ok && name == d.target {
			if n, err := strconv.ParseFloat(v, 64); err == nil && n > 0 {
				return n * (1 << 20)
			}
		}
	}
	return 100 << 20
}

// cutLast cuts s at the last c.
func cutLast(s string, c byte) (before, after string, ok bool) {
	i := strings.LastIndexByte(s, c)
	if i < 0 {
		return s, "", false
	}
	return s[:i], s[i+1:], true
}

// drawIO draws the graphs of what the disk d reads and writes, each with h
// rows, and returns the row after them.
func (u *ui) drawIO(r rect, d *disk, y, bottom, h int) int {
	x, w := r.x+1, r.w-2
	symbols, un := u.cfg.symbols("mem", u.tty), u.units()
	draw := func(hist *history, colors string, down bool, label string) {
		if h = min(h, bottom-y); h <= 0 {
			return
		}
		u.cv.graph(x, y, w, h, graph{hist: hist, top: u.ioTop(d), symbols: symbols, colors: u.theme.grads[colors], down: down})
		u.cv.put(x, y, w, label, u.one("main_fg"))
		y += h
	}
	if u.cfg.on("io_graph_combined") {
		both := &history{}
		for i := range d.reads.v {
			both.push(float64(d.reads.v[i] + d.writes.v[i]))
		}
		draw(both, "available", false, "▲▼"+un.short(d.readRate+d.writeRate)+" ")
		return y
	}
	draw(&d.reads, "free", false, "▲"+un.short(d.readRate)+" ")
	draw(&d.writes, "used", true, "▼"+un.short(d.writeRate)+" ")
	return y
}
