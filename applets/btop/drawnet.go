package btop

import "strings"

// The least top of a graph of the network that fits itself, in bytes.
const leastTop = 10 << 10

// netWide is the width of the box net from which the numbers show bits too.
const netWide = 46

// drawNet draws the box net.
func (u *ui) drawNet(r rect) {
	st := u.one("net_box")
	u.box(r, st, "")
	s := &u.c.net
	i := s.list[s.name]
	x := u.tag(r.x+2, r.y, false, st, u.boxTitle(3, "net"))
	if i == nil {
		u.cv.put(r.x+2, r.y+1, r.w-3, "No network interface.", u.one("inactive_fg"))
		return
	}
	name := strings.TrimRight(cut(i.name, min(width(i.name), max(r.w/4, 4))), " ")
	from := u.tagsRight(x, r.x+r.w-1, r.y, false, st,
		tag{text: "sync", hot: 1, key: "y", off: !u.cfg.on("net_sync")}, tag{text: "auto", hot: 0, key: "a", off: !u.cfg.on("net_auto")},
		tag{text: "zero", hot: 0, key: "z", off: i.down.zero == 0 && i.upload.zero == 0}, tag{text: "←b " + name + " n→", hot: 1, key: "n"})
	if end := r.x + r.w - 1; from < end {
		c := &u.cv
		c.put(end-3, r.y, 1, "n", style{fg: u.theme.one["hi_fg"], attr: bold})
		c.zone(end-width(name)-8, r.y, 3, 1, "b")
	}
	if a := i.address(); a != "" && x+len(a)+2 <= from {
		u.tag(x, r.y, false, st, tag{text: a, hot: -1})
	}

	inner := r.h - 2
	b := rect{w: 19}
	bits := r.w >= netWide
	if bits {
		b.w = 27
	}
	rows := min(inner-2, 7)
	if rows < 2 {
		rows = min(inner, 2)
	}
	b.h = rows + 2
	b.x, b.y = r.x+r.w-1-b.w, r.y+1+max((inner-b.h)/2, 0)

	first, second := &i.down, &i.upload
	if u.cfg.on("swap_upload_download") {
		first, second = second, first
	}
	w := b.x - r.x - 1
	topH := (inner + 1) / 2
	tops := u.netTops(i, 2*w)
	un := u.units()
	draw := func(f *flow, y, h int, down bool) {
		colors, top := "download", tops[0]
		if f == &i.upload {
			colors, top = "upload", tops[1]
		}
		u.cv.graph(r.x+1, y, w, h, graph{hist: &f.hist, top: top, symbols: u.cfg.symbols("net", u.tty), colors: u.theme.grads[colors], down: down})
		label := y
		if down {
			label = y + h - 1
		}
		u.cv.put(r.x+1, label, w, un.short(top)+" ", u.one("graph_text"))
	}
	draw(first, r.y+1, topH, false)
	draw(second, r.y+1+topH, inner-topH, true)

	div := u.one("div_line")
	u.box(b, div, "")
	word := func(f *flow) string {
		if f == &i.upload {
			return "upload"
		}
		return "download"
	}
	u.tag(b.x+2, b.y, false, div, tag{text: word(first), hot: -1})
	u.tag(b.x+2, b.y+b.h-1, true, div, tag{text: word(second), hot: -1})
	y := b.y + 1
	y = u.drawFlow(b, y, first, word(first), rows, bits)
	if rows == 3 || rows == 5 || rows == 7 {
		y++
	}
	u.drawFlow(b, y, second, word(second), rows, bits)
}

// netTops returns the tops of the graphs of what comes in and of what goes
// out, for the last n samples.
func (u *ui) netTops(i *iface, n int) [2]float64 {
	if !u.cfg.on("net_auto") {
		// The options count Mebibits.
		const mebibit = 1 << 20 / 8
		return [2]float64{max(float64(u.cfg.number("net_download")), 1) * mebibit, max(float64(u.cfg.number("net_upload")), 1) * mebibit}
	}
	un := u.units()
	tops := [2]float64{un.roundTop(max(i.down.hist.top(n), leastTop)), un.roundTop(max(i.upload.hist.top(n), leastTop))}
	if u.cfg.on("net_sync") {
		m := max(tops[0], tops[1])
		tops = [2]float64{m, m}
	}
	return tops
}

// drawFlow writes the numbers of one direction in the box b from the row y
// on, and returns the row after them.
func (u *ui) drawFlow(b rect, y int, f *flow, word string, rows int, bits bool) int {
	un, bitUnits := u.units(), u.bitUnits()
	fg := u.one("main_fg")
	arrow := "▼ "
	if word == "upload" {
		arrow = "▲ "
	}
	mark := style{fg: u.theme.grads[word].at(100)}
	line := func(left, right string) {
		x := u.cv.put(b.x+1, y, 2, arrow, mark)
		u.cv.put(x, y, b.w-4, left, fg)
		u.right(b.x+b.w-1, y, right, fg)
		y++
	}
	rate := ""
	if bits {
		rate = "(" + bitUnits.bits(f.rate*8) + ")"
	}
	line(un.size(f.rate)+"/s", rate)
	if rows >= 6 {
		v := bitUnits.bits(f.most * 8)
		if !bits {
			// Without room, the unit loses "ps".
			v = strings.TrimSuffix(v, "ps")
		}
		line("Top:", "("+v+")")
	}
	if rows >= 4 {
		line("Total:", un.size(float64(since(f.total, f.zero))))
	}
	return y
}
