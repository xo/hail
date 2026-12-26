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

// This file translates the modes of tmux.h and screen.c (D107).

package screen

import "strings"

// Mode is a set of modes of a screen.
type Mode uint32

// The modes.
const (
	ModeCursor Mode = 1 << iota
	ModeInsert
	// ModeKeyCursor and ModeKeyKeypad are the application modes of the keys.
	ModeKeyCursor
	ModeKeyKeypad
	ModeWrap
	ModeMouseStandard
	ModeMouseButton
	ModeCursorBlinking
	ModeMouseUTF8
	ModeMouseSGR
	ModeBracketPaste
	ModeFocus
	ModeMouseAll
	ModeOrigin
	ModeCRLF
	ModeKeysExtended
	ModeCursorVeryVisible
	ModeCursorBlinkingSet
	ModeKeysExtended2
	ModeThemeUpdates
	// ModeSync says that the program asked for a synchronized update.
	ModeSync

	// ModesAll holds every mode, and bits that are not in use.
	ModesAll Mode = 0xffffff

	ModesMouse        = ModeMouseStandard | ModeMouseButton | ModeMouseAll
	ModesMouseMotion  = ModeMouseButton | ModeMouseAll
	ModesCursor       = ModeCursor | ModeCursorBlinking | ModeCursorVeryVisible
	ModesExtendedKeys = ModeKeysExtended | ModeKeysExtended2
)

// String returns the names of the modes with commas between them.
func (m Mode) String() string {
	switch m {
	case 0:
		return "NONE"
	case ModesAll:
		return "ALL"
	}
	var names []string
	for _, e := range []struct {
		mode Mode
		name string
	}{
		{ModeCursor, "CURSOR"},
		{ModeInsert, "INSERT"},
		{ModeKeyCursor, "KCURSOR"},
		{ModeKeyKeypad, "KKEYPAD"},
		{ModeWrap, "WRAP"},
		{ModeMouseStandard, "MOUSE_STANDARD"},
		{ModeMouseButton, "MOUSE_BUTTON"},
		{ModeCursorBlinking, "CURSOR_BLINKING"},
		{ModeCursorVeryVisible, "CURSOR_VERY_VISIBLE"},
		{ModeCursorBlinkingSet, "CURSOR_BLINKING_SET"},
		{ModeMouseUTF8, "MOUSE_UTF8"},
		{ModeMouseSGR, "MOUSE_SGR"},
		{ModeBracketPaste, "BRACKETPASTE"},
		{ModeFocus, "FOCUSON"},
		{ModeMouseAll, "MOUSE_ALL"},
		{ModeOrigin, "ORIGIN"},
		{ModeCRLF, "CRLF"},
		{ModeKeysExtended, "KEYS_EXTENDED"},
		{ModeKeysExtended2, "KEYS_EXTENDED_2"},
		{ModeThemeUpdates, "THEME_UPDATES"},
		{ModeSync, "SYNC"},
	} {
		if m&e.mode != 0 {
			names = append(names, e.name)
		}
	}
	return strings.Join(names, ",")
}
