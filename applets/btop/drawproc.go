package btop

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"
)

// detailH is the number of rows of the box of the details.
const detailH = 8

// columns holds the widths of the columns of the list. A column that does
// not show has the width 0.
type columns struct {
	pid, program, command, threads, user, mem, graph, cpu int
}

// The width of the use of a processor and of the memory.
const (
	cpuWidth, memWidth, graphWidth = 4, 5, 5
	// commandFrom and threadsFrom are the columns for the names from which
	// the command line and the threads show.
	commandFrom, threadsFrom = 26, 45
)

// columns divides w columns.
func (u *ui) columns(w int) columns {
	c := columns{pid: 7, mem: memWidth, cpu: cpuWidth, user: 5}
	for _, p := range u.c.procs.list {
		if p.pid >= 1e7 {
			c.pid = 10
		}
		c.user = max(c.user, width(p.user))
	}
	c.user = min(c.user, 5+max(w-60, 0)/8, 16)
	if u.cfg.on("proc_cpu_graphs") {
		c.graph = graphWidth
	}
	room := w - 1 - c.pid - 1 - 1 - c.user - 1 - c.mem - 1 - c.cpu
	if c.graph > 0 {
		room -= c.graph + 1
	}
	if room >= threadsFrom {
		c.threads = 8
		room -= c.threads + 1
	}
	c.program = room
	if room >= commandFrom {
		c.program = min(room/2, 16)
		c.command = room - c.program - 1
	}
	return c
}

// drawProc draws the box proc.
func (u *ui) drawProc(r rect) {
	st := u.one("proc_box")
	s := &u.c.procs
	if s.detail != nil && s.detail.p != nil {
		u.drawDetail(rect{r.x, r.y, r.w, detailH})
		r.y += detailH - 1
		r.h -= detailH - 1
		u.box(r, st, "")
		u.cv.set(r.x, r.y, '├', st)
		u.cv.set(r.x+r.w-1, r.y, '┤', st)
	} else {
		u.box(r, st, "")
	}
	u.listAt = rect{r.x + 1, r.y + 2, r.w - 2, r.h - 3}

	filter := tag{text: "filter", hot: 0, key: "f"}
	if s.filter != "" || u.editing {
		text := s.filter
		if u.editing {
			text += "█"
		}
		// The end of a long filter is what the user types.
		for room := max(r.w/3, 8); width(text) > room; {
			text = string([]rune(text)[1:])
		}
		filter.text = "f " + text
	}
	x := u.tagsLeft(r.x+2, r.x+r.w-2, r.y, false, st, u.boxTitle(4, "proc"), filter)
	if s.filter != "" && !u.editing {
		x = u.tagsLeft(x, r.x+r.w-20, r.y, false, st, tag{text: "del", hot: 0, key: "delete"})
	}
	sorting := tag{text: "← " + u.cfg.text("proc_sorting") + " →", hot: -1, key: "right"}
	from := u.tagsRight(x, r.x+r.w-2, r.y, false, st, tag{text: "pause", hot: 2, key: "u"},
		tag{text: "per-core", hot: 4, key: "c"}, tag{text: "reverse", hot: 0, key: "r"}, tag{text: "tree", hot: 2, key: "e"}, sorting)
	if from <= r.x+r.w-2-sorting.width() {
		u.cv.zone(r.x+r.w-2-sorting.width()+1, r.y, 2, 1, "left")
	}

	count := strconv.Itoa(u.selected+1) + "/" + strconv.Itoa(len(s.list))
	end := u.tagsRight(r.x+20, r.x+r.w-2, r.y+r.h-1, true, st, tag{text: count, hot: -1})
	idle := u.selected < 0 && s.detail == nil
	tags := []tag{{text: "↑ select ↓", hot: 0, key: "down"}, {text: "info ↵", hot: 5, key: "enter", off: idle},
		{text: "terminate", hot: 0, key: "t", off: idle}, {text: "kill", hot: 0, key: "k", off: idle},
		{text: "signals", hot: 0, key: "s", off: idle}, {text: "Nice", hot: 0, key: "N", off: idle}, {text: "Follow", hot: 0, key: "F", off: idle}}
	switch {
	case u.follow != 0:
		tags = append([]tag{{text: "following " + strconv.Itoa(u.follow), hot: 0, key: "F"}}, tags...)
	case s.paused:
		tags = append([]tag{{text: "paused", hot: 2, key: "u"}}, tags...)
	}
	u.tagsLeft(r.x+2, end, r.y+r.h-1, true, st, tags...)
	u.drawList(r)
}

