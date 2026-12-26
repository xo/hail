package input

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/xo/hail/guests/tmux/internal/colour"
	"github.com/xo/hail/guests/tmux/internal/screen"
)

// start returns a model with two panes that have no images.
func start(t *testing.T) *model {
	t.Helper()
	m := newModel()
	m.make(20, 4, 10)
	for _, p := range m.panes {
		p.parser.Close()
		p.parser = New(Config{
			Server: m.server, Pane: m.window, Timers: clock{p}, View: p.view, Host: p, Palette: p.palette, Version: "next-3.9",
		})
	}
	return m
}

// events runs one operation and returns what the host saw of it.
func events(m *model, line string) string {
	before, _, _ := strings.Cut(m.do(line), "| ")
	var list []string
	for _, f := range strings.Fields(before) {
		if !strings.HasPrefix(f, "draw:") && !strings.HasPrefix(f, "damage:") {
			list = append(list, f)
		}
	}
	return strings.Join(list, " ")
}

// TestWithoutImages checks the answers of a tmux without images. The reference
// of the other tests has them.
func TestWithoutImages(t *testing.T) {
	m := start(t)
	for _, tt := range []struct{ in, reply string }{
		{"\x1b[c", "\x1b[?1;2c"},
		{"\x1b[?1;1;0S", ""},
		{"\x1bP0;1qabc\x1b\\", ""},
	} {
		want := ""
		if tt.reply != "" {
			want = "reply:0:" + text(tt.reply)
		}
		if got := events(m, parse(0, tt.in)); got != want {
			t.Errorf("%q gives %q, want %q", tt.in, got, want)
		}
	}
	m.do(parse(0, "\x1b_Gq=1;x\x1b\\"))
	if got, want := m.panes[0].base.Title, "Gq=1;x"; got != want {
		t.Errorf("the title is %q, want %q", got, want)
	}
}

func TestPaletteRequest(t *testing.T) {
	m := start(t)
	m.do("client 0 1 1")
	if got, want := events(m, parse(0, "\x1b]4;1;?\a\x1b[5n")), "ask:0:"+text("\x1b]4;1;?\x1b\\"); got != want {
		t.Errorf("the question gives %q, want %q", got, want)
	}
	got := events(m, "palette 0 1 33554433")
	if color, ready := strings.Index(got, text("\x1b]4;1;")), strings.Index(got, text("\x1b[0n")); color < 0 || ready < color {
		t.Errorf("the answers are %q, want the color and then the status", got)
	}
}

// TestRequestsEnd checks that a client or a pane that goes away leaves nothing
// behind, and that the program gets the answers that waited.
func TestRequestsEnd(t *testing.T) {
	ready := "reply:0:" + text("\x1b[0n")
	for _, end := range []string{"cancel 0", "wait 1000", "free 0"} {
		m := start(t)
		m.do("client 0 1 1")
		m.do(parse(0, "\x1b]4;1;?\a\x1b[5n"))
		got := events(m, end)
		if want := end != "free 0"; strings.Contains(got, ready) != want {
			t.Errorf("%s gives %q, want the answer that waited: %t", end, got, want)
		}
		if n := len(m.clients[0].requests.list); n != 0 {
			t.Errorf("%s leaves %d requests at the client", end, n)
		}
		if n := len(m.panes[0].parser.requests); n != 0 {
			t.Errorf("%s leaves %d requests at the parser", end, n)
		}
	}
}

// TestLongString checks the limit of a string, which the option sets.
func TestLongString(t *testing.T) {
	m := start(t)
	m.server["input-buffer-size"] = 1024
	p := m.panes[0]
	p.parser.Parse([]byte("\x1b]2;"))
	for range 100 {
		p.parser.Parse([]byte(strings.Repeat("x", 1000)))
	}
	if n := cap(p.parser.Pending()); n > 1<<20 {
		t.Errorf("the parser holds %d bytes", n)
	}
	p.parser.Parse([]byte("\aok"))
	if got := p.base.Title; got != "title" {
		t.Errorf("the title is %.20q, want the old one", got)
	}
}

// visible returns what a user can see of a screen. How many empty cells a line
// stores depends on the parts in which the output comes, in C tmux too.
func visible(s *screen.Screen) string {
	var b strings.Builder
	fmt.Fprintln(&b, s.X, s.Y, s.Mode, s.Upper, s.Lower, s.Title, s.Path, s.Grid.HSize)
	for y := range s.Grid.Rows() {
		for x := range s.Grid.SX {
			c := s.Grid.Cell(x, y)
			fmt.Fprintf(&b, "%q %d %d %d %d %t,", c.Data.Bytes[:c.Data.Size], c.Attr, c.FG, c.BG, c.US, c.Link != 0)
		}
		b.WriteByte('\n')
	}
	return b.String()
}

// FuzzParse needs -fuzzminimizetime 20x. Without it, Go spends most of the time
// on making its inputs shorter.
func FuzzParse(f *testing.F) {
	for seed := range uint64(20) {
		var s strings.Builder
		for _, line := range story(seed) {
			if part := strings.Fields(line); part[0] == "parse" {
				s.Write(unhex(part[2]))
			}
		}
		f.Add([]byte(s.String()), uint8(seed))
	}
	f.Fuzz(func(t *testing.T, b []byte, n uint8) {
		if len(b) > 1<<14 {
			return
		}
		// The way in which the bytes come must not change the result.
		var got [2]string
		for i, size := range []int{max(len(b), 1), int(n) + 1} {
			m := newModel()
			m.window["allow-passthrough"], m.window["allow-rename"] = 2, 1
			m.make(1+int(n)%40, 1+int(n)%9, 20)
			m.do("client 0 1 1")
			m.clients[0].bg = colour.RGB(1, 2, 3)
			for rest := b; len(rest) > 0; {
				part := rest[:min(size, len(rest))]
				m.log.Reset()
				m.panes[0].redraw = false
				m.panes[0].parser.Parse(part)
				m.plain.parser.ParseScreen(m.plain.base, part)
				rest = rest[len(part):]
			}
			m.wait(5 * time.Second)
			for _, p := range []*pane{m.panes[0], m.plain} {
				p.parser.Reset(false)
				got[i] += visible(p.base)
			}
		}
		if got[0] != got[1] {
			a, b := difference(got[0], got[1])
			t.Errorf("the result depends on the parts:\n%s\n%s", a, b)
		}
	})
}
