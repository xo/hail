package screen

import (
	"encoding/binary"
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"

	"github.com/xo/hail/guests/tmux/internal/char"
	"github.com/xo/hail/guests/tmux/internal/char/tmuxtest"
	"github.com/xo/hail/guests/tmux/internal/colour"
	"github.com/xo/hail/guests/tmux/internal/grid"
	"github.com/xo/hail/guests/tmux/internal/oracletest"
)

// TestPrintAgreesWithC writes each cell once, because C tmux keeps a flag of
// the cell that was there before.
func TestPrintAgreesWithC(t *testing.T) {
	t.Parallel()
	bin := tmuxtest.Build(t, "screen")
	var lines, got []string
	for seed := range uint64(12) {
		d := newDriver(rand.NewPCG(seed, 2), -1)
		d.w = NewWriter(d.screen())
		d.do("plain", false)
		for range 1 + d.IntN(8)*d.IntN(100) {
			text := strings.ReplaceAll(d.text(), "\x01", "")
			d.w.Puts(&d.cell, text)
			d.do("puts", 0, &d.cell, text)
			c := d.cell
			c.SetTab(2)
			d.w.Cell(&c)
			d.do("cell", &c)
			d.w.Linefeed(false, colour.Default)
			d.do("linefeed", 0, 8)
			d.w.CarriageReturn()
			d.do("return")
		}
		for y := -1; y <= d.screen().Grid.Rows(); y++ {
			d.answer(":=%x", d.screen().Print(y))
			d.do("print", y)
		}
		d.w.Stop()
		d.do("stop")
		lines, got = append(lines, d.lines...), append(got, d.got...)
	}
	for i, want := range oracletest.Ask(t, bin, nil, lines) {
		if want != got[i] && got[i] != "" {
			t.Fatalf("%s:\nexpected: %s\n     got: %s", lines[i], want, got[i])
		}
	}
}

// source gives the bytes of a fuzzer to a rand.Rand.
type source struct {
	data []byte
	// calls makes each number another one, because rand can ask until it gets
	// one that it can use.
	calls uint64
}

func (s *source) Uint64() uint64 {
	var b [2]byte
	s.data = s.data[copy(b[:], s.data):]
	s.calls++
	return uint64(binary.LittleEndian.Uint16(b[:]))*0x9e3779b97f4a7c15 + s.calls<<20
}

// check reports what must be true of a screen after each operation.
func (s *Screen) check() error {
	g, p := s.Grid, &s.pending
	if s.X < 0 || s.Y < 0 || s.Y >= g.SY {
		return fmt.Errorf("the cursor %d,%d is outside %dx%d", s.X, s.Y, g.SX, g.SY)
	}
	if s.Upper < 0 || s.Upper > s.Lower || s.Lower >= g.SY {
		return fmt.Errorf("wrong region %d to %d", s.Upper, s.Lower)
	}
	if len(s.tabs) != g.SX || p.lines != nil && len(p.lines) != g.SY {
		return fmt.Errorf("%d tabs and %d lines for %dx%d", len(s.tabs), len(p.lines), g.SX, g.SY)
	}
	for y, l := range p.lines {
		at := 0
		for i := range l.items {
			it := &l.items[i]
			if it.x < at || it.used <= 0 || it.x+it.used > g.SX {
				return fmt.Errorf("row %d has a wrong item at %d with %d columns", y, it.x, it.used)
			}
			at = it.x + it.used
		}
		if len(l.items) > 0 && (y < p.start || y >= p.end) {
			return fmt.Errorf("row %d has items outside %d to %d", y, p.start, p.end)
		}
	}
	return nil
}

func FuzzWriter(f *testing.F) {
	for seed := range uint64(8) {
		r := rand.New(rand.NewPCG(seed, 3))
		data := make([]byte, 600)
		for i := range data {
			data[i] = byte(r.Uint32())
		}
		f.Add(data)
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		src := &source{data: data}
		d := newDriver(src, -1)
		d.host.visit = func(c *Command) {
			if c.Op != OpSyncStart && (c.X < 0 || c.Y < 0 || c.Y >= c.SY || c.N < 0) {
				t.Fatalf("the command %d at %d,%d with %d is outside %dx%d", c.Op, c.X, c.Y, c.N, c.SX, c.SY)
			}
		}
		for n := 0; len(src.data) > 0 && n < 2000; n++ {
			d.step()
			for _, s := range d.screens {
				if err := s.check(); err != nil {
					t.Fatalf("%s: %v", d.lines[len(d.lines)-1], err)
				}
			}
		}
	})
}

// images writes the calls to log.
type images struct {
	log    []string
	redraw bool
}

type lineImages struct{}

func (lineImages) Empty() bool { return false }

func (m *images) add(format string, args ...any) { m.log = append(m.log, fmt.Sprintf(format, args...)) }

func (m *images) FreeLine(*grid.Line)                      { m.add("free") }
func (m *images) Overwrite(x, y, sx, sy int)               { m.add("overwrite %d %d %d %d", x, y, sx, sy) }
func (m *images) MoveCells(int, int, int, int)             {}
func (m *images) SaveLines(int, int, int, bool) func()     { return nil }
func (m *images) DuplicateLines(*grid.Grid, int, int, int) {}
func (m *images) Free()                                    {}
func (m *images) HasImages() bool                          { return true }
func (m *images) AreaHasImages(int, int, int, int) bool    { return true }
func (m *images) MarkScroll(int, int) bool                 { return m.redraw }

