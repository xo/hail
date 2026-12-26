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
	"bytes"

	"github.com/xo/hail/guests/tmux/internal/char"
	"github.com/xo/hail/guests/tmux/internal/cmdlang"
	"github.com/xo/hail/guests/tmux/internal/grid"
	"github.com/xo/hail/guests/tmux/internal/key"
	"github.com/xo/hail/guests/tmux/internal/screen"
)

const (
	bufferModeName       = "buffer-mode"
	bufferDefaultCommand = "paste-buffer -p -b '%%'"
	bufferDefaultFormat  = "#{t/p:buffer_created}: #{buffer_sample}"
)

// bufferItem names a paste buffer. It keeps the name, because the buffer can go
// away while the list shows it.
type bufferItem struct {
	name  string
	order uint
}

// bufferMode shows the paste buffers.
type bufferMode struct {
	modeBase
	srv  *server
	tree *tree[bufferItem]
	from target

	format, keyFormat, command string

	// editor changes a buffer while the mode waits, or is nil.
	editor *editor
}

func (it *item) cmdChooseBuffer(args *cmdlang.Args) result {
	if _, ok := it.sortFlags(args); ok && len(it.srv.buffers.list) == 0 {
		return resultNormal
	}
	return it.openListMode(it.target.pane, &bufferMode{modeBase: modeBase{name: bufferModeName}}, args)
}

func bufferMenu() []menuItem {
	return []menuItem{
		{name: "Paste", key: 'p'},
		{name: "Paste Tagged", key: 'P'},
		{},
		{name: "Tag", key: 't'},
		{name: "Tag All", key: key.C0DC4}, // it does nothing, as in treeMenu
		{name: "Tag None", key: 'T'},
		{},
		{name: "Delete", key: 'd'},
		{name: "Delete Tagged", key: 'D'},
		{},
		{name: "Cancel", key: 'q'},
	}
}

func bufferHelp() []treeHelp {
	return []treeHelp{
		{"Enter", "Paste selected %1"},
		{"p", "Paste selected %1"},
		{"P", "Paste tagged %1s"},
		{"d", "Delete selected %1"},
		{"D", "Delete tagged %1s"},
		{"e", "Open %1 in editor"},
		{"f", "Enter a filter"},
	}
}

func (m *bufferMode) start(_ *item, t *target, args *cmdlang.Args) *screen.Screen {
	m.srv, m.from = m.pane.srv(), noTarget(0).copyOf(*t)
	m.format = flagOr(args, 'F', bufferDefaultFormat)
	m.keyFormat = flagOr(args, 'K', treeKeyFormat)
	m.command = argumentOr(args, bufferDefaultCommand)
	m.tree = newTree(m.pane, treeConfig[bufferItem]{
		args: args, build: m.build, draw: m.drawPreview, search: m.search, choose: m.choose, key: m.lineKey,
		orders: []sortOrder{sortCreation, sortName, sortSize}, menu: bufferMenu(), help: bufferHelp(), noun: "buffer",
	})
	m.tree.start()
	return m.tree.screen
}

func (m *bufferMode) free() {
	m.editor.cancel()
	m.tree.free()
}

func (m *bufferMode) resize(width, height int) { m.tree.resize(width, height) }

func (m *bufferMode) update() {
	m.tree.refresh()
	m.pane.drawWaiting(m.editor)
}

func (m *bufferMode) newFormats(b *pasteBuffer) *formats {
	ft := m.srv.newFormats(nil, nil, 0)
	if t := &m.from; t.valid() {
		ft.defaults(nil, t.session, t.link, t.pane)
	} else {
		ft.defaults(nil, nil, nil, nil)
	}
	ft.source.buffer = b
	return ft
}

func (m *bufferMode) build() any {
	for _, b := range m.srv.sortedBuffers(m.tree.sort) {
		ft := m.newFormats(b)
		if m.tree.keeps(ft) {
			m.tree.add(nil, bufferItem{b.name, b.order}, b.order, b.name, true).setText(ft.expand(m.format))
		}
	}
	return nil
}

