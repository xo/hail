/*
 * Copyright (c) 2009 Nicholas Marriott <nicholas.marriott@gmail.com>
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
	"slices"

	"github.com/xo/hail/guests/tmux/internal/cmdlang"
	"github.com/xo/hail/guests/tmux/internal/layout"
)

// layoutChange says how to change a layout.
type layoutChange uint8

const (
	layoutNamed layoutChange = iota
	layoutNext
	layoutPrevious
	layoutSpread
)

func (it *item) cmdNextLayout(args *cmdlang.Args) result {
	return it.selectLayout(args, layoutNext)
}

func (it *item) cmdPreviousLayout(args *cmdlang.Args) result {
	return it.selectLayout(args, layoutPrevious)
}

func (it *item) cmdSelectLayout(args *cmdlang.Args) result {
	change := layoutNamed
	switch {
	case args.Has('n'):
		change = layoutNext
	case args.Has('p'):
		change = layoutPrevious
	case args.Has('E'):
		change = layoutSpread
	}
	return it.selectLayout(args, change)
}

func (it *item) selectLayout(args *cmdlang.Args, change layoutChange) result {
	s, w, c := it.srv, it.target.link.window, it.targetClient
	old := c != nil && c.flags&clientControl != 0 && c.flags&clientNewLayouts == 0

	preset := -1
	var parsed *layout.Parsed[*pane]
	if change == layoutNamed {
		text, ok := args.Text(0)
		switch {
		case !ok && args.Has('o'):
			text = w.oldLayout
			ok = text != ""
		case args.Has('o'):
		case !ok:
			preset = w.layout.LastPreset()
		default:
			if n, found := layout.Preset(text); found {
				preset = n
			}
		}
		if preset == -1 && ok {
			var err error
			if parsed, err = w.layout.Parse(text); err != nil {
				return it.fail("%v: %s", err, text)
			}
		}
	}

	w.endZoom()
	w.oldLayout = w.layout.Dump(w.layout.Root(), old)
	switch {
	case change == layoutNext:
		w.layout.NextPreset()
	case change == layoutPrevious:
		w.layout.PreviousPreset()
	case change == layoutSpread:
		w.layout.Spread(it.target.pane)
	case preset != -1:
		w.layout.Select(preset)
	case parsed != nil:
		w.applyLayout(parsed)
	default:
		return resultNormal
	}
	s.recalculateSizes()
	w.redrawAll()
	s.fireWindow("window-layout-changed", w)
	return resultNormal
}

// applyLayout gives the window a layout from a text.
func (w *window) applyLayout(parsed *layout.Parsed[*pane]) {
	s := w.srv
	r := w.layout.Apply(parsed)
	if r.Version > 1 {
		w.front = slices.Concat(r.Stack, slices.DeleteFunc(w.front, (*pane).isFloating))
		w.invalidateScene()
		w.fixFront()
		if r.Active != nil {
			w.setActive(r.Active, true)
		}
		w.last = r.LastPanes
	}
	s.recalculateSizes()
	if r.Version == 1 {
		s.fireWindow("window-layout-changed", w)
	}
}
