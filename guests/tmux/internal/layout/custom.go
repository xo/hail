/*
 * Copyright (c) 2010 Nicholas Marriott <nicholas.marriott@gmail.com>
 *
 * Permission to use, copy, modify, and distribute this software for any
 * purpose with or without fee is hereby granted, provided that the above
 * copyright notice and this permission notice appear in all copies.
 *
 * THE SOFTWARE IS PROVIDED "AS IS" AND THE AUTHOR DISCLAIMS ALL WARRANTIES
 * WITH REGARD TO THIS SOFTWARE INCLUDING ALL IMPLIED WARRANTIES OF
 * MERCHANTABILITY AND FITNESS. IN NO EVENT SHALL THE AUTHOR BE LIABLE FOR
 * ANY SPECIAL, DIRECT, INDIRECT, OR CONSEQUENTIAL DAMAGES OR ANY DAMAGES
 * WHATSOEVER RESULTING FROM LOSS OF MIND, USE, DATA OR PROFITS, WHETHER
 * IN AN ACTION OF CONTRACT, NEGLIGENCE OR OTHER TORTIOUS ACTION, ARISING
 * OUT OF OR IN CONNECTION WITH THE USE OR PERFORMANCE OF THIS SOFTWARE.
 */

// This file translates layout-custom.c of tmux (D107).

package layout

import (
	"cmp"
	"errors"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/xo/hail/guests/tmux/internal/json"
)

// A layout has two forms as a text. Version 1 is a checksum and a list of
// sizes, such as
//
//	bb62,80x24,0,0{40x24,0,0,1,39x24,41,0,2}
//
// and it has no floating pane. Version 2 is JSON. Its keys are V, the version,
// and L, the root. A cell has these keys:
//
//	t  the type: h, v or p for a pane
//	w  the width, and h the height
//	x  the column, and y the row
//	s  the saved place among the tiled panes, with the generations of the parent
//	g  the generation of the cell, when a child has a saved place
//	c  the children
//	a  true for the active pane
//	l  the place in the list of the last panes
//	i  the index of the pane
//	z  the place in the stack of the floating panes
//	I  the ID of the pane, which nothing reads

// maxDepth is how deep the cells of a text of version 1 can be. The package
// json has a limit of its own for version 2.
const maxDepth = 1000

// checksum returns the checksum of a text of version 1.
func checksum(s string) uint16 {
	sum := uint16(0)
	for i := range len(s) {
		sum = sum>>1 + sum&1<<15
		// A byte has a sign in C.
		sum += uint16(int8(s[i]))
	}
	return sum
}

// Dump returns the tree root of the layout as a text. root is Root for the
// format window_visible_layout, and FullRoot for window_layout. A client of
// control mode without the flag new-layouts gets version 1, with old. Without
// a tree the text of version 2 is empty.
func (l *Layout[P]) Dump(root *Cell[P], old bool) string {
	var b strings.Builder
	if old {
		if c := root.tiledCopy(); c != nil {
			if c.kind == Leaf {
				c.g.x, c.g.y = 0, 0
			}
			c.writeOld(&b, P.ID)
		}
		if b.Len() == 0 {
			return "0000,"
		}
		return fmt.Sprintf("%04x,%s", checksum(b.String()), b.String())
	}
	b.WriteString(`{"V":2,"L":`)
	if root == nil || !l.write(&b, root) {
		return ""
	}
	b.WriteByte('}')
	return b.String()
}

// tiledCopy returns a copy of the tree without the floating panes, or nil when
// it has no other.
func (c *Cell[P]) tiledCopy() *Cell[P] {
	if c == nil || c.floating {
		return nil
	}
	d := &Cell[P]{kind: c.kind, pane: c.pane, g: c.g}
	if c.kind == Leaf {
		return d
	}
	for _, child := range c.children {
		if o := child.tiledCopy(); o != nil {
			d.add(o)
		}
	}
	switch len(d.children) {
	case 0:
		return nil
	case 1:
		return d.children[0]
	}
	return d
}

