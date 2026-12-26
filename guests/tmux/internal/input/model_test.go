package input

import (
	"encoding/hex"
	"fmt"
	"strings"
	"time"

	"github.com/xo/hail/guests/tmux/internal/char"
	"github.com/xo/hail/guests/tmux/internal/colour"
	"github.com/xo/hail/guests/tmux/internal/grid"
	"github.com/xo/hail/guests/tmux/internal/screen"
)

// model is a server with two panes in one window, a parser without a pane, and
// two clients. It runs the operations of test/oracle/input.c and gives the same
// answers.
type model struct {
	log    strings.Builder
	now    time.Time
	shared *screen.Shared
	server options
	window options

	timers []*timer
	number int

	panes  [2]*pane
	plain  *pane
	name   string
	rename int64 // automatic-rename of the window, or -1

	clients [2]*client
	buffers [][]byte
}

type options map[string]int64

func (o options) Number(name string) int64 {
	n, ok := o[name]
	if !ok {
		panic("no option " + name)
	}
	return n
}

type timer struct {
	owner  any
	kind   uint8
	at     time.Time
	number int
	expire func()
}

type client struct {
	m        *model
	index    int
	attached bool
	activity int
	fg, bg   colour.Colour
	theme    colour.Theme
	requests Requests
}

func (c *client) Requests() *Requests { return &c.requests }

func (c *client) AskPalette(n int) {
	c.m.logf("ask:%d:%s", c.index, text(fmt.Sprintf("\x1b]4;%d;?\x1b\\", n)))
}

func (c *client) AskClipboard() { c.m.logf("ask:%d:Ms::?", c.index) }

func newModel() *model {
	return &model{
		now: time.UnixMilli(1785600000000),
		server: options{
			"input-buffer-size": 1048576, "set-clipboard": 1, "get-clipboard": 1, "extended-keys": 0,
		},
		window: options{
			"allow-set-title": 1, "allow-rename": 0, "allow-passthrough": 0, "cursor-style": 0,
			"automatic-rename": 1, "scroll-on-clear": 1, "alternate-screen": 1,
		},
	}
}

func (m *model) logf(format string, args ...any) {
	fmt.Fprintf(&m.log, format+" ", args...)
}

func text[T string | []byte](s T) string {
	if len(s) == 0 {
		return "-"
	}
	return hex.EncodeToString([]byte(s))
}

// pane is a pane of the model with its host, or the parser without a pane.
type pane struct {
	m       *model
	index   int
	sx, sy  int
	base    *screen.Screen
	other   *screen.Screen
	view    *screen.Pane
	palette *colour.Palette
	parser  *Parser

	redraw, themeChanged, dead bool

	// The colors of the pane as C tmux keeps them. A reset of the palette
	// does not change them.
	fresh  bool
	fg, bg colour.Colour

	status  ProgramStatus
	line    string
	known   bool
	started time.Time
}

func (p *pane) startTimer(owner any, kind uint8, d time.Duration, expire func()) {
	p.stopTimer(owner, kind)
	p.m.number++
	p.m.timers = append(p.m.timers, &timer{owner, kind, p.m.now.Add(d), p.m.number, expire})
}

func (p *pane) stopTimer(owner any, kind uint8) {
	for i, t := range p.m.timers {
		if t.owner == owner && t.kind == kind {
			p.m.timers = append(p.m.timers[:i:i], p.m.timers[i+1:]...)
			return
		}
	}
}

// clock is the timers of a parser. A type of its own is needed because the pane
// has timers too.
type clock struct{ p *pane }

func (c clock) Now() time.Time { return c.p.m.now }
func (c clock) StartTimer(t Timer, d time.Duration) {
	c.p.startTimer(c, uint8(t), d, func() { c.p.parser.Expire(t) })
}
func (c clock) StopTimer(t Timer) { c.p.stopTimer(c, uint8(t)) }

func (p *pane) StartTimer(t screen.Timer, d time.Duration) {
	p.startTimer(p, uint8(t), d, func() { p.view.Expire(t) })
}
func (p *pane) StopTimer(t screen.Timer) { p.stopTimer(p, uint8(t)) }

func (p *pane) Draw(c *screen.Command) {
	p.m.logf("draw:%d:%d:%d%s", c.Op, c.X, c.Y, func() string {
		switch c.Op {
		case screen.OpCells, screen.OpRawString:
			invisible := 0
			if c.InvisiblePanes {
				invisible = 1
			}
			return fmt.Sprintf(":%d:%s", invisible, text(c.Text))
		case screen.OpSetSelection:
			return ":" + c.Clipboard + ":" + text(c.Text)
		}
		return ""
	}())
}

