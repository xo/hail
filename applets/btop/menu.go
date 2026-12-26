package btop

import (
	"slices"
	"strconv"
	"strings"
	"syscall"
	"unicode"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/sigtab"
)

// menu is a box over the frame that takes the keys. key returns the menu
// that shows next, which is nil at the end.
type menu interface {
	draw(u *ui)
	key(u *ui, ev event) menu
}

// window draws an empty box of w columns and h rows in the middle of the
// screen, and returns its place. Only its own zones take the mouse.
func (u *ui) window(w, h int, title string) rect {
	w, h = min(w, u.cv.w), min(h, u.cv.h)
	r := rect{(u.cv.w - w) / 2, (u.cv.h - h) / 2, w, h}
	u.cv.zones = u.cv.zones[:0]
	u.box(r, u.one("hi_fg"), title)
	return r
}

// text writes s in the window r, in the row n, when the row is inside.
func (u *ui) text(r rect, x, n int, s string, st style) {
	if n >= 1 && n < r.h-1 {
		u.cv.put(r.x+x, r.y+n, max(r.w-1-x, 0), s, st)
	}
}

// button writes a choice in the window r, and gives the key on a click.
func (u *ui) button(r rect, x, n int, s, key string, on bool) {
	st := u.one("main_fg")
	if on {
		st = style{fg: u.theme.one["selected_fg"], bg: u.theme.one["selected_bg"], attr: bold}
	}
	u.text(r, x, n, s, st)
	if n >= 1 && n < r.h-1 {
		u.cv.zone(r.x+x, r.y+n, width(s), 1, key)
	}
}

// step moves n by a key of the arrows inside count choices.
func step(n, count int, key string) int {
	switch key {
	case "up", "left", "k", "h", "backtab", "wheelup":
		return (n + count - 1) % count
	case "down", "right", "j", "l", "tab", "wheeldown":
		return (n + 1) % count
	}
	return n
}

// mainMenu is the first menu.
type mainMenu struct{ at int }

var mainItems = []string{"Options", "Help", "Quit"}

func (m *mainMenu) draw(u *ui) {
	r := u.window(30, 9, "menu")
	u.text(r, 2, 1, "btop of hail", u.title())
	for i, s := range mainItems {
		u.button(r, 8, 3+i, cut("   "+s, 14), strconv.Itoa(i+1), i == m.at)
	}
	u.text(r, 2, 7, "↑ ↓ move, ↵ choose, Esc", u.one("inactive_fg"))
}

func (m *mainMenu) key(u *ui, ev event) menu {
	switch ev.key {
	case "escape", "m", "backspace":
		return nil
	case "q":
		u.quit = true
		return nil
	case "1", "2", "3":
		m.at = int(ev.key[0] - '1')
	case "enter", " ":
	default:
		m.at = step(m.at, len(mainItems), ev.key)
		return m
	}
	switch m.at {
	case 0:
		return &optionsMenu{}
	case 1:
		return &helpMenu{}
	}
	u.quit = true
	return nil
}

// helpMenu shows the keys.
type helpMenu struct{ top int }

// helpLines holds the keys and what they do.
var helpLines = [][2]string{
	{"Mouse 1", "Press a word in a border, choose a process."},
	{"Wheel", "Move a list."},
	{"Esc, m", "Open the menu, or close it."},
	{"F1, ?, h", "Show the keys."},
	{"F2, o", "Show the options."},
	{"1 2 3 4", "Show or hide cpu, mem, net and proc."},
	{"p, P", "Go to the next preset, or to the last one."},
	{"+, -", "Make the time of the update 100 ms longer or shorter."},
	{"Ctrl-R", "Read btop.conf again."},
	{"Ctrl-Z", "Stop btop. The command fg of the shell goes on."},
	{"q, Ctrl-C", "End btop."},
	{"d", "Show or hide the disks."},
	{"i", "Show large graphs of the disks."},
	{"b, n", "Show the network interface before or after this one."},
	{"z", "Count the totals of the network from now, or from the start."},
	{"a", "Fit the graphs of the network to what they show."},
	{"y", "Give both graphs of the network the same top."},
	{"Up, Down", "Choose a process."},
	{"PgUp, PgDn", "Move the list by a page."},
	{"Home, End", "Go to the start or the end of the list."},
	{"Left, Right", "Choose the column that sorts."},
	{"Enter", "Show the details of the process, or hide them."},
	{"f, /", "Type a filter. After ! it is a regular expression."},
	{"Delete", "Clear the filter."},
	{"c", "Count the use of a process in parts of one processor."},
	{"r", "Turn the order around."},
	{"e", "Show the processes as a tree."},
	{"Space", "Open or close a branch of the tree."},
	{"C", "Open or close the branches below a process."},
	{"E", "Open or close all branches."},
	{"%", "Show the memory of a process in bytes, or as a part."},
	{"F", "Follow the process."},
	{"u", "Stop the list, or let it go on."},
	{"t", "Send SIGTERM, after a question."},
	{"k", "Send SIGKILL, after a question. With vim_keys: K."},
	{"s", "Choose a signal."},
	{"N", "Change the nice value."},
}

