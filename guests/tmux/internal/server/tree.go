/*
 * Copyright (c) 2017 Nicholas Marriott <nicholas.marriott@gmail.com>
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

package server

import (
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/xo/hail/guests/tmux/internal/cmdlang"
	"github.com/xo/hail/guests/tmux/internal/colour"
	"github.com/xo/hail/guests/tmux/internal/format"
	"github.com/xo/hail/guests/tmux/internal/formatdraw"
	"github.com/xo/hail/guests/tmux/internal/grid"
	"github.com/xo/hail/guests/tmux/internal/key"
	"github.com/xo/hail/guests/tmux/internal/options"
	"github.com/xo/hail/guests/tmux/internal/screen"
)

// This file has what the modes with a list have in common: the lines, the
// preview below them, the help, the search and the filter. Each mode fills the
// list with items of its own.

// treePreview is the size of the preview.
type treePreview uint8

const (
	previewOff treePreview = iota
	previewNormal
	previewBig
)

const treePrefixStyle = "#[fg=themelightgrey]#[bg=default]#[noacs]"

// treePrefixFormat is what comes before the name of an item: its key, the lines
// of the tree, and a sign that shows whether it is open.
const treePrefixFormat = treePrefixStyle +
	"#{p/#{mode_tree_key_width}:#{?#{!=:#{mode_tree_key},},(#{mode_tree_key}),}}" +
	"#{R:#{?mode_tree_parent_last,    ,#[acs]x" + treePrefixStyle + "   },#{mode_tree_repeat}}" +
	"#{?mode_tree_branch,#[acs]#{?mode_tree_last,mq,tq}+" + treePrefixStyle + " ,}" +
	"#{?mode_tree_has_children," +
	"#{?mode_tree_expanded,#[fg=themered]-" + treePrefixStyle + " ," +
	"#[fg=themegreen]+" + treePrefixStyle + " }," +
	"#{?mode_tree_flat,,  }}"

// treeKeyFormat gives the lines the keys 0 to 9 and M-a to M-z.
const treeKeyFormat = "#{?#{e|<:#{line},10},#{line},#{e|<:#{line},36},M-#{a:#{e|+:97,#{e|-:#{line},10}}}}"

// treeBar is the line between two columns, in the style of the borders.
const treeBar = "#[#{E:tree-mode-border-style},acs]x#[default] "

// treeHelp is a line of the help. In the text, %1 is what the items are.
type treeHelp struct{ keys, text string }

func treeHelpStart() []treeHelp {
	return []treeHelp{
		{"Up, k", "Move cursor up"},
		{"Down, j", "Move cursor down"},
		{"g", "Go to top"},
		{"G", "Go to bottom"},
		{"PPage, C-b", "Page up"},
		{"NPage, C-f", "Page down"},
		{"Left, h", "Collapse %1"},
		{"Right, l", "Expand %1"},
		{"M--", "Collapse all %1s"},
		{"M-+", "Expand all %1s"},
		{"t", "Toggle %1 tag"},
		{"T", "Untag all %1s"},
		{"C-t", "Tag all %1s"},
		{"C-s", "Search forward"},
		{"n", "Repeat search forward"},
		{"N", "Repeat search backward"},
		{"f", "Filter %1s"},
		{"O", "Change sort order"},
		{"r", "Reverse sort order"},
		{"v", "Toggle preview"},
	}
}

// treeHelpWidth is the least width of the help.
const treeHelpWidth = 39

// treeInfo returns a line of a preview with information: a label and a format.
func treeInfo(label, value string) string {
	if label != "" {
		label = "#[fg=themelightgrey]" + fmt.Sprintf("%-14s", label)
	} else {
		label = strings.Repeat(" ", 14)
	}
	return label + treeBar + value
}

// treeInfoColumn is the column of the line between a label and its value.
const treeInfoColumn = 14

// treeConfig is what a mode gives to its tree. T is what the mode knows about
// an item, and its zero value stands for an item without that.
type treeConfig[T comparable] struct {
	args *cmdlang.Args
	// build adds the items. It returns the tag of the item to select, or nil to
	// keep the one before.
	build func() any
	// draw draws the preview of an item at the cursor. Without it, there is no
	// preview.
	draw func(w *screen.Writer, data T, width, height int)
	// search reports whether an item has a text. Without it, the name counts.
	search func(data T, text string, fold bool) bool
	// choose gets the key of an item of the menu.
	choose func(c *client, k key.Code)
	// key returns the key that selects a line. Without it, the keys are those
	// of treeKeyFormat.
	key func(data T, line int) key.Code
	// swap changes the places of two items.
	swap func(a, b T) bool
	// orders are the orders of the key O. The first is the default.
	orders []sortOrder
	menu   []menuItem

	help []treeHelp
	// helpWidth is the width of the help when it is more than treeHelpWidth,
	// and noun is what the help calls an item.
	helpWidth int
	noun      string

	// previewHeight is the height of the preview, or 0 when it follows from the
	// number of the items.
	previewHeight int
}

// treeItem is an item of a tree.
type treeItem[T comparable] struct {
	data   T
	parent *treeItem[T]
	// tag finds the item again after the next build.
	tag        any
	name, text string
	hasText    bool
	children   []*treeItem[T]

	line    int
	key     key.Code
	keyText string

	expanded, tagged bool
	// asParent shows the preview of the parent. noTag is for an item that the
	// user cannot tag, and alignRight for a name that is a number.
	asParent, noTag, alignRight bool
}

// treeLine is an item that shows. flat is set when none of its siblings has a
// child.
type treeLine[T comparable] struct {
	item       *treeItem[T]
	depth      int
	last, flat bool
}

// tree is the list of a mode. The mode calls its methods from the goroutine of
// the server.
type tree[T comparable] struct {
	cfg  treeConfig[T]
	srv  *server
	pane *pane
	// dead is set when the mode ended.
	dead bool
	// unzoom is set when the mode zoomed the pane.
	unzoom bool

	sort     sortCriteria
	viewName string
	filter   *string
	// builds counts the calls of rebuild.
	builds int
	// building is the filter of the build that runs.
	building *string

	roots, saved []*treeItem[T]
	lines        []treeLine[T]
	maxDepth     int
	noMatches    bool

	width, height   int
	offset, current int

	screen  *screen.Screen
	preview treePreview
	help    bool

	prompt    *prompt
	promptTop bool

	searchText     string
	searchBackward bool
	searchFold     bool
}

// newTree returns a tree for a pane. The caller calls start next.
func newTree[T comparable](p *pane, cfg treeConfig[T]) *tree[T] {
	t := &tree[T]{cfg: cfg, srv: p.srv(), pane: p}
	switch n := cfg.args.Count('N'); {
	case cfg.draw == nil || n == 1:
		t.preview = previewOff
	case n > 1:
		t.preview = previewBig
	default:
		t.preview = previewNormal
	}
	order, _ := cfg.args.Get('O')
	t.sort = sortCriteria{order: parseSortOrder(order), reversed: cfg.args.Has('r')}
	if cfg.args.Has('f') {
		text, _ := cfg.args.Get('f')
		t.filter = &text
	}
	t.screen = t.srv.screens.New(p.base.SX(), p.base.SY(), 0)
	t.screen.Mode &^= screen.ModeCursor
	return t
}

// start zooms the pane when the flag -Z asks for it, and draws the tree. The
// mode must have the tree already, because the zoom resizes it.
func (t *tree[T]) start() {
	if t.cfg.args.Has('Z') {
		w := t.pane.window
		t.unzoom = w.flags&windowZoomed == 0
		if t.unzoom && w.zoom(t.pane) {
			w.redrawAll()
		}
	}
	t.rebuild()
	t.draw()
}

func (t *tree[T]) free() {
	if w := t.pane.window; t.unzoom && w.unzoom(true) {
		w.redrawAll()
	}
	t.dead = true
	t.clearPrompt()
	t.screen.Free()
}

// show draws the tree, and the pane shows it later.
func (t *tree[T]) show() {
	t.draw()
	t.pane.flags |= paneRedraw
}

// refresh builds the tree again and shows it.
func (t *tree[T]) refresh() {
	t.rebuild()
	t.show()
}

func (t *tree[T]) resize(width, height int) {
	t.screen.Resize(width, height, false)
	t.refresh()
}

func (t *tree[T]) currentItem() *treeItem[T] {
	if len(t.lines) == 0 {
		return nil
	}
	return t.lines[t.current].item
}

// selected returns the item at the cursor.
func (t *tree[T]) selected() (data T) {
	if it := t.currentItem(); it != nil {
		data = it.data
	}
	return data
}

// isSelected reports whether data is the item at the cursor.
func (t *tree[T]) isSelected(data T) bool { return len(t.lines) > 0 && t.selected() == data }

// add adds an item below parent, or at the top when parent is nil.
func (t *tree[T]) add(parent *treeItem[T], data T, tag any, name string, expanded bool) *treeItem[T] {
	it := &treeItem[T]{data: data, parent: parent, tag: tag, name: name, key: key.None, expanded: expanded}
	if old := findTreeItem(t.saved, tag); old != nil {
		it.tagged = old.tagged && (parent == nil || parent.expanded)
		it.expanded = old.expanded
	}
	if parent != nil {
		parent.children = append(parent.children, it)
	} else {
		t.roots = append(t.roots, it)
	}
	return it
}

func (it *treeItem[T]) setText(text string) { it.text, it.hasText = text, true }

func findTreeItem[T comparable](list []*treeItem[T], tag any) *treeItem[T] {
	for _, it := range list {
		if it.tag == tag {
			return it
		}
		if found := findTreeItem(it.children, tag); found != nil {
			return found
		}
	}
	return nil
}

func (t *tree[T]) remove(it *treeItem[T]) {
	list := &t.roots
	if it.parent != nil {
		list = &it.parent.children
	}
	*list = slices.DeleteFunc(*list, func(o *treeItem[T]) bool { return o == it })
}

// keeps reports whether the filter keeps what the formats are about.
func (t *tree[T]) keeps(ft *formats) bool {
	return t.building == nil || formatTrue(ft.expand(*t.building))
}

// rebuild fills the tree again. The items keep their tags and stay open.
func (t *tree[T]) rebuild() {
	t.builds++
	var tag any
	if len(t.lines) > 0 {
		tag = t.lines[t.current].item.tag
	}
	if t.sort.order == sortNone && len(t.cfg.orders) > 0 {
		t.sort.order = t.cfg.orders[0]
	}
	t.saved, t.roots = t.roots, nil
	fill := func(filter *string) {
		t.building = filter
		if to := t.cfg.build(); to != nil {
			tag = to
		}
	}
	fill(t.filter)
	if t.noMatches = len(t.roots) == 0; t.noMatches {
		fill(nil)
	}
	t.saved, t.lines, t.maxDepth = nil, nil, 0
	t.addLines(t.roots, 0)

	if len(t.lines) > 0 && tag == nil {
		tag = t.lines[min(t.current, len(t.lines)-1)].item.tag
	}
	t.width = t.screen.SX()
	t.setHeight()
	t.selectTag(tag)
	t.scrollToCurrent()
}

func (t *tree[T]) addLines(list []*treeItem[T], depth int) {
	t.maxDepth = max(t.maxDepth, depth)
	flat := !slices.ContainsFunc(list, func(it *treeItem[T]) bool { return len(it.children) > 0 })
	for i, it := range list {
		it.line = len(t.lines)
		t.lines = append(t.lines, treeLine[T]{item: it, depth: depth, last: i == len(list)-1, flat: flat})
		if it.expanded {
			t.addLines(it.children, depth+1)
		}
		it.key = t.lineKey(it)
		if it.key != key.None {
			it.keyText = it.key.Text(keyChars{t.srv.chars}, false)
		}
	}
}

func (t *tree[T]) lineKey(it *treeItem[T]) key.Code {
	if t.cfg.key != nil {
		if k := t.cfg.key(it.data, it.line); k != key.Unknown {
			return k
		}
		return key.None
	}
	switch n := key.Code(it.line); { //nolint:gosec // a line is not negative
	case n < 10:
		return '0' + n
	case n < 36:
		return key.Meta | ('a' + n - 10)
	}
	return key.None
}

// formatKey returns the key that a format gives to a line.
func (t *tree[T]) formatKey(ft *formats, text string, line int) key.Code {
	ft.addLine(line)
	return key.Parse(ft.expand(text), keyChars{t.srv.chars})
}

// setHeight divides the screen between the list and the preview.
func (t *tree[T]) setHeight() {
	sy := t.screen.SY()
	switch {
	case t.preview == previewOff:
		t.height = sy
		return
	case t.cfg.previewHeight != 0:
		if t.cfg.previewHeight < sy {
			t.height = sy - t.cfg.previewHeight
		}
		// On a small screen, the height stays as it was. C tmux needs minutes
		// to draw a list that is higher than its screen.
		t.height = min(t.height, sy)
	case t.preview == previewNormal:
		t.height = sy / 3 * 2
		if t.height > len(t.lines) {
			t.height = sy / 2
		}
		if t.height < 10 {
			t.height = sy
		}
	default:
		t.height = max(min(sy/4, len(t.lines)), 2)
	}
	if n := sy - t.height; n == 0 || n == 1 {
		t.height = sy
	}
}

// lastRow returns the number of the last line that shows.
func (t *tree[T]) lastRow() int {
	if n := t.offset + t.height; n > 0 {
		return n - 1
	}
	return math.MaxInt
}

// scrollToCurrent moves the list so that the current line shows, without empty
// lines at the end.
func (t *tree[T]) scrollToCurrent() {
	if t.height == 0 {
		return
	}
	t.offset = min(t.offset, max(len(t.lines)-t.height, 0))
	if t.current < t.offset {
		t.offset = t.current
	} else if t.current > t.lastRow() {
		t.offset = t.current - t.height + 1
	}
}

func (t *tree[T]) up(wrap bool) {
	switch {
	case len(t.lines) == 0:
	case t.current > 0:
		t.current--
		if t.current < t.offset {
			t.offset--
		}
	case wrap:
		t.current = len(t.lines) - 1
		if len(t.lines) >= t.height {
			t.offset = len(t.lines) - t.height
		}
	}
}

// down goes to the next line. It returns false when there is none.
func (t *tree[T]) down(wrap bool) bool {
	switch {
	case len(t.lines) == 0:
		return false
	case t.current < len(t.lines)-1:
		t.current++
		if t.current > t.lastRow() {
			t.offset++
		}
	case wrap:
		t.current, t.offset = 0, 0
	default:
		return false
	}
	return true
}

func (t *tree[T]) bottom() {
	t.current, t.offset = len(t.lines)-1, 0
	if t.height > 0 && t.current > t.height-1 {
		t.offset = t.current - t.height + 1
	}
}

// swapWith changes the places of the current item and the next one of the same
// parent.
func (t *tree[T]) swapWith(step int) {
	if t.cfg.swap == nil {
		return
	}
	depth := t.lines[t.current].depth
	at := t.current + step
	for at >= 0 && at < len(t.lines) && t.lines[at].depth > depth {
		at += step
	}
	if at < 0 || at >= len(t.lines) || t.lines[at].depth != depth {
		return
	}
	if t.cfg.swap(t.lines[t.current].item.data, t.lines[at].item.data) {
		t.current = at
		t.rebuild()
	}
}

func (t *tree[T]) setExpanded(it *treeItem[T], expanded bool) {
	if it != nil && it.expanded != expanded {
		it.expanded = expanded
		t.rebuild()
	}
}

func (t *tree[T]) findLine(tag any) int {
	return slices.IndexFunc(t.lines, func(l treeLine[T]) bool { return l.item.tag == tag })
}

func (t *tree[T]) expandTag(tag any) {
	if i := t.findLine(tag); i >= 0 {
		t.setExpanded(t.lines[i].item, true)
	}
}

// selectTag goes to the item with a tag. It returns false when none shows.
func (t *tree[T]) selectTag(tag any) bool {
	if i := t.findLine(tag); i >= 0 {
		t.current = i
		t.scrollToCurrent()
		return true
	}
	if len(t.lines) > 0 && t.current >= len(t.lines) {
		t.current = len(t.lines) - 1
		t.scrollToCurrent()
	}
	return false
}

func (t *tree[T]) countTagged() int {
	n := 0
	for _, l := range t.lines {
		if l.item.tagged {
			n++
		}
	}
	return n
}

// eachTagged calls fn for the items with a tag of the user. With current, it
// does so for the current one when there is none.
func (t *tree[T]) eachTagged(current bool, fn func(data T)) {
	lines, found := t.lines, false
	for _, l := range lines {
		if l.item.tagged {
			found = true
			fn(l.item.data)
		}
	}
	if !found && current {
		fn(lines[t.current].item.data)
	}
}

func clearTagged[T comparable](list []*treeItem[T]) {
	for _, it := range list {
		it.tagged = false
		clearTagged(it.children)
	}
}

// nextOrder goes to the next order of the list.
func (t *tree[T]) nextOrder() {
	if len(t.cfg.orders) > 0 {
		t.sort.order = t.cfg.orders[(slices.Index(t.cfg.orders, t.sort.order)+1)%len(t.cfg.orders)]
	}
}

// foldsCase reports whether a search for text ignores the case, which it does
// when the text has no capital letter.
func foldsCase(text string) bool { return !strings.ContainsFunc(text, isUpper) }

func isUpper(r rune) bool { return r >= 'A' && r <= 'Z' }

// lowerASCII is tolower for each byte.
func lowerASCII(text string) string {
	b := []byte(text)
	for i, c := range b {
		if isUpper(rune(c)) {
			b[i] = c + 'a' - 'A'
		}
	}
	return string(b)
}

// hasText reports whether a text has another in it.
func hasText(text, find string, fold bool) bool {
	if fold {
		text, find = lowerASCII(text), lowerASCII(find)
	}
	return strings.Contains(text, find)
}

func (t *tree[T]) matches(it *treeItem[T]) bool {
	if t.cfg.search != nil {
		return t.cfg.search(it.data, t.searchText, t.searchFold)
	}
	return hasText(it.name, t.searchText, t.searchFold)
}

// allItems returns the items in order, with those that do not show.
func allItems[T comparable](list []*treeItem[T]) []*treeItem[T] {
	all := make([]*treeItem[T], 0, len(list))
	for _, it := range list {
		all = append(all, it)
		all = append(all, allItems(it.children)...)
	}
	return all
}

// searchNext goes to the next item that has the text of the search.
func (t *tree[T]) searchNext() {
	if t.searchText == "" {
		return
	}
	all := allItems(t.roots)
	at, step := slices.Index(all, t.lines[t.current].item), 1
	if t.searchBackward {
		step = len(all) - 1
	}
	var found *treeItem[T]
	for i := 1; i < len(all) && found == nil; i++ {
		if it := all[(at+i*step)%len(all)]; t.matches(it) {
			found = it
		}
	}
	if found == nil {
		return
	}
	for it := found.parent; it != nil; it = it.parent {
		it.expanded = true
	}
	t.rebuild()
	t.selectTag(found.tag)
	t.show()
}

// draw draws the lines, the preview and what is on top of them.
func (t *tree[T]) draw() {
	if len(t.lines) == 0 || t.width == 0 || t.height == 0 {
		return
	}
	w := screen.NewWriter(t.screen)
	defer w.Stop()
	w.ClearScreen(colour.Default)
	t.drawLines(w)
	if t.preview != previewOff {
		t.drawPreview(w)
	}
	if t.help {
		t.drawHelp(w)
	}
	if t.prompt != nil {
		t.drawPrompt(w)
		return
	}
	t.screen.Mode &^= screen.ModeCursor
	w.MoveCursor(0, t.current-t.offset, false)
}

func (t *tree[T]) options() *options.Set { return t.pane.window.options }

// borderCell returns the style of the lines.
func (t *tree[T]) borderCell() grid.Cell {
	return t.options().StyleCell("tree-mode-border-style", t.srv.expandSimple)
}

func (t *tree[T]) newFormats() *formats {
	ft := t.srv.newFormats(nil, nil, 0)
	ft.defaults(nil, nil, nil, t.pane)
	return ft
}

func (t *tree[T]) drawLines(w *screen.Writer) {
	base := grid.DefaultCell()
	selected := t.options().StyleCell("tree-mode-selection-style", t.srv.expandSimple)
	ft := t.newFormats()

	keyWidth := 0
	names := make([]int, t.maxDepth+1)
	for _, l := range t.lines {
		if l.item.key != key.None {
			keyWidth = max(keyWidth, len(l.item.keyText)+len("() "))
		}
		if l.item.alignRight {
			names[l.depth] = max(names[l.depth], len(l.item.name))
		}
	}
	ft.add("mode_tree_key_width", strconv.Itoa(keyWidth))
	for i := t.offset; i < len(t.lines) && i <= t.lastRow(); i++ {
		l := &t.lines[i]
		nameWidth := 0
		if l.item.alignRight {
			nameWidth = names[l.depth]
		}
		look, flags := base, formatdraw.Flags(0)
		if i == t.current {
			look, flags = selected, formatdraw.DefaultColours
		}
		t.drawLine(w, ft, i, nameWidth, look, flags)
	}
}

func (t *tree[T]) drawLine(w *screen.Writer, ft *formats, i, nameWidth int, look grid.Cell, flags formatdraw.Flags) {
	l, row := &t.lines[i], i-t.offset
	it := l.item
	repeat, parentLast := 0, false
	if l.depth > 0 {
		repeat = l.depth - 1
		parentLast = it.parent != nil && t.lines[it.parent.line].last
	}
	ft.add("mode_tree_key", it.keyText)
	ft.add("mode_tree_repeat", strconv.Itoa(repeat))
	for _, f := range []struct {
		name string
		is   bool
	}{
		{"mode_tree_selected", i == t.current},
		{"mode_tree_branch", l.depth > 0},
		{"mode_tree_parent_last", parentLast},
		{"mode_tree_has_children", len(it.children) > 0},
		{"mode_tree_last", l.last},
		{"mode_tree_expanded", it.expanded},
		{"mode_tree_flat", l.flat},
	} {
		ft.add(f.name, flagText(f.is))
	}
	prefix := ft.expand(treePrefixFormat)
	prefixWidth := min(format.Width(t.srv.chars, prefix), t.width)

	// The width of a name counts bytes, as in C tmux.
	name := strings.Repeat(" ", max(nameWidth-len(it.name), 0)) + it.name
	if it.tagged {
		name += "*"
	}
	if it.hasText {
		name += "#[fg=themelightgrey]: #[default]"
	}
	left := t.width - prefixWidth
	width := prefixWidth + min(format.Width(t.srv.chars, name), left)

	before := look
	if i != t.current {
		before = grid.DefaultCell()
	}
	if it.tagged {
		look.FG = colour.ThemeCyan | colour.FlagTheme
		if i == t.current {
			before.FG = look.FG
		}
	}
	w.MoveCursor(0, row, false)
	w.ClearEndOfLine(before.BG)
	formatdraw.Draw(w, &before, prefixWidth, prefix, flags)
	if left == 0 {
		return
	}
	w.MoveCursor(prefixWidth, row, false)
	formatdraw.Draw(w, &look, left, name, flags)
	if it.hasText && width < t.width {
		w.MoveCursor(width, row, false)
		formatdraw.Draw(w, &look, t.width-width, it.text, flags)
	}
}

func (t *tree[T]) drawPreview(w *screen.Writer) {
	sx, height := t.width, t.screen.SY()-t.height
	if t.screen.SY() <= 4 || t.height < 2 || height <= 4 || sx <= 4 {
		return
	}
	it := t.lines[t.current].item
	if it.asParent {
		it = it.parent
	}
	border := t.borderCell()
	w.MoveCursor(0, t.height, false)
	w.Box(sx, height, screen.BoxDefault, &border, "")

	title := " " + it.name
	if len(t.cfg.orders) > 0 {
		reversed, view := "", ""
		if t.sort.reversed {
			reversed = ", reversed"
		}
		if t.viewName != "" {
			view = " (view: " + t.viewName + ")"
		}
		title += " (sort: " + t.sort.order.String() + reversed + ")" + view
	}
	if sx-2 >= len(title) {
		w.MoveCursor(1, t.height, false)
		w.Puts(&border, title)
		state := "active"
		if t.noMatches {
			state = "no matches"
		}
		if t.filter != nil && sx-2 >= len(title)+len(" (filter: ")+len(state)+len(") ") {
			w.Puts(&border, " (filter: "+state+") ")
		} else {
			w.Puts(&border, " ")
		}
	}
	w.MoveCursor(2, t.height+1, false)
	t.cfg.draw(w, it.data, sx-4, height-2)
}

func (t *tree[T]) drawHelp(w *screen.Writer) {
	width := max(t.cfg.helpWidth, treeHelpWidth)
	lines := slices.Concat(treeHelpStart(), t.cfg.help, []treeHelp{{"q, Escape", "Exit mode"}})
	sx, sy := t.screen.SX(), t.screen.SY()
	boxWidth, boxHeight := width+2, len(lines)+2
	if sx < boxWidth || sy < boxHeight {
		return
	}
	x, y := (sx-boxWidth)/2, (sy-boxHeight)/2
	border, base := t.borderCell(), grid.DefaultCell()
	ft := t.newFormats()
	w.MoveCursor(x, y, false)
	w.Box(boxWidth, boxHeight, screen.BoxDefault, &border, "")
	for i, l := range lines {
		text := "#[fg=themelightgrey]" + fmt.Sprintf("%11s ", l.keys) + treeBar + strings.ReplaceAll(l.text, "%1", t.cfg.noun)
		w.MoveCursor(x+1, y+1+i, false)
		w.ClearCharacter(width, base.BG)
		w.MoveCursor(x+1, y+1+i, false)
		formatdraw.Draw(w, &base, width, ft.expand(text), 0)
	}
}

// promptRow returns the row of the prompt.
func (t *tree[T]) promptRow() int {
	if t.promptTop {
		return 0
	}
	return t.screen.SY() - 1
}

func (t *tree[T]) drawPrompt(w *screen.Writer) {
	sx, row := t.screen.SX(), t.promptRow()
	if sx == 0 || row < 0 {
		return
	}
	t.screen.Mode |= screen.ModeCursor
	x := t.prompt.draw(w, 0, sx, row)
	w.MoveCursor(x, row, false)
}

func (t *tree[T]) clearPrompt() {
	if q := t.prompt; q != nil {
		t.prompt = nil
		q.release()
		t.screen.Mode &^= screen.ModeCursor
	}
}

// ask opens a prompt at the end of the tree. The function answer gets the text
// of the user, unless the mode ended or the user left the prompt.
func (t *tree[T]) ask(c *client, label, input string, kind promptType, flags promptFlags, answer func(c *client, text string)) {
	t.openPrompt(c, promptConfig{
		label: label, input: input, kind: kind, flags: flags,
		answer: func(c *client, a promptAnswer) bool {
			if !t.dead && !a.canceled {
				answer(c, a.text)
			}
			return false
		},
	})
}

// confirm asks a question, and calls fn when the user types y. With accept, the
// answer is yes without the user.
func (t *tree[T]) confirm(c *client, label string, accept bool, fn func(c *client)) {
	flags := promptSingle | promptNoFormat
	if accept {
		flags |= promptAccept
	}
	t.ask(c, label, "", promptCommand, flags, func(c *client, text string) {
		if text == "y" || text == "Y" {
			fn(c)
		}
	})
}

func (t *tree[T]) openPrompt(c *client, cfg promptConfig) {
	o := t.srv.sessionOptions
	if c != nil && c.session != nil {
		o = c.session.options
	}
	t.clearPrompt()
	cfg.options = o
	cfg.flags |= promptInMode
	t.promptTop = o.Number("status-position") == 0
	q := t.srv.newPrompt(cfg)
	q.asker = c
	t.prompt = q
	t.show()
	if q.flags&(promptSingle|promptAccept) == promptSingle|promptAccept && c != nil {
		c.queue.append(t.srv.callback("accept", func(*item) result {
			if !t.dead && t.prompt != nil {
				t.handleKey(c, 'y', nil)
			}
			return resultNormal
		}))
	}
}

// openSearch asks for a text for the search or for the filter. An empty text
// ends the search, as does the end of the prompt without an answer.
func (t *tree[T]) openSearch(c *client, label, input string, set func(text string)) {
	t.openPrompt(c, promptConfig{
		label: label, input: input, kind: promptSearch, flags: promptNoFormat,
		answer: func(_ *client, a promptAnswer) bool {
			if t.dead {
				return false
			}
			set(a.text)
			return a.result == promptKeyHandled
		},
	})
}

func (t *tree[T]) askSearch(c *client) {
	t.searchBackward = false
	t.openSearch(c, "(search) ", "", func(text string) {
		t.searchText = text
		if text != "" {
			t.searchFold = foldsCase(text)
			t.searchNext()
		}
	})
}

func (t *tree[T]) askFilter(c *client) {
	input := ""
	if t.filter != nil {
		input = *t.filter
	}
	t.openSearch(c, "(filter) ", input, t.setFilter)
}

func (t *tree[T]) setFilter(text string) {
	t.filter = nil
	if text != "" {
		t.filter = &text
	}
	t.refresh()
}

// treeScrollMenu is the menu of a click outside the list.
func treeScrollMenu() []menuItem {
	return []menuItem{{name: "Scroll Left", key: '<'}, {name: "Scroll Right", key: '>'}, {}, {name: "Cancel", key: 'q'}}
}

func (t *tree[T]) showMenu(c *client, x, y int, outside bool) {
	line := t.offset + y
	if line > len(t.lines)-1 {
		line = t.current
	}
	title, items := "", treeScrollMenu()
	if !outside {
		title, items = "#[align=centre]"+t.lines[line].item.name, t.cfg.menu
	}
	list := t.srv.newMenuList(title)
	for _, m := range items {
		list.add(m, nil, c, nil)
	}
	lines := screen.BoxLines(t.options().Number("menu-border-lines")) //nolint:gosec // a choice
	width, _ := list.size(lines)
	t.srv.showMenu(menuConfig{
		list: list, x: max(x-width/2, 0) + t.pane.x, y: y + t.pane.y, client: c, lines: lines,
		done: func(_ int, k key.Code) {
			if !t.dead && c.flags&clientDead == 0 && k != key.None && line < len(t.lines) {
				t.current = line
				t.cfg.choose(c, k)
			}
		},
	})
}

// promptKey gives a key to the prompt. It returns false when the prompt does
// not take it.
func (t *tree[T]) promptKey(c *client, k key.Code, m *key.MouseEvent) bool {
	q := t.prompt
	r, redraw := promptKeyNotHandled, false
	q.asker = c
	if k.IsMouse() {
		if m != nil && m.B.Button() == key.Button1 && !m.B.IsDrag() && !m.B.IsRelease() {
			if x, y, ok := t.pane.mouseAt(m, false); ok && y == t.promptRow() {
				r, redraw = q.mouse(x, 0, t.screen.SX())
			}
		}
	} else {
		r, redraw = q.key(k)
	}
	if t.dead {
		return true
	}
	q.asker = nil
	if t.prompt == q && (r == promptKeyClose || q.closed) {
		t.clearPrompt()
	}
	if redraw || t.prompt != q {
		t.show()
	}
	return r != promptKeyNotHandled
}

// treeKey is what is left of a key after the tree used it.
type treeKey struct {
	// code is what the mode has to do, or key.None.
	code key.Code
	// x is the column of an event of the mouse.
	x int
	// ended is set when the user leaves the mode.
	ended bool
}

// handleKey handles the keys that all trees have.
func (t *tree[T]) handleKey(c *client, k key.Code, m *key.MouseEvent) treeKey {
	if len(t.lines) == 0 {
		return treeKey{code: key.None, ended: true}
	}
	if t.prompt != nil && t.promptKey(c, k, m) {
		return treeKey{code: key.None, ended: t.dead}
	}
	if t.help {
		if !k.IsMouse() && k != key.FocusIn && k != key.FocusOut {
			t.help = false
			t.draw()
		}
		return treeKey{code: key.None}
	}
	if k.IsMouse() && m != nil {
		return t.mouseKey(c, k, m)
	}
	for i, l := range t.lines {
		if k == l.item.key {
			t.current = i
			return treeKey{code: '\r'}
		}
	}
	switch k {
	case 'q', key.C0ESC, '[' | key.Ctrl, 'g' | key.Ctrl:
		return treeKey{code: k, ended: true}
	}
	if !t.moveKey(k) && !t.openKey(k) {
		t.actKey(c, k, m)
	}
	return treeKey{code: k}
}

func (t *tree[T]) mouseKey(c *client, k key.Code, m *key.MouseEvent) treeKey {
	press := func(n uint8) key.Code { return key.MouseKey(key.TypeMouseDown, n, key.LocationPane) }
	double := key.MouseKey(key.TypeDoubleClick, 1, key.LocationPane)
	x, y, ok := t.pane.mouseAt(m, false)
	if !ok {
		return treeKey{code: key.None}
	}
	if x > t.width || y > t.height {
		if k == press(3) {
			t.showMenu(c, x, y, true)
		}
		if t.preview == previewOff {
			k = key.None
		}
		return treeKey{code: k, x: x}
	}
	inside := t.offset+y < len(t.lines)
	if inside && (k == press(1) || k == press(3) || k == double) {
		t.current = t.offset + y
		if k == double {
			return treeKey{code: '\r', x: x}
		}
	}
	if k == press(3) {
		t.showMenu(c, x, y, false)
	}
	return treeKey{code: key.None, x: x}
}

// moveKey handles the keys that move the cursor.
func (t *tree[T]) moveKey(k key.Code) bool {
	switch k {
	case key.Up, 'k', key.MouseKey(key.TypeWheelUp, 0, key.LocationPane), 'p' | key.Ctrl:
		t.up(true)
	case key.Down, 'j', key.MouseKey(key.TypeWheelDown, 0, key.LocationPane), 'n' | key.Ctrl:
		t.down(true)
	case key.Up | key.Shift, 'K':
		t.swapWith(-1)
	case key.Down | key.Shift, 'J':
		t.swapWith(1)
	case key.PageUp, 'b' | key.Ctrl:
		for range t.height {
			t.up(false)
		}
	case key.PageDown, 'f' | key.Ctrl:
		for range t.height {
			t.down(false)
		}
	case 'g', key.Home:
		t.current, t.offset = 0, 0
	case 'G', key.End:
		t.bottom()
	default:
		return false
	}
	return true
}

// openKey handles the keys that open and close items.
func (t *tree[T]) openKey(k key.Code) bool {
	l := t.lines[t.current]
	switch it := l.item; k {
	case key.Left, 'h', '-':
		if l.flat || !it.expanded {
			it = it.parent
		}
		if it == nil {
			t.up(false)
			break
		}
		it.expanded = false
		t.current = it.line
		t.rebuild()
	case key.Right, 'l', '+':
		if l.flat || it.expanded {
			t.down(false)
			break
		}
		it.expanded = true
		t.rebuild()
	case '-' | key.Meta, '+' | key.Meta:
		for _, it := range t.roots {
			it.expanded = k == '+'|key.Meta
		}
		t.rebuild()
	default:
		return false
	}
	return true
}

// actKey handles the keys for tags, orders, searches and the preview.
func (t *tree[T]) actKey(c *client, k key.Code, m *key.MouseEvent) {
	switch k {
	case key.F1, 'h' | key.Ctrl:
		t.help = true
		t.draw()
	case 't':
		t.toggleTag(m != nil)
	case 'T':
		for _, l := range t.lines {
			l.item.tagged = false
		}
	case 't' | key.Ctrl:
		for _, l := range t.lines {
			if up := l.item.parent; up != nil {
				l.item.tagged = up.noTag
			} else {
				l.item.tagged = !l.item.noTag
			}
		}
	case 'O':
		t.nextOrder()
		t.rebuild()
	case 'r':
		t.sort.reversed = !t.sort.reversed
		t.rebuild()
	case '?', '/', 's' | key.Ctrl:
		t.askSearch(c)
	case 'n', 'N':
		t.searchBackward = k == 'N'
		t.searchNext()
	case 'f':
		t.askFilter(c)
	case 'c':
		t.clearPrompt()
		t.setFilter("")
	case 'v':
		switch t.preview {
		case previewOff:
			t.preview = previewBig
		case previewNormal:
			t.preview = previewOff
		case previewBig:
			t.preview = previewNormal
		}
		t.rebuild()
	}
}

// toggleTag tags the current item. An item and the ones above and below it do
// not have a tag at the same time. A key that the user typed then goes to the
// next line.
func (t *tree[T]) toggleTag(next bool) {
	it := t.lines[t.current].item
	if it.noTag {
		return
	}
	it.tagged = !it.tagged
	if it.tagged {
		for up := it.parent; up != nil; up = up.parent {
			up.tagged = false
		}
		clearTagged(it.children)
	}
	if next {
		t.down(false)
	}
}

// runTemplate runs a command in which name takes the place of %% and %1. The
// command goes behind the item after, or to the end of the queue of the client
// when that is nil. It returns the last item, or nil when nothing runs. about
// is the target, and can be nil.
func (s *server) runTemplate(c *client, about *target, template, name string, after *item) *item {
	text := cmdlang.ReplaceTemplate(template, name, 1)
	if text == "" {
		return nil
	}
	list, err := s.parser(nil).String(nil, text)
	if err != nil {
		c.showMessage(message{delay: -1, ignoreStyles: true}, "%s", upperFirst(err.Error()))
		return nil
	}
	st := newState(noTarget(0), noEvent(), 0)
	if about != nil {
		st = newState(*about, noEvent(), 0)
	}
	items := s.commandItems(list, st)
	if after != nil {
		return after.insertAfter(items)
	}
	return c.queue.append(items)
}

// isFirstMode reports whether the pane shows this mode.
func (m *modeBase) isFirstMode() bool {
	return len(m.pane.modes) > 0 && m.pane.modes[0].base() == m
}

// argumentOr returns the first argument of a command, or a default.
func argumentOr(args *cmdlang.Args, fallback string) string {
	if text, ok := args.Text(0); ok {
		return text
	}
	return fallback
}

// flagOr returns the value of a flag, or a default.
func flagOr(args *cmdlang.Args, name byte, fallback string) string {
	if text, ok := args.Get(name); ok {
		return text
	}
	return fallback
}

// drawWaiting shows on top of a mode that an editor runs.
func (p *pane) drawWaiting(e *editor) {
	if e == nil {
		return
	}
	text := "WAITING FOR EDITOR"
	if e.pid != -1 {
		text += fmt.Sprintf(" (PID %d)", e.pid)
	}
	const height = 3
	scr := p.view.Shown
	sx, sy, width := scr.SX(), scr.SY(), len(text)+4
	if sx < width || sy < height {
		return
	}
	x, y := (sx-width)/2, (sy-height)/2
	c := grid.DefaultCell()
	w := screen.NewWriter(scr)
	w.MoveCursor(x, y, false)
	w.Box(width, height, screen.BoxDefault, &c, "")
	w.MoveCursor(x+1, y+1, false)
	w.ClearCharacter(width-2, c.BG)
	w.MoveCursor(x+2, y+1, false)
	w.PutsLimit(width-2, &c, text)
	w.Stop()
}
