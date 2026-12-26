/* $OpenBSD: input.c,v 1.308 2026/12/22 08:55:21 nicm Exp $ */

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

	"github.com/xo/hail/guests/tmux/internal/colour"
	"github.com/xo/hail/guests/tmux/internal/input"
)

// startParser gives the pane a new parser of the output of its program.
func (p *pane) startParser() {
	h := &parserHost{pane: p}
	h.parser = input.New(input.Config{
		Server: p.srv().options, Pane: p.options, Timers: h, View: p.view, Host: h, Palette: p.palette, Images: p.newImages(),
		Version: Version,
	})
	p.parser = h.parser
}

// parserHost is what the parser of a pane sees of the server.
type parserHost struct {
	*pane
	parser *input.Parser
	timers [2]*timer // by input.Timer
}

// Now returns the time.
func (h *parserHost) Now() time.Time { return time.Now() }

// StartTimer starts a timer of the parser.
func (h *parserHost) StartTimer(t input.Timer, d time.Duration) {
	h.StopTimer(t)
	h.timers[t] = h.srv().after(d, func() { h.parser.Expire(t) })
}

// StopTimer stops a timer of the parser.
func (h *parserHost) StopTimer(t input.Timer) { h.timers[t].stop() }

// HasTerminal reports whether a reply can go to a program.
func (h *parserHost) HasTerminal() bool { return h.terminal != nil }

// Reply sends a text to the program.
func (h *parserHost) Reply(text string) { h.send([]byte(text)) }

// ProgramStatus returns what the program says about itself.
func (h *parserHost) ProgramStatus() input.ProgramStatus { return h.program }

// SetProgramStatus replaces what the program says about itself.
func (h *parserHost) SetProgramStatus(st input.ProgramStatus) { h.setProgram(st) }

// Output says that the program wrote something.
func (h *parserHost) Output() {
	p := h.pane
	p.outputs++
	p.outputAt = time.Now()
	p.window.updateActivity()
	if p.flags&paneActivity == 0 {
		p.flags |= paneActivity
		p.srv().firePane("pane-activity", p)
	}
	p.flags |= paneChanged
	if len(p.modes) > 0 {
		p.flags |= paneUnseenChanges
	}
}

// Bell rings the bell of the window.
func (h *parserHost) Bell() {
	h.srv().firePane("pane-bell", h.pane)
	h.window.queueAlerts(windowBell)
}

// TitleChanged says that the program set the title.
func (h *parserHost) TitleChanged(title string) {
	e := &payload{}
	e.setTarget(targetOfPane(h.pane, 0))
	e.setPane("pane", h.pane)
	e.setWindow("window", h.window)
	e.setString("new_title", title)
	h.srv().fire("pane-title-changed", e)
}

// InfoChanged draws what a format can show.
func (h *parserHost) InfoChanged() {
	h.window.redrawBorders()
	h.window.redrawStatus()
}

// PromptShown says that the shell shows a prompt.
func (h *parserHost) PromptShown() {
	h.lastCommand.promptAt = time.Now()
	h.srv().firePane("pane-shell-prompt", h.pane)
}

// shellCommand is the last command of a shell that marks its commands.
type shellCommand struct {
	line    string
	hasLine bool
	// status is the exit status, or -1.
	status int
	// The times are zero when they are not known.
	started, ended, promptAt time.Time
	running                  bool
}

// duration returns how many seconds the command ran.
func (c *shellCommand) duration(now time.Time) int {
	end := c.ended
	if c.running {
		end = now
	}
	return int(max(end.Unix()-c.started.Unix(), 0))
}

// CommandStarted says that the shell runs a command.
func (h *parserHost) CommandStarted(line string, known bool) {
	h.lastCommand = shellCommand{
		line: line, hasLine: known, status: -1, started: time.Now(), running: true, promptAt: h.lastCommand.promptAt,
	}
	h.fireCommand("pane-command-started")
}

