package layout

import (
	"cmp"
	"errors"
	"fmt"
	"math"
	"slices"
	"strconv"

	"github.com/xo/hail/guests/tmux/internal/cmdlang"
)

// This file is a small model of the windows and panes of the server of tmux,
// for the tests. It holds as much of window.c, resize.c, spawn.c and of the
// commands as the comparison with C tmux needs.

type server struct {
	windows              []*window
	nextPane, nextWindow uint32
	settings             Settings
	ownStatus            Status
	scrollbar            [2]int
	events               []string
}

type pane struct {
	s         *server
	id        uint32
	g         Geometry
	onTop     bool
	noBorder  *bool
	hasWindow *window
}

func (p *pane) ID() uint32             { return p.id }
func (p *pane) Geometry() Geometry     { return p.g }
func (p *pane) String() string         { return fmt.Sprintf("%%%d", p.id) }
func (p *pane) SetGeometry(g Geometry) { p.g = g }

func (p *pane) LayoutState() PaneState {
	none := p.s.settings.NoBorder
	if p.noBorder != nil {
		none = *p.noBorder
	}
	return PaneState{
		ScrollbarWidth: p.s.scrollbar[0], ScrollbarPad: p.s.scrollbar[1],
		BorderStatus: p.s.ownStatus, NoBorder: none, AlwaysOnTop: p.onTop,
	}
}

type window struct {
	s                  *server
	id                 uint32
	l                  *Layout[*pane]
	panes, stack, last []*pane
	active, modal      *pane
	modalLast          *pane
	manualX, manualY   int
	wasZoomed          *pane
	restoreZoom        bool
	old                string
}

func (w *window) Panes() []*pane     { return w.panes }
func (w *window) Stack() []*pane     { return w.stack }
func (w *window) LastPanes() []*pane { return w.last }
func (w *window) Active() *pane      { return w.active }
func (w *window) Modal() *pane       { return w.modal }
func (w *window) Resized(int, int)   {}
func (w *window) Invalidate()        {}
func (w *window) Redraw()            {}
func (w *window) Changed() {
	if w.l.Root() == nil {
		return
	}
	flag := ""
	if w.l.IsZoomed() {
		flag = "Z"
	}
	w.s.events = append(w.s.events, fmt.Sprintf("@%d %s %s %s", w.id, w.l.Dump(w.l.FullRoot(), false), w.l.Dump(w.l.Root(), false), flag))
}

func (s *server) newPane() *pane {
	p := &pane{s: s, id: s.nextPane}
	s.nextPane++
	return p
}

func (s *server) newWindow(p *pane, sx, sy int) *window {
	w := &window{s: s, id: s.nextWindow, manualX: sx, manualY: sy}
	s.nextWindow++
	w.l = New[*pane](w, sx, sy)
	w.l.Settings = s.settings
	w.panes, w.stack, w.active, p.hasWindow = []*pane{p}, []*pane{p}, p, w
	s.windows = append(s.windows, w)
	return w
}

func without(list []*pane, p *pane) []*pane {
	return slices.DeleteFunc(slices.Clone(list), func(o *pane) bool { return o == p })
}

func insertAt(list []*pane, i int, p *pane) []*pane {
	return slices.Insert(slices.Clone(list), i, p)
}

func (w *window) isOnTopActive() bool {
	return w.l.IsZoomed() && w.active != nil && w.active.onTop && w.l.IsFloating(w.active)
}

func (w *window) setActive(p *pane) bool {
	if p == w.active || w.modal != nil && p != w.modal {
		return false
	}
	if w.l.IsZoomed() && w.l.Cell(p) == nil {
		w.unzoom()
	}
	old := w.active
	w.last = without(w.last, p)
	if old != nil {
		w.last = insertAt(without(w.last, old), 0, old)
	}
	w.active = p
	return true
}

func (w *window) raise(p *pane) {
	if w.l.Cell(p) != nil && !w.l.IsFloating(p) {
		return
	}
	w.stack = without(w.stack, p)
	i := 0
	for ; i < len(w.stack); i++ {
		o := w.stack[i]
		if o != w.modal && (!o.onTop || p.onTop || !w.l.IsFloatingOrHidden(o)) {
			break
		}
	}
	w.stack = insertAt(w.stack, i, p)
}

