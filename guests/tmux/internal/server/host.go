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
	"os/user"
	"slices"
	"time"
	"unicode/utf8"

	"github.com/xo/hail/guests/tmux/internal/char"
	"github.com/xo/hail/guests/tmux/internal/cmdlang"
	"github.com/xo/hail/guests/tmux/internal/environ"
	"github.com/xo/hail/guests/tmux/internal/key"
	"github.com/xo/hail/guests/tmux/internal/screen"
)

// keyChars shows the characters of the server to the package key.
type keyChars struct{ table *char.Table }

// Pack packs a character.
func (c keyChars) Pack(s string) (uint32, bool) {
	r, n := utf8.DecodeRuneInString(s)
	if n != len(s) || r == utf8.RuneError && n <= 1 {
		return 0, false
	}
	d, _ := c.table.FromRune(r)
	p, ok := c.table.Pack(&d)
	return uint32(p), ok
}

// Unpack returns the bytes of a packed character.
func (c keyChars) Unpack(n uint32) string {
	d := c.table.Unpack(char.Char(n))
	return d.String()
}

func (s *server) keyOptions() key.Options {
	return key.Options{
		Extended:  key.Format(s.options.Number("extended-keys-format")), //nolint:gosec // the option has two values
		Backspace: key.Code(s.options.Number("backspace")),
	}
}

// parserEnviron shows the environment of the server to the parser.
type parserEnviron struct{ env *environ.Env }

func (e parserEnviron) Getenv(name string) (string, bool) {
	v, ok := e.env.Find(name)
	return v.Value, ok && !v.Cleared
}

func (e parserEnviron) Setenv(name, value string, hidden bool) {
	var flags environ.Flags
	if hidden {
		flags = environ.Hidden
	}
	e.env.Set(name, flags, value)
}

// parser returns a parser of commands for a client, which can be nil.
func (s *server) parser(c *client) *cmdlang.Parser { return s.parserFor(c, nil) }

func (s *server) parserFor(c *client, it *item) *cmdlang.Parser {
	p := &cmdlang.Parser{
		Environ: parserEnviron{s.environ},
		Home: func(name string) (string, bool) {
			if name == "" {
				return s.config.Home, s.config.Home != ""
			}
			u, err := user.Lookup(name)
			if err != nil {
				return "", false
			}
			return u.HomeDir, true
		},
		Expand: func(text string) string {
			t := s.targetOfClient(c, 0)
			ft := s.newFormats(c, it, formatNoJobs)
			ft.defaults(c, t.session, t.link, t.pane)
			return ft.expand(text)
		},
		Aliases: func() []string {
			if s.options == nil {
				return nil
			}
			return s.options.Texts("command-alias")
		},
	}
	if it != nil {
		p.Print = func(line string) { it.printf("%s", line) }
	}
	return p
}

// The methods from here on are what the screen of a pane asks of the server.

// AwaitsRedraw reports whether the server draws the whole pane later.
func (p *pane) AwaitsRedraw() bool { return p.flags&(paneRedraw|paneDrop) != 0 }

// Redraw asks for a redraw of the pane.
func (p *pane) Redraw() { p.flags |= paneRedraw }

// RedrawScrollbar asks for a redraw of the scrollbar.
func (p *pane) RedrawScrollbar() { p.redrawScrollbarLater() }

// Damage draws an area of the pane later.
func (p *pane) Damage(x, y, sx, sy int) { p.window.damageArea(area{p.x + x, p.y + y, sx, sy}) }

// IsDamaged reports whether the window has an area to draw later.
func (p *pane) IsDamaged() bool { return p.window.hasDamage() }

// IsActive reports whether the pane is the active one of its window.
func (p *pane) IsActive() bool { return p == p.window.active }

// HasPrompt reports whether a prompt shows in the pane.
func (p *pane) HasPrompt() bool { return p.prompt != nil }

// HasScrollbarOverlay reports whether a scrollbar covers a part of the pane.
func (p *pane) HasScrollbarOverlay() bool { return p.scrollbarOverlay() && p.scrollbarVisible() }

// ScrollOnClear returns the option scroll-on-clear.
func (p *pane) ScrollOnClear() bool { return p.options.Flag("scroll-on-clear") }

// AlternateScreen returns the option alternate-screen.
func (p *pane) AlternateScreen() bool { return p.options.Flag("alternate-screen") }

// CursorMoved moves the view of the clients a little later.
func (p *pane) CursorMoved() {
	w := p.window
	if !w.offsetTimer.pending() {
		w.offsetTimer = w.srv.after(10*time.Millisecond, func() { w.srv.updateWindowOffset(w) })
	}
}

// AlternateChanged says that the alternate screen went on or off.
func (p *pane) AlternateChanged(on bool) {
	waiting := len(p.resizes) > 0
	if on {
		p.resizes = nil
	}
	p.window.layout.FixPanes()
	p.window.redrawBorders()
	if waiting || len(p.resizes) > 0 {
		p.resizes = nil
		p.sendSize(p.width, p.height)
	}
}

// StartTimer starts a timer of the screen.
func (p *pane) StartTimer(t screen.Timer, d time.Duration) {
	p.StopTimer(t)
	p.screenTimers[t] = p.srv().after(d, func() { p.view.Expire(t) })
}

// StopTimer stops a timer of the screen.
func (p *pane) StopTimer(t screen.Timer) { p.screenTimers[t].stop() }

// Search returns the first line of the screen that has a text, counted from 1.
func (p *pane) Search(text string, regex, fold bool) uint {
	return uint(p.searchText(text, regex, fold))
}

func (s *server) checkMarked() bool { return s.marked.valid() }
func (s *server) clearMarked()      { s.marked = noTarget(0) }

func (s *server) isMarked(l *link, p *pane) bool {
	return l != nil && p != nil && s.marked.link == l && s.marked.pane == p && s.marked.session == l.session && s.checkMarked()
}

func (s *server) checkSessionAlerts(ses *session) {
	for _, l := range slices.Clone(ses.links) {
		l.window.checkAlerts()
	}
}

func (s *server) findSessionID(id uint32) *session {
	if i := slices.IndexFunc(s.sessions, func(ses *session) bool { return ses.id == id }); i >= 0 {
		return s.sessions[i]
	}
	return nil
}

func (p *pane) fireMode(event, old, name string, entered bool) {
	e := &payload{}
	e.setTarget(targetOfPane(p, 0))
	e.setPane("pane", p)
	e.setWindow("window", p.window)
	if name != "" {
		e.setString("current_mode", name)
	}
	if old != "" {
		e.setString("previous_mode", old)
	}
	e.setInt("mode_entered", number(entered))
	p.srv().fire(event, e)
}
