package grid

import (
	"encoding/hex"
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/xo/hail/guests/tmux/internal/char"
	"github.com/xo/hail/guests/tmux/internal/char/tmuxtest"
	"github.com/xo/hail/guests/tmux/internal/colour"
	"github.com/xo/hail/guests/tmux/internal/oracletest"
)

// walk gives every number of the grid to emit, in the order of
// test/oracle/grid.c. line is called before each line.
func (g *Grid) walk(emit func(...uint32), line func(int)) {
	flags := uint32(0)
	if g.History {
		flags |= 1
	}
	if g.queued {
		flags |= 2
	}
	emit(uint32(g.SX), uint32(g.SY), uint32(g.HScrolled), uint32(g.HSize), uint32(g.HLimit), flags,
		g.ScrollAdded, g.ScrollCollected, g.ScrollGeneration, uint32(g.uncompacted))
	for y := range g.Rows() {
		line(y)
		l := &g.lines[y]
		o := l.OSC133
		emit(uint32(l.used), uint32(l.Size()), uint32(len(l.long)), uint32(l.LongAlloc()), l.time, uint32(l.Flags),
			uint32(o.PromptCol), uint32(o.CommandCol), uint32(o.OutputStartCol), uint32(o.OutputEndCol), uint32(o.ExitStatus))
		for _, e := range l.cells {
			emit(uint32(e.flags), e.value)
		}
		for _, p := range l.long {
			emit(uint32(p.Char), uint32(p.Attr), uint32(p.Flags), uint32(p.FG), uint32(p.BG), uint32(p.US), p.Link)
		}
	}
}

func (g *Grid) hash() string {
	h := uint64(14695981039346656037)
	g.walk(func(list ...uint32) {
		for _, v := range list {
			h = (h ^ uint64(v)) * 1099511628211
		}
	}, func(int) {})
	return fmt.Sprintf("%x", h)
}

func (g *Grid) dump() string {
	var s strings.Builder
	g.walk(func(list ...uint32) {
		for _, v := range list {
			fmt.Fprintf(&s, "%x ", v)
		}
	}, func(y int) { fmt.Fprintf(&s, "/%d: ", y) })
	return s.String()
}

// driver makes the same random operations for the port and for the program
// test/oracle/grid.c.
type driver struct {
	*rand.Rand
	pool  *Pool
	links *LinkPool
	grids [3]*Grid
	sets  [3]*Links
	last  Cell
	lines []string
	got   []string
	// stop is the operation after which the test wants the state, or -1.
	stop  int
	state string
}

func newDriver(seed uint64, stop int) *driver {
	d := &driver{Rand: rand.New(rand.NewPCG(seed, 1)), pool: NewPool(char.NewTable(), time.Unix(1000000000, 0)), links: NewLinkPool(), stop: stop}
	for i := range d.sets {
		d.sets[i] = d.links.NewLinks()
	}
	for i := range d.grids {
		d.newGrid(i)
	}
	return d
}

// ask adds a question and the answer of the port.
func (d *driver) ask(line, got string) {
	d.lines = append(d.lines, line)
	d.got = append(d.got, got)
}

// change adds an operation that changed the grid i.
func (d *driver) change(i int, prefix, op string, args ...int) {
	line := fmt.Sprintf("%s %d", op, i)
	for _, a := range args {
		line += fmt.Sprint(" ", a)
	}
	d.changed(i, prefix, line)
}

func (d *driver) changed(i int, prefix, line string) {
	d.ask(line, prefix+d.grids[i].hash())
	if len(d.lines)-1 == d.stop {
		d.state = d.grids[i].dump()
	}
}

func (d *driver) newGrid(i int) {
	if d.grids[i] != nil {
		d.grids[i].Free()
	}
	sx, sy, limit := 1+d.IntN(24), 1+d.IntN(8), 0
	if d.IntN(4) > 0 {
		limit = 1 + d.IntN(30)
	}
	d.grids[i] = d.pool.New(sx, sy, limit)
	d.change(i, "", "new", sx, sy, limit)
}

func (d *driver) colour() colour.Colour {
	switch d.IntN(12) {
	case 0:
		return colour.Colour(d.IntN(8))
	case 1:
		return colour.Colour(90 + d.IntN(8))
	case 2:
		return colour.Colour(d.IntN(256)) | colour.Flag256
	case 3:
		return colour.RGB(uint8(d.IntN(3)), 0x80, 0xff)
	case 4:
		return colour.Colour(d.IntN(12)) | colour.FlagTheme
	case 5:
		return colour.Terminal
	}
	return colour.Default
}

