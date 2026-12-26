/*
 * Copyright (c) 2008 Nicholas Marriott <nicholas.marriott@gmail.com>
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

package options

import "strings"

// Effects is a set of things that a server does after a change of an option.
// It does them in the order of the constants. After the change of any option,
// also one without an effect here, it then updates the cached values of the
// status line of each session, computes the sizes of the windows again, and
// draws each client that has a session.
//
// In these texts, each client, window and pane is each one of the server, and
// not only those that use the set that changed.
type Effects uint32

// The effects of a change.
const (
	// UpdateTheme gives each client the colours of its theme, forgets what
	// its terminal shows if it is open, and draws it, with or without a
	// session.
	UpdateTheme Effects = 1 << iota
	// Rename marks the active pane of each window with automatic-rename as
	// changed.
	Rename
	// UpdateCursor sets the default cursor of each pane.
	UpdateCursor
	// UpdateFill sets the cells of each window for fill-character.
	UpdateFill
	// ResetKeyTable puts each client back in its first key table.
	ResetKeyTable
	// BuildKeys reads the keys of each open terminal again.
	BuildKeys
	// UpdateUtmp adds each pane to utmp or removes it, as the option of the
	// server says.
	UpdateUtmp
	// StartStatusTimers starts the timer of the status line of each client.
	StartStatusTimers
	// InvalidateScenes forgets every scene of the redraw.
	InvalidateScenes
	// ResetSilence starts the timer for silence again. For the global set,
	// it does so in each window that has no monitor-silence of its own, and
	// for the set of a window only there.
	ResetSilence
	// ChangeTheme marks the style and the theme of each pane as changed.
	ChangeTheme
	// ChangeStyle marks the style of each pane as changed.
	ChangeStyle
	// UpdatePalette gives each pane the colours of pane-colours.
	UpdatePalette
	// FixPanes reads pane-scrollbars and pane-scrollbars-position for each
	// window, and then fixes its panes. If that changes the layout, it fires
	// window-layout-changed.
	FixPanes
	// FitScrollbars reads the same two options for each window, and then fits
	// its layout as options_fit_window of C does.
	FitScrollbars
	// HideScrollbars hides the scrollbar of each pane.
	HideScrollbars
	// UpdateScrollbars gives each pane its [Set.ScrollbarStyle], and then
	// fits the layout of each window.
	UpdateScrollbars
	// UpdateWidths reads the widths of characters again, and then does
	// UpdateFill.
	UpdateWidths
	// UpdateInputBuffer sets the limit of the input of a pane.
	UpdateInputBuffer
	// UpdateHistory sets the limit of the history in each session.
	UpdateHistory
)

// EffectsOf returns what a change of the option with this full name does.
func EffectsOf(name string) Effects {
	switch name {
	case "theme":
		return UpdateTheme
	case "automatic-rename":
		return Rename
	case "cursor-colour", "cursor-style", "copy-mode-cursor-colour", "copy-mode-cursor-style":
		return UpdateCursor
	case "fill-character":
		return UpdateFill
	case "key-table":
		return ResetKeyTable
	case "user-keys":
		return BuildKeys
	case "utmp":
		return UpdateUtmp
	case "status", "side-status":
		return StartStatusTimers | InvalidateScenes
	case "status-interval":
		return StartStatusTimers
	case "status-position", "side-status-width", "pane-border-indicators", "pane-border-lines", "pane-scrollbars-timeout":
		return InvalidateScenes
	case "monitor-silence":
		return ResetSilence
	case "window-style", "window-active-style":
		return ChangeTheme
	case "pane-colours":
		return UpdatePalette
	case "pane-border-status", "pane-scrollbars-position":
		return InvalidateScenes | FixPanes
	case "pane-border-type":
		return InvalidateScenes | FitScrollbars
	case "pane-scrollbars":
		return InvalidateScenes | FitScrollbars | HideScrollbars
	case "pane-scrollbars-style":
		return InvalidateScenes | UpdateScrollbars
	case "codepoint-widths", "ambiguous-width", "unicode-cluster-width":
		return UpdateWidths
	case "input-buffer-size":
		return UpdateInputBuffer
	case "history-limit":
		return UpdateHistory
	}
	switch {
	case strings.HasPrefix(name, "dark-theme-"), strings.HasPrefix(name, "light-theme-"):
		return UpdateTheme
	case strings.HasPrefix(name, "@"):
		return ChangeStyle
	}
	return 0
}