func (c *Cell[P]) writeOld(b *strings.Builder, id func(P) uint32) {
	fmt.Fprintf(b, "%dx%d,%d,%d", c.g.sx, c.g.sy, c.g.x, c.g.y)
	if c.kind == Leaf {
		if none := *new(P); c.pane != none {
			fmt.Fprintf(b, ",%d", id(c.pane))
		}
		return
	}
	brackets := "[]"
	if c.kind == LeftRight {
		brackets = "{}"
	}
	for i, child := range c.children {
		if i == 0 {
			b.WriteByte(brackets[0])
		} else {
			b.WriteByte(',')
		}
		child.writeOld(b, id)
	}
	b.WriteByte(brackets[1])
}

// write adds a cell in version 2. It returns false when a cell has no pane.
func (l *Layout[P]) write(b *strings.Builder, c *Cell[P]) bool {
	// The cell of a tree that only floats has no size.
	fmt.Fprintf(b, `{"t":"%c","w":%d,"h":%d,"x":%d,"y":%d`, "hvp"[c.kind],
		max(c.g.sx, PaneMinimum), max(c.g.sy, PaneMinimum), c.g.x, c.g.y)
	if s := c.saved; s.isSet() && c.parent != nil {
		fmt.Fprintf(b, `,"s":{"w":%d,"h":%d,"x":%d,"y":%d,"g":%d,"p":%d}`, s.sx, s.sy, s.x, s.y, s.generation, s.previous)
	}
	if c.kind != Leaf {
		if slices.ContainsFunc(c.children, func(o *Cell[P]) bool { return o.saved.isSet() }) {
			fmt.Fprintf(b, `,"g":%d`, c.generation)
		}
		b.WriteString(`,"c":[`)
		for i, child := range c.children {
			if i > 0 {
				b.WriteByte(',')
			}
			if !l.write(b, child) {
				return false
			}
		}
		b.WriteString("]}")
		return len(c.children) > 0
	}

	index := slices.Index(l.window.Panes(), c.pane)
	if index < 0 {
		return false
	}
	if c.pane == l.window.Active() {
		b.WriteString(`,"a":true`)
	} else if i := slices.Index(l.window.LastPanes(), c.pane); i >= 0 {
		fmt.Fprintf(b, `,"l":%d`, i)
	}
	fmt.Fprintf(b, `,"i":%d`, uint32(l.Settings.PaneBaseIndex+index))
	if c.floating {
		fmt.Fprintf(b, `,"z":%d`, l.stackIndex(c))
	}
	fmt.Fprintf(b, `,"I":"%%%d"}`, c.pane.ID())
	return true
}

// class orders the panes of a stack: the modal pane, those that stay on top,
// and the others.
func (l *Layout[P]) class(p P) int {
	switch {
	case p == l.window.Modal():
		return 0
	case p.LayoutState().AlwaysOnTop:
		return 1
	}
	return 2
}

// aboveZoom reports whether the floating pane p is above the pane z, when z
// also floats after the zoom.
func (l *Layout[P]) aboveZoom(p, z P) bool {
	if a, b := l.class(p), l.class(z); a != b {
		return a < b
	}
	return z != l.window.Active()
}

// stackIndex returns the place of a floating pane among the floating panes of
// its tree. The zoomed pane is at the end of the stack for the time of the
// zoom, so its place is where Unzoom puts it.
func (l *Layout[P]) stackIndex(c *Cell[P]) int {
	var none, z P
	p, cells := c.pane, l.cells
	if l.fullCells[p] == c {
		cells = l.fullCells
		if cells[l.zoomed].IsFloating() {
			z = l.zoomed
		}
	}
	n := 0
	for _, o := range l.window.Stack() {
		if z != none && o == z {
			continue
		}
		if o == p {
			break
		}
		if cells[o].IsFloating() && (p != z || l.aboveZoom(o, z)) {
			n++
		}
	}
	if z != none && p != z && !l.aboveZoom(p, z) {
		n++
	}
	return n
}