// style returns a cell with a random style and no text, and its fields for the
// program.
func (d *driver) style() (Cell, string) {
	c := DefaultCell()
	if d.IntN(2) == 0 {
		c.FG, c.BG = d.colour(), d.colour()
	}
	if d.IntN(8) == 0 {
		c.US = d.colour()
	}
	for d.IntN(3) == 0 {
		c.Attr |= 1 << d.IntN(15)
	}
	if d.IntN(12) == 0 {
		c.Flags |= []CellFlags{FlagSelected, FlagNoPalette, FlagCleared, FlagNoErase}[d.IntN(4)]
	}
	if d.IntN(8) == 0 {
		c.Link = uint32(d.IntN(12))
	}
	return c, fmt.Sprintf("%d %d %d %d %d %d", c.Attr, c.Flags, c.FG, c.BG, c.US, c.Link)
}

var texts = []string{"a", "b", "z", " ", " ", "-", ".", "\\", "é", "\u00a0", "漢", "字", "\u3000", "👍", "👩\u200d🚀", "e\u0301"}

// put writes a character with the padding of a wide one, as a screen does.
func (d *driver) put(i, x, y int) {
	g := d.grids[i]
	c, style := d.style()
	if d.IntN(10) == 0 {
		width := 1 + d.IntN(min(8, g.SX))
		c.SetTab(width)
		fields := strings.SplitN(style, " ", 3)
		g.SetCell(x, y, &c)
		d.changed(i, "", fmt.Sprintf("set %d %d %d 0 - %d %s %d %s", i, x, y, width, fields[0], c.Flags, fields[2]))
	} else {
		text := texts[d.IntN(len(texts))]
		width := min(d.pool.Chars.Width(text), 2)
		c.Data = char.Data{Have: uint8(len(text)), Size: uint8(len(text)), Width: uint8(width)}
		copy(c.Data.Bytes[:], text)
		g.SetCell(x, y, &c)
		d.changed(i, "", fmt.Sprintf("set %d %d %d 0 %s %d %s", i, x, y, oracletest.Hex(text), width, style))
	}
	for n := 1; n < int(c.Data.Width) && x+n < g.SX; n++ {
		g.SetPadding(x+n, y, c.BG)
		d.change(i, "", "pad", x+n, y, int(c.BG))
	}
}

func (d *driver) putMany(i, x, y int) {
	g := d.grids[i]
	c, style := d.style()
	c.Flags &^= FlagTab
	text := make([]byte, d.IntN(max(g.SX-x, 1)+1))
	for n := range text {
		text[n] = "ab  -."[d.IntN(6)]
	}
	if d.IntN(3) == 0 && y < g.Rows() {
		// Write the same text again to test the check.
		for n := range text {
			old := g.Cell(x+n, y)
			text[n] = old.Data.Bytes[0]
			if n == 0 && old.Flags&^(FlagSelected|FlagNoPalette) == 0 {
				c = old
				c.Data = char.OneByte('a')
				style = fmt.Sprintf("%d %d %d %d %d %d", c.Attr, c.Flags, c.FG, c.BG, c.US, c.Link)
			}
		}
	}
	if slices.Contains(text, 0) {
		return
	}
	check := d.IntN(3) > 0
	wx, wn, written := g.SetCells(x, y, &c, text, check)
	w, n := 0, 0
	if written {
		w = 1
	}
	if check {
		n = 1
	}
	d.changed(i, fmt.Sprintf("%d %d %d ", wx, wn, w), fmt.Sprintf("cells %d %d %d %d 61 1 %s %s", i, x, y, n, style, oracletest.Hex(string(text))))
}