// rows returns how many processes the list shows.
func (u *ui) rows() int {
	return max(u.listAt.h, 1)
}

// scroll keeps the process that is selected on the screen.
func (u *ui) scroll() {
	n := len(u.c.procs.list)
	if u.follow != 0 {
		found := false
		for i, p := range u.c.procs.list {
			if p.pid == u.follow {
				u.selected, found = i, true
				break
			}
		}
		if !found && u.c.procs.all[u.follow] == nil {
			u.follow = 0
		}
	}
	u.selected = min(u.selected, n-1)
	if u.selected >= 0 {
		u.top = min(max(u.top, u.selected-u.rows()+1), u.selected)
	}
	u.top = max(min(u.top, n-u.rows()), 0)
}

// drawList draws the head and the rows of the list.
func (u *ui) drawList(r rect) {
	u.scroll()
	s, c := &u.c.procs, &u.cv
	// The last column holds the bar that shows the place in the list.
	x, w := r.x+1, r.w-4
	cols := u.columns(w)
	tree := u.cfg.on("proc_tree")
	y := r.y + 1
	head := u.title()
	at := x + 1
	if tree {
		c.put(at, y, 5, "Tree:", head)
		at += cols.pid + 1 + cols.program + 1
	} else {
		u.right(at+cols.pid, y, "Pid:", head)
		at += cols.pid + 1
		c.put(at, y, cols.program, "Program:", head)
		at += cols.program + 1
	}
	if cols.command > 0 {
		if !tree {
			c.put(at, y, cols.command, "Command:", head)
		}
		at += cols.command + 1
	}
	if cols.threads > 0 {
		c.put(at, y, cols.threads, "Threads:", head)
		at += cols.threads + 1
	}
	c.put(at, y, cols.user, "User:", head)
	at += cols.user + 1
	mem := "MemB"
	if !u.cfg.on("proc_mem_bytes") {
		mem = "Mem%"
	}
	u.right(at+cols.mem, y, mem, head)
	u.right(x+w, y, "Cpu%", head)

	rows := u.rows()
	for i := range rows {
		n := u.top + i
		if n >= len(s.list) {
			break
		}
		u.drawRow(rect{x, y + 1 + i, w, 1}, cols, s.list[n], n == u.selected, i)
	}
	if n := len(s.list); n > rows {
		bar := r.x + r.w - 2
		c.put(bar, y, 1, "↑", head)
		c.put(bar, r.y+r.h-2, 1, "↓", head)
		c.zone(bar, y, 1, 1, "pageup")
		c.zone(bar, r.y+r.h-2, 1, 1, "pagedown")
		if track := rows - 1; track > 0 {
			c.set(bar, y+1+min(u.top*track/max(n-rows, 1), track-1), '█', u.one("main_fg"))
		}
	}
}