func (w *window) lower(p *pane) {
	if p == w.modal {
		return
	}
	w.stack = without(w.stack, p)
	i := 0
	for ; i < len(w.stack); i++ {
		o := w.stack[i]
		if o == w.modal {
			continue
		}
		if !w.l.IsFloatingOrHidden(o) || p.onTop && !o.onTop {
			break
		}
	}
	w.stack = insertAt(w.stack, i, p)
}

func (w *window) fixStack() {
	var top, rest []*pane
	for _, p := range w.stack {
		if p.onTop && w.l.IsFloating(p) {
			top = append(top, p)
		} else {
			rest = append(rest, p)
		}
	}
	w.stack = slices.Concat(top, rest)
	if w.modal != nil {
		w.stack = insertAt(without(w.stack, w.modal), 0, w.modal)
	}
}

func (w *window) zoom(p *pane) bool {
	if w.l.IsZoomed() || len(w.panes) == 1 {
		return false
	}
	if w.active != p && (w.active == nil || !w.active.onTop || !w.l.IsFloating(w.active)) {
		w.setActive(p)
	}
	w.l.Zoom(p)
	if p != w.modal && w.l.SavedCell(p).IsFloating() {
		w.stack = append(without(w.stack, p), p)
	}
	w.Changed()
	return true
}

func (w *window) unzoom() bool {
	if !w.l.IsZoomed() {
		return false
	}
	p := w.l.Unzoom()
	if w.l.IsFloating(p) {
		if p == w.active {
			w.raise(p)
		} else {
			w.lower(p)
		}
	}
	w.l.FixPanes()
	w.Changed()
	return true
}

func (w *window) pushZoom(always, flag bool) bool {
	w.wasZoomed = nil
	w.restoreZoom = flag && (always || w.l.IsZoomed())
	if w.restoreZoom {
		w.wasZoomed = w.l.Zoomed()
	}
	return w.unzoom()
}

func (w *window) popZoom() bool {
	p := w.wasZoomed
	if !w.restoreZoom {
		return false
	}
	w.restoreZoom, w.wasZoomed = false, nil
	if w.active != nil && (!w.active.onTop || !w.l.IsFloating(w.active)) {
		p = w.active
	}
	if p == nil || !slices.Contains(w.panes, p) {
		p = w.active
	}
	return p != nil && w.zoom(p)
}

func (w *window) lost(p *pane) {
	if p == w.modalLast {
		w.modalLast = nil
	}
	if p == w.wasZoomed {
		w.wasZoomed = nil
	}
	w.last = without(w.last, p)
	if p != w.active {
		if p == w.modal {
			w.modal, w.modalLast = nil, nil
		}
		return
	}
	var next *pane
	if p == w.modal {
		next = w.modalLast
		w.modal, w.modalLast = nil, nil
	}
	if next == nil && len(w.last) > 0 {
		next = w.last[0]
	}
	if i := slices.Index(w.panes, p); next == nil {
		if i > 0 {
			next = w.panes[i-1]
		} else if i+1 < len(w.panes) {
			next = w.panes[i+1]
		}
	}
	w.active = next
	if next != nil {
		w.last = without(w.last, next)
	}
}

func (w *window) remove(p *pane) {
	w.lost(p)
	w.panes, w.stack = without(w.panes, p), without(w.stack, p)
}

func (w *window) resize(sx, sy int) {
	z := w.l.Zoomed()
	if z != nil {
		w.unzoom()
	}
	w.l.Resize(sx, sy)
	if z != nil {
		w.zoom(z)
	}
	w.Changed()
}

func (s *server) recalculate() {
	for _, w := range s.windows {
		if sx, sy := w.l.Size(); w.active != nil && (sx != w.manualX || sy != w.manualY) {
			w.resize(w.manualX, w.manualY)
		}
	}
}

// args are the arguments of a command: flags with a value or without one.
type args map[byte]string

func (a args) Has(name byte) bool { _, ok := a[name]; return ok }
func (a args) Number(name byte, lowest, highest int64, _ func(string) string) (int64, error) {
	return cmdlang.ParseNumber(a[name], lowest, highest)
}