// place is what a text of version 2 says of a pane.
type place[P comparable] struct {
	cell   *Cell[P]
	active bool
	// last is -1 for a pane that is not in the list of the last panes.
	last, index int
	// stack is math.MaxInt32 for a tiled pane.
	stack int
}

// Parsed is a layout that Parse read from a text.
type Parsed[P comparable] struct {
	version int64
	root    *Cell[P]
	places  []place[P]
}

// Parse reads a layout from a text, and makes sure that it fits the panes of
// the window. It changes nothing. When the text has more cells than there are
// panes, the cells at the bottom right close.
func (l *Layout[P]) Parse(s string) (*Parsed[P], error) {
	s, _, _ = strings.Cut(s, "\x00")
	s = strings.TrimLeft(s, " \t\n\v\f\r")
	parsed := &Parsed[P]{version: 1}
	var err error
	if strings.HasPrefix(s, "{") {
		err = parsed.read(s)
	} else {
		parsed.root, err = parseOld[P](s)
	}
	if err != nil {
		return nil, err
	}

	floating := parsed.version > 1
	panes := 0
	if !floating && l.fullRoot != nil {
		panes = l.fullRoot.count(false)
	} else {
		panes = l.countPanes(floating)
	}
	if panes == 0 {
		return nil, errNoPanes{}
	}
	cells := parsed.root.count(floating)
	if panes > cells {
		return nil, fmt.Errorf("have %d panes but need %d", panes, cells)
	}
	for panes < cells {
		c := parsed.root.bottomRight()
		if c.kind == Leaf {
			cells--
		}
		if floating {
			i := slices.IndexFunc(parsed.places, func(p place[P]) bool { return p.cell == c })
			if i < 0 {
				return nil, errors.New("empty/missing layout parse context")
			}
			parsed.places = slices.Delete(parsed.places, i, i+1)
		}
		if parsed.root = l.destroy(parsed.root, c); parsed.root == nil {
			return nil, errors.New("layout has no cells")
		}
	}

	// Old versions of tmux wrote a wrong size for the root.
	if root := parsed.root; root.HasTiled() && root.kind != Leaf {
		t := root.kind
		along, across := uint32(0), uint32(0)
		for child := range root.tiled() {
			along += child.g.size(t) + 1
			across = child.g.size(t.cross())
		}
		root.g.setSize(t, along-1)
		root.g.setSize(t.cross(), across)
	}
	if !parsed.root.fits() {
		return nil, errors.New("size mismatch after applying layout")
	}
	return parsed, nil
}

// errNoPanes is the error of Parse for a window without a pane that the text
// can place. Its text needs the ID of the window, which only the caller has.
type errNoPanes struct{}

func (errNoPanes) Error() string { return "window has no panes" }

// NoPanes reports whether an error of Parse means that the window has no pane.
// C tmux prints "window @ID has no panes" for it.
func NoPanes(err error) bool { return errors.As(err, new(errNoPanes)) }

// bottomRight returns the last cell of the tree.
func (c *Cell[P]) bottomRight() *Cell[P] {
	for len(c.children) > 0 {
		c = c.children[len(c.children)-1]
	}
	return c
}

// fits reports whether the sizes of the children add up in each cell.
func (c *Cell[P]) fits() bool {
	total := uint32(0)
	for child := range c.tiled() {
		if child.g.size(c.kind.cross()) != c.g.size(c.kind.cross()) || !child.fits() {
			return false
		}
		total += child.g.size(c.kind) + 1
	}
	return total == 0 || total-1 == c.g.size(c.kind)
}

// Applied is what the caller does after Apply, in this order.
type Applied[P Pane] struct {
	// Version is 1 or 2. For version 1 the other fields are empty, and the
	// caller sends the event window-layout-changed once more, after it
	// calculated the sizes of the windows again.
	Version int
	// Stack is the floating panes from the front to the back. They go before
	// the tiled ones. The panes that stay on top then go before them.
	Stack []P
	// Active is the pane to make active, or the zero value.
	Active P
	// LastPanes is the new list of the last panes.
	LastPanes []P
}

