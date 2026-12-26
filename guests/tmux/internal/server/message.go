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
	"fmt"
	"strings"
	"time"

	"github.com/xo/hail/guests/tmux/internal/screen"
	"github.com/xo/hail/guests/tmux/internal/style"
	"github.com/xo/hail/guests/tmux/internal/tty"
)

// message says how to show a text in the status line. The delay -1 is the one
// of the option display-time, and 0 waits for a key.
type message struct {
	delay                    int
	ignoreKeys, ignoreStyles bool
	noFreeze                 bool
}

// shownMessage is the message that a client shows.
type shownMessage struct {
	text                     string
	ignoreKeys, ignoreStyles bool
}

// showMessage shows a text in place of the status line. Without a session, the
// text goes only to the messages of the server.
func (c *client) showMessage(m message, format string, args ...any) {
	text := fmt.Sprintf(format, args...)
	if c.session == nil {
		c.srv.addMessage("message: %s", text)
		return
	}
	c.clearMessage()
	c.pushStatus()
	c.srv.addMessage("%s message: %s", c.name, text)
	sl := &c.status
	delay := m.delay
	if delay == -1 {
		delay = int(c.session.options.Number("display-time"))
	}
	if delay > 0 {
		sl.messageTimer.stop()
		sl.messageTimer = c.srv.after(time.Duration(delay)*time.Millisecond, c.clearMessage)
	}
	if delay != 0 {
		// A message that waits for a key keeps the timer and this flag of the
		// message before it, as in C tmux.
		sl.ignoreKeys = m.ignoreKeys
	}
	c.message = &shownMessage{text: text, ignoreKeys: sl.ignoreKeys, ignoreStyles: m.ignoreStyles}
	if !m.noFreeze {
		c.tty.tty.Flags |= tty.FlagFreeze
	}
	c.tty.tty.Flags |= tty.FlagNoCursor
	c.redrawStatusLater()
}

func (c *client) clearMessage() {
	if c.message == nil {
		return
	}
	c.message = nil
	if c.prompt == nil {
		c.tty.tty.Flags &^= tty.FlagNoCursor | tty.FlagFreeze
	}
	c.redraw() // the panes can have changed while they were frozen
	c.popStatus()
}

// messageArea returns the columns that the option message-style gives a message
// or a prompt.
func (c *client) messageArea() (x, width int) {
	total, _ := c.tty.size()
	sy := c.session.options.Style("message-style", nil)
	if sy == nil {
		return 0, total
	}
	width = total
	if sy.Width >= 0 {
		if width = sy.Width; sy.WidthPercent {
			width = total * sy.Width / 100
		}
	}
	if width == 0 || width > total {
		width = total
	}
	switch sy.Align {
	case style.AlignCentre, style.AlignAbsoluteCentre:
		x = (total - width) / 2
	case style.AlignRight:
		x = total - width
	}
	return x, width
}

// drawOver draws a message or a prompt over a copy of the status line. It
// reports whether the result is another one than before.
func (c *client) drawOver(draw func(w *screen.Writer, x, width, row int)) bool {
	width, height := c.tty.size()
	if width == 0 || height == 0 {
		return false
	}
	sl, old := &c.status, c.status.active
	lines := max(c.statusLines(), 1)
	sl.active = c.srv.screens.New(width, lines, 0)
	x, n := c.messageArea()
	w := screen.NewWriter(sl.active)
	w.Copy(sl.own, 0, 0, width, lines)
	draw(w, x, n, min(c.messageLine(), lines-1))
	w.Stop()
	same := sl.active.Grid.Same(old.Grid)
	old.Free()
	return !same
}

func (c *client) drawMessage() bool {
	return c.drawOver(func(w *screen.Writer, x, width, row int) {
		o := c.session.options
		ft := c.srv.newFormats(c, nil, formatStatus)
		ft.defaults(c, nil, nil, nil)
		base := o.StyleCell("message-style", ft.expand)
		text := c.message.text
		if c.message.ignoreStyles {
			text = strings.ReplaceAll(text, "#", "##")
		}
		ft.add("message", text)
		ft.add("command_prompt", "0")
		text = ft.expandTime(o.Text("message-format"))
		w.MoveCursor(x, row, false)
		drawFormat(w, &base, width, text)
	})
}