func (a args) Percentage(name byte, lowest, highest, current int64, expand func(string) string) (int64, error) {
	return cmdlang.ParsePercentage(a[name], lowest, highest, current, expand)
}

// adjust reads the value of a flag that is optional.
func (a args) adjust(name byte) (int, error) {
	n, err := cmdlang.ParseNumber(cmp.Or(a[name], "1"), math.MinInt32, math.MaxInt32)
	return int(n), err
}

// newPaneCommand is split-window, and new-pane when create is set.
func (s *server) newPaneCommand(w *window, p *pane, a args, create bool) error {
	restore := w.isOnTopActive()
	var floating bool
	if create {
		floating = !a.Has('L')
	} else {
		if w.l.IsZoomed() && w.l.Cell(p) == nil {
			restore = false
		}
		if !restore {
			w.unzoom()
		}
		floating = w.l.IsFloating(p) || w.l.SavedCell(p).IsFloating()
	}
	if a.Has('O') {
		if !floating {
			return errors.New("modal pane must be floating")
		}
		if w.modal != nil {
			return errors.New("window already has a modal pane")
		}
	}
	onTop := a.Has('O') || floating && a.Has('A')
	if w.l.IsZoomed() && onTop {
		restore = true
	}
	noBorder := s.settings.NoBorder
	if a.Has('B') {
		noBorder = a['B'] == "none"
	}
	split := Split{Horizontal: a.Has('h'), Before: a.Has('b'), Full: a.Has('f'), Size: -1}

	var c *Cell[*pane]
	var err error
	if floating {
		var g Geometry
		if create {
			g, err = w.l.FloatingGeometry(nil, a, !noBorder, nil)
		} else {
			g, err = w.l.SplitFloating(p, split, !noBorder)
		}
		if err == nil {
			if onTop || w.isOnTopActive() {
				w.pushZoom(false, true)
			} else {
				w.pushZoom(true, a.Has('Z'))
			}
			c = w.l.FloatingCell(p, g)
		}
	} else {
		if split.Size, err = w.l.SplitSize(p, split, a, nil); err == nil {
			if w.isOnTopActive() {
				w.pushZoom(false, true)
			} else {
				w.pushZoom(true, a.Has('Z'))
			}
			c, err = w.l.Split(p, split)
		}
	}
	if err != nil {
		if restore {
			w.popZoom()
		}
		return err
	}

	n := s.newPane()
	n.hasWindow = w
	i := slices.Index(w.panes, p)
	switch {
	case split.Before && split.Full:
		i = 0
	case split.Before:
	case split.Full || floating:
		i = len(w.panes)
	default:
		i++
	}
	w.panes = insertAt(w.panes, i, n)
	if floating {
		n.onTop = onTop
		w.stack = insertAt(w.stack, 0, n)
		if !a.Has('O') {
			w.raise(n)
		}
	} else {
		w.stack = append(w.stack, n)
	}
	sx, sy := w.l.Size()
	n.g = Geometry{Width: sx, Height: sy}
	if a.Has('Z') {
		w.l.AssignZoomed(c, n)
	} else {
		w.l.Assign(c, n)
	}
	if a.Has('O') {
		w.modalLast, w.modal = w.active, n
		w.setActive(n)
	} else if !a.Has('d') && w.modal == nil {
		w.setActive(n)
	}
	w.Changed()
	if a.Has('B') {
		n.noBorder = &noBorder
	}
	w.popZoom()
	return nil
}

func (s *server) killPane(w *window, p *pane) {
	w.pushZoom(false, p.onTop)
	w.l.Close(p)
	w.remove(p)
	w.popZoom()
}

