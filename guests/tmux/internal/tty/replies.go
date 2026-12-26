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

// This file translates the answers of the terminal of tty-keys.c of tmux (D107).

package tty

import (
	"encoding/base64"
	"errors"
	"strconv"
	"strings"

	"github.com/xo/hail/guests/tmux/internal/colour"
	"github.com/xo/hail/guests/tmux/internal/feature"
)

const (
	// maxSize is the largest size that a terminal can report.
	maxSize = 10000
	// maxProgramStatus is the size of the longest answer to a question for the
	// program status.
	maxProgramStatus = 4096
	// maxAnswer is the size of a buffer of C tmux for the text of an answer.
	maxAnswer = 128
	// space holds the white space of isspace(3).
	space = " \t\n\v\f\r"
)

// lookupReply reads an answer of the terminal, an event of the mouse or an
// extended key. The answers have no effect before the call of apply.
func (t *TTY) lookupReply(buf []byte) (parsed, match) {
	for _, reply := range []func([]byte) (parsed, match){
		t.clipboardReply,
		t.programStatusReply,
		t.syncReply,
		t.attributesReply,
		t.secondaryReply,
		t.versionReply,
		t.colourReply,
		t.paletteReply,
		t.sizeReply,
		t.kittyReply,
		t.lookupMouse,
	} {
		if k, m := reply(buf); m != matchNo {
			return k, m
		}
	}
	return t.lookupExtended(buf)
}

// Colours of the terminal that a program set, as [TTY.ParseColour] returns
// them.
const (
	Foreground = '0'
	Background = '1'
)

// text returns s up to its first NUL, where a string of C ends.
func text(s []byte) string {
	before, _, _ := strings.Cut(string(s), "\x00")
	return before
}

// stringReply reads the text of an answer that starts with start and ends with
// ESC \ or BEL.
func stringReply(buf []byte, start string) (s string, size int, m match) {
	if m := prefix(buf, start); m != matchYes {
		return "", 0, m
	}
	body := buf[len(start):]
	for i := range maxAnswer - 1 {
		if i == len(body) {
			return "", 0, matchMore
		}
		if body[i] == '\a' || i > 0 && body[i-1] == '\x1b' && body[i] == '\\' {
			// As in C, an Escape before a BEL goes away too.
			s := body[:i]
			if i > 0 && s[i-1] == '\x1b' {
				s = s[:i-1]
			}
			return text(s), len(start) + i + 1, matchYes
		}
	}
	return "", 0, matchNo
}

// clipboardReply reads the clipboard (OSC 52).
func (t *TTY) clipboardReply(buf []byte) (parsed, match) {
	const start = "\x1b]52;"
	if m := prefix(buf, start); m != matchYes {
		return parsed{}, m
	}
	// A search that found no end also holds for each part of the input after
	// it.
	if len(buf) <= t.unfinished {
		return parsed{}, matchMore
	}
	body := buf[len(start):]
	first := 0
	if len(buf) <= t.searched+t.added {
		first = max(len(body)-t.added, 0)
	}
	for i := first; i < len(body); i++ {
		n, c := i, body[i]
		switch {
		case c == '\a':
		case c == '\\' && i > 0 && body[i-1] == '\x1b':
			n--
		default:
			continue
		}
		return parsed{size: len(start) + i + 1, apply: func() { t.takeClipboard(body[:n]) }}, matchYes
	}
	t.unfinished = len(buf)
	return parsed{}, matchMore
}

func (t *TTY) takeClipboard(s []byte) {
	e := ClipboardEvent{Paste: t.Flags&FlagClipboardQuery != 0}
	if len(s) >= 2 && s[0] != ';' && s[1] == ';' {
		e.Clip = s[0]
	}
	_, encoded, ok := strings.Cut(string(s), ";")
	if !ok {
		return
	}
	if encoded != "" {
		if e.Data, ok = decodeBase64(text([]byte(encoded))); !ok {
			return
		}
	}
	if e.Paste {
		t.stopTimer(&t.clipboardTimer)
		t.Flags &^= FlagClipboardQuery
	}
	t.host.Handle(e)
}

// decodeBase64 decodes s as b64_pton(3) does, which skips white space.
func decodeBase64(s string) ([]byte, bool) {
	s = strings.Map(func(r rune) rune {
		if strings.ContainsRune(space, r) {
			return -1
		}
		return r
	}, s)
	b, err := base64.StdEncoding.Strict().DecodeString(s)
	return b, err == nil
}