func (m *helpMenu) draw(u *ui) {
	r := u.window(78, len(helpLines)+2, "help")
	rows := r.h - 2
	m.top = max(min(m.top, len(helpLines)-rows), 0)
	for i := range rows {
		if n := m.top + i; n < len(helpLines) {
			u.text(r, 2, 1+i, helpLines[n][0], style{fg: u.theme.one["hi_fg"], attr: bold})
			u.text(r, 15, 1+i, helpLines[n][1], u.one("main_fg"))
		}
	}
	if len(helpLines) > rows {
		u.tag(r.x+2, r.y+r.h-1, true, u.one("hi_fg"), tag{text: "↑ ↓ " + strconv.Itoa(m.top+1) + "/" + strconv.Itoa(len(helpLines)-rows+1), hot: -1, key: "down"})
	}
}

func (m *helpMenu) key(u *ui, ev event) menu {
	page := max(u.cv.h-4, 1)
	switch ev.key {
	case "escape", "q", "h", "?", "f1", "enter", "backspace":
		return nil
	case "m":
		return &mainMenu{}
	case "up", "k", "wheelup":
		m.top--
	case "down", "j", "wheeldown":
		m.top++
	case "pageup":
		m.top -= page
	case "pagedown", " ":
		m.top += page
	case "home":
		m.top = 0
	case "end":
		m.top = len(helpLines)
	}
	return m
}

// optionsMenu shows the options and changes them.
type optionsMenu struct {
	tab, at, top int
	// editing says that the user types a value, and input holds it.
	editing bool
	input   string
}

// options returns the options of the page that shows.
func (m *optionsMenu) options() []option {
	var list []option
	for _, o := range options {
		if o.tab == tabs[m.tab] {
			list = append(list, o)
		}
	}
	return list
}

// optionsList is the width of the list of the options, and optionsWide the
// width of the window with the texts.
const optionsList, optionsWide = 32, 80

func (m *optionsMenu) draw(u *ui) {
	list := m.options()
	r := u.window(optionsWide, 28, "options")
	x := 2
	for i, t := range tabs {
		s := strconv.Itoa(i+1) + t
		if i == m.tab {
			s = "[" + t + "]"
		}
		u.button(r, x, 1, s, strconv.Itoa(i+1), i == m.tab)
		x += width(s) + 2
	}
	// An option takes two rows: the name and the value.
	rows := max((r.h-4)/2, 1)
	m.top = max(min(m.top, m.at), m.at-rows+1)
	for i := range rows {
		n := m.top + i
		if n >= len(list) {
			break
		}
		o := list[n]
		on := n == m.at
		u.button(r, 1, 3+2*i, cut(" "+strings.ReplaceAll(o.name, "_", " "), optionsList), "option"+strconv.Itoa(n), on)
		v := u.cfg.text(o.name)
		switch {
		case on && m.editing:
			for v = m.input + "█"; width(v) > optionsList-4; {
				v = string([]rune(v)[1:])
			}
			u.text(r, 4, 4+2*i, v, u.title())
		case on:
			s := cut(v, min(width(v), optionsList-8))
			u.text(r, 2, 4+2*i, "←", u.one("hi_fg"))
			u.text(r, 4, 4+2*i, s, u.title())
			u.text(r, 5+width(s), 4+2*i, "→", u.one("hi_fg"))
			u.cv.zone(r.x+1, r.y+4+2*i, 2, 1, "left")
			u.cv.zone(r.x+5+width(s), r.y+4+2*i, 2, 1, "right")
		default:
			u.text(r, 4, 4+2*i, cut(v, min(width(v), optionsList-4)), u.one("main_fg"))
		}
	}
	if m.at < len(list) && r.w > optionsList+20 {
		o := list[m.at]
		for n := 2; n < r.h-1; n++ {
			u.text(r, optionsList+1, n, "│", u.one("div_line"))
		}
		for i, h := range o.help {
			u.text(r, optionsList+3, 3+i, h, u.one("main_fg"))
		}
		hint := "← → change"
		if o.values == nil && o.kind != isBool {
			hint += ", ↵ type a value"
		}
		u.text(r, optionsList+3, r.h-2, hint, u.one("inactive_fg"))
	}
	if len(list) > rows {
		u.tag(r.x+2, r.y+r.h-1, true, u.one("hi_fg"), tag{text: strconv.Itoa(m.at+1) + "/" + strconv.Itoa(len(list)), hot: -1})
	}
}

