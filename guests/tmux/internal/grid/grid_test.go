package grid

import (
	"fmt"
	"reflect"
	"slices"
	"testing"
	"time"
	"unsafe"

	"github.com/xo/hail/guests/tmux/internal/char"
	"github.com/xo/hail/guests/tmux/internal/colour"
)

// These tests need no C tmux, so they run on every system.

func newPool() *Pool {
	return NewPool(char.NewTable(), time.Unix(1000, 0))
}

// write puts a text at the start of a line, with the padding of wide
// characters.
func write(g *Grid, y int, text string) {
	x := 0
	for _, d := range g.pool.Chars.Split(text) {
		c := DefaultCell()
		c.Data = d
		g.SetCell(x, y, &c)
		for x++; d.Width > 1; d.Width-- {
			g.SetPadding(x, y, colour.Default)
			x++
		}
	}
}

func text(g *Grid) []string {
	list := make([]string, 0, g.Rows())
	for y := range g.Rows() {
		list = append(list, g.StringCells(0, y, g.SX, nil, 0, nil))
	}
	return list
}

// hasPointer reports whether the collector of Go must read a value of the type.
func hasPointer(t reflect.Type) bool {
	switch t.Kind() {
	case reflect.Struct:
		for f := range t.Fields() {
			if hasPointer(f.Type) {
				return true
			}
		}
		return false
	case reflect.Array:
		return hasPointer(t.Elem())
	case reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Int32:
		return false
	}
	return true
}

func TestCellsAreSmall(t *testing.T) {
	t.Parallel()
	if n := unsafe.Sizeof(entry{}); n > 8 {
		t.Errorf("expected at most 8 bytes for a compact cell, got: %d", n)
	}
	if n := unsafe.Sizeof(Packed{}); n != 24 {
		t.Errorf("expected 24 bytes for a long cell, got: %d", n)
	}
	for _, v := range []any{entry{}, Packed{}, Cell{}} {
		if hasPointer(reflect.TypeOf(v)) {
			t.Errorf("expected no pointer in %T", v)
		}
	}
}

func TestReflowKeepsTheText(t *testing.T) {
	t.Parallel()
	g := newPool().New(10, 3, 100)
	write(g, 0, "abcd漢字ij")
	write(g, 1, "second")
	x, y := g.WrapPosition(4, 0)
	g.Reflow(5)
	g.SX = 5
	if got, want := text(g), []string{"abcd", "漢字i", "j", "secon", "d", ""}; !slices.Equal(got, want) {
		t.Errorf("expected %q, got: %q", want, got)
	}
	if x, y = g.UnwrapPosition(x, y); x != 0 || y != 1 {
		t.Errorf("expected 0 and 1, got: %d and %d", x, y)
	}
	g.Reflow(10)
	g.SX = 10
	if got, want := text(g), []string{"abcd漢字ij", "second", ""}; !slices.Equal(got, want) {
		t.Errorf("expected %q, got: %q", want, got)
	}
}

func TestUnwrapStopsAtTheLastLine(t *testing.T) {
	t.Parallel()
	g := newPool().New(5, 2, 0)
	write(g, 0, "abc")
	write(g, 1, "de")
	g.Line(0).Flags |= LineWrapped
	g.Line(1).Flags |= LineWrapped
	if x, y := g.UnwrapPosition(20, 0); x != 17 || y != 1 {
		t.Errorf("expected 17 and 1, got: %d and %d", x, y)
	}
	if x, y := g.UnwrapPosition(WrapEnd, 0); x != 2 || y != 1 {
		t.Errorf("expected 2 and 1, got: %d and %d", x, y)
	}
}

func TestStringHasStyleAndLink(t *testing.T) {
	t.Parallel()
	links := NewLinkPool().NewLinks()
	g := newPool().New(4, 1, 0)
	c := DefaultCell()
	c.Data = char.OneByte('x')
	c.Attr, c.FG, c.Link = AttrBright|AttrUnderscore3, colour.RGB(1, 2, 3), links.Put("http://a", "one")
	g.SetCell(0, 0, &c)
	write(g, 0, "")
	last := DefaultCell()
	got := g.StringCells(0, 0, 2, &last, StringWithSequences|StringEmptyCells, links)
	want := "\x1b[1;4:3m\x1b[38;2;1;2;3m\x1b]8;id=one;http://a\x1b\\x\x1b[0m\x1b]8;;\x1b\\ "
	if got != want {
		t.Errorf("expected %q, got: %q", want, got)
	}
}

func TestLinksHaveALimit(t *testing.T) {
	t.Parallel()
	pool := NewLinkPool()
	a, b := pool.NewLinks(), pool.NewLinks()
	first := a.Put("http://a", "1")
	if a.Put("http://a", "1") != first {
		t.Error("expected the same number for the same link")
	}
	for range maxLinks - 2 {
		b.Put("http://b", "")
	}
	if _, ok := a.Get(first); !ok {
		t.Error("expected the first link before the limit")
	}
	b.Put("http://b", "")
	if _, ok := a.Get(first); ok {
		t.Error("expected no first link after the limit")
	}
	b.Free()
	if n := pool.all.Len(); n != 0 {
		t.Errorf("expected no links, got: %d", n)
	}
}