// programStatusReply reads the answer to a question for the program status
// (OSC 7501).
func (t *TTY) programStatusReply(buf []byte) (parsed, match) {
	const start = "\x1b]7501;?"
	if m := prefix(buf, start); m != matchYes {
		return parsed{}, m
	}
	i := len(start)
	switch {
	case i == len(buf):
		return parsed{}, matchMore
	case buf[i] != ':' && buf[i] != '\a' && buf[i] != '\x1b',
		buf[i] == '\x1b' && i+1 < len(buf) && buf[i+1] != '\\':
		return parsed{}, matchNo
	}
	limit := min(len(buf), maxProgramStatus)
	for ; i < limit; i++ {
		size := 0
		switch {
		case buf[i] == '\a':
			size = i + 1
		case buf[i] == '\x1b' && i+1 < limit && buf[i+1] == '\\':
			size = i + 2
		default:
			continue
		}
		return parsed{size: size, apply: func() {
			before := t.Features.On
			t.Features.Parse("programstatus", ",")
			if t.Features.On != before {
				t.UpdateFeatures()
				t.host.Handle(ProgramStatusEvent{})
			}
			t.Flags |= FlagHaveProgramStatus
		}}, matchYes
	}
	if len(buf) >= maxProgramStatus {
		return parsed{}, matchNo
	}
	return parsed{}, matchMore
}

// syncReply reads whether the terminal has synchronized updates (DECRPM).
func (t *TTY) syncReply(buf []byte) (parsed, match) {
	const start = "\x1b[?2026;"
	if t.Flags&FlagHaveSync != 0 {
		return parsed{}, matchNo
	}
	if m := prefix(buf, start); m != matchYes {
		return parsed{}, m
	}
	rest := buf[len(start):]
	if len(rest) == 0 {
		return parsed{}, matchMore
	}
	status := rest[0]
	if status < '0' || status > '4' {
		return parsed{}, matchNo
	}
	if m := prefix(rest[1:], "$y"); m != matchYes {
		return parsed{}, m
	}
	return parsed{size: len(start) + 3, apply: func() {
		if status >= '1' && status <= '3' {
			t.addFeatures("sync")
		}
		t.Flags |= FlagHaveSync
	}}, matchYes
}

// addFeatures adds features because of an answer.
func (t *TTY) addFeatures(list string) {
	t.Features.Parse(list, ",")
	t.UpdateFeatures()
}

// attributes reads an answer to a question for the device attributes, which
// starts with start and ends with c.
func attributes(buf []byte, start string) (args string, size int, m match) {
	if m := prefix(buf, start); m != matchYes {
		return "", 0, m
	}
	body := buf[len(start):]
	for i := range maxAnswer {
		switch {
		case i == len(body):
			return "", 0, matchMore
		case body[i] == 'c':
			return text(body[:i]), len(start) + i + 1, matchYes
		case body[i] >= 'a' && body[i] <= 'z':
			return "", 0, matchNo
		}
	}
	return "", 0, matchNo
}

// numbers returns the first 32 numbers of a list with semicolons. As in C on
// Linux, a number has 8 bits with a sign, and it is 0 when it is wrong.
func numbers(s string) []int8 {
	const limit = 32
	var list []int8
	for part := range strings.SplitSeq(s, ";") {
		part = strings.TrimLeft(part, space)
		digits, negative := strings.CutPrefix(part, "-")
		if !negative {
			digits = strings.TrimPrefix(part, "+")
		}
		var n uint64
		if isNumber(digits) {
			// A number that is too large is the largest one.
			var err error
			if n, err = strconv.ParseUint(digits, 10, 64); err == nil && negative {
				n = -n
			}
		}
		if list = append(list, int8(n)); len(list) == limit {
			break
		}
	}
	return list
}

// isNumber reports whether s has digits and nothing else.
func isNumber(s string) bool { return s != "" && strings.Trim(s, "0123456789") == "" }

// attributesReply reads the primary device attributes, which are also the
// answer to the last question at the start.
func (t *TTY) attributesReply(buf []byte) (parsed, match) {
	if t.Flags&FlagHaveDA != 0 {
		return parsed{}, matchNo
	}
	args, size, m := attributes(buf, "\x1b[?")
	if m != matchYes {
		return parsed{}, m
	}
	return parsed{size: size, apply: func() {
		list := numbers(args)
		if list[0] >= 61 && list[0] <= 65 {
			for _, n := range list[1:] {
				switch n {
				case 4:
					t.Features.Parse("sixel", ",")
				case 21:
					t.Features.Parse("margins", ",")
				case 28:
					t.Features.Parse("rectfill", ",")
				case 52:
					t.Features.Parse("clipboard", ",")
				}
			}
		}
		t.UpdateFeatures()
		t.Flags |= allRequests
		t.Flags &^= FlagWaitForeground | FlagWaitBackground
	}}, matchYes
}