func (m *optionsMenu) key(u *ui, ev event) menu {
	list := m.options()
	o := list[m.at]
	if m.editing {
		switch ev.key {
		case "escape":
			m.editing = false
		case "enter":
			m.editing = false
			u.option(o.name, m.input)
		default:
			m.input = edit(m.input, ev.key)
		}
		return m
	}
	switch ev.key {
	case "escape", "q", "o", "f2", "backspace":
		return nil
	case "m":
		return &mainMenu{}
	case "tab", "backtab":
		m.tab, m.at, m.top = step(m.tab, len(tabs), ev.key), 0, 0
	case "1", "2", "3", "4", "5":
		m.tab, m.at, m.top = int(ev.key[0]-'1'), 0, 0
	case "up", "k", "wheelup", "down", "j", "wheeldown":
		m.at = step(m.at, len(list), ev.key)
	case "home", "pageup":
		m.at = 0
	case "end", "pagedown":
		m.at = len(list) - 1
	case "left", "h", "right", "l", " ":
		m.change(u, o, ev.key != "left" && ev.key != "h")
	case "enter":
		if o.kind == isBool || o.values != nil {
			m.change(u, o, true)
			break
		}
		m.editing, m.input = true, u.cfg.text(o.name)
	default:
		if n, ok := strings.CutPrefix(ev.key, "option"); ok {
			if i, err := strconv.Atoi(n); err == nil && i < len(list) {
				m.at = i
			}
		}
	}
	return m
}

// change gives the option o its next value, or the one before.
func (m *optionsMenu) change(u *ui, o option, next bool) {
	sign := 1
	if !next {
		sign = -1
	}
	v := u.cfg.text(o.name)
	values := o.values
	switch {
	case o.kind == isBool:
		values = []string{"true", "false"}
	case o.kind == isNumber:
		by := 1
		switch o.name {
		case "update_ms":
			by = minUpdate
		case "net_download", "net_upload":
			by = 10
		}
		u.option(o.name, strconv.Itoa(max(u.cfg.number(o.name)+sign*by, 0)))
		return
	case o.name == "color_theme":
		values = themes(u.inv, u.dirs)
	case o.name == "cpu_sensor":
		values = []string{"Auto"}
		for _, t := range u.c.cpu.machine.Temps {
			values = append(values, t.Sensor)
		}
	case o.name == "net_iface":
		values = append([]string{""}, u.c.net.order...)
	}
	if len(values) == 0 {
		return
	}
	i := max(slices.Index(values, v), 0)
	u.option(o.name, values[(i+sign+len(values))%len(values)])
}

// maxInput is the most characters of a value that the user types.
const maxInput = 400

// edit returns the text s after the key key.
func edit(s, key string) string {
	switch {
	case key == "backspace":
		if r := []rune(s); len(r) > 0 {
			return string(r[:len(r)-1])
		}
	case key == "ctrl-u":
		return ""
	case len([]rune(key)) == 1 && unicode.IsPrint([]rune(key)[0]) && len(s) < maxInput:
		return s + key
	}
	return s
}

// target is the process that a menu acts on.
type target struct {
	pid   int
	name  string
	start uint64
}