func (d *driver) step() {
	i := d.IntN(len(d.grids))
	g := d.grids[i]
	rows := g.Rows()
	x, y, vy, bg := d.IntN(g.SX), d.IntN(rows), d.IntN(g.SY), d.colour()
	upper, lower := d.IntN(g.SY), d.IntN(g.SY)
	upper, lower = min(upper, lower), max(upper, lower)
	n := 1 + d.IntN(g.SX-x)
	lines := 1 + d.IntN(g.SY-vy)
	switch op := d.IntN(64); {
	case op < 14:
		d.put(i, x, g.HSize+vy)
	case op < 22:
		d.putMany(i, x, g.HSize+vy)
	case op < 25:
		ny := 1 + d.IntN(3)
		g.Clear(x, y, n, ny, bg)
		d.change(i, "", "clear", x, y, n, ny, int(bg))
	case op == 25:
		g.ClearLines(y, lines, bg)
		d.change(i, "", "clearlines", y, lines, int(bg))
	case op == 26:
		dy := d.IntN(rows)
		g.MoveLines(dy, y, lines, bg)
		d.change(i, "", "movelines", dy, y, lines, int(bg))
	case op == 27:
		dx := d.IntN(g.SX)
		g.MoveCells(dx, x, y, n, bg)
		d.change(i, "", "movecells", dx, x, y, n, int(bg))
	case op == 28:
		g.CollectHistory(n%2 == 0)
		d.change(i, "", "collect", 1-n%2)
	case op == 29 && d.IntN(4) == 0:
		n = min(d.IntN(4), g.HSize)
		g.RemoveHistory(n)
		d.change(i, "", "remove", n)
	case op == 30 && g.HSize < 60:
		g.ScrollHistory(bg)
		d.change(i, "", "scroll", int(bg))
	case op == 31 && d.IntN(20) == 0:
		g.ClearHistory()
		d.change(i, "", "clearhistory")
	case op == 32:
		j := (i + 1 + d.IntN(2)) % 3
		sy, dy := d.IntN(d.grids[j].Rows()), y
		lines = 1 + d.IntN(10)
		g.DuplicateLines(dy, d.grids[j], sy, lines)
		d.change(i, "", "duplicate", dy, j, sy, lines)
	case op == 33 || op == 34:
		sx := 1 + d.IntN(30)
		g.Reflow(sx)
		g.SX = sx
		d.change(i, "", "reflow", sx)
	case op == 35:
		for d.pool.NeedsCompact() {
			d.pool.Compact()
		}
		d.change(i, "", "compact")
	case op == 36:
		now := 0
		d.pool.Now = time.Time{}
		if d.IntN(4) > 0 {
			now = 1000000000 + d.IntN(1000)
			d.pool.Now = time.Unix(int64(now), 0)
		}
		d.ask(fmt.Sprintf("now 0 %d", now), "ok")
	case op < 39:
		l := g.Line(y)
		f := LineFlags(d.Uint32()) & LineOSC133
		col := func() uint16 { return uint16(d.IntN(g.SX)) }
		l.Flags = l.Flags&^LineOSC133 | f
		l.OSC133 = OSC133{PromptCol: col(), CommandCol: col(), OutputStartCol: col(), OutputEndCol: col(), ExitStatus: uint8(d.IntN(256))}
		o := l.OSC133
		d.change(i, "", "mark", y, int(f), int(o.PromptCol), int(o.CommandCol), int(o.OutputStartCol), int(o.OutputEndCol), int(o.ExitStatus))
	case op < 43:
		// C reads past the end when the last line is wrapped.
		if y < rows-1 {
			g.Line(y).Flags ^= LineWrapped
			d.change(i, "", "wrapped", y)
		}
	case op == 43:
		g.View().ClearHistory(bg)
		d.change(i, "", "vclearhistory", int(bg))
	case op == 44:
		g.View().Clear(x, vy, n, lines, bg)
		d.change(i, "", "vclear", x, vy, n, lines, int(bg))
	case op < 48:
		if d.IntN(2) == 0 {
			upper, lower = 0, g.SY-1
		}
		g.View().ScrollUp(upper, lower, bg)
		d.change(i, "", "vup", upper, lower, int(bg))
	case op == 48:
		g.View().ScrollDown(upper, lower, bg)
		d.change(i, "", "vdown", upper, lower, int(bg))
	case op == 49:
		g.View().InsertLines(vy, lines, bg)
		d.change(i, "", "vinsert", vy, lines, int(bg))
	case op == 50:
		lines = 1 + d.IntN(lower-upper+1)
		g.View().InsertLinesRegion(lower, upper, lines, bg)
		d.change(i, "", "vinsertregion", lower, upper, lines, int(bg))
	case op == 51:
		g.View().DeleteLines(vy, lines, bg)
		d.change(i, "", "vdelete", vy, lines, int(bg))
	case op == 52:
		lines = 1 + d.IntN(lower-upper+1)
		g.View().DeleteLinesRegion(lower, upper, lines, bg)
		d.change(i, "", "vdeleteregion", lower, upper, lines, int(bg))
	case op == 53:
		g.View().InsertCells(x, vy, n, bg)
		d.change(i, "", "vinsertcells", x, vy, n, int(bg))
	case op == 54:
		g.View().DeleteCells(x, vy, n, bg)
		d.change(i, "", "vdeletecells", x, vy, n, int(bg))
	case op == 55 && d.IntN(10) == 0:
		d.newGrid(i)
	case op < 58:
		d.string(i, x, y)
	case op < 62:
		d.reader(i)
	case op == 62:
		d.read(i, x, y)
	default:
		d.link(i)
	}
}

