package server

import (
	"context"
	"fmt"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/xo/hail/guests/tmux/internal/grid"
	"github.com/xo/hail/guests/tmux/internal/key"
	"github.com/xo/hail/guests/tmux/internal/screen"
)

// The tests here draw the status line, prompts and menus without a terminal, and
// compare them with a C tmux that runs in a pane of another C tmux.

// newTestServer returns a server with a session and a client of 80x24, and
// without a socket. Nothing runs in the pane.
func newTestServer(t *testing.T) (*server, *client) {
	t.Helper()
	s, err := newServer(Config{Dir: "/", Home: t.TempDir(), Shell: "/bin/sh", Name: "tmux"})
	if err != nil {
		t.Fatal(err)
	}
	s.startHooks()
	s.configured.done = true
	c := &client{
		srv: s, name: "test", flags: clientIdentified | clientFocused | clientUTF8 | clientAttached, uid: -1,
		table: s.keyTable("root", true), themeColours: noThemeColours(), stdin: nil,
	}
	c.environ = s.environ
	c.queue = &queue{srv: s, client: c}
	c.tty = newClientTTY(c)
	c.initStatus()
	c.mouse.reset()
	s.clients = append(s.clients, c)
	ses := s.newSession(sessionConfig{name: "0", cwd: "/", environ: s.environ, options: s.sessionOptions.NewChild()})
	sp := &spawn{session: ses, client: c, index: -1, flags: spawnEmpty}
	if _, err := sp.window(); err != nil {
		t.Fatal(err)
	}
	c.setSession(ses)
	ses.current.window.resize(windowSize{width: 80, height: 23})
	c.turn()
	c.clearMessage() // from default keys whose commands are not ported yet
	c.status.messageTimer.stop()
	return s, c
}

// run runs commands as the client.
func (c *client) run(t *testing.T, line string) {
	t.Helper()
	list, err := c.srv.parser(c).String(nil, line)
	if err != nil {
		t.Fatalf("%s: %v", line, err)
	}
	c.queue.append(c.srv.commandItems(list, nil))
	c.turn()
}

// turn runs what waits in the queues.
func (c *client) turn() {
	for {
		n := c.srv.queue.run() + c.queue.run()
		for _, fn := range c.srv.takeEvents() {
			fn()
			n++
		}
		if n == 0 {
			return
		}
	}
}

// typeKeys gives the client keys, each by its name.
func (c *client) typeKeys(t *testing.T, names ...string) {
	t.Helper()
	for _, name := range names {
		k := key.Parse(name, keyChars{c.srv.chars})
		if k == key.Unknown {
			t.Fatalf("no key %q", name)
		}
		c.handleKey(&keyEvent{key: k})
		c.turn()
	}
}

// statusScreen returns the screen of the status line, the first row of the
// terminal that shows it, and how many rows it has. A message shows on one row
// when there is no status line.
func (c *client) statusScreen() (scr *screen.Screen, y, rows int) {
	rows = c.statusLines()
	if c.message != nil || c.prompt != nil {
		rows = max(rows, 1)
	}
	if c.session.options.Number("status-position") != 0 {
		_, height := c.tty.size()
		y = height - rows
	}
	return c.status.active, y, rows
}

// look is a cell as the outer tmux or the port shows it.
type look struct{ text, style string }

// looks reads lines of capture-pane -e. A line starts with the style at the end
// of the one before.
func looks(lines []string, width int) [][]look {
	list := make([][]look, len(lines))
	attrs, fg, bg, charset := map[string]bool{}, "39", "49", false
	for i, line := range lines {
		list[i] = lineLooks(line, width, attrs, &fg, &bg, &charset)
	}
	return list
}

func lineLooks(line string, width int, attrs map[string]bool, fg, bg *string, charset *bool) []look {
	var list []look
	current := func(at int) string {
		if line[at] == ' ' && len(attrs) == 0 && *bg == "49" {
			return " fg39 bg49 false" // the color of a blank does not show
		}
		names := make([]string, 0, len(attrs))
		for name := range attrs {
			names = append(names, name)
		}
		slices.Sort(names)
		return fmt.Sprintf("%s fg%s bg%s %v", strings.Join(names, ","), *fg, *bg, *charset)
	}
	for i := 0; i < len(line); {
		switch {
		case strings.HasPrefix(line[i:], "\x1b["):
			end := i + strings.IndexByte(line[i:], 'm')
			for code := range strings.SplitSeq(line[i+2:end], ";") {
				n, _ := strconv.Atoi(code)
				switch {
				case n == 0:
					clear(attrs)
					*fg, *bg = "39", "49"
				case n >= 30 && n < 40 || n >= 90 && n < 100:
					*fg = code
				case n >= 40 && n < 50 || n >= 100:
					*bg = code
				default:
					attrs[code] = true
				}
			}
			i = end + 1
		case line[i] == '\x0e' || line[i] == '\x0f':
			*charset = line[i] == '\x0e'
			i++
		default:
			n := 1
			for i+n < len(line) && line[i+n]&0xc0 == 0x80 {
				n++
			}
			list = append(list, look{line[i : i+n], current(i)})
			i += n
		}
	}
	for len(list) < width {
		list = append(list, look{" ", " fg39 bg49 false"})
	}
	return list
}