// String returns the number and the name.
func (t target) String() string {
	return strconv.Itoa(t.pid) + " (" + t.name + ")"
}

// send sends the signal sig to t, and returns a menu with the error, or nil.
func (u *ui) send(t target, sig int) menu {
	if p := u.c.procs.all[t.pid]; p == nil || p.dead || p.start != t.start {
		return &note{"error", []string{"The process " + t.String() + " ended."}}
	}
	if u.inv.Host.Signals == nil {
		return &note{"error", []string{"hail cannot send a signal on this system."}}
	}
	if err := u.inv.Host.Signals.Kill(t.pid, syscall.Signal(sig)); err != nil {
		return &note{"error", []string{"Signal " + strconv.Itoa(sig) + " to " + t.String() + ":", applet.ErrorText(err)}}
	}
	// The list shows soon what the signal did.
	u.soon()
	return nil
}

// signalName returns the number and the name of a signal.
func signalName(sig int) string {
	if n := sigtab.Name(sig); n != "" {
		return strconv.Itoa(sig) + " (SIG" + strings.TrimPrefix(n, "SIG") + ")"
	}
	return strconv.Itoa(sig)
}

// ask asks before it sends a signal. No is what Enter chooses at first.
type ask struct {
	to  target
	sig int
	yes bool
}

func (m *ask) draw(u *ui) {
	r := u.window(52, 7, "signal")
	center := func(n int, s string, st style) {
		u.text(r, max((r.w-width(s))/2, 1), n, s, st)
	}
	center(1, "Send signal: "+signalName(m.sig), u.title())
	center(2, "To PID: "+m.to.String(), u.one("main_fg"))
	mid := r.w / 2
	u.button(r, mid-12, 4, "   Yes   ", "y", m.yes)
	u.button(r, mid+3, 4, "   No    ", "n", !m.yes)
}

func (m *ask) key(u *ui, ev event) menu {
	switch ev.key {
	case "y", "Y":
		return u.send(m.to, m.sig)
	case "n", "N", "escape", "q":
		return nil
	case "enter", " ":
		if m.yes {
			return u.send(m.to, m.sig)
		}
		return nil
	case "left", "right", "h", "l", "tab", "backtab":
		m.yes = !m.yes
	}
	return m
}

// signalMenu chooses a signal.
type signalMenu struct {
	to   target
	list []sigtab.Entry
	at   int
	// typed is the number that the user types.
	typed string
}

// signalCols is the number of the columns of the signals.
const signalCols = 5

func newSignalMenu(to target) *signalMenu {
	m := &signalMenu{to: to}
	for _, e := range sigtab.Entries(false) {
		// A signal with two names, such as SIGCHLD and SIGCLD, shows once.
		if !slices.ContainsFunc(m.list, func(f sigtab.Entry) bool { return f.Num == e.Num }) {
			m.list = append(m.list, e)
		}
	}
	m.at = max(slices.IndexFunc(m.list, func(e sigtab.Entry) bool { return e.Num == int(syscall.SIGTERM) }), 0)
	return m
}

func (m *signalMenu) draw(u *ui) {
	rows := (len(m.list) + signalCols - 1) / signalCols
	const wide = 15
	r := u.window(signalCols*wide+4, rows+7, "signals")
	u.text(r, 2, 1, "Send a signal to PID "+m.to.String(), u.title())
	number := m.typed
	if number == "" && len(m.list) > 0 {
		number = strconv.Itoa(m.list[m.at].Num)
	}
	u.text(r, 2, 2, "Number: "+number+"█", u.one("main_fg"))
	for i, e := range m.list {
		u.button(r, 2+i%signalCols*wide, 4+i/signalCols, cut(signalName(e.Num), wide-1), "signal"+strconv.Itoa(i), i == m.at && m.typed == "")
	}
	u.text(r, 2, r.h-2, "↑ ↓ ← → choose, 0-9 type, ↵ send, Esc go back", u.one("inactive_fg"))
}