func (s *server) resizePane(w *window, p *pane, a args) error {
	if a.Has('Z') {
		if !w.unzoom() {
			w.zoom(p)
		}
		return nil
	}
	if !w.l.IsFloating(p) {
		w.unzoom()
	}
	for _, o := range []struct {
		name byte
		what string
		t    Type
	}{{'x', "width", LeftRight}, {'y', "height", TopBottom}} {
		if !a.Has(o.name) {
			continue
		}
		sx, sy := w.l.Size()
		size := sx
		if o.name == 'y' {
			size = sy
		}
		n, err := a.Percentage(o.name, 0, PaneMaximum, int64(size), nil)
		if err != nil {
			return fmt.Errorf("%s %w", o.what, err)
		}
		if w.l.IsFloating(p) {
			if err := w.l.ResizeFloatingTo(p, o.t, int(n)); err != nil {
				return fmt.Errorf("size %w", err)
			}
			continue
		}
		if status := w.l.Status(); o.name == 'y' && !s.settings.SeparateBorders &&
			(status == StatusTop && p.g.Y == 1 || status == StatusBottom && p.g.Y+p.g.Height == sy-1) {
			n++
		}
		w.l.ResizePaneTo(p, o.t, int(n))
	}
	for _, name := range []byte("UDLR") {
		if !a.Has(name) {
			continue
		}
		n, err := a.adjust(name)
		if err != nil {
			return fmt.Errorf("adjustment %w", err)
		}
		t, back := TopBottom, name == 'L' || name == 'U'
		if name == 'L' || name == 'R' {
			t = LeftRight
		}
		if w.l.IsFloating(p) {
			if err := w.l.ResizeFloating(p, t, n, back); err != nil {
				return fmt.Errorf("adjustment %w", err)
			}
			continue
		}
		if back {
			n = -n
		}
		w.l.ResizePane(p, t, n, true)
	}
	if w.l.Cell(p).Parent() != nil {
		w.l.FixOffsets()
	}
	w.l.FixPanes()
	w.Changed()
	return nil
}

// selectLayout is select-layout. given is whether the command has a name.
func (s *server) selectLayout(w *window, p *pane, a args, name string, given bool) error {
	preset := -1
	var parsed *Parsed[*pane]
	if !given && a.Has('o') {
		name, given = w.old, w.old != ""
	}
	if !a.Has('n') && !a.Has('p') && !a.Has('E') {
		if !a.Has('o') {
			if given {
				preset, _ = Preset(name)
			} else {
				preset = w.l.LastPreset()
			}
		}
		if preset == -1 && given {
			var err error
			if parsed, err = w.l.Parse(name); err != nil {
				if NoPanes(err) {
					err = fmt.Errorf("window @%d has no panes", w.id)
				}
				return fmt.Errorf("%w: %s", err, name)
			}
		}
	}
	w.unzoom()
	w.old = w.l.Dump(w.l.Root(), false)
	switch {
	case a.Has('n'):
		w.l.NextPreset()
	case a.Has('p'):
		w.l.PreviousPreset()
	case a.Has('E'):
		w.l.Spread(p)
	case preset != -1:
		w.l.Select(preset)
	case parsed != nil:
		s.apply(w, parsed)
	default:
		return nil
	}
	s.recalculate()
	w.Changed()
	return nil
}

func (s *server) apply(w *window, parsed *Parsed[*pane]) {
	r := w.l.Apply(parsed)
	if r.Version > 1 {
		for _, p := range slices.Backward(r.Stack) {
			w.stack = insertAt(without(w.stack, p), 0, p)
		}
		w.fixStack()
		if r.Active != nil {
			w.setActive(r.Active)
		}
		w.last = r.LastPanes
	}
	s.recalculate()
	if r.Version == 1 {
		w.Changed()
	}
}

