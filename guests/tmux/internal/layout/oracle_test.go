//go:build unix

package layout

import (
	"bufio"
	"cmp"
	"flag"
	"fmt"
	"io"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

var (
	seed  = flag.Uint64("layout.seed", 1, "first seed of the comparison with C tmux")
	runs  = flag.Int("layout.runs", 6, "number of seeds")
	steps = flag.Int("layout.steps", 1200, "steps for each seed")
	trace = flag.Bool("layout.trace", false, "print each command before C tmux gets it")
	batch = flag.Int("layout.batch", 50, "steps that C tmux gets at once")
)

// step is one command, with what the model expects of it.
type step struct {
	command string
	fault   string
	events  []string
	states  []string
}

// client is a client of control mode of a private server of C tmux.
type client struct {
	in    io.WriteCloser
	lines *bufio.Reader
}

// startOracle starts C tmux with a socket of its own (D103).
func startOracle(t *testing.T) *client {
	t.Helper()
	tmux, err := filepath.Abs(filepath.Join("..", "..", "test", ".oracle", "current", "tmux"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(tmux); err != nil {
		t.Skipf("no C tmux in %s. Build it with test/oracle/build.sh", tmux)
	}
	dir, err := os.MkdirTemp("", "layout") //nolint:usetesting // t.TempDir is too long for a socket on macOS
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	sock := filepath.Join(dir, "s")
	run := func(args ...string) *exec.Cmd {
		c := exec.Command(tmux, append([]string{"-S", sock, "-f", os.DevNull}, args...)...)
		c.Env = []string{"TERM=xterm-256color", "PATH=/usr/bin:/bin", "LC_ALL=C.UTF-8", "SHELL=/bin/sh"}
		return c
	}
	if out, err := run("new-session", "-d", "-s", "work", "-x", "80", "-y", "24", "sleep 600", ";",
		"set-option", "-g", "window-size", "manual", ";", "resize-window", "-x", "80", "-y", "24").CombinedOutput(); err != nil {
		t.Fatalf("starting C tmux: %v: %s", err, out)
	}
	t.Cleanup(func() { _ = run("kill-server").Run() })
	c := run("-C", "attach-session", "-f", "new-layouts", "-t", "work")
	in, err := c.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	out, err := c.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = c.Process.Kill()
		_ = c.Wait()
	})
	return &client{in: in, lines: bufio.NewReaderSize(out, 1<<20)}
}

// reply is the lines of C tmux up to the text END, without the frames.
type reply struct {
	errors, output, events []string
}

func windowID(line string) int {
	id := 0
	_, _ = fmt.Sscanf(line, "@%d ", &id)
	return id
}

func (c *client) read() (reply, error) {
	var r reply
	var block []string
	open, exit := false, ""
	for {
		line, err := c.lines.ReadString('\n')
		if err != nil {
			return r, fmt.Errorf("C tmux is gone: %q, %w", exit, err)
		}
		line = strings.TrimSuffix(line, "\n")
		switch {
		case strings.HasPrefix(line, "%begin "):
			block, open = block[:0:0], true
		case strings.HasPrefix(line, "%end "):
			// The model sorts the windows by their ID.
			slices.SortStableFunc(block, func(a, b string) int { return cmp.Compare(windowID(a), windowID(b)) })
			r.output = append(r.output, block...)
			open = false
			if slices.Contains(block, "END") {
				return r, nil
			}
		case strings.HasPrefix(line, "%error "):
			r.errors = append(r.errors, block...)
			open = false
		case strings.HasPrefix(line, "%layout-change "):
			f := strings.Split(strings.TrimPrefix(line, "%layout-change "), " ")
			zoomed := ""
			if len(f) > 3 && strings.Contains(f[3], "Z") {
				zoomed = "Z"
			}
			r.events = append(r.events, strings.Join(append(f[:min(3, len(f))], zoomed), " "))
		case strings.HasPrefix(line, "%exit"):
			exit = line
		case open:
			block = append(block, line)
		}
	}
}

const (
	windowFormat = "#{window_id} #{window_width}x#{window_height} #{window_layout} #{window_visible_layout}"
	paneFormat   = "#{window_id} #{pane_id} #{pane_left} #{pane_top} #{pane_width} #{pane_height} #{pane_active} #{pane_floating_flag}"
)

func quote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

// script returns the lines that run a step and ask for the state after it.
func (s step) script() string {
	return s.command + "\n" +
		"list-windows -F '" + windowFormat + "'\n" +
		"list-panes -s -F '" + paneFormat + "'\n" +
		"refresh-client -f '!new-layouts'\n" +
		"list-windows -F '" + windowFormat + "'\n" +
		"refresh-client -f new-layouts\n" +
		"display-message -p END\n"
}

func (s *server) states() []string {
	windows := slices.SortedFunc(slices.Values(s.windows), func(a, b *window) int { return cmp.Compare(a.id, b.id) })
	var states []string
	for _, w := range windows {
		states = append(states, w.state(false))
	}
	for _, w := range windows {
		states = append(states, w.places()...)
	}
	for _, w := range windows {
		states = append(states, w.state(true))
	}
	return states
}

// generator makes random commands, and runs them in the model.
type generator struct {
	*rand.Rand
	*server
	texts []string
}

func (g *generator) one(n int) bool { return g.IntN(n) == 0 }

func pick[T any](g *generator, list ...T) T { return list[g.IntN(len(list))] }

// flags builds the text of a command and its arguments at the same time.
type flags struct {
	args
	text []string
}

func (f *flags) set(name byte, value string) {
	f.args[name] = value
	f.text = append(f.text, "-"+string(name))
	if value != "" {
		f.text = append(f.text, quote(value))
	}
}

func (g *generator) maybe(f *flags, n int, name byte) {
	if g.one(n) {
		f.set(name, "")
	}
}

func (g *generator) size() string {
	switch g.IntN(12) {
	case 0:
		return pick(g, "0", "1", "2", "-1", "x", "101%", "10001", "100%", "0%", "2000%", "99999999999")
	case 1, 2, 3, 4:
		return fmt.Sprintf("%d%%", g.IntN(101))
	}
	return fmt.Sprint(g.IntN(50))
}

func (g *generator) offset() string {
	if g.one(4) {
		return fmt.Sprintf("%d%%", g.IntN(101))
	}
	return fmt.Sprint(g.IntN(110) - 20)
}

func (g *generator) position(f *flags) {
	if g.one(2) {
		f.set('x', g.size())
	}
	if g.one(2) {
		f.set('y', g.size())
	}
	if g.one(3) {
		f.set('X', g.offset())
	}
	if g.one(3) {
		f.set('Y', g.offset())
	}
}

// clone returns a copy of the full tree of a layout, with the same panes.
func clone(l *Layout[*pane]) *Layout[*pane] {
	n := &Layout[*pane]{Settings: l.Settings, window: l.window, sx: l.sx, sy: l.sy, cells: map[*pane]*Cell[*pane]{}}
	var walk func(c, parent *Cell[*pane]) *Cell[*pane]
	walk = func(c, parent *Cell[*pane]) *Cell[*pane] {
		o := *c
		o.parent, o.children = parent, nil
		for _, child := range c.children {
			o.children = append(o.children, walk(child, &o))
		}
		if o.kind == Leaf {
			n.cells[o.pane] = &o
		}
		return &o
	}
	n.root = walk(l.FullRoot(), nil)
	return n
}

// killsC reports whether C tmux dies when it splits the whole window. It
// divides by the size of a cell that holds only floating panes, which is zero,
// or it gives a pane four billion lines.
func killsC(w *window, p *pane, a args) bool {
	l, s := clone(w.l), Split{Horizontal: a.Has('h'), Before: a.Has('b'), Full: true}
	t := s.direction()
	var err error
	if s.Size, err = l.SplitSize(p, s, a, nil); err != nil || l.root.floating || !l.canSplit(l.root, p, t) {
		return false
	}
	var empty func(c *Cell[*pane]) bool
	empty = func(c *Cell[*pane]) bool {
		return slices.ContainsFunc(c.children, func(o *Cell[*pane]) bool { return o.kind == t && o.g.size(t) == 0 || empty(o) })
	}
	if empty(l.root) {
		return true
	}
	first, second := l.splitSizes(l.root, int32(s.Size), s.Before, t)
	if s.Before {
		first = second
	}
	if !l.canResize(l.root, t, first) {
		return false
	}
	_, err = l.Split(p, s)
	return err != nil
}

func (g *generator) step() step {
	g.events = nil
	w := pick(g, g.windows...)
	p := pick(g, w.panes...)
	f := &flags{args: args{}}
	target := fmt.Sprintf("-t %%%d", p.id)
	var err error
	name, tail := "", ""
	kind := g.IntN(100)
	if len(w.panes) < 3 {
		kind %= 30
	} else if len(w.panes) > 14 {
		kind = 40 + kind%20
	}
	switch {
	case kind < 20:
		name, tail = "split-window", "''"
		for _, o := range []byte("hbf") {
			g.maybe(f, 2+int(o)%3, o)
		}
		g.maybe(f, 3, 'd')
		g.maybe(f, 12, 'Z')
		if g.one(2) {
			f.set('l', g.size())
		} else if g.one(6) {
			f.set('p', g.size())
		}
		c := w.l.Cell(p)
		floating := c.IsFloating()
		if o := w.l.SavedCell(p); o != nil && !floating {
			// A pane that a pane on top covers stays zoomed.
			floating = o.floating
			if c == nil || !w.isOnTopActive() {
				c = o
			}
		}
		if floating {
			// C tmux dies for a size below zero.
			split := Split{Horizontal: f.Has('h'), Before: f.Has('b'), Full: f.Has('f')}
			if a, b := w.l.shareFloating(c.Geometry(), split, !g.settings.NoBorder); min(a.Width, a.Height, b.Width, b.Height) < 0 {
				return g.step()
			}
		}
		if !floating && f.Has('f') && killsC(w, p, f.args) {
			return g.step()
		}
		err = g.newPaneCommand(w, p, f.args, false)
	case kind < 30:
		name, tail = "new-pane", "''"
		g.position(f)
		g.maybe(f, 3, 'd')
		g.maybe(f, 12, 'Z')
		g.maybe(f, 4, 'A')
		g.maybe(f, 40, 'O')
		if g.one(5) {
			f.set('B', pick(g, "none", "single", "heavy"))
		}
		if g.one(10) && !w.l.SavedCell(p).IsFloating() {
			f.set('L', "")
			g.maybe(f, 2, 'h')
			g.maybe(f, 2, 'b')
		}
		err = g.newPaneCommand(w, p, f.args, true)
	case kind < 45:
		name = "resize-pane"
		for _, o := range []byte("UDLR") {
			if g.one(4) {
				f.set(o, "")
				n := fmt.Sprint(g.IntN(12))
				f.args[o] = n
				f.text[len(f.text)-1] += n
			}
		}
		if g.one(3) {
			f.set('x', g.size())
		}
		if g.one(3) {
			f.set('y', g.size())
		}
		g.maybe(f, 5, 'Z')
		err = g.resizePane(w, p, f.args)
	case kind < 52:
		name = "kill-pane"
		g.killPane(w, p)
	case kind < 68:
		name = "select-layout"
		given, text := true, ""
		switch g.IntN(10) {
		case 0, 1, 2:
			text = pick(g, presetNames()...)
			if g.one(3) {
				text = text[:g.IntN(len(text)+1)]
			}
		case 3:
			f.set(pick(g, byte('n'), 'p', 'E', 'o'), "")
			given = false
		case 4:
			given = false
		default:
			text = g.text(w)
		}
		if given {
			tail = "-- " + quote(text)
		}
		// The size that a window has without a zoom can still change here.
		if sx, sy := w.l.Size(); min(sx, sy, w.manualX, w.manualY) < len(w.panes) && !strings.Contains(text, ",") {
			// C tmux dies when it tiles more panes than there is space for.
			return g.step()
		}
		err = g.selectLayout(w, p, f.args, text, given)
	case kind < 73:
		name = "break-pane"
		target = fmt.Sprintf("-s %%%d", p.id)
		if g.one(5) && len(g.windows) < 4 && len(w.panes) > 1 {
			f.set('d', "")
			err = g.breakPane(w, p)
			break
		}
		f.set('W', "")
		g.maybe(f, 2, 'd')
		g.position(f)
		err = g.float(w, p, f.args)
	case kind < 82:
		name = pick(g, "join-pane", "move-pane")
		from := pick(g, g.windows...)
		q := pick(g, from.panes...)
		if g.one(2) {
			from, q = w, p
		}
		target = fmt.Sprintf("-s %%%d -t %%%d", q.id, p.id)
		for _, o := range []byte("dhbf") {
			g.maybe(f, 3, o)
		}
		if g.one(3) {
			f.set('W', "")
			g.position(f)
			g.maybe(f, 4, 'A')
		} else if g.one(3) {
			f.set('l', g.size())
		}
		if f.Has('f') && !f.Has('W') && p != q && killsC(w, p, f.args) {
			return g.step()
		}
		err = g.join(from, q, w, p, f.args)
	case kind < 86:
		name = "move-pane"
		for _, o := range []byte("XYUDLR") {
			if g.one(3) || o == 'R' && len(f.args) == 0 {
				if strings.IndexByte("XY", o) >= 0 {
					f.set(o, g.offset())
					continue
				}
				f.set(o, "")
				n := fmt.Sprint(g.IntN(12))
				f.args[o] = n
				f.text[len(f.text)-1] += n
			}
		}
		err = g.movePane(w, p, f.args)
	case kind < 91:
		name = "swap-pane"
		from := pick(g, g.windows...)
		q := pick(g, from.panes...)
		target = fmt.Sprintf("-s %%%d -t %%%d", q.id, p.id)
		g.maybe(f, 3, 'd')
		g.maybe(f, 3, 'Z')
		if g.one(4) {
			f.set(pick(g, byte('U'), 'D'), "")
		}
		err = g.swap(from, q, w, p, f.args)
	case kind < 93:
		name = "rotate-window"
		g.maybe(f, 2, 'D')
		g.maybe(f, 3, 'Z')
		g.rotate(w, f.args)
	case kind < 96:
		name = "resize-window"
		sx, sy := 2+g.IntN(200), 2+g.IntN(70)
		if g.one(2) {
			sx, sy = 80, 24
		}
		if g.one(12) {
			sx, sy = 1+g.IntN(20), 1+g.IntN(10)
		}
		f.text = []string{fmt.Sprintf("-x %d -y %d", sx, sy)}
		w.manualX, w.manualY = sx, sy
		w.resize(sx, sy)
	default:
		o := g.option()
		g.setOption(o[0], o[1])
		return g.result("set-option -g "+o[0]+" "+quote(o[1]), nil)
	}
	return g.result(strings.Join(append([]string{name, target}, append(f.text, tail)...), " "), err)
}

func (g *generator) result(command string, err error) step {
	s := step{command: command, events: g.events, states: g.states()}
	if err != nil {
		s.fault = err.Error()
	}
	return s
}

func (g *generator) option() [2]string {
	sizes := func() string { return g.size() }
	switch g.IntN(12) {
	case 0, 1:
		return [2]string{"pane-border-status", pick(g, "off", "off", "top", "bottom", "top-floating", "bottom-floating")}
	case 2, 3:
		return [2]string{"pane-border-type", pick(g, "joined", "joined", "separate", "separate-active")}
	case 4:
		return [2]string{"pane-border-lines", pick(g, "none", "single")}
	case 5:
		return [2]string{"pane-scrollbars", pick(g, "off", "modal", "on")}
	case 6:
		return [2]string{"pane-scrollbars-position", pick(g, "left", "right")}
	case 7:
		return [2]string{"pane-scrollbars-style", fmt.Sprintf("width=%d,pad=%d", 1+g.IntN(3), g.IntN(3))}
	case 8, 9:
		return [2]string{pick(g, "main-pane-width", "main-pane-height", "other-pane-width", "other-pane-height"), sizes()}
	case 10:
		if g.one(2) {
			return [2]string{"tiled-layout-max-columns", fmt.Sprint(g.IntN(5))}
		}
		return [2]string{"tiled-layout-min-columns", fmt.Sprint(1 + g.IntN(4))}
	}
	return [2]string{"pane-base-index", fmt.Sprint(g.IntN(3))}
}

// text returns the text of a layout: one of now, one of before, or one with a
// fault.
func (g *generator) text(w *window) string {
	o := pick(g, g.windows...)
	if g.one(2) {
		o = w
	}
	text := o.l.Dump(pick(g, o.l.FullRoot(), o.l.Root()), g.one(3))
	if len(g.texts) < 40 {
		g.texts = append(g.texts, text)
	} else {
		g.texts[g.IntN(len(g.texts))] = text
	}
	if g.one(2) {
		text = pick(g, g.texts...)
	}
	if !g.one(3) || text == "" {
		return text
	}
	b := []byte(text)
	const letters = `0123456789,x{}[]":hvptailzgswyVL-`
	for range 1 + g.IntN(2) {
		switch i := g.IntN(len(b)); g.IntN(3) {
		case 0:
			b[i] = letters[g.IntN(len(letters))]
		case 1:
			b = slices.Delete(b, i, i+1)
		default:
			b = slices.Insert(b, i, letters[g.IntN(len(letters))])
		}
		if len(b) == 0 {
			break
		}
	}
	text = string(b)
	if _, body, ok := strings.Cut(text, ","); ok && text[0] != '{' && !g.one(4) {
		text = fmt.Sprintf("%04x,%s", checksum(body), body)
	}
	return text
}

// TestOracleServer runs the same random commands in C tmux and in the model on
// the package, and compares the layouts, the places of the panes, the errors
// and the events after each one.
func TestOracleServer(t *testing.T) {
	t.Parallel()
	for i := range *runs {
		t.Run(fmt.Sprint(*seed+uint64(i)), func(t *testing.T) {
			t.Parallel()
			compare(t, *seed+uint64(i))
		})
	}
}

func compare(t *testing.T, seed uint64) {
	c := startOracle(t)
	watch := time.AfterFunc(55*time.Second, func() { _ = c.in.Close() })
	defer watch.Stop()
	if _, err := io.WriteString(c.in, "display-message -p END\n"); err != nil {
		t.Fatal(err)
	}
	if _, err := c.read(); err != nil {
		t.Fatal(err)
	}

	s := &server{settings: Settings{
		MainPaneWidth: "80", MainPaneHeight: "24", OtherPaneWidth: "0", OtherPaneHeight: "0", TiledMinColumns: 1,
	}, scrollbar: [2]int{1, 0}}
	w := s.newWindow(s.newPane(), 80, 24)
	w.l.Init(w.panes[0])
	g := &generator{Rand: rand.New(rand.NewPCG(seed, 0)), server: s}

	var done []string
	for n := 0; n < *steps; n += *batch {
		all := make([]step, 0, *batch)
		var script strings.Builder
		for range *batch {
			st := g.step()
			all = append(all, st)
			script.WriteString(st.script())
			if *trace {
				fmt.Fprintln(os.Stderr, st.command)
			}
			for _, w := range s.windows {
				if err := w.check(); err != nil {
					t.Fatalf("after %s: %v", st.command, err)
				}
			}
		}
		sent := make(chan error, 1)
		go func() {
			_, err := io.WriteString(c.in, script.String())
			sent <- err
		}()
		for i, st := range all {
			r, err := c.read()
			done = append(done, st.command)
			fail := func(what string, expected, got []string) {
				var b strings.Builder
				for j := range max(len(expected), len(got)) {
					a, z := "", ""
					if j < len(expected) {
						a = expected[j]
					}
					if j < len(got) {
						z = got[j]
					}
					if a != z {
						fmt.Fprintf(&b, "expected %s\n     got %s\n", a, z)
					}
				}
				t.Fatalf("step %d differs in %s:\n%s\nlast commands:\n%s\n", n+i, what, b.String(),
					strings.Join(done[max(0, len(done)-6):], "\n"))
			}
			if err != nil {
				t.Fatalf("step %d: %v. Last commands:\n%s", n+i, err, strings.Join(done[max(0, len(done)-6):], "\n"))
			}
			if got := strings.Join(r.errors, "\n"); got != st.fault {
				fail("the error", []string{st.fault}, []string{got})
			}
			if output := slices.DeleteFunc(r.output, func(s string) bool { return s == "END" }); !slices.Equal(output, st.states) {
				fail("the state", st.states, output)
			}
			if !slices.Equal(r.events, st.events) {
				fail("the events", st.events, r.events)
			}
		}
		if err := <-sent; err != nil {
			t.Fatal(err)
		}
	}
	t.Logf("%d steps", *steps)
}