// drawRow draws the process p in the row r, which is the row i of the list.
func (u *ui) drawRow(r rect, cols columns, p *process, selected bool, i int) {
	c := &u.cv
	fg := u.one("main_fg")
	number := fg
	if u.cfg.on("proc_gradient") {
		from := 0
		if u.selected >= 0 {
			from = u.selected - u.top
		}
		fg.fg = u.theme.grads["process"].at(abs(i-from) * 80 / max(u.rows(), 1))
		number = fg
	}
	cpu, mem, threads := p.cpu, p.mem, p.threads
	if u.cfg.on("proc_tree") && (u.cfg.on("proc_aggregate") || u.c.procs.closed[p.pid]) {
		cpu, mem, threads = p.sumCPU, p.sumMem, p.sumThreads
	}
	memPart := part(mem, u.c.mem.total)
	cpuStyle, memStyle, graphStyle := number, number, u.theme.grads["cpu"]
	if u.cfg.on("proc_colors") {
		if cpu >= 0.05 {
			cpuStyle.fg = u.theme.grads["cpu"].at(int(cpu))
		}
		if memPart >= 1 {
			memStyle.fg = u.theme.grads["cpu"].at(int(memPart))
		}
	}
	if p.dead {
		fg = u.one("inactive_fg")
		cpuStyle, memStyle, number = fg, fg, fg
	}
	if selected {
		bg := u.theme.one["selected_bg"]
		fg = style{fg: u.theme.one["selected_fg"], bg: bg, attr: bold}
		cpuStyle, memStyle, number = fg, fg, fg
		for x := r.x; x < r.x+r.w; x++ {
			c.set(x, r.y, ' ', fg)
		}
	}
	y, at := r.y, r.x+1
	if u.cfg.on("proc_tree") {
		w := cols.pid + 1 + cols.program
		if cols.command > 0 {
			w += 1 + cols.command
		}
		sign := ""
		if len(p.children) > 0 {
			sign = "[-]─"
			if u.c.procs.closed[p.pid] {
				sign = "[+]─"
			}
		}
		name := p.name
		text := p.prefix + sign + strconv.Itoa(p.pid) + " "
		x := c.put(at, y, w, text, number)
		x = c.put(x, y, at+w-x, name, fg)
		if p.command != name && at+w-x > 8 {
			c.put(x+1, y, at+w-x-1, strings.TrimRight(cut("("+p.command, at+w-x-2), " ")+")", number)
		}
		at += w + 1
	} else {
		u.right(at+cols.pid, y, strconv.Itoa(p.pid), number)
		at += cols.pid + 1
		c.put(at, y, cols.program, p.name, fg)
		at += cols.program + 1
		if cols.command > 0 {
			c.put(at, y, cols.command, p.command, number)
			at += cols.command + 1
		}
	}
	if cols.threads > 0 {
		u.right(at+cols.threads-1, y, strconv.Itoa(threads), number)
		at += cols.threads + 1
	}
	c.put(at, y, cols.user, p.user, number)
	at += cols.user + 1
	text := u.units().short(mem)
	if !u.cfg.on("proc_mem_bytes") {
		text = percent(memPart)
	}
	u.right(at+cols.mem, y, text, memStyle)
	at += cols.mem + 1
	if cols.graph > 0 {
		c.graph(at, y, cols.graph, 1, graph{hist: &p.hist, top: 100, symbols: u.cfg.symbols("proc", u.tty), colors: graphStyle})
		if selected {
			for x := at; x < at+cols.graph; x++ {
				if i := y*c.w + x; x < c.w {
					c.cells[i].st.bg = u.theme.one["selected_bg"]
				}
			}
		}
	}
	u.right(r.x+r.w, y, percent(cpu), cpuStyle)
}

// states names the states of a process, by the letter of stat.
var states = map[byte]string{
	'R': "Running", 'S': "Sleeping", 'D': "Waiting", 'Z': "Zombie", 'T': "Stopped", 't': "Tracing", 'X': "Dead",
	'x': "Dead", 'I': "Idle", 'K': "Wakekill", 'W': "Waking", 'P': "Parked",
}

