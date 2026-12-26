package btop

import (
	"context"
	"io"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/xo/hail/applet"
)

// ui is one run of btop on the terminal.
type ui struct {
	inv   *applet.Invocation
	cfg   *config
	c     *collector
	cv    canvas
	d     display
	theme *theme
	sess  *applet.Session
	out   io.Writer
	// colors is what the terminal has, and lowColor the flag -l.
	colors   depth
	lowColor bool
	// console is true on a terminal without a font for the graphs, and
	// noTTY the flag --no-tty. tty is what the two and the options give.
	console, forceTTY, noTTY, tty bool
	// dirs holds the folders of the themes.
	dirs       []string
	host, user string
	zone       *time.Location

	at     layout
	listAt rect
	menu   menu
	// selected is the process that is selected, from 0, or -1, and top the
	// first one that shows.
	selected, top int
	// follow is the process that the selection follows, or 0.
	follow int
	// editing says that the user types the filter, and before is the filter
	// that Escape brings back.
	editing bool
	before  string
	// preset is the number of the preset, or -1.
	preset int

	// due is the time of the next sample.
	due time.Time
	// keys holds the bytes that decode did not take yet.
	keys []byte
	open bool
	quit bool
	// failed is the error of a write.
	failed error
}

func (u *ui) units() units {
	return units{ten: u.cfg.on("base_10_sizes")}
}

// bitUnits returns the units of the bits of the network.
func (u *ui) bitUnits() units {
	switch u.cfg.text("base_10_bitrate") {
	case "True":
		return units{ten: true}
	case "False":
		return units{}
	}
	return u.units()
}

// look takes the options that change how the screen looks.
func (u *ui) look() error {
	u.tty = !u.noTTY && (u.forceTTY || u.console || u.cfg.on("force_tty"))
	d := u.colors
	if u.lowColor || !u.cfg.on("truecolor") {
		d = min(d, depth256)
	}
	name := u.cfg.text("color_theme")
	if u.tty {
		d, name = depth16, "TTY"
	}
	t, err := loadTheme(u.inv, name, u.dirs, d)
	u.theme = t
	u.cv.base = style{fg: t.one["main_fg"]}
	if u.cfg.on("theme_background") {
		u.cv.base.bg = t.one["main_bg"]
	}
	return err
}

// write sends s to the terminal.
func (u *ui) write(s string) {
	if s == "" || u.failed != nil {
		return
	}
	_, u.failed = io.WriteString(u.out, s)
}

// The sequences that turn the mouse on and off: presses, moves with a
// button, and the form SGR.
const (
	mouseOn  = "\x1b[?1000h\x1b[?1006h"
	mouseOff = "\x1b[?1006l\x1b[?1000l"
)

// enter goes to the screen of full-screen programs.
func (u *ui) enter() {
	u.open = true
	u.write("\x1b[?1049h\x1b[?25l")
	if !u.cfg.on("disable_mouse") {
		u.write(mouseOn)
	}
	u.d.forget()
}

// leave goes back to the screen of the shell. It is safe to call more than
// once.
func (u *ui) leave() {
	if u.open {
		u.open = false
		u.write("\x1b[m" + mouseOff + "\x1b[?25h\x1b[?1049l")
	}
}

// resize takes the size ws of the window.
func (u *ui) resize(ws applet.WinSize) {
	// A terminal can claim any size. More than this is not a window.
	const most = 2000
	w, h := min(int(ws.Cols), most), min(int(ws.Rows), most)
	if w <= 0 || h <= 0 {
		w, h = 80, 24
	}
	u.cv.resize(w, h)
	u.d.forget()
}

// draw draws a frame and sends what changed.
func (u *ui) draw() {
	u.cv.clear()
	u.drawBoxes()
	if u.menu != nil {
		u.menu.draw(u)
	}
	u.write(u.d.frame(&u.cv, u.cfg.on("terminal_sync")))
}

// soon makes the next sample come a little later than now, whatever the time
// between two updates is.
func (u *ui) soon() {
	if t := u.inv.Now().Add(100 * time.Millisecond); t.Before(u.due) {
		u.due = t
	}
}

// firstWait is the time between the first two samples, which give the first
// rates.
const firstWait = 250 * time.Millisecond