func (m *signalMenu) key(u *ui, ev event) menu {
	n := len(m.list)
	switch ev.key {
	case "escape", "q":
		return nil
	case "left", "h":
		m.typed, m.at = "", max(m.at-1, 0)
	case "right", "l":
		m.typed, m.at = "", min(m.at+1, n-1)
	case "up", "k", "wheelup":
		if m.typed = ""; m.at >= signalCols {
			m.at -= signalCols
		}
	case "down", "j", "wheeldown":
		if m.typed = ""; m.at+signalCols < n {
			m.at += signalCols
		}
	case "backspace":
		m.typed = edit(m.typed, ev.key)
	case "enter":
		sig := 0
		if m.typed != "" {
			sig, _ = strconv.Atoi(m.typed)
		} else if n > 0 {
			sig = m.list[m.at].Num
		}
		if sig < 1 || sig > sigtab.Max() {
			m.typed = ""
			return m
		}
		return u.send(m.to, sig)
	default:
		if i, ok := strings.CutPrefix(ev.key, "signal"); ok {
			k, _ := strconv.Atoi(i)
			if m.typed = ""; m.at == k {
				return u.send(m.to, m.list[k].Num)
			}
			m.at = min(k, n-1)
		} else if ev.key >= "0" && ev.key <= "9" && len(ev.key) == 1 && len(m.typed) < 2 {
			m.typed += ev.key
		}
	}
	return m
}

// niceMenu changes the nice value of a process.
type niceMenu struct {
	to    target
	value int
	typed string
}

// The limits of a nice value.
const minNice, maxNice = -20, 19

func (m *niceMenu) draw(u *ui) {
	r := u.window(52, 8, "nice")
	u.text(r, 2, 1, "Nice value of PID "+m.to.String(), u.title())
	v := strconv.Itoa(m.value)
	if m.typed != "" {
		v = m.typed
	}
	u.text(r, 2, 3, "Value from -20 to 19: "+v+"█", u.one("main_fg"))
	u.text(r, 2, 5, "↑ ↓ by 1, ← → by 5, 0-9 and - type", u.one("inactive_fg"))
	u.text(r, 2, 6, "↵ set, Esc go back", u.one("inactive_fg"))
}

func (m *niceMenu) key(u *ui, ev event) menu {
	move := func(by int) {
		m.typed, m.value = "", min(max(m.value+by, minNice), maxNice)
	}
	switch ev.key {
	case "escape", "q":
		return nil
	case "up", "k", "wheelup":
		move(1)
	case "down", "j", "wheeldown":
		move(-1)
	case "right", "l":
		move(5)
	case "left", "h":
		move(-5)
	case "backspace":
		m.typed = edit(m.typed, ev.key)
	case "enter":
		if m.typed != "" {
			v, err := strconv.Atoi(m.typed)
			if err != nil || v < minNice || v > maxNice {
				m.typed = ""
				return m
			}
			m.value = v
		}
		return u.renice(m.to, m.value)
	default:
		if len(ev.key) == 1 && len(m.typed) < 3 && (ev.key >= "0" && ev.key <= "9" || ev.key == "-" && m.typed == "") {
			m.typed += ev.key
		}
	}
	return m
}

// renice gives t the nice value v.
func (u *ui) renice(t target, v int) menu {
	if p := u.c.procs.all[t.pid]; p == nil || p.dead || p.start != t.start {
		return &note{"error", []string{"The process " + t.String() + " ended."}}
	}
	if u.inv.Host.Priority == nil {
		return &note{"error", []string{"hail cannot change a nice value on this system."}}
	}
	if err := u.inv.Host.Priority.SetPriority(applet.PrioProcess, t.pid, v); err != nil {
		return &note{"error", []string{"Nice value of " + t.String() + ":", applet.ErrorText(err)}}
	}
	u.soon()
	return nil
}

// note shows a message until the next key.
type note struct {
	title string
	lines []string
}

func (m *note) draw(u *ui) {
	w := 30
	for _, l := range m.lines {
		w = max(w, width(l)+4)
	}
	r := u.window(w, len(m.lines)+4, m.title)
	for i, l := range m.lines {
		u.text(r, 2, 1+i, l, u.one("main_fg"))
	}
	u.button(r, 2, len(m.lines)+2, "  Ok  ", "enter", true)
}

func (m *note) key(u *ui, ev event) menu {
	if ev.key == "wheelup" || ev.key == "wheeldown" || ev.key == "" {
		return m
	}
	return nil
}