// secondaryReply reads the secondary device attributes.
func (t *TTY) secondaryReply(buf []byte) (parsed, match) {
	if t.Flags&FlagHaveDA2 != 0 {
		return parsed{}, matchNo
	}
	args, size, m := attributes(buf, "\x1b[>")
	if m != matchYes {
		return parsed{}, m
	}
	return parsed{size: size, apply: func() {
		name := ""
		switch numbers(args)[0] {
		case 'M':
			name = "mintty"
		case 'T':
			name = "tmux"
		case 'U':
			name = "rxvt-unicode"
		}
		t.addFeatures(feature.Defaults(name))
		t.Flags |= FlagHaveDA2
	}}, matchYes
}

// versionReply reads the name and the version of the terminal (XTVERSION).
func (t *TTY) versionReply(buf []byte) (parsed, match) {
	const start = "\x1bP>|"
	if t.Flags&FlagHaveXDA != 0 {
		return parsed{}, matchNo
	}
	if m := prefix(buf, start); m != matchYes {
		return parsed{}, m
	}
	body := buf[len(start):]
	for i := range maxAnswer - 1 {
		if i == len(body) {
			return parsed{}, matchMore
		}
		if i > 0 && body[i-1] == '\x1b' && body[i] == '\\' {
			return parsed{size: len(start) + i + 1, apply: func() { t.takeVersion(text(body[:i-1])) }}, matchYes
		}
	}
	return parsed{}, matchNo
}

func (t *TTY) takeVersion(s string) {
	name := ""
	for _, e := range []struct{ start, name string }{
		{"iTerm2 ", "iTerm2"},
		{"tmux ", "tmux"},
		{"XTerm(", "XTerm"},
		{"mintty ", "mintty"},
		{"foot(", "foot"},
		{"kitty(", "kitty"},
		{"WezTerm", "WezTerm"}, // C does not compare the space.
		{"ghostty ", "ghostty"},
		{"Rio ", "Rio"},
	} {
		if strings.HasPrefix(s, e.start) {
			name = e.name
			break
		}
	}
	t.Type = s
	t.addFeatures(feature.Defaults(name))
	t.Flags |= FlagHaveXDA
}

// parseColour reads the colour of the text or the background of the terminal
// (OSC 10 and OSC 11). ok is false when the answer names no colour.
func parseColour(buf []byte) (which byte, c colour.Colour, ok bool, size int, m match) {
	const common = "\x1b]1"
	if m := prefix(buf, common); m != matchYes {
		return 0, 0, false, 0, m
	}
	if len(buf) == len(common) {
		return 0, 0, false, 0, matchMore
	}
	if which = buf[len(common)]; which != Foreground && which != Background {
		return 0, 0, false, 0, matchNo
	}
	s, size, m := stringReply(buf, common+string(rune(which))+";")
	// As in C, an answer without any text has no effect.
	if m == matchYes && size > len(common)+3 {
		c, ok = colour.ParseX11(s)
	}
	return which, c, ok, size, m
}

// ParseColour reads an answer that a control client passes on, and returns
// whether it is the [Foreground] or the [Background]. It reports false when the
// text is not such an answer. The terminal then no longer waits for this colour.
func (t *TTY) ParseColour(s string) (which byte, c colour.Colour, ok bool) {
	if s == "" {
		return 0, 0, false
	}
	which, c, ok, _, _ = parseColour([]byte(s))
	if ok {
		t.haveColour(which)
	}
	return which, c, ok
}

func (t *TTY) haveColour(which byte) {
	if which == Foreground {
		t.Flags &^= FlagWaitForeground
	} else {
		t.Flags &^= FlagWaitBackground
	}
}

func (t *TTY) colourReply(buf []byte) (parsed, match) {
	which, c, ok, size, m := parseColour(buf)
	if m != matchYes {
		return parsed{}, m
	}
	return parsed{size: size, apply: func() {
		if ok {
			t.haveColour(which)
			if which == Foreground {
				t.FG = c
			} else if t.BG != c {
				t.BG = c
				t.host.Handle(BackgroundEvent{})
				if t.Flags&FlagOpened != 0 {
					t.Invalidate()
				}
				t.host.Redraw()
			}
		}
		t.host.Handle(ColoursEvent{})
	}}, matchYes
}