func (s *server) swap(sw *window, sp *pane, dw *window, dp *pane, a args) error {
	if sp == sw.modal || dp == dw.modal {
		return errors.New("pane is modal")
	}
	dw.pushZoom(false, a.Has('Z'))
	for _, o := range []struct {
		name byte
		what string
		step int
	}{{'D', "down", 1}, {'U', "up", -1}} {
		if !a.Has(o.name) {
			continue
		}
		if dw.l.IsFloating(dp) {
			dw.popZoom()
			return fmt.Errorf("cannot swap %s on floating pane", o.what)
		}
		sw = dw
		for i, n := slices.Index(dw.panes, dp), len(dw.panes); ; {
			i = (i + o.step + n) % n
			if sp = dw.panes[i]; dw.l.Cell(sp).IsTiled() {
				break
			}
		}
		break
	}
	if sw != dw {
		sw.pushZoom(false, a.Has('Z'))
	}
	if sp == dp {
		sw.popZoom()
		if sw != dw {
			dw.popZoom()
		}
		return nil
	}
	exchange := func(a, b []*pane, p, q *pane) {
		i, j := slices.Index(a, p), slices.Index(b, q)
		a[i], b[j] = q, p
	}
	exchange(sw.panes, dw.panes, sp, dp)
	exchange(sw.stack, dw.stack, sp, dp)
	Swap(sw.l, sp, dw.l, dp)
	sp.hasWindow, dp.hasWindow = dw, sw
	sp.g, dp.g = dp.g, sp.g
	if sp.onTop != dp.onTop {
		sw.fixStack()
		if sw != dw {
			dw.fixStack()
		}
	}
	if sw != dw {
		sw.last, dw.last = without(sw.last, sp), without(dw.last, dp)
	}
	gone := func(w *window, p, old *pane) {
		w.setActive(p)
		w.last = without(w.last, old)
	}
	switch {
	case !a.Has('d') && sw != dw:
		gone(sw, dp, sp)
		gone(dw, sp, dp)
	case !a.Has('d'):
		sw.setActive(dp)
	case sw != dw:
		if sw.active == sp {
			gone(sw, dp, sp)
		}
		if dw.active == dp {
			gone(dw, sp, dp)
		}
	}
	if sw != dw {
		if sw.modalLast == sp {
			sw.modalLast = nil
		}
		if dw.modalLast == dp {
			dw.modalLast = nil
		}
		sw.l.FixPanes()
	}
	dw.l.FixPanes()
	sw.Changed()
	if sw != dw {
		dw.Changed()
	}
	sw.popZoom()
	if sw != dw {
		dw.popZoom()
	}
	return nil
}

func (s *server) rotate(w *window, a args) {
	w.pushZoom(false, a.Has('Z'))
	r := w.l.Rotate(a.Has('D'))
	w.panes, w.stack = r.Panes, r.Stack
	w.l.FixPanes()
	w.setActive(r.Active)
	w.popZoom()
}

func (s *server) float(w *window, p *pane, a args) error {
	switch {
	case p == w.modal:
		return errors.New("pane is modal")
	case w.l.IsFloating(p):
		return errors.New("pane is already floating")
	case w.l.IsZoomed():
		return errors.New("can't float a pane while window is zoomed")
	}
	g, err := w.l.FloatingGeometry(p, a, !s.settings.NoBorder, nil)
	if err != nil {
		return fmt.Errorf("failed to float pane: %w", err)
	}
	w.l.Float(p, g)
	w.raise(p)
	if !a.Has('d') {
		w.setActive(p)
	}
	w.l.FixOffsets()
	w.l.FixPanes()
	w.Changed()
	return nil
}

// breakPane moves a pane to a window of its own.
func (s *server) breakPane(w *window, p *pane) error {
	if p == w.modal {
		return errors.New("pane is modal")
	}
	w.unzoom()
	floating := w.l.IsFloating(p)
	g := w.l.Cell(p).Geometry()
	// The pane leaves the lists before the layout.
	w.remove(p)
	w.l.Close(p)
	sx, sy := w.l.Size()
	n := s.newWindow(p, sx, sy)
	if floating {
		n.l.InitFloating(p, g)
	} else {
		n.l.Init(p)
	}
	return nil
}

func (s *server) move(w *window, p *pane, to *window) {
	w.l.Close(p)
	if w != to {
		w.lost(p)
	}
	w.panes, w.stack = without(w.panes, p), without(w.stack, p)
	p.hasWindow = to
}

// moved is the end of join-pane.
func (s *server) moved(sw *window) {
	if len(sw.panes) == 0 {
		s.windows = slices.DeleteFunc(s.windows, func(o *window) bool { return o == sw })
		s.recalculate()
	}
}