func (p *pane) Style() screen.Style {
	if !p.fresh {
		p.fresh, p.fg, p.bg = true, p.palette.FG, p.palette.BG
	}
	return screen.Style{FG: p.fg, BG: p.bg, Palette: p.palette}
}
func (p *pane) Visible(x, _, n int) []screen.Span { return []screen.Span{{X: x, N: n}} }
func (p *pane) AwaitsRedraw() bool                { return p.redraw }
func (p *pane) Redraw()                           { p.redraw = true }
func (p *pane) RedrawScrollbar()                  {}
func (p *pane) Damage(x, y, sx, sy int)           { p.m.logf("damage:%d:%d:%d:%d", x, y, sx, sy) }
func (p *pane) DamageScroll(x, y, sx, sy int)     { p.Damage(x, y, sx, sy) }
func (p *pane) IsDamaged() bool                   { return false }
func (p *pane) IsActive() bool                    { return p.index == 0 }
func (p *pane) IsObscured() bool                  { return false }
func (p *pane) HasPrompt() bool                   { return false }
func (p *pane) HasScrollbarOverlay() bool         { return false }
func (p *pane) ScrollOnClear() bool               { return p.m.window["scroll-on-clear"] != 0 }
func (p *pane) AlternateScreen() bool             { return p.m.window["alternate-screen"] != 0 }
func (p *pane) CursorMoved()                      {}
func (p *pane) AlternateChanged(bool)             { p.m.logf("alternate") }

func (p *pane) HasTerminal() bool { return !p.dead }
func (p *pane) Reply(s string) {
	if !p.dead {
		p.m.logf("reply:%d:%s", p.index, text(s))
	}
}
func (p *pane) ProgramStatus() ProgramStatus      { return p.status }
func (p *pane) SetProgramStatus(st ProgramStatus) { p.status = st }
func (p *pane) Output()                           {}
func (p *pane) Bell()                             { p.m.logf("pane-bell alert") }
func (p *pane) TitleChanged(title string)         { p.m.logf("pane-title-changed:%s", text(title)) }
func (p *pane) InfoChanged()                      { p.m.logf("info") }
func (p *pane) PromptShown()                      { p.m.logf("pane-shell-prompt") }
func (p *pane) CommandStarted(line string, ok bool) {
	p.line, p.known, p.started = line, ok, p.m.now
	p.m.logf("pane-command-started%s:duration=0", p.commandLine())
}

func (p *pane) CommandFinished(status int) {
	duration := ""
	if !p.started.IsZero() {
		duration = fmt.Sprintf(":duration=%d", p.m.now.Unix()-p.started.Unix())
	}
	p.m.logf("pane-command-finished%s:status=%d%s", p.commandLine(), status, duration)
}

func (p *pane) commandLine() string {
	if !p.known {
		return ""
	}
	return ":line=" + text(p.line)
}

func (p *pane) CellSize() (x, y int) { return 7, 13 }
func (p *pane) Rename(name string) {
	m := p.m
	if name != "" {
		m.rename = 0
	} else if m.rename = -1; m.window["automatic-rename"] != 0 {
		return
	}
	s := m.shared.New(1, 1, 0)
	s.SetTitle(name, true)
	m.name = s.Title
}

func (p *pane) shownBy(f func(*client) bool) *client {
	for _, c := range p.m.clients {
		if c.attached && f(c) {
			return c
		}
	}
	return nil
}

func (p *pane) Foreground() colour.Colour {
	if fg := p.Style().FG; !fg.IsDefault() {
		return fg
	}
	if c := p.shownBy(func(c *client) bool { return c.fg != colour.None }); c != nil {
		return c.fg
	}
	return colour.None
}

func (p *pane) Background() colour.Colour {
	if bg := p.Style().BG; !bg.IsDefault() {
		return bg
	}
	if c := p.shownBy(func(c *client) bool { return c.bg != colour.None }); c != nil {
		return c.bg
	}
	return colour.None
}

func (p *pane) ColoursChanged(background bool) {
	p.fresh = false
	p.themeChanged = p.themeChanged || background
}
func (p *pane) ForgetThemeChange() { p.themeChanged = false }
func (p *pane) TellTheme() colour.Theme {
	p.themeChanged = false
	light := p.shownBy(func(c *client) bool { return c.theme == colour.ThemeLight }) != nil
	dark := p.shownBy(func(c *client) bool { return c.theme == colour.ThemeDark }) != nil
	switch {
	case dark && !light:
		return colour.ThemeDark
	case light && !dark:
		return colour.ThemeLight
	}
	return p.Background().Theme()
}

