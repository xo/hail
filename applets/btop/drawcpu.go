package btop

import (
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/date"
)

// cpuName returns the name of the processors without the words that say
// nothing.
func cpuName(s string) string {
	for _, w := range []string{"(R)", "(r)", "(TM)", "(tm)", "®", "™"} {
		s = strings.ReplaceAll(s, w, "")
	}
	s, _, _ = strings.Cut(s, "@")
	var words []string
	for _, w := range strings.Fields(s) {
		switch {
		case w == "CPU" || w == "Processor" || strings.HasSuffix(w, "-Core") || w == "with":
			continue
		}
		words = append(words, w)
	}
	return strings.Join(words, " ")
}

// clock returns the text of the clock.
func (u *ui) clock() string {
	f := u.cfg.text("clock_format")
	if f == "" {
		return ""
	}
	if strings.Contains(f, "/host") || strings.Contains(f, "/user") {
		f = strings.NewReplacer("/host", strings.ReplaceAll(u.host, "%", "%%"), "/user", strings.ReplaceAll(u.user, "%", "%%")).Replace(f)
	}
	f = strings.ReplaceAll(f, "/uptime", uptime(u.c.cpu.uptime))
	s, err := date.String(u.inv.Now().In(u.zone), f)
	if err != nil {
		return ""
	}
	return s
}

// uptime returns d as in "2d 12:07".
func uptime(d time.Duration) string {
	m := int64(d / time.Minute)
	s := fmt.Sprintf("%02d:%02d", m/60%24, m%60)
	if days := m / 60 / 24; days > 0 {
		s = strconv.FormatInt(days, 10) + "d " + s
	}
	return s
}

// speed returns the speed of the processors, as the option freq_mode says.
func (u *ui) speed() string {
	mhz := u.c.cpu.machine.MHz
	if len(mhz) == 0 || !u.cfg.on("show_cpu_freq") {
		return ""
	}
	v := mhz[0]
	switch u.cfg.text("freq_mode") {
	case "lowest":
		v = slices.Min(mhz)
	case "highest":
		v = slices.Max(mhz)
	case "average":
		v = 0
		for _, f := range mhz {
			v += f / float64(len(mhz))
		}
	case "range":
		return ghz(slices.Min(mhz)) + " - " + ghz(slices.Max(mhz))
	}
	return ghz(v)
}

// ghz returns a speed.
func ghz(mhz float64) string {
	if mhz >= 999.5 {
		return strconv.FormatFloat(mhz/1000, 'f', 1, 64) + " GHz"
	}
	return strconv.FormatFloat(mhz, 'f', 0, 64) + " MHz"
}

// degrees returns a temperature in the scale of the options.
func (u *ui) degrees(c float64) string {
	n := func(v float64, unit string) string { return strconv.Itoa(int(math.Round(v))) + unit }
	switch u.cfg.text("temp_scale") {
	case "fahrenheit":
		return n(c*9/5+32, "°F")
	case "kelvin":
		return n(c+273.15, "K")
	case "rankine":
		return n((c+273.15)*9/5, "°R")
	}
	return n(c, "°C")
}

// The parts of a processor in the box: the name, the graph, the percent and
// the temperature.
const (
	coreName, corePercent, coreTemp = 3, 4, 6
)