func (m *bufferMode) lineKey(it bufferItem, line int) key.Code {
	b := m.srv.findBuffer(it.name)
	if b == nil {
		return key.None
	}
	return m.tree.formatKey(m.newFormats(b), m.keyFormat, line)
}

func (m *bufferMode) drawPreview(w *screen.Writer, it bufferItem, width, height int) {
	b := m.srv.findBuffer(it.name)
	if b == nil {
		return
	}
	base := grid.DefaultCell()
	x, y := w.Screen().X, w.Screen().Y
	rest, more := b.data, true
	for i := 0; i < height && more; i++ {
		var line []byte
		line, rest, more = bytes.Cut(rest, []byte{'\n'})
		if text := char.Escape(string(line), char.VisOctal|char.VisCStyle|char.VisTab); text != "" {
			w.MoveCursor(x, y+i, false)
			w.PutsLimit(width, &base, text)
		}
	}
}

func (m *bufferMode) search(it bufferItem, text string, fold bool) bool {
	b := m.srv.findBuffer(it.name)
	return b != nil && (hasText(it.name, text, fold) || hasText(string(b.data), text, fold))
}

func (m *bufferMode) choose(c *client, k key.Code) {
	if m.isFirstMode() {
		m.key(c, nil, nil, k, nil)
	}
}

func (m *bufferMode) key(c *client, _ *session, _ *link, k key.Code, ev *key.MouseEvent) {
	ended := len(m.srv.buffers.list) == 0
	switch {
	case ended:
	case m.editor != nil:
		ended = endsEditor(k)
	default:
		left := m.tree.handleKey(c, k, ev)
		if m.tree.dead {
			return
		}
		ended = m.act(c, left.code) || left.ended || len(m.srv.buffers.list) == 0
	}
	if ended {
		m.pane.resetMode()
		return
	}
	m.tree.show()
	m.pane.drawWaiting(m.editor)
}

// endsEditor reports whether a key ends a mode that waits for an editor.
func endsEditor(k key.Code) bool { return k == 'q' || k == key.C0ESC || k == key.C0ETX }

// act does what a key asks for. It returns true when the mode ends.
func (m *bufferMode) act(c *client, k key.Code) bool {
	switch k {
	case 'e':
		m.edit(c, m.tree.selected())
	case 'd':
		m.remove(m.tree.selected())
		m.tree.rebuild()
	case 'D':
		m.tree.eachTagged(false, m.remove)
		m.tree.rebuild()
	case 'P':
		m.tree.eachTagged(false, func(it bufferItem) { m.paste(c, it) })
		return true
	case 'p', '\r':
		m.paste(c, m.tree.selected())
		return true
	}
	return false
}

// remove deletes a buffer. The cursor goes to the next one, or up at the end,
// because the list goes back to its start when the current item is gone.
func (m *bufferMode) remove(it bufferItem) {
	if m.tree.isSelected(it) && !m.tree.down(false) {
		m.tree.up(false)
	}
	if b := m.srv.findBuffer(it.name); b != nil {
		m.srv.deleteBuffer(b)
	}
}

func (m *bufferMode) paste(c *client, it bufferItem) {
	if m.srv.findBuffer(it.name) != nil {
		m.srv.runTemplate(c, nil, m.command, it.name, nil)
	}
}

func (m *bufferMode) edit(c *client, it bufferItem) {
	b := m.srv.findBuffer(it.name)
	if b == nil {
		return
	}
	m.editor = c.startEditor(b.data, "", func(text []byte, _ bool) {
		m.editor = nil
		if len(text) == 0 || m.srv.findBuffer(it.name) != b {
			return
		}
		if n := len(b.data); n != 0 && b.data[n-1] != '\n' {
			text = bytes.TrimSuffix(text, []byte{'\n'})
		}
		if len(text) != 0 {
			m.srv.replaceBuffer(b, text)
		}
		if m.isFirstMode() {
			m.tree.refresh()
		}
	})
}