func (d *driver) string(i, x, y int) {
	g := d.grids[i]
	n, flags := d.IntN(g.SX+3), StringFlags(d.IntN(32))
	if d.IntN(4) == 0 {
		y -= g.HSize
		if y >= 0 {
			d.ask(fmt.Sprintf("vstring %d %d %d %d", i, x, y, n), oracletest.Hex(g.View().StringCells(x, y, n)))
		}
		return
	}
	mode, last := d.IntN(3), &d.last
	switch mode {
	case 0:
		last = nil
	case 2:
		d.last = DefaultCell()
	}
	if mode == 1 && d.last.FG == 0 && d.last.Data.Size == 0 {
		return
	}
	var links *Links
	useLinks := d.IntN(2)
	if useLinks == 1 {
		links = d.sets[0]
	}
	got := g.StringCells(x, y, n, last, flags, links)
	d.ask(fmt.Sprintf("string %d %d %d %d %d %d %d", i, x, y, n, flags, mode, useLinks), oracletest.Hex(got))
}

func (d *driver) reader(i int) {
	g := d.grids[i]
	op, args := d.IntN(14), [3]int{d.IntN(2), d.IntN(2), d.IntN(2)}
	r := NewReader(g, d.IntN(g.SX+1), d.IntN(g.Rows()))
	line := fmt.Sprintf("reader %d %d %d %d %d %d %d", i, op, r.X, r.Y, args[0], args[1], args[2])
	set := []string{"", " ", "-.", "-. \t", "\t", "漢é"}[d.IntN(6)]
	if op == 9 || op == 10 {
		set = append(texts, "\t")[d.IntN(len(texts)+1)]
	}
	ret := 0
	var out Range
	yes := func(b bool) {
		if b {
			ret = 1
		}
	}
	var first char.Data
	if list := d.pool.Chars.Split(set); len(list) > 0 {
		first = list[0]
	}
	switch op {
	case 0:
		r.Right(args[0] == 1, args[1] == 1, args[2] == 1)
	case 1:
		r.Left(args[0] == 1)
	case 2:
		r.Down()
	case 3:
		r.Up()
	case 4:
		r.StartOfLine(args[0] == 1)
	case 5:
		r.EndOfLine(args[0] == 1, args[1] == 1)
	case 6:
		r.NextWord(set)
	case 7:
		r.NextWordEnd(set)
	case 8:
		r.PreviousWord(set, args[0] == 1, args[1] == 1)
	case 9:
		yes(r.Jump(&first))
	case 10:
		yes(r.JumpBack(&first))
	case 11:
		r.BackToIndentation()
	case 12:
		ret = r.InSet(set)
	case 13:
		var ok bool
		out, ok = r.OutputRange()
		yes(ok)
	}
	d.ask(line+" ="+oracletest.Hex(set), fmt.Sprintf("%d %d %d %d %d %d %d", r.X, r.Y, ret, out.StartX, out.StartY, out.EndX, out.EndY))
}