// loop runs btop until the user ends it. The session gives every wait an end.
func (u *ui) loop(ctx context.Context) error {
	u.c.sample()
	now := u.inv.Now()
	u.due = now.Add(min(firstWait, u.interval()))
	u.draw()
	for !u.quit && u.failed == nil && ctx.Err() == nil {
		now = u.inv.Now()
		if !now.Before(u.due) {
			if u.menu == nil || u.cfg.on("background_update") {
				u.c.sample()
			}
			u.due = now.Add(u.interval())
			u.draw()
			continue
		}
		wait := u.due.Sub(now)
		if u.cfg.shown("cpu") && u.cfg.text("clock_format") != "" {
			// The clock goes on each second.
			wait = min(wait, time.Second-time.Duration(now.Nanosecond())+time.Millisecond)
		}
		if len(u.keys) > 0 {
			wait = min(wait, applet.EscapeWait)
		}
		ev, err := u.sess.Next(ctx, wait)
		if err != nil {
			return err
		}
		switch ev.Kind {
		case applet.EventInput:
			u.keys = append(u.keys, ev.Input...)
			u.input(false)
		case applet.EventTimeout:
			u.input(true)
		case applet.EventResize:
			u.resize(ev.Size)
		case applet.EventStop:
			u.leave()
			continue
		case applet.EventResume:
			u.enter()
			if ws, err := u.sess.Size(); err == nil {
				u.resize(ws)
			}
			u.due = u.inv.Now()
		case applet.EventHangup:
			u.quit = true
			continue
		}
		u.draw()
	}
	return u.failed
}

// interval returns the time between two samples.
func (u *ui) interval() time.Duration {
	return time.Duration(u.cfg.number("update_ms")) * time.Millisecond
}

// input acts on the keys that came. last says that no more of a sequence
// comes.
func (u *ui) input(last bool) {
	for len(u.keys) > 0 && !u.quit {
		ev, n := decode(u.keys, last)
		if n == 0 {
			return
		}
		u.keys = u.keys[n:]
		u.act(ev)
	}
}

// act acts on one event.
func (u *ui) act(ev event) {
	switch ev.key {
	case "":
		return
	case "ctrl-c":
		u.quit = true
		return
	case "click":
		key, ok := u.cv.hit(ev.x, ev.y)
		if !ok {
			if u.menu == nil {
				u.clickList(ev)
			}
			return
		}
		ev.key = key
	}
	if u.menu != nil {
		u.menu = u.menu.key(u, ev)
		return
	}
	if u.editing {
		u.edit(ev.key)
		return
	}
	if u.cfg.on("vim_keys") {
		if k, ok := vimKeys[ev.key]; ok {
			ev.key = k
		}
	}
	if !u.common(ev.key) && u.cfg.shown("proc") {
		u.processKey(ev.key)
	}
}

// vimKeys gives the keys of the option vim_keys.
var vimKeys = map[string]string{
	"h": "left", "j": "down", "k": "up", "l": "right", "g": "home", "G": "end", "H": "h", "K": "k",
}

// common acts on the keys that do not need the list of the processes. It
// returns false for another key.
func (u *ui) common(key string) bool {
	switch key {
	case "q":
		u.quit = true
	case "escape", "m":
		u.menu = &mainMenu{}
	case "f1", "?", "h":
		u.menu = &helpMenu{}
	case "f2", "o":
		u.menu = &optionsMenu{}
	case "1", "2", "3", "4":
		u.cfg.toggle([]string{"cpu", "mem", "net", "proc"}[key[0]-'1'])
		u.preset = -1
		u.fresh()
	case "p", "P":
		by := 1
		if key == "P" {
			by = -1
		}
		u.nextPreset(by)
	case "+", "=":
		u.option("update_ms", strconv.Itoa(u.cfg.number("update_ms")+minUpdate))
	case "-":
		u.option("update_ms", strconv.Itoa(max(u.cfg.number("update_ms")-minUpdate, minUpdate)))
	case "ctrl-r":
		if err := u.cfg.read(); err != nil {
			u.menu = &note{"error", []string{applet.ErrorText(err)}}
		}
		u.changed()
	case "d", "i":
		if !u.cfg.shown("mem") {
			return true
		}
		if key == "d" {
			u.cfg.flip("show_disks")
		} else {
			u.cfg.flip("io_mode")
		}
		u.fresh()
	case "b", "n", "z", "a", "y":
		if u.cfg.shown("net") {
			u.netKey(key)
		}
	default:
		return false
	}
	return true
}