func (s *server) joinFloating(sw *window, p *pane, dw *window, q *pane, a args) error {
	if p == q {
		if sw.l.IsFloatingOrHidden(p) {
			return errors.New("pane is already floating")
		}
		return errors.New("same source and target pane")
	}
	none := s.settings.NoBorder
	if p.noBorder != nil {
		none = *p.noBorder
	}
	g, err := dw.l.FloatingGeometry(nil, a, !none, nil)
	if err != nil {
		return fmt.Errorf("failed to float pane: %w", err)
	}
	keep := (a.Has('A') || dw.modal != nil) && p != dw.l.Zoomed()
	if keep {
		dw.pushZoom(false, true)
	} else {
		dw.unzoom()
	}
	if sw != dw {
		sw.unzoom()
	}
	s.move(sw, p, dw)
	p.onTop = a.Has('A')
	dw.panes, dw.stack = append(dw.panes, p), append(dw.stack, p)
	dw.l.Assign(dw.l.FloatingCell(q, g), p)
	dw.raise(p)
	if !a.Has('d') {
		dw.setActive(p)
	}
	if keep {
		dw.popZoom()
	}
	s.recalculate()
	s.moved(sw)
	if sw != dw && len(sw.panes) > 0 {
		sw.Changed()
	}
	dw.Changed()
	return nil
}

func (s *server) join(sw *window, p *pane, dw *window, q *pane, a args) error {
	if p == sw.modal || q == dw.modal {
		return errors.New("pane is modal")
	}
	if a.Has('W') {
		return s.joinFloating(sw, p, dw, q, a)
	}
	dw.unzoom()
	sw.unzoom()
	if p == q {
		if !sw.l.IsFloating(p) {
			return errors.New("source and target panes must be different")
		}
		sw.l.Tile(p)
		sw.stack = append(without(sw.stack, p), p)
		if !a.Has('d') {
			sw.setActive(p)
		}
		sw.l.FixOffsets()
		sw.l.FixPanes()
		sw.Changed()
		return nil
	}
	split := Split{Horizontal: a.Has('h'), Before: a.Has('b'), Full: a.Has('f')}
	var err error
	var c *Cell[*pane]
	if split.Size, err = dw.l.SplitSize(q, split, a, nil); err == nil {
		dw.pushZoom(true, false)
		c, err = dw.l.Split(q, split)
	}
	if err != nil {
		return fmt.Errorf("size or position %w", err)
	}
	s.move(sw, p, dw)
	i, j := slices.Index(dw.panes, q), slices.Index(dw.stack, q)
	switch {
	case split.Before && split.Full:
		i = 0
	case split.Before:
	case split.Full:
		i, j = len(dw.panes), j+1
	default:
		i, j = i+1, j+1
	}
	dw.panes, dw.stack = insertAt(dw.panes, i, p), insertAt(dw.stack, j, p)
	dw.l.Assign(c, p)
	s.recalculate()
	if !a.Has('d') {
		dw.setActive(p)
	}
	if s.moved(sw); len(sw.panes) > 0 {
		sw.Changed()
	}
	dw.Changed()
	return nil
}

// movePane is move-pane with -X, -Y, -U, -D, -L or -R.
func (s *server) movePane(w *window, p *pane, a args) error {
	if !w.l.IsFloating(p) {
		return errors.New("pane is not floating")
	}
	if p == w.l.Zoomed() {
		return errors.New("pane is zoomed")
	}
	g := w.l.Cell(p).Geometry()
	old := g
	sx, sy := w.l.Size()
	for _, o := range []struct {
		name byte
		size int
		to   *int
	}{{'X', sx, &g.X}, {'Y', sy, &g.Y}} {
		if a.Has(o.name) {
			n, err := a.Percentage(o.name, -int64(o.size), int64(o.size), int64(o.size), nil)
			if err != nil {
				return fmt.Errorf("position %w", err)
			}
			*o.to = int(n)
			if w.l.HasBorder(p) {
				*o.to++
			}
		}
	}
	for _, name := range []byte("UDLR") {
		if !a.Has(name) {
			continue
		}
		n, err := a.adjust(name)
		if err != nil {
			return fmt.Errorf("offset %w", err)
		}
		switch name {
		case 'U':
			g.Y -= n
		case 'D':
			g.Y += n
		case 'L':
			g.X -= n
		default:
			g.X += n
		}
	}
	if g != old {
		w.l.Place(p, g)
		w.l.FixPanes()
		w.Changed()
	}
	return nil
}