var acs = strings.NewReplacer(
	"j", "┘", "k", "┐", "l", "┌", "m", "└", "n", "┼", "q", "─", "t", "├", "u", "┤", "v", "┴", "w", "┬", "x", "│", "+", "→",
)

// screenLooks returns the cells of a row of a screen.
func screenLooks(scr *screen.Screen, y int) []look {
	last := grid.DefaultCell()
	line := scr.Grid.StringCells(0, scr.Grid.HSize+y, scr.SX(), &last, grid.StringWithSequences|grid.StringEmptyCells, scr.Links)
	list := looks([]string{line}, scr.SX())[0]
	// The terminal of the outer tmux shows lines as UTF-8.
	for i := range list {
		if style, ok := strings.CutSuffix(list[i].style, " true"); ok {
			list[i] = look{acs.Replace(list[i].text), style + " false"}
		}
	}
	return list
}

// oracle is a C tmux in a pane of another one.
type oracle struct {
	t   *testing.T
	bin string
	env []string
	// about says what the test does, for an error.
	about func() string
	// light is true after typed reported a light theme.
	light bool
	// clicked is when C had read the last event of the mouse.
	clicked time.Time
}

func newOracle(t *testing.T) *oracle {
	t.Helper()
	bin, err := filepath.Abs("../../test/.oracle/current/tmux")
	if err == nil {
		_, err = os.Stat(bin)
	}
	if err != nil {
		t.Skip("no C tmux")
	}
	dir, err := os.MkdirTemp("", "tmux-status") //nolint:usetesting // the path of a socket has to be short
	if err != nil {
		t.Fatal(err)
	}
	o := &oracle{t: t, bin: bin, env: []string{
		"TMUX_TMPDIR=" + dir, "PATH=/usr/bin:/bin", "TERM=screen", "LC_ALL=C.UTF-8", "HOME=/nonexistent", "SHELL=/bin/sh",
	}}
	t.Cleanup(func() {
		_, _ = o.try("in", "kill-server")
		_, _ = o.try("out", "kill-server")
		_ = os.RemoveAll(dir)
	})
	o.in("new-session", "-d", "-s0", "-x80", "-y24", "exec sleep 1000")
	o.out("new-session", "-d", "-x80", "-y24", "TMUX= exec "+bin+" -Lin attach")
	o.out("set", "-g", "status", "off")
	for range 200 {
		if o.in("list-clients") != "" {
			return o
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("the C client does not attach")
	return nil
}

func (o *oracle) try(name string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	c := exec.CommandContext(ctx, o.bin, append([]string{"-L" + name, "-f/dev/null"}, args...)...)
	c.Env = o.env
	out, err := c.CombinedOutput()
	return strings.TrimSuffix(string(out), "\n"), err
}

func (o *oracle) must(name string, args ...string) string {
	o.t.Helper()
	out, err := o.try(name, args...)
	if err != nil {
		if o.about != nil {
			args = append(args, o.about())
		}
		o.t.Fatalf("%q: %v: %s", args, err, out)
	}
	return out
}

func (o *oracle) in(args ...string) string  { o.t.Helper(); return o.must("in", args...) }
func (o *oracle) out(args ...string) string { o.t.Helper(); return o.must("out", args...) }

// both runs commands in the C tmux and in the port.
func (o *oracle) both(c *client, line string) {
	o.t.Helper()
	o.in("source-file", o.file(line))
	c.run(o.t, line)
	// The status line below a prompt is the last one without a prompt.
	c.makeStatusLine()
}

// shownArea is an area of the terminal with what the port shows there.
type shownArea struct {
	x, y int
	rows [][]look
}

func (p *shownArea) text() string {
	var b strings.Builder
	for _, row := range p.rows {
		for _, l := range row {
			b.WriteString(l.text)
		}
		b.WriteByte('\n')
	}
	return b.String()
}

func (c *client) statusPlace() shownArea {
	c.makeStatusLine()
	scr, y, n := c.statusScreen()
	p := shownArea{y: y}
	for i := range n {
		p.rows = append(p.rows, screenLooks(scr, i))
	}
	return p
}

// expect waits until the C tmux shows what the port does, and the cursor is at
// the same place. A negative x is for no cursor.
func (o *oracle) expect(what string, p shownArea, x, y int) bool {
	o.t.Helper()
	cursor := ""
	if x >= 0 {
		cursor = fmt.Sprintf("%d,%d", x, y)
	}
	var got string
	for range 150 {
		lines := strings.Split(o.out("capture-pane", "-peN", ";", "display-message", "-p", "#{cursor_x},#{cursor_y}"), "\n")
		at := lines[len(lines)-1]
		screen := looks(lines[:len(lines)-1], 80)
		got = ""
		for i, row := range p.rows {
			have := screen[p.y+i]
			column := 0
			for j, l := range row {
				if p.x+j >= len(have) || have[p.x+j] != l {
					g := look{"(none)", ""}
					if p.x+j < len(have) {
						g = have[p.x+j]
					}
					got += fmt.Sprintf("row %d column %d: C has %q, the port %q\n", i, column, g, l)
					break
				}
				column++
			}
			if got != "" {
				got += fmt.Sprintf("C:    %q\nport: %q\n", lines[p.y+i], p.text())
				break
			}
		}
		if cursor != "" && at != cursor {
			got += "the cursor of C is at " + at + ", and of the port at " + cursor + "\n"
		}
		if got == "" {
			return true
		}
		time.Sleep(10 * time.Millisecond)
	}
	o.t.Errorf("%s:\n%s", what, got)
	return false
}

const plainStyles = `set -g message-style "bg=yellow,fg=black,fill=yellow"
set -g message-command-style "bg=black,fg=yellow,fill=black"
set -g status-style "bg=green,fg=black"
set -g menu-style "bg=blue,fg=white"
set -g menu-selected-style "bg=yellow,fg=black"
set -g menu-border-style "fg=red"
set -g status-format[0] "#[align=left]left#[align=centre]mid#[align=right,fg=red]right"
set -g status-format[1] "second #[range=window|0]zero#[norange] #[align=right]end"
`

var promptWords = []string{
	"split", "sp", "display-", "mai", "main-v", "status-", "a-b", "x", "中文", "é", "e\u0301", " ", "  ", "word one", "/a/b",
}

var promptKeys = []string{
	"Left", "Right", "Home", "End", "C-a", "C-e", "C-b", "C-f", "BSpace", "DC", "C-d", "C-u", "C-k", "C-w", "C-y", "C-t",
	"M-b", "M-f", "C-Left", "C-Right", "Up", "Down", "C-p", "C-n", "Tab", "Tab", "BTab", "C-v", "C-h", "F1", "KP5", "Space",
	"C-r", "C-s", "Escape", "b", "e", "w", "B", "E", "W", "0", "$", "h", "l", "X", "D", "A", "I", "i", "p", "C", "s", "S",
}

// TestPromptOracle types the same keys into both.
func TestPromptOracle(t *testing.T) {
	t.Parallel()
	o := newOracle(t)
	_, c := newTestServer(t)
	o.both(c, plainStyles)
	o.in("set-buffer", "paste 中 me")
	c.srv.addBuffer("", []byte("paste 中 me"))
	r := rand.New(rand.NewPCG(1, testSeed()))
	steps := 0
	for i := range 80 {
		if i == 40 {
			o.both(c, "set -g status-keys vi")
		}
		if i%10 == 0 {
			width := []string{"100%", "20", "50%", "11"}[r.IntN(4)]
			align := []string{"left", "centre", "right"}[r.IntN(3)]
			o.both(c, fmt.Sprintf("set -g message-style 'bg=yellow,fg=black,fill=yellow,width=%s,align=%s'", width, align))
		}
		flags := []string{"", "", "-e", "-i"}[r.IntN(4)]
		input := promptWords[r.IntN(len(promptWords))]
		o.both(c, fmt.Sprintf("command-prompt -b %s -I '%s' -p 'n%d' \"set -g @r '%%%%'\"", flags, input, i))
		var typed []string
		o.about = func() string { return fmt.Sprintf("prompt %d %s, input %q, keys %q", i, flags, input, typed) }
		for range 6 {
			for range 1 + r.IntN(3) {
				k := promptKeys[r.IntN(len(promptKeys))]
				if r.IntN(3) == 0 {
					k = promptWords[r.IntN(len(promptWords))]
				}
				typed = append(typed, k)
				names := []string{k}
				if key.Parse(k, keyChars{c.srv.chars}) == key.Unknown {
					names = nil //nolint:prealloc // it has few items
					for _, d := range c.srv.chars.Split(k) {
						names = append(names, strings.ReplaceAll(d.String(), " ", "Space"))
					}
				}
				for _, name := range names {
					if c.prompt != nil {
						o.in("send-keys", "-K", name)
						c.typeKeys(t, name)
					}
				}
			}
			steps++
			x, y := -1, -1
			p := c.statusPlace()
			if c.prompt != nil {
				x, y = c.statusPromptCursor()
			}
			if !o.expect(fmt.Sprintf("prompt %d %s, input %q, keys %q", i, flags, input, typed), p, x, y) {
				return
			}
			if c.prompt == nil {
				break
			}
		}
		for range 2 { // the first one can follow C-v
			if c.prompt != nil {
				o.in("send-keys", "-K", "C-c")
				c.typeKeys(t, "C-c")
			}
		}
		if c.prompt != nil {
			t.Fatal("the prompt does not close")
		}
	}
	t.Logf("compared %d states of prompts", steps)
}

// typed gives the inner C tmux input from its terminal, and returns after it
// read all of it. A report of the theme ends the input, because C shows the
// theme and does not give the report to a prompt or a menu.
func (o *oracle) typed(s string) {
	o.t.Helper()
	o.light = !o.light
	report, theme := "\x1b[?997;1n", "dark"
	if o.light {
		report, theme = "\x1b[?997;2n", "light"
	}
	o.out("send-keys", "-l", s+report)
	for range 1000 {
		if o.in("list-clients", "-F", "#{client_theme}") == theme {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	o.t.Fatalf("the C client does not read %q", s)
}

// send types a key into both.
func (o *oracle) send(c *client, name string) {
	o.t.Helper()
	o.in("send-keys", "-K", name)
	c.typeKeys(o.t, name)
}

// mouse gives both an event of the mouse at a place of the terminal. b is the
// number of the button as the terminal sends it.
func (o *oracle) mouse(c *client, b uint32, x, y int, release bool) {
	o.t.Helper()
	end := "M"
	if release {
		end = "m"
	}
	// Two quick clicks are a double click. C tells the prompt of it when its
	// timer ends, and this test gives the port no such event.
	if wait := (key.ClickTimeout+20)*time.Millisecond - time.Since(o.clicked); wait > 0 {
		time.Sleep(wait)
	}
	o.in("list-clients") // after the answer, C has seen the end of its timer
	o.typed(fmt.Sprintf("\x1b[<%d;%d;%d%s", b, x+1, y+1, end))
	o.clicked = time.Now()
	m := key.MouseEvent{
		Valid: true, X: uint32(x), Y: uint32(y), B: key.Buttons(b), StatusAt: c.statusAt(),
		StatusLines: uint32(c.statusLines()), SideAt: c.sideStatusAt(), SideWidth: uint32(c.sideStatusWidth()),
	}
	if release {
		m.B = 3
	}
	e := &keyEvent{key: key.Mouse, mouse: m}
	switch w := c.session.current.window; {
	case c.prompt != nil:
		c.promptKey(key.Mouse, &e.mouse)
	case w.menu != nil:
		if w.menu.key(c, e) {
			w.closeMenu()
		}
	}
	c.turn()
}

// TestCompleteOracle completes words, and selects matches with keys and the
// mouse.
func TestCompleteOracle(t *testing.T) {
	t.Parallel()
	o := newOracle(t)
	_, c := newTestServer(t)
	o.both(c, plainStyles)
	o.both(c, "set -g mouse on")
	r := rand.New(rand.NewPCG(2, testSeed()))
	words := []string{"split-w", "sp", "display-", "mai", "main-v", "status-", "s", "st", "xx", "", "list-", "neww"}
	steps := 0
	for i := range 60 {
		if i%15 == 0 {
			width := []string{"100%", "30", "50%", "9"}[r.IntN(4)]
			align := []string{"left", "centre", "right"}[r.IntN(3)]
			o.both(c, fmt.Sprintf("set -g message-style 'bg=yellow,fg=black,width=%s,align=%s'", width, align))
			format := []string{
				"#[dim]#{completion_prefix}#[default,bold]#{?is_selected,#[reverse],}#{completion_suffix}",
				"#{?is_selected,<#{completion_suffix}>,#{completion_suffix}}",
				"#{?#{m:*s,#{completion_suffix}},,#{completion_prefix}#{completion_suffix}}",
			}[r.IntN(3)]
			o.both(c, "set -g prompt-completion-format '"+format+"'")
		}
		input := words[r.IntN(len(words))]
		if r.IntN(2) == 0 {
			input = "x " + input
		}
		o.both(c, "command-prompt -b -I '"+input+"' 'set -g @r \"%%%\"'")
		typed := []string{"Tab"}
		o.about = func() string { return fmt.Sprintf("completion %d, input %q, keys %q", i, input, typed) }
		o.send(c, "Tab")
		for range 6 {
			if c.prompt == nil {
				break
			}
			steps++
			p := c.statusPlace()
			x, y := c.statusPromptCursor()
			if !o.expect(o.about(), p, x, y) {
				return
			}
			if r.IntN(4) == 0 {
				x := r.IntN(80)
				typed = append(typed, fmt.Sprintf("click %d", x))
				o.mouse(c, 0, x, 23, false)
				o.typed(fmt.Sprintf("\x1b[<0;%d;24m", x+1))
				continue
			}
			k := []string{"Tab", "Tab", "Tab", "BTab", "BTab", "Enter", "Left", "a", "BSpace"}[r.IntN(9)]
			if k == "Enter" && c.prompt.match == 0 {
				k = "Tab"
			}
			typed = append(typed, k)
			o.send(c, k)
		}
		if c.prompt != nil {
			o.send(c, "C-c")
		}
	}
	t.Logf("compared %d states of completion", steps)
}

func testSeed() uint64 {
	n, _ := strconv.ParseUint(os.Getenv("STATUS_SEED"), 10, 64)
	return n
}

// TestStatusOracle compares status lines, messages and the side status line.
func TestStatusOracle(t *testing.T) {
	t.Parallel()
	o := newOracle(t)
	_, c := newTestServer(t)
	o.both(c, `set -g status-style "bg=green,fg=black"; set -g side-status-style fg=green
set -g message-style "bg=yellow,fg=black"`)
	o.both(c, "set -g status-right 'R#[fg=red]x'")
	o.in("rename-window", "one")
	c.session.current.window.setName("one", false)
	steps := 0
	check := func(line string) {
		o.both(c, line)
		o.about = func() string { return line }
		steps++
		o.expect(line, c.statusPlace(), -1, 0)
		if at := c.sideStatusAt(); at != -1 {
			c.makeSideStatus()
			p := shownArea{x: at}
			if c.statusAt() == 0 {
				p.y = c.statusLines()
			}
			for y := range c.sideStatusRows() {
				p.rows = append(p.rows, screenLooks(c.sideStatus.screen, y))
			}
			steps++
			o.expect(line+" (side)", p, -1, 0)
		}
	}
	for _, line := range []string{
		"set -g status on", "set -g status-left '#[bg=blue]#{session_name} 中'", "set -g status-justify centre",
		"set -g status-style 'bg=cyan,fg=red,bold'", "set -g status-bg magenta", "set -g status-fg default",
		"set -g status 3", "set -g status-position top", "set -g status-format[1] 'a#[align=right]b'",
		"set -gu status-format[1]", "set -g status 5", "set -g status-format[4] '#{window_name}'", "set -g status 2",
		"set -g status-position bottom", "display-message -d 0 'hello #[fg=red]red'", "display-message -d 0 -l '#[fg=red]x'",
		"set -g message-line 1; display-message -d 0 'line 1'", "set -g message-line 4; display-message -d 0 'line 4'",
		"set -g message-style 'fg=red,bg=blue,width=20,align=right'; display-message -d 0 'a long text that does not fit'",
		"set -g message-style 'fg=red,bg=blue,width=50%,align=centre,fill=green'; display-message -d 0 'part'",
		"set -g message-format '<#{message}>'; display-message -d 0 'format'",
		"set -g status off; display-message -d 0 'no status line'", "set -g status on; display-message -d 0 'again'",
		"set -g status-position top; display-message -d 0 'top'",
	} {
		check(line)
	}
	c.clearMessage()
	o.in("send-keys", "-K", "F12")
	for _, line := range []string{
		"set -g side-status left", "set -g side-status-width 20", "set -g side-status right", "set -g status-position bottom",
		"set -g side-status-style 'fg=red,bg=blue'", "set -g side-status-format 'one#[nl]two#[align=right]x#[nl]#[fg=red]three'",
		"set -g status 2", "set -g status off", "set -g side-status-width 1", "set -g side-status-width 2",
		"set -g side-status-width 79", "set -g side-status-width 200", "set -g side-status off",
	} {
		check(line)
	}
	t.Logf("compared %d states of status lines", steps)
}

func (m *menu) shownPlace() shownArea {
	m.update()
	a := m.area()
	p := shownArea{x: a.x, y: a.y}
	for y := range a.height {
		p.rows = append(p.rows, screenLooks(m.shown(), y))
	}
	return p
}

// TestMenuOracle opens menus, and gives them keys and the mouse.
func TestMenuOracle(t *testing.T) {
	t.Parallel()
	o := newOracle(t)
	_, c := newTestServer(t)
	o.both(c, plainStyles)
	o.both(c, "set -g mouse on; set -g @r none")
	r := rand.New(rand.NewPCG(3, testSeed()))
	steps := 0
	w := c.session.current.window
	pick := func(list ...string) string { return list[r.IntN(len(list))] }
	for i := range 60 {
		line := "display-menu"
		line += pick("", " -T title", " -T '#[align=centre,fg=red]中 long title of a menu'")
		line += pick("", " -b none", " -b rounded", " -b padded", " -b double", " -b heavy", " -b simple")
		line += pick("", " -x 0", " -x 70", " -x C", " -x R", " -x P", " -x '#{popup_width}'", " -x -5")
		line += pick("", " -y 0", " -y 70", " -y C", " -y S", " -y P", " -y '#{popup_height}'", " -y 12")
		line += pick("", "", " -C -", " -C 2", " -C 90", " -C 0")
		line += pick("", " -O") + pick("", " -M")
		line += pick("", " -s bg=red", " -H fg=green", " -S fg=yellow,bold", " -s ''")
		line += " --"
		for j := range 1 + r.IntN(14) {
			switch r.IntN(7) {
			case 0:
				line += " ''"
			case 1:
				line += fmt.Sprintf(" '-off %d' '' ''", j)
			case 2:
				line += " '" + strings.Repeat("long 中", 1+r.IntN(29)) + "' C-M-F5 'set -g @r long'"
			default:
				line += fmt.Sprintf(" '#[fg=red]item %d' %s 'set -g @r %d-%d'", j, pick("a", "''", "C-x", "z", "F3"), i, j)
			}
		}
		var typed []string
		o.about = func() string { return fmt.Sprintf("menu %d %s, keys %q", i, line, typed) }
		o.both(c, line)
		for range 7 {
			if w.menu == nil {
				break
			}
			steps++
			if !o.expect(o.about(), w.menu.shownPlace(), -1, 0) {
				return
			}
			if r.IntN(3) == 0 {
				a := w.menu.area()
				x, y := min(max(a.x-1+r.IntN(a.width+2), 0), 79), min(max(a.y-1+r.IntN(a.height+2), 0), 22)
				b, release := []uint32{0, 0, 35, 32, 2, 64}[r.IntN(6)], false
				if b == 0 {
					release = r.IntN(2) == 0
				}
				typed = append(typed, fmt.Sprintf("mouse %d %d,%d %v", b, x, y, release))
				o.mouse(c, b, x, y, release)
				continue
			}
			k := pick("Up", "Down", "j", "k", "PPage", "NPage", "Home", "End", "g", "G", "Tab", "BTab", "BSpace", "a", "C-x", "Enter")
			typed = append(typed, k)
			o.send(c, k)
		}
		for range 100 {
			// The menu of C is gone when the pane shows no border or item there.
			if o.in("show", "-gv", "@r") == c.srv.sessionOptions.Text("@r") {
				break
			}
			time.Sleep(10 * time.Millisecond)
		}
		if got, want := c.srv.sessionOptions.Text("@r"), o.in("show", "-gv", "@r"); got != want {
			t.Fatalf("%s: the port ran %q, C ran %q", o.about(), got, want)
		}
		if w.menu != nil {
			o.send(c, "Escape")
		}
		empty := shownArea{y: 0, rows: make([][]look, 23)}
		for y := range empty.rows {
			empty.rows[y] = looks([]string{""}, 80)[0]
		}
		if !o.expect(o.about()+": closed", empty, -1, 0) {
			return
		}
	}
	t.Logf("compared %d states of menus", steps)
}

// TestPanePromptOracle types into a prompt in a pane.
func TestPanePromptOracle(t *testing.T) {
	t.Parallel()
	o := newOracle(t)
	_, c := newTestServer(t)
	o.both(c, plainStyles)
	r := rand.New(rand.NewPCG(4, testSeed()))
	pane := c.session.current.window.active
	steps := 0
	for i := range 40 {
		position := []string{"top", "bottom"}[i/10%2]
		if i%10 == 0 {
			o.both(c, "set -g status-position "+position)
			o.both(c, "set -g status-keys "+[]string{"emacs", "vi"}[i/20%2])
		}
		o.both(c, fmt.Sprintf("command-prompt -P -b -p 'one,two' -I 'first %d' 'set -g @r \"%%1 %%2\"'", i))
		var typed []string
		o.about = func() string { return fmt.Sprintf("pane prompt %d, keys %q", i, typed) }
		for range 6 {
			if pane.prompt == nil {
				break
			}
			scr, cursor := pane.prompt.draw(pane.width)
			p := shownArea{rows: [][]look{screenLooks(scr, 0)}}
			scr.Free()
			if position == "top" {
				p.y = 1
			} else {
				p.y = pane.height - 1
			}
			steps++
			if !o.expect(o.about(), p, cursor, p.y) {
				return
			}
			k := append(promptKeys, "Enter", "Enter", "Enter")[r.IntN(len(promptKeys)+3)]
			typed = append(typed, k)
			o.send(c, k)
		}
		for range 3 {
			if pane.prompt != nil {
				o.send(c, "C-c")
			}
		}
	}
	t.Logf("compared %d states of prompts in a pane", steps)
}

// TestPopupOracle compares the place and the options of popups.
func TestPopupOracle(t *testing.T) {
	t.Parallel()
	o := newOracle(t)
	s, c := newTestServer(t)
	r := rand.New(rand.NewPCG(5, testSeed()))
	pick := func(list ...string) string { return list[r.IntN(len(list))] }
	w := c.session.current.window
	state := "#{pane_left},#{pane_top} #{pane_width}x#{pane_height} #{pane_title} "
	for _, name := range []string{
		"pane-border-lines", "remain-on-exit", "remain-on-exit-format", "window-style", "pane-border-style",
		"pane-border-status", "pane-border-format", "pane-active-border-style",
	} {
		state += name + "=#{" + name + "} "
	}
	opened := 0
	for range 40 {
		line := "display-popup" + pick("", " -B", " -b none", " -b rounded", " -b padded", " -b double")
		line += pick("", " -w 20", " -w 100%", " -w 2", " -w 50%", " -w 0", " -w 500", " -w x")
		line += pick("", " -h 10", " -h 100%", " -h 2", " -h 30%", " -h 3")
		line += pick("", " -x 0", " -x 60", " -x R", " -x C", " -x P") + pick("", " -y 0", " -y 20", " -y S", " -y C", " -y P")
		line += pick("", " -E", " -EE", " -k", " -Ek", " -EEk") + pick("", " -T 'title #S'", " -T ''")
		line += pick("", " -s bg=red") + pick("", " -S fg=blue") + " 'exec sleep 100'"
		// A key binding does not wait for the popup. Some of the commands fail, as
		// they should.
		o.in("source-file", o.file("bind -n F5 { "+line+" }"))
		o.out("send-keys", "F5")
		c.run(t, line)
		var want string
		for range 100 {
			want = o.in("display-message", "-p", "#{window_panes}")
			if want != "1" || w.modal == nil {
				break
			}
			time.Sleep(10 * time.Millisecond)
		}
		if (want == "2") != (w.modal != nil) {
			t.Fatalf("%s: C has %s panes, the port has a popup: %v", line, want, w.modal != nil)
		}
		if w.modal == nil {
			c.clearMessage()
			continue
		}
		opened++
		list := strings.Split(o.in("list-panes", "-F", state), "\n")
		for _, p := range w.panes {
			got := s.expandFor(state, c, c.session, c.session.current, p)
			if p == w.modal && !slices.Contains(list, got) {
				t.Errorf("%s:\nport %q\nC    %q", line, got, list)
			}
		}
		o.in("display-popup", "-C")
		c.run(t, "display-popup -C")
		if w.modal != nil {
			t.Fatalf("%s: the popup does not close", line)
		}
	}
	t.Logf("compared %d popups", opened)
}

// TestHistoryOracle compares the history file and the commands for it.
func TestHistoryOracle(t *testing.T) {
	t.Parallel()
	o := newOracle(t)
	s, c := newTestServer(t)
	o.both(c, "set -g status-keys emacs; set -s prompt-history-limit 4")
	typeLine := func(kind, text string) {
		o.both(c, "command-prompt -b -T "+kind+" -I '"+text+"' 'set -g @r x'")
		o.send(c, "Enter")
	}
	compare := func() {
		t.Helper()
		var b strings.Builder
		for k := range promptType(promptTypes) {
			fmt.Fprintf(&b, "History for %s:\n\n", k)
			for i, line := range s.history[k] {
				fmt.Fprintf(&b, "%d: %s\n", i+1, line)
			}
			b.WriteString("\n")
		}
		if got, want := strings.TrimSuffix(b.String(), "\n"), o.in("show-prompt-history"); got != want {
			t.Errorf("the port has\n%q\nC has\n%q", got, want)
		}
	}
	for _, text := range []string{"a", "a", "b", "a", "", "中 x", "c:d", "e"} {
		typeLine("command", text)
		typeLine("search", text+"s")
		compare()
	}
	o.both(c, "set -s prompt-history-limit 2")
	typeLine("command", "e")
	compare()
	o.both(c, "set -s prompt-history-limit 0")
	typeLine("command", "f")
	compare()
	o.both(c, "clear-prompt-history -T search")
	compare()
	o.both(c, "clear-prompt-history")
	compare()
}

// file writes a line to a file and returns its path.
func (o *oracle) file(line string) string {
	o.t.Helper()
	path := filepath.Join(o.t.TempDir(), "commands")
	if err := os.WriteFile(path, []byte(line+"\n"), 0o600); err != nil {
		o.t.Fatal(err)
	}
	return path
}

// TestHistoryFile saves the history and loads it in another server.
func TestHistoryFile(t *testing.T) {
	s, _ := newTestServer(t)
	path := filepath.Join(s.config.Home, "history")
	s.options.SetText("history-file", "~/history", false)
	text := "command:a\nsearch:b:c\nold line\nother:x\ncommand:\nsearch:last"
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	s.loadHistory()
	if want := (promptHistory{{"a", "old line", "other:x", ""}, {"b:c", "last"}}); !slices.Equal(s.history[0], want[0]) ||
		!slices.Equal(s.history[1], want[1]) {
		t.Errorf("got %q, want %q", s.history, want)
	}
	s.saveHistory()
	got, err := os.ReadFile(path)
	want := "command:a\ncommand:old line\ncommand:other:x\ncommand:\nsearch:b:c\nsearch:last\n"
	if err != nil || string(got) != want {
		t.Errorf("got %q, %v, want %q", got, err, want)
	}
}

// TestConfirmOracle answers confirm-before in both.
func TestConfirmOracle(t *testing.T) {
	t.Parallel()
	o := newOracle(t)
	s, c := newTestServer(t)
	o.both(c, plainStyles)
	for i, test := range []struct{ line, key string }{
		{"confirm-before -b 'set -g @r %d'", "y"},
		{"confirm-before -b 'set -g @r %d'", "n"},
		{"confirm-before -b 'set -g @r %d'", "Enter"},
		{"confirm-before -by 'set -g @r %d'", "Enter"},
		{"confirm-before -b -c x -p 'sure #S?' 'set -g @r %d'", "x"},
		{"confirm-before -b -c x 'set -g @r %d'", "y"},
		{"confirm-before -b 'set -g @r %d ; set -g @q 1'", "Escape"},
		{"confirm-before 'set -g @r %d'", "y"},
		{"command-prompt -1 'set -g @r %d%%%%'", "中"},
		{"command-prompt -k 'set -g @r %d%%%%'", "C-Up"},
		{"command-prompt -N 'set -g @r %d%%%%'", "x"},
	} {
		line := fmt.Sprintf(test.line, i)
		o.about = func() string { return line }
		o.in("set", "-g", "@r", "none")
		c.run(t, "set -g @r none")
		// Without -b, the command waits. A key binding runs it in the client.
		o.in("bind", "-n", "F5", line)
		o.out("send-keys", "F5")
		c.run(t, line)
		if c.prompt == nil {
			t.Fatalf("%s: no prompt", line)
		}
		p := c.statusPlace()
		x, y := c.statusPromptCursor()
		if !o.expect(line, p, x, y) {
			return
		}
		o.send(c, test.key)
		if c.prompt != nil {
			t.Fatalf("%s: the prompt stays", line)
		}
		if got, want := s.sessionOptions.Text("@r"), o.in("show", "-gv", "@r"); got != want {
			t.Errorf("%s, key %s: the port has %q, C has %q", line, test.key, got, want)
		}
	}
}