// drawCPU draws the box cpu.
func (u *ui) drawCPU(r rect) {
	st := u.one("cpu_box")
	u.box(r, st, "")
	preset := "*"
	if u.preset >= 0 {
		preset = strconv.Itoa(u.preset)
	}
	y, bottom := r.y, u.cfg.on("cpu_bottom") && r.y > 0
	if bottom {
		y = r.y + r.h - 1
	}
	end := u.tagsLeft(r.x+2, r.x+r.w-2, y, bottom, st, u.boxTitle(1, "cpu"),
		tag{text: "menu", hot: 0, key: "m"}, tag{text: "preset " + preset, hot: 0, key: "p"})
	ms := strconv.Itoa(u.cfg.number("update_ms")) + "ms"
	from := u.tagsRight(end, r.x+r.w-2, y, bottom, st, tag{text: "- " + ms + " +", hot: 0, key: "+"})
	if from < r.x+r.w-2 {
		c := &u.cv
		c.put(r.x+r.w-4, y, 1, "+", style{fg: u.theme.one["hi_fg"], attr: bold})
		c.zone(from+1, y, 2, 1, "-")
	}
	if s := u.clock(); s != "" {
		if x := r.x + (r.w-width(s)-2)/2; x >= end && x+width(s)+2 <= from {
			u.tag(x, y, bottom, st, tag{text: s, hot: -1})
		}
	}

	inner := u.drawCores(r)
	w := inner.x - r.x - 1
	s := &u.c.cpu
	symbols, colors := u.cfg.symbols("cpu", u.tty), u.theme.grads["cpu"]
	field := func(name string) *history {
		if v := u.cfg.text(name); v != "Auto" && s.hist[v] != nil {
			return s.hist[v]
		}
		return s.hist["total"]
	}
	h := r.h - 2
	if u.cfg.on("cpu_single_graph") {
		u.cv.graph(r.x+1, r.y+1, w, h, graph{hist: field("cpu_graph_upper"), top: 100, symbols: symbols, colors: colors})
	} else {
		up := (h + 1) / 2
		u.cv.graph(r.x+1, r.y+1, w, up, graph{hist: field("cpu_graph_upper"), top: 100, symbols: symbols, colors: colors})
		u.cv.graph(r.x+1, r.y+1+up, w, h-up, graph{hist: field("cpu_graph_lower"), top: 100, symbols: symbols, colors: colors, down: u.cfg.on("cpu_invert_lower")})
	}
	if u.cfg.on("show_uptime") && s.uptime > 0 {
		row := r.y + r.h - 2
		if bottom {
			row = r.y + 1
		}
		u.cv.put(r.x+1, row, w, " up "+uptime(s.uptime)+" ", u.one("graph_text"))
	}
}

