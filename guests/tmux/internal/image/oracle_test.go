package image

import (
	"bytes"
	"compress/zlib"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"io"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/xo/hail/guests/tmux/internal/char"
	"github.com/xo/hail/guests/tmux/internal/char/tmuxtest"
	"github.com/xo/hail/guests/tmux/internal/colour"
	"github.com/xo/hail/guests/tmux/internal/grid"
	"github.com/xo/hail/guests/tmux/internal/oracletest"
)

// driver does what test/oracle/image.c does for the same lines.
type driver struct {
	out     strings.Builder
	pool    *grid.Pool
	store   *Store
	inputs  [2]*Input
	outputs [2]*Output
	terms   [2]*fakeTerminal

	grid, saved  *grid.Grid
	cx, cy       int
	upper, lower int
	cell         CellSize
	redraw       bool
}

func newDriver() *driver {
	d := &driver{pool: grid.NewPool(char.NewTable(), time.Unix(0, 0))}
	for i := range d.terms {
		d.terms[i] = &fakeTerminal{d: d}
	}
	return d
}

func (d *driver) print(format string, args ...any) { fmt.Fprintf(&d.out, format+" ", args...) }

func (d *driver) hex(b []byte) string { return oracletest.Hex(string(b)) }

// fakeTerminal writes down what an Output does.
type fakeTerminal struct {
	d    *driver
	caps Caps
}

func (t *fakeTerminal) Caps() Caps      { return t.caps }
func (t *fakeTerminal) MoveTo(x, y int) { t.d.print("C %d %d", x, y) }
func (t *fakeTerminal) Erase(n int)     { t.d.print("E %d", n) }
func (t *fakeTerminal) Puts(s string)   { t.d.print("P %s", t.d.hex([]byte(s))) }
func (t *fakeTerminal) Putn(b []byte)   { t.d.print("N %s", t.d.hex(b)) }
func (t *fakeTerminal) SIXEL(x, y int, b []byte) {
	t.d.print("C %d %d S %s", x, y, t.d.hex(b))
}

// The driver is the Screen, too.

func (d *driver) Grid() *grid.Grid      { return d.grid }
func (d *driver) SavedGrid() *grid.Grid { return d.saved }
func (d *driver) Flush()                {}
func (d *driver) Position() (x, y int)  { return d.cx, d.cy }
func (d *driver) Region() (int, int)    { return d.upper, d.lower }
func (d *driver) Redraw()               { d.redraw = true }

func (d *driver) Damage(x, y, sx, sy int) { d.print("damage %d %d %d %d", x, y, sx, sy) }

func (d *driver) ScrollUp(n int, bg colour.Colour) {
	for range n {
		d.grid.View().ScrollUp(d.upper, d.lower, bg)
	}
}

func (d *driver) MoveTo(x, y int) {
	if x != -1 {
		d.cx = min(x, d.grid.SX-1)
	}
	if y != -1 {
		d.cy = min(y, d.grid.SY-1)
	}
}

func fnv(h uint64, b []byte) uint64 {
	for _, c := range b {
		h = (h ^ uint64(c)) * 1099511628211
	}
	return h
}

const fnvStart = 14695981039346656037

func (d *driver) dumpGrid(name string, g *grid.Grid) {
	if g == nil {
		return
	}
	d.print("| %s %d %d %d", name, g.SX, g.SY, g.HSize)
	if p := placementsOf(g); p != nil {
		for _, pl := range p.list {
			n := uint32(0)
			for e := pl.spans.Front(); e != nil; e = e.Next() {
				s := e.Value.(*span)
				n = n*31 + uint32(s.x+s.srcY*7)
			}
			d.print("p%d:%d:%d:%d:%d", pl.index, pl.image.id, pl.x, pl.recoverFrom, n)
		}
	}
	for y := range g.Rows() {
		l := imagesOf(g.Line(y))
		if l == nil {
			continue
		}
		d.print("/%d", y)
		for _, s := range l.spans {
			d.print("%d+%d=%d@%d,%d", s.x, s.n, s.place.index, s.srcX, s.srcY)
		}
	}
}

