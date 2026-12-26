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
	"time"

	"github.com/xo/hail/guests/tmux/internal/environ"
	"github.com/xo/hail/guests/tmux/internal/format"
	"github.com/xo/hail/guests/tmux/internal/key"
	"github.com/xo/hail/guests/tmux/internal/options"
)

const (
	formatStatus  = format.Status
	formatForce   = format.Force
	formatNoJobs  = format.NoJobs
	formatVerbose = format.Verbose
)

// formats is what a format of the user can read.
type formats struct {
	*format.Tree
	source *formatSource
}

// formatSource gives a format the objects of the server.
type formatSource struct {
	format.NoSource
	srv *server
	// asked is the client that runs the command, and client the one that the
	// format is about.
	asked, client *client
	session       *session
	link          *link
	window        *window
	pane          *pane
	buffer        *pasteBuffer
	// mouse is the event of the key that ran the command.
	mouse key.MouseEvent
	// item is the command that made the formats, or nil.
	item  *item
	about formatKind
}

// formatKind is the kind of the object that a caller named for the formats.
type formatKind uint8

const (
	aboutNothing formatKind = iota
	aboutSession
	aboutWindow
	aboutPane
)

// newFormats returns formats without an object. The client runs the jobs of the
// format. The client and the item can be nil.
func (s *server) newFormats(c *client, it *item, flags format.Flags) *formats {
	src := &formatSource{srv: s, asked: c, item: it}
	ft := &formats{source: src, Tree: s.formats.New(src, flags)}
	ft.Jobs = s.formatJobs(c)
	if c != nil {
		ft.Animate = c.animateStatus
	}
	if it != nil {
		ft.Print = func(line string) { it.printf("%s", line) }
		ft.addItem(it)
	}
	return ft
}

func (ft *formats) add(name, value string)               { ft.Add(name, value) }
func (ft *formats) addTime(name string, value time.Time) { ft.AddTime(name, value) }
func (ft *formats) merge(o *formats)                     { ft.Merge(o.Tree) }
func (ft *formats) expand(text string) string            { return ft.Expand(text) }
func (ft *formats) expandTime(text string) string        { return ft.ExpandTime(text) }

func formatTrue(value string) bool { return format.True(value) }

// addItem adds what a command knows: its name, its hook and its key.
func (ft *formats) addItem(it *item) {
	if it.client != nil && it.client.flags&clientReadOnly != 0 {
		ft.Flags |= formatNoJobs
	}
	ft.source.mouse = it.state.event.mouse
	if it.command != nil {
		ft.add("command", it.command.Entry().Name)
	}
	if it.state.formats != nil {
		ft.merge(it.state.formats)
	}
}

// defaults says what the format is about. Each object can be nil, and then it
// follows from the one before it.
func (ft *formats) defaults(c *client, ses *session, l *link, p *pane) {
	src := ft.source
	switch {
	case p != nil:
		src.about = aboutPane
	case l != nil:
		src.about = aboutWindow
	case ses != nil:
		src.about = aboutSession
	default:
		src.about = aboutNothing
	}
	if ses == nil && c != nil {
		ses = c.session
	}
	if l == nil && ses != nil {
		l = ses.current
	}
	if p == nil && l != nil {
		p = l.window.active
	}
	if c != nil {
		src.client = c
	}
	if ses != nil {
		src.session = ses
	}
	if l != nil {
		src.link = l
		if src.window == nil {
			src.window = l.window
		}
	}
	if p != nil {
		src.setPane(ft, p)
	}
	if b := src.srv.topBuffer(); b != nil {
		src.buffer = b
	}
}

// setPane is for a format about one pane.
func (src *formatSource) setPane(ft *formats, p *pane) {
	if src.window == nil {
		src.window = p.window
	}
	src.pane = p
	if len(p.modes) > 0 {
		if m, ok := p.modes[0].(formatter); ok {
			m.addFormats(ft)
		}
	}
}

// expandFor expands one format about some objects.
func (it *item) expandFor(text string, c *client, ses *session, l *link, p *pane) string {
	var asked *client
	s := it.srv
	if it != nil {
		asked = it.client
	}
	ft := s.newFormats(asked, it, 0)
	ft.defaults(c, ses, l, p)
	return ft.expand(text)
}

// expand expands a format about the target of the command.
func (it *item) expand(text string) string {
	t := it.target
	return it.expandFor(text, it.targetClient, t.session, t.link, t.pane)
}

// targetFormats returns the formats of the target of the command.
func (it *item) targetFormats(flags format.Flags) *formats {
	ft := it.srv.newFormats(it.client, it, flags)
	ft.defaults(it.targetClient, it.target.session, it.target.link, it.target.pane)
	return ft
}

func (s *server) expandFor(text string, c *client, ses *session, l *link, p *pane) string {
	ft := s.newFormats(nil, nil, 0)
	ft.defaults(c, ses, l, p)
	return ft.expand(text)
}

// expandSimple is for a format that is about no object.
func (s *server) expandSimple(text string) string {
	return s.newFormats(nil, nil, formatNoJobs).expand(text)
}

// Options returns a set of options for a format.
func (src *formatSource) Options(which format.OptionSet) *options.Set {
	switch which {
	case format.ServerOptions:
		return src.srv.options
	case format.GlobalSessionOptions:
		return src.srv.sessionOptions
	case format.GlobalWindowOptions:
		return src.srv.windowOptions
	case format.SessionOptions:
		if src.session != nil {
			return src.session.options
		}
	case format.WindowOptions:
		if src.window != nil {
			return src.window.options
		}
	case format.PaneOptions:
		if src.pane != nil {
			return src.pane.options
		}
	}
	return nil
}

// Environ returns an environment for a format.
func (src *formatSource) Environ(which format.EnvironSet) *environ.Env {
	switch which {
	case format.GlobalEnviron:
		return src.srv.environ
	case format.SessionEnviron:
		if src.session != nil {
			return src.session.environ
		}
	case format.CommandClientEnviron:
		if src.asked != nil {
			return src.asked.environ
		}
	case format.ClientEnviron:
		if src.client != nil {
			return src.client.environ
		}
	}
	return nil
}