// drawDetail draws the box of the details in r.
func (u *ui) drawDetail(r rect) {
	d := u.c.procs.detail
	p := d.p
	st := u.one("proc_box")
	u.box(r, st, "")
	hide := tag{text: "hide ↵", hot: 5, key: "enter"}
	end := r.x + r.w - 2
	x := u.tagsLeft(r.x+2, end-hide.width(), r.y, false, st, tag{text: strconv.Itoa(p.pid), hot: -1},
		tag{text: strings.TrimRight(cut(p.name, min(width(p.name), 16)), " "), hot: -1})
	u.tagsRight(x, end, r.y, false, st, tag{text: "terminate", hot: 0, key: "t", off: p.dead}, tag{text: "kill", hot: 0, key: "k", off: p.dead},
		tag{text: "signals", hot: 0, key: "s", off: p.dead}, tag{text: "Nice", hot: 0, key: "N", off: p.dead}, hide)

	c := &u.cv
	fg, title := u.one("main_fg"), u.title()
	left := (r.w - 2) / 3
	c.graph(r.x+1, r.y+1, left, r.h-2, graph{hist: &p.hist, top: max(p.hist.top(2*left)*1.2, 5), symbols: u.cfg.symbols("proc", u.tty), colors: u.theme.grads["cpu"]})
	c.put(r.x+1, r.y+1, left, percent(p.cpu)+"% ", title)
	for i, l := range "CPU" {
		c.set(r.x+1, r.y+3+i, l, title)
	}
	sep := r.x + 1 + left
	for y := r.y + 1; y < r.y+r.h-1; y++ {
		c.set(sep, y, '│', u.one("div_line"))
	}

	state := states[p.state]
	if state == "" {
		state = "Unknown"
	}
	elapsed := ages(u.c.age(p))
	if p.dead {
		state, elapsed = "Dead", "-"
	}
	un := u.units()
	read, written := "-", "-"
	if d.counted {
		read, written = un.size(float64(d.read)), un.size(float64(d.written))
	}
	parent := "-"
	if q := u.c.procs.all[p.ppid]; q != nil {
		parent = q.name
	}
	x, w := sep+1, r.x+r.w-1-sep-1
	at := x
	const field = 11
	for _, f := range [][2]string{{"Status:", state}, {"Elapsed:", elapsed}, {"IO/R:", read}, {"IO/W:", written},
		{"Parent:", parent}, {"User:", p.user}, {"Threads:", strconv.Itoa(p.threads)}, {"Nice:", strconv.Itoa(p.nice)}} {
		if at+field > x+w {
			break
		}
		c.put(at+1, r.y+1, field-1, f[0], title)
		c.put(at+1, r.y+2, field-1, f[1], fg)
		at += field
	}
	label := fmt.Sprintf(" M:%.1f%% ", part(p.mem, u.c.mem.total))
	size := un.size(p.mem)
	gx := c.put(x, r.y+4, w, label, title)
	if gw := x + w - gx - width(size) - 2; gw > 0 {
		c.graph(gx, r.y+4, gw, 1, graph{hist: &d.mem, top: max(d.mem.top(maxHistory)*1.2, 1), symbols: u.cfg.symbols("proc", u.tty), colors: u.theme.grads["used"]})
	}
	u.right(x+w-1, r.y+4, size, fg)
	// The command line goes over the last two rows.
	c.put(x+1, r.y+5, 4, "CMD", title)
	line := p.command
	for i := range 2 {
		part := strings.TrimRight(cut(line, max(w-6, 0)), " ")
		c.put(x+5, r.y+5+i, w-5, part, fg)
		line = strings.TrimLeft(strings.TrimPrefix(line, part), " ")
	}
}

// ages returns d as in "00:01:23" or "2d 01:02".
func ages(d time.Duration) string {
	s := int64(math.Floor(d.Seconds()))
	if days := s / 86400; days > 0 {
		return fmt.Sprintf("%dd %02d:%02d", days, s/3600%24, s/60%60)
	}
	return fmt.Sprintf("%02d:%02d:%02d", s/3600, s/60%60, s%60)
}