func (d *driver) dump() {
	s := d.store
	d.print("| %d %d %d,%d", len(s.images), s.size, d.cx, d.cy)
	for e := s.recent.Front(); e != nil; e = e.Next() {
		im := e.Value.(*image)
		g := &im.geom
		h := uint64(fnvStart)
		for y := range uint64(g.srcH) {
			h = fnv(h, im.part()[y*im.stride:][:g.srcW*4])
		}
		parent := uint32(0)
		if im.parent != nil {
			parent = im.parent.id
		}
		d.print("i%d:%d:%d:%d:%d:%d %d,%d,%d,%d,%d,%d,%d,%d,%x,%x,%d,%d %x", im.id, im.kind, im.refs, im.order, parent, im.size,
			g.srcX, g.srcY, g.srcW, g.srcH, g.canvasW, g.canvasH, g.xoff, g.yoff,
			math.Float64bits(g.scaledW), math.Float64bits(g.scaledH), g.sx, g.sy, h)
	}
	d.dumpGrid("grid", d.grid)
	d.dumpGrid("saved", d.saved)
	for _, in := range d.inputs {
		if in == nil {
			continue
		}
		d.print("| parser %d %d", len(in.data), int32(in.control.more))
		for _, m := range in.images {
			d.print("%d=%d", m.kittyID, m.image.id)
			for _, p := range m.placements {
				d.print(".%d=%d", p.kittyID, p.id)
			}
		}
	}
	d.print("| cache %d", s.sixels.size)
	for e := s.sixels.order.Front(); e != nil; e = e.Next() {
		item := e.Value.(*sixelItem)
		d.print("%d:%d:%d:%d", item.key.id, item.key.cw, item.key.ch, item.size)
	}
}

func (d *driver) reset() {
	if d.store == nil {
		return
	}
	for i := range d.inputs {
		if d.inputs[i] != nil {
			d.inputs[i].Close()
			d.inputs[i] = nil
		}
		d.outputs[i].Close()
		d.outputs[i], d.terms[i].caps = nil, Caps{}
	}
	for _, g := range []*grid.Grid{d.grid, d.saved} {
		if g != nil {
			g.Free()
		}
	}
	d.grid, d.saved = nil, nil
	if n := len(d.store.images); n != 0 || d.store.size != 0 {
		d.print("%d images are left", n)
	}
}

const testBG = colour.Colour(8)

func (d *driver) gridOp(op string, v []int) {
	g, w := d.grid, d.grid.View()
	switch op {
	case "clear":
		w.Clear(v[0], v[1], v[2], v[3], testBG)
	case "clearhistory":
		g.ClearHistory()
	case "viewhistory":
		w.ClearHistory(testBG)
	case "collect":
		g.CollectHistory(v[0] != 0)
	case "up":
		w.ScrollUp(v[0], v[1], testBG)
	case "down":
		w.ScrollDown(v[0], v[1], testBG)
	case "insl":
		w.InsertLines(v[0], v[1], testBG)
	case "dell":
		w.DeleteLines(v[0], v[1], testBG)
	case "inslr":
		w.InsertLinesRegion(v[0], v[1], v[2], testBG)
	case "dellr":
		w.DeleteLinesRegion(v[0], v[1], v[2], testBG)
	case "insc":
		w.InsertCells(v[0], v[1], v[2], testBG)
	case "delc":
		w.DeleteCells(v[0], v[1], v[2], testBG)
	case "width":
		g.SX = v[0]
		ResizeWidth(g, v[0])
	case "reflow":
		g.SX = v[0]
		g.Reflow(v[0])
	default:
		d.print("no operation %s", op)
	}
}

func (d *driver) alternate(on bool) {
	g := d.grid
	if on && d.saved == nil {
		d.saved = d.pool.New(g.SX, g.SY, 0)
		d.saved.DuplicateLines(0, g, g.HSize, g.SY)
		g.View().Clear(0, 0, g.SX, g.SY, testBG)
	} else if !on && d.saved != nil {
		g.DuplicateLines(g.HSize, d.saved, 0, g.SY)
		d.saved.Free()
		d.saved = nil
	}
}

func (d *driver) pixels(p []byte, w, h int) {
	if p == nil {
		d.print("none")
		return
	}
	d.print("%d %d", w, h)
	if w*h <= 64 {
		d.out.WriteString(hex.EncodeToString(p))
	}
	d.print(" %x", fnv(fnvStart, p))
}

func (d *driver) parse(data []byte) {
	s := parseSIXEL(data, uint64(d.store.Limits.Size))
	if s == nil {
		d.print("none")
		return
	}
	h := uint64(fnvStart)
	for y := range s.h {
		for x := range s.w {
			c := s.at(x, y)
			h = fnv(h, []byte{byte(c), byte(c >> 8)})
		}
	}
	d.print("%d %d %d %x", s.w, s.h, s.allocated, h)
	for _, c := range s.colours {
		d.print("%x", c)
	}
}