func TestImages(t *testing.T) {
	t.Parallel()
	cell := grid.DefaultCell()
	cell.Data = char.OneByte('a')
	for _, test := range []struct {
		name string
		f    func(w *Writer)
		// host is a part of the log of the host, and call one of the images.
		host, call string
		redraw     bool
	}{
		{"cell", func(w *Writer) { w.Cell(&cell) }, "damage:1:1:1:1 ", "overwrite 1 1 1 1", false},
		{"text", func(w *Writer) { w.AddText(&cell, []byte("ab")) }, "damage:1:1:2:1 ", "overwrite 1 1 2 1", false},
		{"line", func(w *Writer) { w.ClearLine(colour.Default) }, "damage:0:1:8:1 ", "", false},
		{"end of line", func(w *Writer) { w.ClearEndOfLine(colour.Default) }, "damage:1:1:7:1 ", "", false},
		{"screen", func(w *Writer) { w.ClearScreen(colour.Default) }, "damage:0:0:8:4 ", "free", false},
		{"scroll", func(w *Writer) { w.ScrollUp(1, colour.Default) }, "damagescroll:0:0:8:4 ", "", false},
		{"scroll down", func(w *Writer) { w.ScrollDown(1, colour.Default) }, "damage:0:0:8:4 ", "", true},
		{"insert line", func(w *Writer) { w.InsertLine(1, colour.Default) }, "damage:0:1:8:3 ", "", false},
		{"characters", func(w *Writer) { w.DeleteCharacter(1, colour.Default) }, "damage:0:1:8:1 ", "", false},
	} {
		s := newShared().New(8, 4, 0)
		m := &images{redraw: test.redraw}
		s.Grid.Images = m
		s.Grid.Line(1).Images = lineImages{}
		h := &host{width: 8, height: 4, paneX: 8, paneY: 4, active: true}
		w := NewPane(s, h).Writer(nil)
		w.Input = true
		w.MoveCursor(1, 1, false)
		test.f(w)
		w.Stop()
		if !strings.Contains(h.log.String(), test.host) {
			t.Errorf("%s: expected %q in the calls to the host, got: %q", test.name, test.host, h.log.String())
		}
		if test.call != "" && !slices.Contains(m.log, test.call) {
			t.Errorf("%s: expected the call %q, got: %q", test.name, test.call, m.log)
		}
		if h.timers[TimerBatch] {
			t.Errorf("%s: expected no batch with an image", test.name)
		}
	}
}

func TestBorderWithWideCharacters(t *testing.T) {
	t.Parallel()
	sh := newShared()
	c := grid.DefaultCell()
	sh.SetBorder(&c, BoxHeavy, grid.CellRD)
	if got := c.Data.String(); got != "┏" || c.Attr != 0 {
		t.Errorf("expected ┏, got: %s with %v", got, c.Attr)
	}
	sh.Pool.Chars.Configure(char.Settings{AmbiguousWide: true})
	sh.SetBorder(&c, BoxHeavy, grid.CellRD)
	if got := c.Data.String(); got != "l" || c.Attr != grid.AttrCharset {
		t.Errorf("expected l of the alternative set, got: %s with %v", got, c.Attr)
	}
}

func TestTextEndsInANarrowArea(t *testing.T) {
	t.Parallel()
	s := newShared().New(1, 2, 0)
	c := grid.DefaultCell()
	if NewWriter(s).Text(0, 1, 100, false, &c, "世世") {
		t.Error("expected that a wide text does not fit in one column")
	}
}

func BenchmarkAddText(b *testing.B) {
	s := newShared().New(200, 50, 2000)
	c := grid.DefaultCell()
	line := []byte(strings.Repeat("abcdefgh ", 20))
	b.SetBytes(int64(len(line)))
	b.ReportAllocs()
	w := NewWriter(s)
	for b.Loop() {
		w.AddText(&c, line)
		w.End()
		w.Linefeed(false, colour.Default)
		w.CarriageReturn()
	}
	w.Stop()
}

func TestTitles(t *testing.T) {
	t.Parallel()
	s := newShared().New(20, 2, 0)
	for i := range 12 {
		s.SetTitle(fmt.Sprint(i), true)
		s.PushTitle()
	}
	s.SetTitle("last", true)
	got := make([]string, 0, 12)
	for range 12 {
		s.PopTitle()
		got = append(got, s.Title)
	}
	// The stack holds 10, and an empty one keeps the title.
	if want := "11 10 9 8 7 6 5 4 3 2 2 2"; strings.Join(got, " ") != want {
		t.Errorf("expected %s, got: %s", want, got)
	}
	if !s.SetPath("/a#(b)", true) || s.Path != "/a_(b)" {
		t.Errorf("expected /a_(b), got: %s", s.Path)
	}
	if s.SetPath("\xff", true) || s.Path != "/a_(b)" {
		t.Errorf("expected that a path that is not UTF-8 has no effect, got: %q", s.Path)
	}
}

func TestClose(t *testing.T) {
	t.Parallel()
	h := &host{width: 8, height: 4, paneX: 8, paneY: 4, active: true, alternate: true}
	s := newShared().New(8, 4, 10)
	p := NewPane(s, h)
	w := p.Writer(nil)
	w.Input = true
	c := grid.DefaultCell()
	w.AlternateOn(&c, true)
	p.StartSync()
	w.Puts(&c, "text")
	w.Stop()
	if !p.HasPending() || !s.HasPending() {
		t.Error("expected changes that wait")
	}
	p.Close()
	if s.HasPending() || h.timers != [2]bool{} {
		t.Errorf("expected no changes and no timer, got: %v", h.timers)
	}
	s.Free()
}