// Apply replaces the tree by a parsed one, and puts the panes into it. The
// caller ends a zoom first. parsed can be used only once.
func (l *Layout[P]) Apply(parsed *Parsed[P]) Applied[P] {
	root := parsed.root
	panes := l.window.Panes()
	var floating []*Cell[P]
	if parsed.version == 1 {
		// This version does not know the floating panes. They stay.
		for _, p := range panes {
			if c := l.cells[p]; c.IsFloating() {
				c.remove()
				c.parent = nil
				c.saved.geometry = unset()
				floating = append(floating, c)
			}
		}
		if l.root.IsFloating() {
			l.root = nil
		}
	}
	l.release(l.root)
	l.root = root

	if parsed.version == 1 {
		tiled := make([]P, 0, len(panes))
		for _, p := range panes {
			if l.cells[p] == nil {
				tiled = append(tiled, p)
			}
		}
		l.fill(root, tiled)
		top := root
		if len(panes) > 1 && root.kind == Leaf {
			top = l.wrap(root, TopBottom)
		}
		for _, c := range floating {
			top.add(c)
		}
	} else {
		slices.SortFunc(parsed.places, func(a, b place[P]) int { return cmp.Compare(a.index, b.index) })
		for i, p := range parsed.places[:min(len(parsed.places), len(panes))] {
			l.makeLeaf(p.cell, panes[i])
		}
	}

	l.Fit()
	if root.HasTiled() {
		l.resizeWindow(root.g.sx, root.g.sy)
	}
	l.FixOffsets()
	l.FixPanes()

	r := Applied[P]{Version: int(parsed.version)}
	if parsed.version == 1 {
		return r
	}
	slices.SortFunc(parsed.places, func(a, b place[P]) int { return cmp.Compare(a.stack, b.stack) })
	for _, p := range parsed.places {
		if p.cell.floating {
			r.Stack = append(r.Stack, p.cell.pane)
		}
		if p.active {
			r.Active = p.cell.pane
		}
	}
	slices.SortFunc(parsed.places, func(a, b place[P]) int { return cmp.Compare(a.last, b.last) })
	for _, p := range parsed.places {
		if p.last >= 0 {
			r.LastPanes = append(r.LastPanes, p.cell.pane)
		}
	}
	return r
}

// fill puts the panes into the leaves of a tree, and returns those that are
// left.
func (l *Layout[P]) fill(c *Cell[P], panes []P) []P {
	if c.kind != Leaf {
		for _, child := range c.children {
			panes = l.fill(child, panes)
		}
		return panes
	}
	if len(panes) == 0 {
		return nil
	}
	l.makeLeaf(c, panes[0])
	return panes[1:]
}

// parseOld reads a text of version 1.
func parseOld[P comparable](s string) (*Cell[P], error) {
	sum, ok := parseHeader(s)
	if !ok {
		return nil, errors.New("malformed layout header")
	}
	s = s[5:]
	if sum != checksum(s) {
		return nil, errors.New("invalid layout checksum")
	}
	c, rest, ok := parseOldCell[P](s, 0)
	if !ok {
		return nil, errors.New("invalid layout")
	}
	if rest != "" {
		return nil, errors.New("trailing data")
	}
	return c, nil
}

// parseHeader reads the checksum as sscanf does: four characters, which can
// have a sign and 0x, and a comma.
func parseHeader(s string) (uint16, bool) {
	if len(s) < 5 || s[4] != ',' {
		return 0, false
	}
	digits, minus := s[:4], s[0] == '-'
	if minus || s[0] == '+' {
		digits = digits[1:]
	}
	if len(digits) > 2 && digits[0] == '0' && (digits[1] == 'x' || digits[1] == 'X') {
		digits = digits[2:]
	}
	n, err := strconv.ParseUint(digits, 16, 16)
	if err != nil {
		return 0, false
	}
	if minus {
		n = -n
	}
	return uint16(n), true
}