// netKey acts on a key of the box net.
func (u *ui) netKey(key string) {
	switch key {
	case "b":
		u.c.stepNet(-1)
	case "n":
		u.c.stepNet(1)
	case "a":
		u.cfg.flip("net_auto")
	case "y":
		u.cfg.flip("net_sync")
	case "z":
		i := u.c.net.list[u.c.net.name]
		if i == nil {
			return
		}
		if i.down.zero == 0 && i.upload.zero == 0 {
			i.down.zero, i.upload.zero = i.down.total, i.upload.total
		} else {
			i.down.zero, i.upload.zero = 0, 0
		}
	}
}

// fresh reads the system for a box that shows now, and asks for the next
// sample soon, which gives the rates.
func (u *ui) fresh() {
	u.due = u.inv.Now()
	u.d.forget()
}

// changed takes options that changed.
func (u *ui) changed() {
	if err := u.look(); err != nil && u.menu == nil {
		u.menu = &note{"error", []string{applet.ErrorText(err)}}
	}
	u.preset = -1
	if u.cfg.on("disable_mouse") {
		u.write(mouseOff)
	} else {
		u.write(mouseOn)
	}
	u.fresh()
}

// option gives the option name the value v.
func (u *ui) option(name, v string) {
	before := u.cfg.text(name)
	if !u.cfg.set(name, v) || u.cfg.text(name) == before {
		return
	}
	switch name {
	case "update_ms":
		u.due = min2(u.due, u.inv.Now().Add(u.interval()))
	case "net_iface":
		u.c.net.chosen = false
		u.fresh()
	case "proc_tree", "proc_sorting", "proc_reversed", "proc_filter_kernel", "proc_aggregate":
		u.c.arrange()
	default:
		preset := u.preset
		u.changed()
		if name != "shown_boxes" {
			u.preset = preset
		}
	}
}

// min2 returns the earlier of two times.
func min2(a, b time.Time) time.Time {
	if a.Before(b) {
		return a
	}
	return b
}

// nextPreset takes the preset that is by places further.
func (u *ui) nextPreset(by int) {
	list := u.cfg.presets()
	n := u.preset
	if n < 0 && by < 0 {
		n = 0
	}
	for range list {
		n = (n + by + len(list)) % len(list)
		if u.cfg.allowed(n) {
			u.cfg.apply(list[n])
			u.fresh()
			u.preset = n
			return
		}
	}
}

// clickList chooses the process under the mouse. A second click on it shows
// the details.
func (u *ui) clickList(ev event) {
	l := u.listAt
	if !u.cfg.shown("proc") || ev.x < l.x || ev.x >= l.x+l.w || ev.y < l.y || ev.y >= l.y+l.h {
		return
	}
	n := u.top + ev.y - l.y
	if n >= len(u.c.procs.list) {
		u.selected, u.follow = -1, 0
		return
	}
	if n == u.selected {
		u.processKey("enter")
		return
	}
	u.selected, u.follow = n, 0
}

// edit takes a key of the filter.
func (u *ui) edit(key string) {
	s := &u.c.procs
	switch key {
	case "escape":
		u.editing, s.filter = false, u.before
	case "enter":
		u.editing = false
	case "up", "down":
		u.editing = false
		u.move(map[string]int{"up": -1, "down": 1}[key])
		return
	case "delete":
		s.filter = ""
	default:
		s.filter = edit(s.filter, key)
	}
	u.selected, u.top, u.follow = -1, 0, 0
	u.c.arrange()
}

// move moves the selection by n processes.
func (u *ui) move(n int) {
	u.follow = 0
	u.selected = min(max(u.selected+n, -1), len(u.c.procs.list)-1)
	if u.selected < 0 {
		u.top = 0
	}
}