func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}

// run does what a line says, and returns the answer.
func (d *driver) run(line string) string {
	d.out.Reset()
	f := strings.Split(line, " ")
	v := make([]int, 10)
	for i, s := range f[1:] {
		if i < len(v) && len(s) < 12 {
			v[i], _ = strconv.Atoi(s)
		}
	}
	text := func(i int) []byte {
		b, err := hex.DecodeString(strings.TrimPrefix(f[i], "-"))
		if err != nil {
			panic(err)
		}
		return b
	}
	t := v[0] & 1
	switch f[0] {
	case "new":
		d.reset()
		d.store = NewStore(DefaultLimits())
		d.store.Redraw = func() { d.print("clients") }
		for i := range d.outputs {
			d.outputs[i] = d.store.NewOutput(d.terms[i])
		}
		d.cell = CellSize{}
		d.grid = d.pool.New(v[0], v[1], v[2])
		d.cx, d.cy, d.upper, d.lower = 0, 0, 0, v[1]-1
	case "opt":
		var n [3]int64
		for i := range n {
			n[i], _ = strconv.ParseInt(f[i+1], 10, 64)
		}
		d.store.Limits = Limits{n[0], n[1], n[2]}
	case "win":
		d.cell = CellSize{v[0], v[1]}
	case "tty":
		c := Caps{Kitty: v[1]&1 != 0, SIXEL: v[1]&2 != 0, Scrolls: v[1]&4 != 0, NoUTF8: v[1]&8 != 0, NoBright: v[1]&16 != 0,
			Colours: v[2], Cell: CellSize{v[3], v[4]}}
		if v[1]&32 != 0 {
			c.Kitty, c.SIXEL = false, false
		}
		d.terms[t].caps = c
		d.print("%d", b2i(d.outputs[t].Update()))
	case "apc":
		if d.inputs[t] == nil {
			d.inputs[t] = d.store.NewInput()
		}
		if reply := d.inputs[t].Parse(d, text(2), d.cell, testBG); reply != "" {
			d.print("reply %s", d.hex([]byte(reply)))
		}
		if d.redraw {
			d.print("pane")
		}
		d.redraw = false
	case "end":
		if d.inputs[t] != nil {
			d.inputs[t].Close()
			d.inputs[t] = nil
		}
	case "dcs":
		d.store.WriteSIXEL(d, text(2), v[0], d.cell, testBG)
	case "cur":
		d.cx, d.cy = v[0], v[1]
	case "region":
		d.upper, d.lower = v[0], v[1]
	case "grid":
		d.gridOp(f[1], v[1:])
	case "alt":
		d.alternate(v[0] != 0)
	case "copy":
		g := d.pool.New(v[2], v[3], 0)
		CopyArea(g, 0, 0, d.grid, v[0], v[1], v[2], v[3])
		d.dumpGrid("copy", g)
		g.Free()
	case "draw":
		o := d.outputs[t]
		x, y, sx, sy := v[1], v[2], v[3], v[4]
		d.print("start")
		o.Start(x+3, y+1, sx, sy)
		for i := range sy {
			o.DrawLine(d.grid, x, d.grid.HSize+y+i, sx, x+3, y+1+i)
		}
		d.print("flush")
		o.Flush()
		d.print("finish")
		o.Finish()
		d.print("%d", 2*b2i(o.Scrolls()))
	case "text":
		c := grid.DefaultCell()
		c.Attr, c.Flags = grid.AttrBright, grid.FlagSelected
		state := d.outputs[t].MapCell(d.grid, v[1], v[2], &c)
		d.print("%d", map[CellState]int{CellPlain: 2, CellEmpty: 1, CellImage: 0}[state])
		d.print("%s:%d:%d:%x:%x", d.hex([]byte(c.Data.String())), c.Attr, c.Flags, uint32(c.FG), uint32(c.BG))
	case "scroll":
		d.outputs[t].Scroll(v[1], v[2], v[3], v[4], v[5])
	case "size":
		d.outputs[t].Resize()
	case "release":
		d.outputs[t].Release(v[1] != 0)
	case "parse":
		d.parse(text(1))
		return d.out.String()
	case "png":
		p, w, h := decodePNG(text(2), uint64(v[0]), false, 0)
		d.pixels(p, int(w), int(h))
		return d.out.String()
	case "raw":
		p := decodeRaw(text(6), uint64(v[0]), uint32(v[1]), uint32(v[2]), uint32(v[3]), v[4] != 0)
		d.pixels(p, v[2], v[3])
		return d.out.String()
	case "base64":
		if b, ok := decodeBase64(text(2), uint64(v[0])); ok {
			d.print("%s", d.hex(b))
		} else {
			d.print("none")
		}
		return d.out.String()
	}
	d.dump()
	return d.out.String()
}