// cutDigits splits s after its first digits.
func cutDigits(s string) (digits, rest string) {
	rest = strings.TrimLeft(s, "0123456789")
	return s[:len(s)-len(rest)], rest
}

func parseOldCell[P comparable](s string, depth int) (c *Cell[P], rest string, ok bool) {
	if depth > maxDepth {
		return nil, "", false
	}
	var n [4]int
	for i, end := range []string{"x", ",", ",", ""} {
		digits, rest := cutDigits(s)
		if end == "" && len(digits) > 5 {
			// As in C, only the first five digits of the last number count.
			digits = digits[:5]
		}
		if len(digits) == 0 || len(digits) > 5 || !strings.HasPrefix(rest, end) {
			return nil, "", false
		}
		n[i], _ = strconv.Atoi(digits)
		s = rest[len(end):]
	}
	if min(n[0], n[1]) < PaneMinimum || max(n[0], n[1]) > PaneMaximum || max(n[2], n[3]) > WindowMaximum {
		return nil, "", false
	}
	// The ID of a pane can follow. When an x comes after the number, it is the
	// width of the next cell.
	if strings.HasPrefix(s, ",") {
		if _, rest := cutDigits(s[1:]); !strings.HasPrefix(rest, "x") {
			s = rest
		}
	}
	c = newCell[P](nil)
	c.g = geometry{sx: uint32(n[0]), sy: uint32(n[1]), x: int32(n[2]), y: int32(n[3])}
	if s == "" {
		return c, s, true
	}
	end := byte(']')
	switch s[0] {
	case ',', '}', ']':
		return c, s, true
	case '{':
		c.kind, end = LeftRight, '}'
	case '[':
		c.kind = TopBottom
	default:
		return nil, "", false
	}
	for {
		var child *Cell[P]
		if child, s, ok = parseOldCell[P](s[1:], depth+1); !ok || s == "" {
			return nil, "", false
		}
		c.add(child)
		if s[0] != ',' {
			break
		}
	}
	if s[0] != end {
		return nil, "", false
	}
	return c, s[1:], true
}

// read reads a text of version 2.
func (r *Parsed[P]) read(s string) error {
	n, err := json.Parse(s)
	if err != nil {
		return err
	}
	if r.version, err = n.FindInt("V"); err != nil {
		return err
	}
	if n, err = n.FindObject("L"); err != nil {
		return err
	}
	if r.root, err = r.readCell(n); err != nil {
		return err
	}
	if r.version != 2 {
		return errors.New("version mismatch")
	}
	active := 0
	for _, p := range r.places {
		if p.active {
			active++
		}
	}
	if active > 1 {
		return errors.New("more than one active pane")
	}
	if len(r.places) == 0 {
		return errors.New("no panes")
	}
	for _, check := range []struct {
		what string
		// number returns false for a pane that has no such number.
		number func(place[P]) (int, bool)
	}{
		{"duplicate pane index", func(p place[P]) (int, bool) { return p.index, true }},
		{"duplicate pane z-index", func(p place[P]) (int, bool) { return p.stack, p.stack != math.MaxInt32 }},
		{"duplicate last pane index", func(p place[P]) (int, bool) { return p.last, p.last >= 0 }},
	} {
		seen := make(map[int]bool, len(r.places))
		for _, p := range r.places {
			if n, ok := check.number(p); ok {
				if seen[n] {
					return errors.New(check.what)
				}
				seen[n] = true
			}
		}
	}
	return nil
}

// readNumbers reads numbers of an object in their order. what returns the
// error for a number that is outside of its limits.
type number struct {
	key             string
	lowest, highest int64
	to              func(int64)
	what            string
}