// chosen returns the process that is selected, or that of the details.
func (u *ui) chosen() *process {
	s := &u.c.procs
	if u.selected >= 0 && u.selected < len(s.list) {
		return s.list[u.selected]
	}
	if s.detail != nil {
		return s.detail.p
	}
	return nil
}

// processKey acts on a key of the box proc.
func (u *ui) processKey(key string) {
	s := &u.c.procs
	switch key {
	case "up", "wheelup":
		u.move(-1)
	case "down", "wheeldown":
		u.move(1)
	case "pageup":
		u.move(-u.rows())
	case "pagedown":
		u.move(u.rows())
	case "home":
		u.move(-len(s.list))
		if len(s.list) > 0 {
			u.selected = 0
		}
	case "end":
		u.move(len(s.list))
	case "left", "right":
		i := slices.Index(sortNames, u.cfg.text("proc_sorting"))
		by := 1
		if key == "left" {
			by = -1
		}
		u.option("proc_sorting", sortNames[(i+by+len(sortNames))%len(sortNames)])
	case "f", "/":
		u.editing, u.before = true, s.filter
	case "delete":
		s.filter = ""
		u.selected, u.top = -1, 0
		u.c.arrange()
	case "c":
		u.cfg.flip("proc_per_core")
		// The next sample counts the other way, and the numbers that show
		// change at once.
		f := float64(max(len(u.c.cpu.cores), 1))
		if !u.cfg.on("proc_per_core") {
			f = 1 / f
		}
		for _, p := range s.all {
			p.cpu *= f
		}
		u.c.arrange()
	case "r":
		u.option("proc_reversed", strconv.FormatBool(!u.cfg.on("proc_reversed")))
	case "e":
		u.option("proc_tree", strconv.FormatBool(!u.cfg.on("proc_tree")))
	case "%":
		u.cfg.flip("proc_mem_bytes")
	case "u":
		if s.paused = !s.paused; !s.paused {
			u.fresh()
		}
	case " ", "C", "E":
		u.branch(key)
	case "enter", "F", "t", "k", "s", "N":
		if p := u.chosen(); p != nil {
			u.processAct(key, p)
		}
	}
}

// branch opens and closes branches of the tree.
func (u *ui) branch(key string) {
	s := &u.c.procs
	if !u.cfg.on("proc_tree") {
		return
	}
	var list []*process
	if key == "E" {
		for _, p := range s.all {
			if len(p.children) > 0 {
				list = append(list, p)
			}
		}
	} else if p := u.chosen(); p != nil {
		list = []*process{p}
		if key == "C" {
			list = p.children
		}
	}
	// The branches close when one of them is open.
	open := slices.ContainsFunc(list, func(p *process) bool { return len(p.children) > 0 && !s.closed[p.pid] })
	for _, p := range list {
		if len(p.children) == 0 {
			continue
		}
		if open {
			s.closed[p.pid] = true
		} else {
			delete(s.closed, p.pid)
		}
	}
	u.c.arrange()
}

// processAct acts on the process p.
func (u *ui) processAct(key string, p *process) {
	s := &u.c.procs
	to := target{p.pid, p.name, p.start}
	switch key {
	case "enter":
		if s.detail != nil && (s.detail.pid == p.pid || u.selected < 0) {
			s.detail, u.follow = nil, 0
			return
		}
		s.detail = &detail{pid: p.pid}
		u.c.readDetail()
		if u.cfg.on("proc_follow_detailed") {
			u.follow = p.pid
		}
	case "F":
		if u.follow == p.pid {
			u.follow = 0
		} else {
			u.follow = p.pid
		}
	case "t":
		u.menu = &ask{to: to, sig: int(syscall.SIGTERM)}
	case "k":
		u.menu = &ask{to: to, sig: int(syscall.SIGKILL)}
	case "s":
		u.menu = newSignalMenu(to)
	case "N":
		u.menu = &niceMenu{to: to, value: p.nice}
	}
}

// depthOf returns the colors of the terminal that the variables TERM and
// COLORTERM name.
func depthOf(term, colorterm string) depth {
	switch colorterm {
	case "truecolor", "24bit":
		return depthTrue
	}
	switch {
	case strings.HasSuffix(term, "-direct"):
		return depthTrue
	case strings.Contains(term, "256color"):
		return depth256
	}
	return depth16
}