// drawCores draws the box of the processors inside the box cpu, and returns
// its place.
func (u *ui) drawCores(r rect) rect {
	s := &u.c.cpu
	rows := max(r.h-6, 1)
	n := max(len(s.cores), 1)
	temps := 0
	if _, ok := u.c.coreTemperature(0); ok && u.cfg.on("check_temp") && u.cfg.on("show_coretemp") {
		temps = coreTemp
	}
	most := (r.w-2)*2/3 - 2
	graphW, cols, wide := 0, (n+rows-1)/rows, 0
	for _, g := range []int{11, 6, 0} {
		// A graph has a space after the name.
		graphW, wide = max(g-1, 0), coreName+g+corePercent+temps+1
		if g == 11 {
			wide++
		}
		if cols*wide-1 <= most {
			break
		}
	}
	if cols*wide-1 > most && temps > 0 {
		wide -= temps
		temps = 0
	}
	if cols*wide-1 > most {
		cols = max((most+1)/wide, 1)
	}
	rows = min(rows, (n+cols-1)/cols)
	w := max(cols*wide-1, min(38, most))
	b := rect{h: rows + 4, w: w + 2}
	b.x, b.y = r.x+r.w-1-b.w, r.y+1+max((r.h-2-b.h)/2, 0)
	b.h = min(b.h, r.h-2)
	st := u.one("div_line")
	u.box(b, st, "")
	speed := u.speed()
	from := b.x + b.w - 1
	if speed != "" {
		from = u.tagsRight(b.x+1, from, b.y, false, st, tag{text: speed, hot: -1})
	}
	name := u.cfg.text("custom_cpu_name")
	if name == "" {
		name = cpuName(s.machine.CPU)
	}
	if room := from - b.x - 5; name != "" && room > 3 {
		u.tag(b.x+2, b.y, false, st, tag{text: strings.TrimRight(cut(name, room), " "), hot: -1})
	}

	c, x, end := &u.cv, b.x+1, b.x+b.w-1
	fg := u.one("main_fg")
	y := b.y + 1
	c.put(x, y, 3, "CPU", u.title())
	right := end
	if t, ok := u.c.sensor(); ok && u.cfg.on("check_temp") {
		text := u.degrees(t.Celsius)
		u.right(end, y, text, style{fg: u.theme.grads["temp"].at(int(part(t.Celsius, u.critical())))})
		right -= max(width(text), 5) + 1
		if right-x > 35 {
			right -= 5
			c.graph(right, y, 5, 1, graph{hist: &s.temp, top: u.critical(), symbols: u.cfg.symbols("cpu", u.tty), colors: u.theme.grads["temp"]})
			right--
		}
	}
	p := int(math.Round(s.percent))
	u.right(right, y, fmt.Sprintf("%3d%%", p), style{fg: u.theme.grads["cpu"].at(p)})
	c.meter(x+4, y, right-x-9, s.percent, u.theme.grads["cpu"], u.theme.one["meter_bg"])

	for i := range s.cores {
		col, row := i/rows, i%rows
		if col >= cols {
			break
		}
		cx, cy := x+col*wide, y+1+row
		if col > 0 {
			c.set(cx-1, cy, '│', st)
		}
		label := strconv.Itoa(i)
		if len(label) < coreName {
			label = "C" + label
		}
		c.put(cx, cy, coreName, label, fg)
		h := s.coreHist[i]
		v := int(math.Round(h.last()))
		if graphW > 0 {
			c.graph(cx+coreName+1, cy, graphW, 1, graph{hist: h, top: 100, symbols: u.cfg.symbols("cpu", u.tty), colors: u.theme.grads["cpu"]})
		}
		at := cx + wide - 1
		if temps > 0 {
			if t, ok := u.c.coreTemperature(i); ok {
				u.right(at, cy, u.degrees(t), style{fg: u.theme.grads["temp"].at(int(part(t, u.critical())))})
			}
			at -= temps
		}
		u.right(at, cy, strconv.Itoa(v)+"%", style{fg: u.theme.grads["cpu"].at(v)})
	}
	last := b.y + b.h - 2
	if last > y+min(rows, len(s.cores)) {
		if s.load != "" {
			text := "Load avg: " + s.load
			if width(text) > b.w-2 {
				text = s.load
			}
			u.right(end, last, text, fg)
		}
	}
	u.drawBattery(r, b)
	return b
}

// critical returns the temperature that is too hot.
func (u *ui) critical() float64 {
	if t, ok := u.c.sensor(); ok && t.Critical > 0 {
		return t.Critical
	}
	return 95
}

// drawBattery writes the battery in the border of the box cpu, between the
// clock and the time of the update.
func (u *ui) drawBattery(r, b rect) {
	bat := u.c.battery()
	if bat == nil || !u.cfg.on("show_battery") {
		return
	}
	s := "BAT"
	switch bat.State {
	case applet.BatteryCharging:
		s += "▲"
	case applet.BatteryDischarging:
		s += "▼"
	case applet.BatteryFull:
		s += "■"
	default:
		s += " "
	}
	s += " " + strconv.Itoa(int(math.Round(bat.Percent))) + "%"
	if bat.Seconds > 0 {
		s += fmt.Sprintf(" %d:%02d", bat.Seconds/3600, bat.Seconds/60%60)
	}
	if bat.Watts > 0 && u.cfg.on("show_battery_watts") {
		s += " " + strconv.FormatFloat(bat.Watts, 'f', 1, 64) + "W"
	}
	// The border at the bottom of the box of the processors has room.
	if b.w > width(s)+4 {
		u.tag(b.x+2, b.y+b.h-1, true, u.one("div_line"), tag{text: s, hot: -1})
	}
}