func readNumbers(n *json.Node, numbers []number, failure func(what string, v int64) error) error {
	for _, o := range numbers {
		v, err := n.FindInt(o.key)
		if err != nil {
			return err
		}
		if v < o.lowest || v > o.highest {
			return failure(o.what, v)
		}
		o.to(v)
	}
	return nil
}

// geometryNumbers are the keys of a geometry, with its limits.
func geometryNumbers(g *geometry) []number {
	return []number{
		{"w", PaneMinimum, PaneMaximum, func(v int64) { g.sx = uint32(v) }, "width"},
		{"h", PaneMinimum, PaneMaximum, func(v int64) { g.sy = uint32(v) }, "height"},
		{"x", -WindowMaximum, WindowMaximum, func(v int64) { g.x = int32(v) }, "x-offset"},
		{"y", -WindowMaximum, WindowMaximum, func(v int64) { g.y = int32(v) }, "y-offset"},
	}
}

func errNumber(what string, v int64) error { return fmt.Errorf("invalid %s %d", what, v) }

// readCell reads a cell and the cells in it.
func (r *Parsed[P]) readCell(n *json.Node) (*Cell[P], error) {
	c := newCell[P](nil)
	t, err := n.FindText("t")
	if err != nil {
		return nil, err
	}
	switch t {
	case "p":
		c.kind = Leaf
	case "v":
		c.kind = TopBottom
	case "h":
		c.kind = LeftRight
	default:
		return nil, errors.New(`unknown cell type "` + t + `"`)
	}
	if err := readNumbers(n, geometryNumbers(&c.g), errNumber); err != nil {
		return nil, err
	}
	if c.kind == Leaf {
		err = r.readPane(n, c)
	} else {
		err = r.readChildren(n, c)
	}
	if err != nil {
		return nil, err
	}
	generation := func(key string, to *uint32) number {
		return number{key: key, highest: math.MaxUint32, to: func(v int64) { *to = uint32(v) }}
	}
	if n.Find("g") != nil {
		err := readNumbers(n, []number{generation("g", &c.generation)},
			func(string, int64) error { return errors.New("invalid split generation") })
		if err != nil {
			return nil, err
		}
	}
	if n.Find("s") != nil {
		o, err := n.FindObject("s")
		if err != nil {
			return nil, err
		}
		numbers := append(geometryNumbers(&c.saved.geometry),
			generation("g", &c.saved.generation), generation("p", &c.saved.previous))
		err = readNumbers(o, numbers, func(string, int64) error { return errors.New("invalid saved tiled geometry") })
		if err != nil {
			return nil, err
		}
	}
	return c, nil
}

func (r *Parsed[P]) readPane(n *json.Node, c *Cell[P]) error {
	if n.Find("c") != nil {
		return errors.New("panes cannot have children")
	}
	p := place[P]{cell: c, last: -1, stack: math.MaxInt32}
	read := func(key, what string, highest int64, to *int) error {
		return readNumbers(n, []number{{key, 0, highest, func(v int64) { *to = int(v) }, what}}, errNumber)
	}
	if err := read("i", "index", math.MaxInt32, &p.index); err != nil {
		return err
	}
	if n.Find("a") != nil {
		var err error
		if p.active, err = n.FindBool("a"); err != nil {
			return err
		}
	} else if n.Find("l") != nil {
		if err := read("l", "last", math.MaxInt32, &p.last); err != nil {
			return err
		}
	}
	if n.Find("z") != nil {
		if err := read("z", "floating zindex", math.MaxInt32-1, &p.stack); err != nil {
			return err
		}
		c.floating = true
	}
	r.places = append(r.places, p)
	return nil
}

func (r *Parsed[P]) readChildren(n *json.Node, c *Cell[P]) error {
	list, err := n.FindArray("c")
	if err != nil {
		return err
	}
	if len(list.Members()) < 2 {
		return errors.New("nodes must have more than one child")
	}
	for _, m := range list.Members() {
		child, err := r.readCell(m)
		if err != nil {
			return err
		}
		c.add(child)
	}
	return nil
}