func (p *pane) ClipboardSet() { p.m.logf("pane-set-clipboard") }
func (p *pane) AddBuffer(b []byte) {
	if len(b) > 0 {
		p.m.buffers = append(p.m.buffers, b)
		p.m.logf("paste-buffer-changed")
	}
}

func (p *pane) NewestBuffer() ([]byte, bool) {
	if n := len(p.m.buffers); n > 0 {
		return p.m.buffers[n-1], true
	}
	return nil, false
}

func (p *pane) Terminal() Terminal {
	var best *client
	for _, c := range p.m.clients {
		if c.attached && (best == nil || c.activity > best.activity) {
			best = c
		}
	}
	if best == nil {
		return nil
	}
	return best
}

func (p *pane) SIXEL(_ *screen.Writer, data []byte, background int, bg colour.Colour) {
	p.m.logf("sixel:%d:%s:%d", background, text(data), bg)
}

func (p *pane) Kitty(_ *screen.Writer, data []byte, bg colour.Colour) string {
	p.m.logf("kitty:%s:%d", text(data), bg)
	if len(data)%2 != 0 {
		return fmt.Sprintf("kitty%d", len(data))
	}
	return ""
}

func (p *pane) Close() {}

func (p *pane) newParser() {
	cfg := Config{Server: p.m.server, Pane: p.m.window, Timers: clock{p}, Version: "next-3.9"}
	if p.view != nil {
		cfg.View, cfg.Host, cfg.Palette, cfg.Images = p.view, p, p.palette, p
	}
	p.parser = New(cfg)
}

func (m *model) make(sx, sy, history int) {
	if m.shared != nil {
		for _, p := range []*pane{m.panes[0], m.panes[1], m.plain} {
			p.parser.Close()
		}
	}
	m.timers, m.name, m.rename = nil, "window", -1
	var extended bool
	if m.shared != nil {
		extended = m.shared.ExtendedKeysAlways
	}
	links := grid.NewLinkPool()
	if m.shared != nil {
		links = m.shared.Links
	}
	m.shared = &screen.Shared{
		Pool: grid.NewPool(char.NewTable(), m.now), Links: links, ExtendedKeysAlways: extended, VariationWide: true,
	}
	for i := range 3 {
		p := &pane{m: m, index: i, sx: sx, sy: sy, base: m.shared.New(sx, sy, history)}
		if i < 2 {
			p.palette = colour.NewPalette()
			p.base.SetTitle("title", false)
			p.other = m.shared.New(sx, sy, 0)
			p.view = screen.NewPane(p.base, p)
			m.panes[i] = p
		} else {
			m.plain = p
		}
		p.newParser()
	}
	for i := range m.clients {
		m.clients[i] = &client{m: m, index: i, fg: colour.None, bg: colour.None}
	}
}

func (m *model) wait(d time.Duration) {
	end := m.now.Add(d)
	for {
		var next *timer
		for _, t := range m.timers {
			if !t.at.After(end) && (next == nil || t.at.Before(next.at) || t.at.Equal(next.at) && t.number < next.number) {
				next = t
			}
		}
		if next == nil {
			break
		}
		m.now = next.at
		(&pane{m: m}).stopTimer(next.owner, next.kind)
		next.expire()
	}
	m.now = end
}

func unhex(s string) []byte {
	if s == "-" {
		return nil
	}
	b, err := hex.DecodeString(s)
	if err != nil {
		panic(err)
	}
	return b
}