func TestCompactStopsInTime(t *testing.T) {
	t.Parallel()
	pool := newPool()
	g := pool.New(80, 1, 1<<20)
	for range 100000 {
		write(g, g.HSize, "x")
		g.ScrollHistory(colour.Default)
	}
	calls := 0
	for ; pool.NeedsCompact(); calls++ {
		start := time.Now()
		pool.Compact()
		if d := time.Since(start); d > 2*time.Second {
			t.Errorf("expected a short call, got: %v", d)
		}
	}
	if calls < 1 || g.Line(0).Size() != 1 || cap(g.Line(0).cells) != 1 {
		t.Errorf("expected lines of one cell, got: %d in %d calls", g.Line(0).Size(), calls)
	}
}

func TestLongestLine(t *testing.T) {
	t.Parallel()
	g := newPool().New(10, 1, 0)
	c := DefaultCell()
	g.SetCell(maxCells-1, 0, &c)
	g.SetCell(maxCells, 0, &c)
	x, n, _ := g.View().SetCells(maxCells-2, 0, &c, []byte("abcd"), false)
	if l := g.Line(0); l.Size() != maxCells || l.Used() != maxCells || x != maxCells-2 || n != 2 {
		t.Errorf("expected %d cells, got: %d and %d after %d at %d", maxCells, l.Size(), l.Used(), n, x)
	}
}

// fakeImages writes down what the grid tells the images.
type fakeImages struct {
	calls []string
}

func (f *fakeImages) add(format string, args ...any) {
	f.calls = append(f.calls, fmt.Sprintf(format, args...))
}

func (f *fakeImages) FreeLine(*Line)             { f.add("free line") }
func (f *fakeImages) Overwrite(x, y, sx, sy int) { f.add("overwrite %d %d %d %d", x, y, sx, sy) }
func (f *fakeImages) MoveCells(dx, x, y, n int)  { f.add("move %d %d %d %d", dx, x, y, n) }
func (f *fakeImages) Free()                      { f.add("free") }
func (f *fakeImages) DuplicateLines(_ *Grid, dy, y, n int) {
	f.add("duplicate %d %d %d", dy, y, n)
}

func (f *fakeImages) SaveLines(dy, y, n int, scroll bool) func() {
	f.add("save %d %d %d %v", dy, y, n, scroll)
	return func() { f.add("restore") }
}

type fakeLine bool

func (f fakeLine) Empty() bool { return bool(f) }

func TestImagesHearOfEachChange(t *testing.T) {
	t.Parallel()
	pool := newPool()
	g, other := pool.New(10, 4, 0), pool.New(10, 4, 0)
	images := &fakeImages{}
	g.Images = images
	expect := func(want ...string) {
		t.Helper()
		if !slices.Equal(images.calls, want) {
			t.Errorf("expected %q, got: %q", want, images.calls)
		}
		images.calls = nil
	}
	v := g.View()
	v.Clear(1, 1, 2, 2, colour.Default)
	expect("overwrite 1 1 2 2")
	g.Line(1).Images = fakeLine(false)
	v.Clear(0, 1, 10, 1, colour.Default)
	expect("overwrite 0 1 10 1")
	if g.Line(1).Images == nil {
		t.Error("expected the images of an erased line")
	}
	v.InsertCells(2, 0, 3, colour.Default)
	expect("move 5 2 0 5", "overwrite 2 0 3 1")
	other.DuplicateLines(1, g, 0, 2)
	expect("duplicate 1 0 2")
	if other.Line(2).Images != nil {
		t.Error("expected no images in the copy of a line")
	}

	g.Line(1).Images = nil
	v.ScrollUp(0, 2, colour.Default)
	expect("save 0 1 2 true", "restore")
	v.ScrollDown(0, 2, colour.Default)
	expect("save 1 0 2 true", "restore")
	v.InsertLines(1, 1, colour.Default)
	expect("save 2 1 2 false", "restore")
	v.DeleteLines(1, 1, colour.Default)
	expect("save 1 2 2 false", "restore", "overwrite 0 3 10 1")

	// A line with an image does not join another one, and it is never split.
	write(g, 0, "abcdefghij")
	g.Line(0).Images, g.Line(0).Flags = fakeLine(false), LineWrapped
	g.Line(3).Images = fakeLine(true)
	g.Reflow(5)
	if l := g.Line(0); l.Used() != 10 || l.Images == nil {
		t.Errorf("expected the same line, got: %d cells", l.Used())
	}
	images.calls = nil
	g.Free()
	expect("free line", "free line", "free")
}