// paletteReply reads one of the 256 colours (OSC 4).
func (t *TTY) paletteReply(buf []byte) (parsed, match) {
	const start = "\x1b]4;"
	s, size, m := stringReply(buf, start)
	if m != matchYes || size == len(start)+1 {
		return parsed{size: size, apply: func() {}}, m
	}
	number, name, ok := strings.Cut(s, ";")
	index, valid := parseLong(number)
	if !ok || !valid || index < 0 || index > 255 {
		return parsed{}, matchNo
	}
	return parsed{size: size, apply: func() {
		if c, ok := colour.ParseX11(name); ok {
			t.host.Handle(PaletteEvent{Index: int(index), Colour: c})
		}
	}}, matchYes
}

// parseLong reads a number as strtol(3) does, and keeps the 32 bits of an int.
// No digits are 0 when there is nothing else.
func parseLong(s string) (int32, bool) {
	if s == "" {
		return 0, true
	}
	s = strings.TrimLeft(s, space)
	if !isNumber(strings.TrimPrefix(strings.TrimPrefix(s, "-"), "+")) {
		return 0, false
	}
	// A number that is too large is the largest one.
	n, err := strconv.ParseInt(s, 10, 64)
	if errors.Is(err, strconv.ErrSyntax) {
		return 0, false
	}
	return int32(n), true
}

// sizeReply reads the size of the terminal in cells or in pixels.
func (t *TTY) sizeReply(buf []byte) (parsed, match) {
	if t.Flags&(FlagSizeQuery|FlagPixelQuery) == 0 {
		return parsed{}, matchNo
	}
	params, final, m := parameters(buf)
	if m != matchYes {
		return parsed{}, m
	}
	if final != 't' {
		return parsed{}, matchNo
	}
	size := len(params) + 3
	if rest, ok := strings.CutPrefix(params, "8;"); ok {
		if sy, sx, ok := twoNumbers(rest); ok {
			if t.Flags&FlagSizeQuery == 0 {
				return parsed{}, matchNo
			}
			return parsed{size: size, apply: func() { t.takeSize(sx, sy) }}, matchYes
		}
	}
	if rest, ok := strings.CutPrefix(params, "4;"); ok {
		if y, x, ok := twoNumbers(rest); ok && t.Flags&FlagPixelQuery != 0 {
			return parsed{size: size, apply: func() { t.takePixels(x, y) }}, matchYes
		}
	}
	return parsed{}, matchNo
}

func (t *TTY) takeSize(sx, sy uint32) {
	resize := t.Flags&FlagSizeApply != 0
	t.Flags &^= FlagSizeQuery | FlagSizeApply
	switch {
	case sx == 0 || sy == 0 || sx > maxSize || sy > maxSize:
	case resize:
		t.host.Handle(SizeEvent{SX: int(sx), SY: int(sy)})
	case t.SetSize(int(sx), int(sy), t.XPixel, t.YPixel):
		t.host.Redraw()
	}
}

func (t *TTY) takePixels(x, y uint32) {
	t.Flags &^= FlagPixelQuery
	cx, cy := 0, 0
	if t.SX != 0 {
		cx = int(x / uint32(t.SX))
	}
	if t.SY != 0 {
		cy = int(y / uint32(t.SY))
	}
	if t.SetSize(t.SX, t.SY, cx, cy) {
		t.host.Redraw()
	}
	t.Invalidate()
	t.host.Handle(PixelsEvent{})
}

// kittyReply reads whether the terminal has the graphics of kitty.
func (t *TTY) kittyReply(buf []byte) (parsed, match) {
	const start = "\x1b_Gi=31;"
	if t.Flags&FlagHaveKittyGraphics != 0 {
		return parsed{}, matchNo
	}
	if m := prefix(buf, start); m != matchYes {
		return parsed{}, m
	}
	body := buf[len(start):]
	end := 0
	for ; end < len(body) && body[end] != '\x1b'; end++ {
		if body[end] < ' ' || body[end] > '~' {
			return parsed{}, matchNo
		}
	}
	switch {
	case end+1 >= len(body):
		return parsed{}, matchMore
	case end == 0 || body[end+1] != '\\':
		return parsed{}, matchNo
	}
	return parsed{size: len(start) + end + 2, apply: func() {
		if string(body[:end]) == "OK" {
			t.addFeatures("kittygraphics")
		}
		t.Flags |= FlagHaveKittyGraphics
	}}, matchYes
}