var uploadRE = regexp.MustCompile(`^\x1b_Ga=t,f=32,(o=z,)?s=(\d+),v=(\d+),i=(\d+),q=2,m=([01]);$`)

// inflateUploads puts the pixels in the place of the sequences of an upload to a
// terminal, because compress/zlib and zlib give other bytes for them.
func inflateUploads(t *testing.T, answer string) string {
	t.Helper()
	if !strings.Contains(answer, "P ") {
		return answer
	}
	f := strings.Split(answer, " ")
	var out []string
	var head []string
	var data []byte
	for i := 0; i < len(f); i++ {
		if f[i] != "P" && f[i] != "N" {
			out = append(out, f[i])
			continue
		}
		i++
		b, err := hex.DecodeString(f[i])
		if err != nil {
			t.Fatalf("bad answer %q: %v", f[i], err)
		}
		more := string(b) == "\x1b_Gm=1;" || string(b) == "\x1b_Gm=0;"
		switch m := uploadRE.FindStringSubmatch(string(b)); {
		case m != nil:
			head, data = m, nil
		case f[i-1] == "N":
			p, err := base64.StdEncoding.DecodeString(string(b))
			if err != nil || len(p) > kittyChunk {
				t.Fatalf("bad chunk of %d bytes: %v", len(p), err)
			}
			data = append(data, p...)
		case head != nil && (more || string(b) == "\x1b\\"):
			if more {
				head[5] = string(b[5])
			} else if head[5] == "0" {
				if head[1] != "" {
					r, err := zlib.NewReader(bytes.NewReader(data))
					if err != nil {
						t.Fatal(err)
					}
					if data, err = io.ReadAll(r); err != nil {
						t.Fatal(err)
					}
				}
				out = append(out, "UPLOAD", head[2], head[3], head[4], fmt.Sprintf("%d:%x", len(data), fnv(fnvStart, data)))
				head = nil
			}
		default:
			out = append(out, "P", strconv.Quote(string(b)))
		}
	}
	return strings.Join(out, " ")
}

// compare runs the lines here and in C. The lines from the last new to the first
// difference are the message.
func compare(t *testing.T, bin string, lines []string, normalize bool) []string {
	t.Helper()
	return compareExcept(t, bin, lines, normalize, nil)
}

// compareExcept is compare, but a difference for which except is true counts as
// equal.
func compareExcept(t *testing.T, bin string, lines []string, normalize bool, except func(line, want string) bool) []string {
	t.Helper()
	d := newDriver()
	got := make([]string, len(lines))
	for i, l := range lines {
		got[i] = d.run(l)
	}
	want := oracletest.Ask(t, bin, nil, lines)
	start := 0
	for i := range lines {
		if strings.HasPrefix(lines[i], "new ") {
			start = i
		}
		g, w := got[i], want[i]
		if normalize {
			g, w = inflateUploads(t, g), inflateUploads(t, w)
		}
		if g == w || except != nil && except(lines[i], w) {
			continue
		}
		at := 0
		for at < min(len(g), len(w)) && g[at] == w[at] {
			at++
		}
		from := max(at-200, 0)
		var before []string
		for _, l := range lines[max(start, i-12) : i+1] {
			if len(l) > 300 && l != lines[i] || len(l) > 4000 {
				l = l[:300] + "..."
			}
			before = append(before, l)
		}
		t.Fatalf("line %d differs at %d:\ngot  %.500s\nwant %.500s\nafter\n%s", i, at, g[from:], w[from:], strings.Join(before, "\n"))
	}
	return got
}

func build(t *testing.T) string {
	t.Helper()
	return tmuxtest.Build(t, "image")
}

// answered counts the answers for which f is true, so that a test shows that it
// had cases of both kinds.
func answered(list []string, f func(string) bool) int {
	return len(slices.Collect(func(yield func(string) bool) {
		for _, s := range list {
			if f(s) && !yield(s) {
				return
			}
		}
	}))
}