func (s *server) setOption(name, value string) {
	number, _ := strconv.Atoi(value)
	fit := func() {
		for _, w := range s.windows {
			w.l.Settings = s.settings
			changed := w.l.Fit()
			root := w.l.FullRoot()
			if root == nil {
				continue
			}
			g := root.Geometry()
			if sx, sy := w.l.Size(); root.HasTiled() && (g.Width > sx || g.Height > sy) {
				w.resize(g.Width, g.Height)
			} else if w.l.FixPanes() || changed {
				w.Changed()
			}
		}
	}
	fix := func() {
		for _, w := range s.windows {
			w.l.Settings = s.settings
			if w.l.FixPanes() {
				w.Changed()
			}
		}
	}
	switch name {
	case "pane-border-status":
		s.ownStatus = Status(slices.Index([]string{"off", "top", "bottom", "top-floating", "bottom-floating"}, value))
		s.settings.BorderStatus = s.ownStatus
		fix()
	case "pane-border-type":
		s.settings.SeparateBorders = value != "joined"
		fit()
	case "pane-border-lines":
		s.settings.NoBorder = value == "none"
	case "pane-scrollbars":
		s.settings.Scrollbars = value == "on"
		fit()
	case "pane-scrollbars-position":
		s.settings.ScrollbarsLeft = value == "left"
		fix()
	case "pane-scrollbars-style":
		_, _ = fmt.Sscanf(value, "width=%d,pad=%d", &s.scrollbar[0], &s.scrollbar[1])
		fit()
	case "main-pane-width":
		s.settings.MainPaneWidth = value
	case "main-pane-height":
		s.settings.MainPaneHeight = value
	case "other-pane-width":
		s.settings.OtherPaneWidth = value
	case "other-pane-height":
		s.settings.OtherPaneHeight = value
	case "tiled-layout-max-columns":
		s.settings.TiledMaxColumns = number
	case "tiled-layout-min-columns":
		s.settings.TiledMinColumns = number
	case "pane-base-index":
		s.settings.PaneBaseIndex = number
	default:
		panic("unknown option " + name)
	}
	for _, w := range s.windows {
		w.l.Settings = s.settings
	}
	s.recalculate()
}

// check returns an error when the tree and the lists do not agree.
func (w *window) check() error {
	var err error
	fail := func(format string, v ...any) {
		if err == nil {
			err = fmt.Errorf(format, v...)
		}
	}
	for _, o := range []struct {
		root  *Cell[*pane]
		cells map[*pane]*Cell[*pane]
	}{{w.l.root, w.l.cells}, {w.l.fullRoot, w.l.fullCells}} {
		n := 0
		var walk func(c *Cell[*pane])
		walk = func(c *Cell[*pane]) {
			if c == nil {
				return
			}
			if c.kind == Leaf {
				n++
				if o.cells[c.pane] != c {
					fail("cell of %v is not that of the pane", c.pane)
				}
			} else if len(c.children) < 1 {
				fail("a node has %d children", len(c.children))
			}
			for _, child := range c.children {
				if child.parent != c {
					fail("a child has another parent")
				}
				walk(child)
			}
		}
		walk(o.root)
		if n != len(o.cells) {
			fail("%d cells for %d panes", n, len(o.cells))
		}
	}
	if len(w.stack) != len(w.panes) {
		fail("%d panes in the stack of %d", len(w.stack), len(w.panes))
	}
	return err
}

// state is what a step compares, in the form of the formats of tmux.
func (w *window) state(old bool) string {
	sx, sy := w.l.Size()
	return fmt.Sprintf("@%d %dx%d %s %s", w.id, sx, sy, w.l.Dump(w.l.FullRoot(), old), w.l.Dump(w.l.Root(), old))
}

func (w *window) places() []string {
	lines := make([]string, 0, len(w.panes))
	for _, p := range w.panes {
		active, floating := 0, 0
		if p == w.active {
			active = 1
		}
		if c := w.l.SavedCell(p); c.IsFloating() || c == nil && w.l.IsFloating(p) {
			floating = 1
		}
		lines = append(lines, fmt.Sprintf("@%d %v %d %d %d %d %d %d", w.id, p, p.g.X, p.g.Y, p.g.Width, p.g.Height, active, floating))
	}
	return lines
}
