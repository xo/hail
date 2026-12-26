/*
 * Copyright (c) 2026 Nicholas Marriott <nicholas.marriott@gmail.com>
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
	"strings"

	"github.com/xo/hail/guests/tmux/internal/char"
	"github.com/xo/hail/guests/tmux/internal/cmdlang"
	"github.com/xo/hail/guests/tmux/internal/format"
	"github.com/xo/hail/guests/tmux/internal/options"
)

// maxCompleteWord is the length from which a word has no completion.
const maxCompleteWord = 64

// promptMatch is a word that completes the one at the cursor.
type promptMatch struct {
	word string
	// normal and selected are what the prompt shows for it.
	normal, selected promptLabel
}

type promptLabel struct {
	text  string
	width int
}

func (q *prompt) clearMatches() { q.matches, q.match = nil, 0 }

// matchLabel returns what the prompt shows now for a match.
func (q *prompt) matchLabel(i int) *promptLabel {
	if q.match == i+1 {
		return &q.matches[i].selected
	}
	return &q.matches[i].normal
}

// cycleMatches selects the next match that shows something, or the one before.
func (q *prompt) cycleMatches(back bool) {
	i := q.match
	for range q.matches {
		switch {
		case back && i <= 1:
			i = len(q.matches)
		case back:
			i--
		case i == len(q.matches):
			i = 1
		default:
			i++
		}
		if q.matches[i-1].selected.width != 0 {
			q.match = i
			return
		}
	}
}

func (q *prompt) acceptMatch(i int) {
	word := q.matches[i].word + " "
	q.replace(q.matchStart, q.cursor, q.srv.chars.Split(word))
	q.clearMatches()
}

// completions returns the names that start with a text, in their order. The
// first word of a command line can only be a command.
func (s *server) completions(prefix string, first bool) []string {
	var list []string
	add := func(name string) {
		if strings.HasPrefix(name, prefix) {
			list = append(list, name)
		}
	}
	for e := range cmdlang.Entries() {
		add(e.Name)
	}
	for _, alias := range s.options.Texts("command-alias") {
		if name, _, ok := strings.Cut(alias, "="); ok {
			add(name)
		}
	}
	if !first {
		for d := range options.Definitions() {
			add(d.Name)
		}
		for _, name := range []string{
			"even-horizontal", "even-vertical", "main-horizontal", "main-horizontal-mirrored", "main-vertical",
			"main-vertical-mirrored", "tiled",
		} {
			add(name)
		}
	}
	slices.Sort(list)
	return slices.Compact(list)
}

// commonPrefix returns the longest text that each name starts with. It does not
// end inside a character. The names have the first n bytes in common.
func commonPrefix(list []string, n int) string {
	out := list[0]
	for _, name := range list[1:] {
		i := n
		for i < len(out) && i < len(name) && out[i] == name[i] {
			i++
		}
		for i > n && i < len(list[0]) && list[0][i]&0xc0 == 0x80 {
			i--
		}
		out = out[:i]
	}
	return out
}

// complete completes the word at the cursor. When there is more than one match,
// the prompt shows them. It returns true when the text changed.
func (q *prompt) complete() bool {
	if q.kind != promptCommand {
		return false
	}
	atEnd := q.cursor == len(q.text)
	i := max(q.cursor-1, 0)
	first, last := i, i
	for first > 0 && !isSpace(q.at(first)) {
		first--
	}
	for first < len(q.text) && isSpace(q.at(first)) {
		first++
	}
	for last < len(q.text) && !isSpace(q.at(last)) {
		last++
	}
	for last > 0 && isSpace(q.at(last)) {
		last--
	}
	if last < len(q.text) {
		last++
	}
	if last <= first {
		return false
	}
	word := char.Merge(q.text[first:last])
	if len(word) >= maxCompleteWord {
		return false
	}
	word, _, _ = strings.Cut(word, "\x00") // as in C tmux
	list := q.srv.completions(word, first == 0)
	if len(list) == 0 {
		return false
	}
	out := list[0] + " "
	if len(list) > 1 {
		out = commonPrefix(list, len(word))
	}
	changed := out != word
	if changed {
		q.replace(first, last, q.srv.chars.Split(out))
	}
	if len(list) > 1 && atEnd {
		q.matchStart = first
		q.storeMatches(list, out)
	}
	return changed
}

// storeMatches formats what the prompt shows for each match.
func (q *prompt) storeMatches(list []string, prefix string) {
	ft := q.inputFormats()
	ft.add("completion_prefix", prefix)
	text := q.looks.completionFormat
	label := func(selected string) promptLabel {
		ft.add("is_selected", selected)
		s := ft.expand(text)
		return promptLabel{text: s, width: format.Width(q.srv.chars, s)}
	}
	q.matches = make([]promptMatch, len(list))
	for i, word := range list {
		ft.add("completion_suffix", word[len(prefix):])
		q.matches[i] = promptMatch{word: word, normal: label("0"), selected: label("1")}
	}
}