func (d *driver) read(i, x, y int) {
	g := d.grids[i]
	switch d.IntN(5) {
	case 0:
		c := g.Cell(x, y)
		d.ask(fmt.Sprintf("cell %d %d %d", i, x, y), fmt.Sprintf("%d %d %d %d %d %d %d %d %s", c.Attr, c.Flags, c.FG, c.BG, c.US, c.Link,
			c.Data.Size, c.Data.Width, hex.EncodeToString([]byte(c.Data.String()))))
	case 1:
		wx, wy := g.WrapPosition(x, y)
		if wx == WrapEnd {
			wx = -1
		}
		d.ask(fmt.Sprintf("wrap %d %d %d", i, x, y), fmt.Sprintf("%d %d", wx, wy))
		cx := wx
		if wx == -1 {
			cx = WrapEnd
		}
		bx, by := g.UnwrapPosition(cx, wy)
		d.ask(fmt.Sprintf("unwrap %d %d %d", i, wx, wy), fmt.Sprintf("%d %d", bx, by))
	case 2:
		at := int64(0)
		if when := g.LineTime(g.Line(y)); !when.IsZero() {
			at = when.Unix()
		}
		d.ask(fmt.Sprintf("line %d %d", i, y), fmt.Sprintf("%d %d %d", g.LineLength(y), g.LineLimit(y), at))
	case 3:
		j := d.IntN(3)
		got := 1
		if g.Same(d.grids[j]) {
			got = 0
		}
		d.ask(fmt.Sprintf("compare %d %d", i, j), fmt.Sprint(got))
	case 4:
		f := d.IntN(1 << 15)
		d.ask(fmt.Sprintf("flags 0 %d", f), fmt.Sprintf("%s %s %s", LineFlags(f), CellFlags(f), AttrNames(Attr(f))))
	}
}

func (d *driver) link(i int) {
	set := d.sets[i]
	switch op := d.IntN(20); {
	case op < 12:
		uri := []string{"http://a", "http://b", "x\ty\"é\xff", ""}[d.IntN(4)]
		id := []string{"", "", "1", "two\n", "3"}[d.IntN(5)]
		if d.IntN(20) == 0 {
			uri = strings.Repeat("\x01", 1000+d.IntN(50))
		}
		d.ask(fmt.Sprintf("lput %d %s %s", i, oracletest.Hex(uri), oracletest.Hex(id)), fmt.Sprint(set.Put(uri, id)))
	case op < 17:
		n := d.IntN(int(d.links.next) + 2)
		got := "none"
		if l, ok := set.Get(uint32(n)); ok {
			got = fmt.Sprintf("%s %s %s", oracletest.Hex(l.URI), oracletest.Hex(l.ID), l.ExternalID)
		}
		d.ask(fmt.Sprintf("lget %d %d", i, n), got)
	case op == 17 && d.IntN(20) == 0:
		set.Reset()
		d.ask(fmt.Sprintf("lreset %d", i), "ok")
	case op == 18 && d.IntN(20) == 0:
		n := d.IntN(3000)
		for range n {
			set.Put("many", "")
		}
		d.ask(fmt.Sprintf("lmany %d %d", i, n), "ok")
	case op == 19 && d.IntN(20) == 0:
		if set.Share() != set {
			panic("expected the same set")
		}
		set.Free()
		set.Free()
		d.sets[i] = d.links.NewLinks()
		d.ask(fmt.Sprintf("lfree %d", i), "ok")
	}
}

func TestOperationsAgreeWithC(t *testing.T) {
	t.Parallel()
	bin := tmuxtest.Build(t, "grid")
	const steps = 30000
	total := 0
	for seed := range uint64(4) {
		d := newDriver(seed, -1)
		for range steps {
			d.step()
		}
		total += len(d.lines)
		for i, want := range oracletest.Ask(t, bin, nil, d.lines) {
			if want == d.got[i] {
				continue
			}
			t.Errorf("seed %d, operation %d, %s: expected %s, got: %s", seed, i, d.lines[i], want, d.got[i])
			d.explain(t, bin, seed, i)
			break
		}
	}
	t.Logf("%d operations", total)
}

// explain shows the lines of the grid that differ after the operation i.
func (d *driver) explain(t *testing.T, bin string, seed uint64, i int) {
	t.Helper()
	again := newDriver(seed, i)
	for len(again.lines) <= i {
		again.step()
	}
	id := strings.Fields(d.lines[i])[1]
	from := max(i-3, 0)
	t.Logf("the operations before:\n%s", strings.Join(d.lines[from:i], "\n"))
	answers := oracletest.Ask(t, bin, nil, append(slices.Clone(d.lines[:i+1]), "dump "+id))
	want, got := strings.Split(answers[i+1], "/"), strings.Split(again.state, "/")
	for n := range min(len(want), len(got)) {
		if want[n] != got[n] {
			t.Logf("expected %s\n got: %s", want[n], got[n])
		}
	}
}
