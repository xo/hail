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

// This file translates the parts that need the server of input.c of tmux (D107).

package input

import (
	"time"

	"github.com/xo/hail/guests/tmux/internal/colour"
	"github.com/xo/hail/guests/tmux/internal/screen"
)

// Options gives the values of options. An options.Set is one.
type Options interface {
	// Number returns an option that is a number, a flag or a choice.
	Number(name string) int64
}

// Timer is a timer of a [Parser].
type Timer uint8

// The timers of a parser.
const (
	// TimerString ends a string, such as an OSC, that has no terminator.
	TimerString Timer = iota
	// TimerRequest removes the requests that no terminal answered.
	TimerRequest
)

// Timers is the clock of the server.
type Timers interface {
	// Now returns the time, for the age of a request.
	Now() time.Time
	// StartTimer calls [Parser.Expire] after d. When the timer runs already,
	// it starts again.
	StartTimer(t Timer, d time.Duration)
	StopTimer(t Timer)
}

// Images takes the sequences that draw an image. The writer is the one of the
// screen that the program writes to.
type Images interface {
	// SIXEL draws an image at the cursor. data starts with the letter q, and
	// background is the second parameter of the sequence, or 0 (sixel_parse
	// and sixel_write).
	SIXEL(w *screen.Writer, data []byte, background int, bg colour.Colour)
	// Kitty runs a sequence of the graphics protocol of Kitty. data starts with
	// the letter G. The result is the answer for the program, or empty
	// (kitty_parse_input).
	Kitty(w *screen.Writer, data []byte, bg colour.Colour) (reply string)
	// Close is called when the parser goes away (kitty_free_state).
	Close()
}

// ProgramStatus is what a program says about itself with OSC 7501. State is
// empty when it says nothing.
type ProgramStatus struct{ State, Kind, Name, Message string }

// Program is the program in the pane.
type Program interface {
	// HasTerminal reports whether the pane has a terminal to which a reply can
	// go. It has none after the program ended.
	HasTerminal() bool
	// Reply sends text to the program. Without a terminal it does nothing.
	Reply(text string)
	// ProgramStatus returns the status that the program gave last.
	ProgramStatus() ProgramStatus
	// SetProgramStatus replaces it (window_pane_set_program_status). The parser then
	// calls [Events.InfoChanged].
	SetProgramStatus(st ProgramStatus)
}

// Events is what the server hears of.
type Events interface {
	// Output says that the program wrote something. The parser calls it before
	// it reads the bytes. The server then counts the output, updates the
	// activity of the window, fires pane-activity when the pane has no
	// activity yet, and sets the flags of the pane (input_parse_buffer).
	Output()
	// Bell fires pane-bell and the alert of the window.
	Bell()
	// TitleChanged fires pane-title-changed. title is the text of the program
	// as it came, and the clean one is in the screen. The parser then calls
	// InfoChanged.
	TitleChanged(title string)
	// InfoChanged says that something changed that a format can show. The
	// server draws the borders and the status line of the window again
	// (server_redraw_window_borders and server_status_window).
	InfoChanged()
	// PromptShown says that the shell shows a prompt. The server keeps the
	// time and fires pane-shell-prompt.
	PromptShown()
	// CommandStarted says that the shell runs a command. line is its text, and
	// known is false when the shell did not give one. The server keeps the
	// line and the time, clears the time of the end and the exit status, and
	// fires pane-command-started.
	CommandStarted(line string, known bool)
	// CommandFinished says that the command ended. The exit status is 0 when
	// the shell did not give one. The server keeps it with the time and fires
	// pane-command-finished.
	CommandFinished(status int)
}

// Window is the window of the pane.
type Window interface {
	// CellSize returns the size of a cell in pixels.
	CellSize() (x, y int)
	// Rename gives the window a name that is not trusted (window_set_name with
	// CLEAN_UNTRUSTED), and sets its option automatic-rename to off. An empty
	// name does the opposite: it removes the option from the window, and
	// clears the name only when the option is then still off. The parser then
	// calls [Events.InfoChanged].
	Rename(name string)
}

// Colours is the colours of the pane that depend on the terminals.
type Colours interface {
	// Foreground returns the answer to a query of the colour of the text, or
	// [colour.None]. It is the one of a control client, the one of the style of
	// the pane, or the one of a terminal that shows the pane, in this order.
	Foreground() colour.Colour
	// Background is Foreground for the background (window_pane_get_bg).
	Background() colour.Colour
	// ColoursChanged says that the program changed the default colours in the
	// palette (PANE_STYLECHANGED). With background, the theme can change too
	// (PANE_THEMECHANGED). C tmux keeps the style of a pane until it hears of a
	// change, and a reset of the palette (RIS, OSC 104) does not tell it. A
	// server that behaves like it keeps the style too.
	ColoursChanged(background bool)
	// TellTheme returns the theme of the pane. The server keeps it as the one
	// that the program knows, and forgets a change that waits.
	TellTheme() colour.Theme
	// ForgetThemeChange forgets a change of the theme that waits
	// (PANE_THEMECHANGED).
	ForgetThemeChange()
}

// Clipboard is the paste buffers and the clipboards of the terminals.
type Clipboard interface {
	// ClipboardSet fires pane-set-clipboard.
	ClipboardSet()
	// AddBuffer adds a paste buffer that the server names. The server owns the
	// text after that. An empty text adds nothing (paste_add).
	AddBuffer(text []byte)
	// NewestBuffer returns the text of the newest buffer that the server named,
	// or false (paste_get_top).
	NewestBuffer() ([]byte, bool)
	// Terminal returns the terminal to ask. It is the one of the client with
	// the latest activity among those that are attached to a session with the
	// window and have a terminal that started. It returns nil when there is
	// none (input_add_request).
	Terminal() Terminal
}

// Terminal is the terminal of a client, for a question of a program.
type Terminal interface {
	// Requests returns the requests that wait for this client.
	Requests() *Requests
	// AskPalette asks for the colour n with OSC 4, whatever the features of the
	// terminal are.
	AskPalette(n int)
	// AskClipboard sends the capability Ms with an empty text and a question
	// mark.
	AskClipboard()
}

// Host is the server, as the parser of a pane sees it. The methods must not
// call the parser.
type Host interface {
	Program
	Events
	Window
	Colours
	Clipboard
}
