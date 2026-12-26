/*
 * Copyright (c) 2007 Nicholas Marriott <nicholas.marriott@gmail.com>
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
	"github.com/xo/hail/guests/tmux/internal/key"
	"github.com/xo/hail/guests/tmux/internal/screen"
	"github.com/xo/hail/guests/tmux/internal/tty"
)

// statusPrompt is a prompt in the status line of a client.
type statusPrompt struct{ *prompt }

// panePrompt is a prompt in the first or the last row of a pane.
type panePrompt struct{ *prompt }

// setPrompt opens a prompt in the status line, in place of the one before. The
// fields client and options of cfg do not count.
func (c *client) setPrompt(cfg promptConfig) {
	c.clearMessage()
	c.clearPrompt()
	c.pushStatus()
	cfg.client, cfg.options = c, nil
	if c.session != nil {
		cfg.options = c.session.options
	}
	q := &statusPrompt{c.srv.newPrompt(cfg)}
	q.asker = c
	c.prompt = q
	if q.flags&(promptIncremental|promptNoFreeze) == 0 {
		c.tty.tty.Flags |= tty.FlagFreeze
	}
	c.redrawStatusLater()
	q.startIncremental()
	if q.flags&(promptSingle|promptAccept) == promptSingle|promptAccept {
		c.queue.append(c.srv.callback("accept", func(*item) result {
			if c.prompt != nil {
				c.promptKey('y', nil)
			}
			return resultNormal
		}))
	}
}

func (c *client) clearPrompt() {
	if c.prompt == nil {
		return
	}
	c.prompt.release()
	c.prompt = nil
	c.tty.tty.Flags &^= tty.FlagNoCursor | tty.FlagFreeze
	c.redraw() // the panes can have changed while they were frozen
	c.popStatus()
}

// updatePrompt gives the prompt another label and another text.
func (c *client) updatePrompt(label, input string) {
	if c.prompt != nil {
		c.prompt.update(label, input)
		c.redrawStatusLater()
	}
}

// promptRow returns the row of the terminal on which the prompt is. Without a
// status line, it is the one after the last, as in C tmux.
func (c *client) promptRow() int {
	line := c.messageLine()
	if c.session.options.Number("status-position") == 0 {
		return line
	}
	_, height := c.tty.size()
	if n := c.statusLines() - line; n <= height {
		return height - n
	}
	return height - 1
}

func (c *client) statusPromptCursor() (x, y int) { return c.status.promptX, c.promptRow() }

func (c *client) drawPrompt() bool {
	return c.drawOver(func(w *screen.Writer, x, width, row int) {
		c.status.promptX = c.prompt.draw(w, x, width, row)
	})
}

// isPromptClick reports whether an event of the mouse is for a prompt.
func isPromptClick(m *key.MouseEvent) bool {
	return m != nil && m.B.Button() == key.Button1 && !m.B.IsDrag() && !m.B.IsRelease()
}

func (c *client) promptKey(k key.Code, m *key.MouseEvent) promptKeyResult {
	var r promptKeyResult
	var redraw bool
	q := c.prompt
	if k.IsMouse() {
		if !isPromptClick(m) || int(m.Y) != c.promptRow() {
			return promptKeyNotHandled
		}
		x, width := c.messageArea()
		r, redraw = q.mouse(int(m.X), x, width)
	} else {
		r, redraw = q.key(k)
	}
	if c.prompt == nil {
		return r
	}
	if redraw {
		c.redrawStatusLater()
	}
	if c.prompt.closed {
		c.clearPrompt()
	}
	return r
}

func (p *pane) firePrompt(name string, t promptType) {
	e := &payload{}
	e.setTarget(targetOfPane(p, 0))
	e.setPane("pane", p)
	e.setWindow("window", p.window)
	e.setString("prompt_type", t.String())
	p.srv().fire(name, e)
}

// setPrompt opens a prompt in the pane, in place of the one before. The options
// are those of the session of the client, which can be nil. The field client of
// cfg does not count.
func (p *pane) setPrompt(c *client, cfg promptConfig) {
	p.clearPrompt()
	cfg.client, cfg.options = nil, nil
	if c != nil && c.session != nil {
		cfg.options = c.session.options
	}
	p.prompt = &panePrompt{p.srv().newPrompt(cfg)}
	p.prompt.asker = c
	p.flags |= paneRedraw
	p.prompt.startIncremental()
	p.firePrompt("pane-prompt-opened", cfg.kind)
}

func (p *pane) clearPrompt() {
	q := p.prompt
	if q == nil {
		return
	}
	p.prompt = nil
	q.release()
	p.flags |= paneRedraw
	if p.flags&paneDestroyed == 0 {
		p.firePrompt("pane-prompt-closed", q.kind)
	}
}

// updatePrompt gives the prompt another label and another text.
func (p *pane) updatePrompt(label, input string) {
	if p.prompt != nil {
		p.prompt.update(label, input)
		p.flags |= paneRedraw
	}
}

// draw returns a new screen of one row with the prompt, and the column of the
// cursor. The row goes to the first row of the pane when the option
// status-position is top, and to the last one when not. The caller frees the
// screen.
func (q *panePrompt) draw(width int) (scr *screen.Screen, cursor int) {
	scr = q.srv.screens.New(width, 1, 0)
	w := screen.NewWriter(scr)
	cursor = q.prompt.draw(w, 0, width, 0)
	w.Stop()
	return scr, cursor
}

func (p *pane) promptKey(c *client, k key.Code, m *key.MouseEvent) promptKeyResult {
	q := p.prompt
	if q == nil {
		return promptKeyNotHandled
	}
	q.asker = c
	defer func() { q.asker = nil }()
	var r promptKeyResult
	var redraw bool
	if k.IsMouse() {
		row := p.height - 1
		if c.session.options.Number("status-position") == 0 {
			row = 0
		}
		if isPromptClick(m) {
			if x, y, ok := p.mouseAt(m, false); ok && y == row {
				r, redraw = q.mouse(x, 0, p.width)
			}
		}
	} else {
		r, redraw = q.key(k)
	}
	if p.flags&paneDestroyed != 0 {
		return r
	}
	if p.prompt == q && (r == promptKeyClose || q.closed) {
		p.clearPrompt()
	}
	if redraw || p.prompt != q {
		p.flags |= paneRedraw
	}
	return r
}