// CommandFinished says that the command ended.
func (h *parserHost) CommandFinished(status int) {
	h.lastCommand.ended, h.lastCommand.running, h.lastCommand.status = time.Now(), false, status
	h.fireCommand("pane-command-finished")
}

func (h *parserHost) fireCommand(name string) {
	c, t := &h.lastCommand, targetOfPane(h.pane, 0)
	e := &payload{}
	e.setTarget(t)
	if t.session != nil {
		e.setSession("session", t.session)
	}
	if t.link != nil {
		e.setInt("window_index", t.link.index)
	}
	e.setWindow("window", h.window)
	e.setPane("pane", h.pane)
	if c.hasLine {
		e.setString("command_line", c.line)
	}
	if c.status != -1 {
		e.setInt("command_status", c.status)
	}
	if !c.ended.IsZero() {
		e.setTime("command_end_time", c.ended)
	}
	if !c.started.IsZero() {
		e.setTime("command_start_time", c.started)
		e.setInt("command_duration", c.duration(time.Now()))
	}
	h.srv().fire(name, e)
}

// CellSize returns the size of a cell in pixels.
func (h *parserHost) CellSize() (x, y int) { return h.window.xpixel, h.window.ypixel }

// Rename gives the window a name that the program chose.
func (h *parserHost) Rename(name string) {
	w := h.window
	if name != "" {
		w.options.SetNumber("automatic-rename", 0)
		w.setName(name, true)
		return
	}
	if o := w.options.Local("automatic-rename"); o != nil {
		_ = o.Remove("")
	}
	if !w.options.Flag("automatic-rename") {
		w.setName("", true)
	}
}

// Foreground returns the color of the text for a program that asks.
func (h *parserHost) Foreground() colour.Colour {
	if fg, _ := h.controlColours(); fg != colour.None {
		return fg
	}
	if fg := h.defaultStyle().FG; !fg.IsDefault() {
		return fg
	}
	return h.foreground()
}

// Background returns the color of the background for a program that asks.
func (h *parserHost) Background() colour.Colour { return h.background() }

// ColoursChanged says that the program changed its default colors.
func (h *parserHost) ColoursChanged(background bool) {
	h.flags |= paneStyleChanged
	if background {
		h.flags |= paneThemeChanged
	}
}

// TellTheme returns the theme, which the program then knows.
func (h *parserHost) TellTheme() colour.Theme {
	h.lastTheme = h.theme()
	h.flags &^= paneThemeChanged
	return h.lastTheme
}

// ForgetThemeChange forgets a change of the theme that waits.
func (h *parserHost) ForgetThemeChange() { h.flags &^= paneThemeChanged }

// ClipboardSet says that the program set the clipboard.
func (h *parserHost) ClipboardSet() { h.srv().firePane("pane-set-clipboard", h.pane) }

// AddBuffer adds a paste buffer.
func (h *parserHost) AddBuffer(text []byte) { h.srv().addBuffer("", text) }

// NewestBuffer returns the text of the newest buffer that no user named.
func (h *parserHost) NewestBuffer() ([]byte, bool) {
	b := h.srv().topBuffer()
	if b == nil {
		return nil, false
	}
	return b.data, true
}

// Terminal returns the terminal that answers a question of the program.
func (h *parserHost) Terminal() input.Terminal {
	var found *client
	for _, c := range h.srv().clients {
		if c.flags&clientUnattached != 0 || c.session == nil || !c.session.has(h.window) || !c.tty.isStarted() {
			continue
		}
		if found == nil || c.activity.After(found.activity) {
			found = c
		}
	}
	if found == nil {
		return nil // and not a nil client in an interface
	}
	return found
}

// Requests returns the questions that wait for the terminal of the client.
func (c *client) Requests() *input.Requests { return &c.requests }

// AskPalette asks the terminal for a color.
func (c *client) AskPalette(n int) { c.tty.askPalette(n) }

// AskClipboard asks the terminal for the clipboard.
func (c *client) AskClipboard() { c.tty.askClipboard() }