// do runs one operation and returns the answer.
func (m *model) do(line string) string {
	m.log.Reset()
	f := strings.Fields(line)
	arg := func(i int) (n int) {
		if _, err := fmt.Sscan(f[i], &n); err != nil {
			panic(line)
		}
		return n
	}
	index, dump := 0, false
	at := func() *pane {
		if index = arg(1); index == 2 {
			return m.plain
		}
		return m.panes[index]
	}
	if m.shared != nil {
		m.panes[0].redraw, m.panes[1].redraw = false, false
	}
	switch f[0] {
	case "new":
		m.make(arg(1), arg(2), arg(3))
	case "parse":
		if p := at(); p == m.plain {
			p.parser.ParseScreen(p.base, unhex(f[2]))
		} else {
			p.parser.Parse(unhex(f[2]))
		}
	case "reset":
		at().parser.Reset(arg(2) != 0)
	case "free":
		p := at()
		p.parser.Close()
		p.newParser()
	case "wait":
		m.wait(time.Duration(arg(1)) * time.Millisecond)
	case "server":
		m.server[f[1]] = int64(arg(2))
		if m.shared != nil {
			m.shared.ExtendedKeysAlways = m.server["extended-keys"] == 2
		}
	case "window":
		m.window[f[1]] = int64(arg(2))
	case "mode":
		p := at()
		if p.view.Shown = p.base; arg(2) != 0 {
			p.view.Shown = p.other
		}
	case "terminal":
		at().dead = arg(2) == 0
	case "client":
		c := m.clients[arg(1)]
		c.attached, c.activity = arg(2) != 0, arg(3)
	case "colours":
		c := m.clients[arg(1)]
		c.fg, c.bg, c.theme = colour.Colour(arg(2)), colour.Colour(arg(3)), colour.Theme(arg(4))
		m.panes[0].themeChanged = true
	case "palette":
		m.clients[arg(1)].requests.Palette(arg(2), colour.Colour(arg(3)))
	case "clipboard":
		m.clients[arg(1)].requests.Clipboard(byte(arg(2)), unhex(f[3]))
	case "cancel":
		m.clients[arg(1)].requests.Cancel()
	case "dump":
		at()
		dump = true
	default:
		panic(line)
	}
	m.log.WriteString("| ")
	if index == 2 {
		m.plain.print(dump)
	} else {
		m.panes[index].print(dump)
	}
	return m.log.String()
}

// hasher makes the hash of a screen. With dump, it also prints the values.
type hasher struct {
	hash uint64
	log  *strings.Builder
	dump bool
}

func (h *hasher) emit(list ...uint32) {
	for _, v := range list {
		h.hash = (h.hash ^ uint64(v)) * 1099511628211
		if h.dump {
			fmt.Fprintf(h.log, "%x ", v)
		}
	}
}

func (h *hasher) walk(g *grid.Grid) {
	history := uint32(0)
	if g.History {
		history = 1
	}
	h.emit(uint32(g.SX), uint32(g.SY), uint32(g.HScrolled), uint32(g.HSize), history)
	for y := range g.Rows() {
		l := g.Line(y)
		if h.dump {
			fmt.Fprintf(h.log, "/%d: ", y)
		}
		o := l.OSC133
		h.emit(uint32(l.Used()), uint32(l.Size()), uint32(l.Flags), uint32(o.PromptCol), uint32(o.CommandCol),
			uint32(o.OutputStartCol), uint32(o.OutputEndCol), uint32(o.ExitStatus))
		for x := range l.Size() {
			c := g.Cell(x, y)
			for _, b := range c.Data.Bytes[:c.Data.Size] {
				h.emit(uint32(b))
			}
			h.emit(uint32(c.Data.Width), uint32(c.Attr), uint32(c.Flags), uint32(c.FG), uint32(c.BG), uint32(c.US), c.Link)
		}
	}
}

func (p *pane) print(dump bool) {
	m, s := p.m, p.base
	fmt.Fprintf(&m.log, "%d:%d:%x:%d:%d:%d:%d:%d:%d:%s:%s:", s.X, s.Y, uint32(s.Mode), s.Upper, s.Lower,
		s.CursorStyle, s.CursorColour, s.Progress.State, s.Progress.Percent, text(s.Title), text(s.Path))
	for x := range s.SX() {
		if s.HasTab(x) {
			m.log.WriteByte('1')
		} else {
			m.log.WriteByte('0')
		}
	}
	h := &hasher{14695981039346656037, &m.log, dump}
	h.walk(s.Grid)
	x, y, _ := s.SavedCursor()
	h.emit(uint32(x), uint32(y))
	if s.IsAlternate() {
		h.walk(s.SavedGrid())
	}
	fmt.Fprintf(&m.log, " %x ", h.hash)
	pending := p.parser.Pending()
	if n := len(pending); n > 100 {
		fmt.Fprintf(&m.log, "%d:", n)
		pending = pending[n-100:]
	}
	m.logf("%s", text(pending))
	if p.view == nil {
		return
	}
	theme, st := 0, p.status
	if p.themeChanged {
		theme = 1
	}
	m.logf("%d:%s:%s:%s:%s", theme, text(st.State), text(st.Kind), text(st.Name), text(st.Message))
	fmt.Fprintf(&m.log, "%s:%d:", text(m.name), m.rename)
	if b, ok := p.NewestBuffer(); ok {
		m.log.WriteString(text(b))
	}
	h = &hasher{14695981039346656037, &m.log, dump}
	h.emit(uint32(p.palette.FG), uint32(p.palette.BG))
	for n := range colour.Colour(256) {
		h.emit(uint32(p.palette.Get(n | colour.Flag256)))
	}
	fmt.Fprintf(&m.log, " %x", h.hash)
}
