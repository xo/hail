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
	"os"
	"strings"

	"github.com/xo/hail/guests/tmux/internal/cerr"
)

// promptHistory holds what the users typed into each kind of prompt, the oldest
// first.
type promptHistory [promptTypes][]string

// up returns the line before the one at the place at, which counts from the end.
func (h *promptHistory) up(at *[promptTypes]int, t promptType) (string, bool) {
	// Another client can have made the history shorter.
	i, list := &at[t], h[t]
	*i = min(*i, len(list))
	if *i == len(list) {
		return "", false
	}
	*i++
	return list[len(list)-*i], true
}

// down returns the line after the one at the place at, or an empty one.
func (h *promptHistory) down(at *[promptTypes]int, t promptType) string {
	i, list := &at[t], h[t]
	*i = min(*i, len(list))
	if *i <= 1 {
		*i = 0
		return ""
	}
	*i--
	return list[len(list)-*i]
}

// add keeps a line, when it is not the same as the last one.
func (h *promptHistory) add(line string, t promptType, limit int) {
	list := h[t]
	if len(list) == 0 || list[len(list)-1] != line {
		list = append(list, line)
	}
	if n := len(list) - limit; n > 0 {
		list = append([]string(nil), list[n:]...)
	}
	h[t] = list
}

func (h *promptHistory) clear(t promptType) { h[t] = nil }

// addTyped adds a line of the history file.
func (h *promptHistory) addTyped(line string, limit int) {
	line, _, _ = strings.Cut(line, "\x00") // as in C tmux
	if name, text, ok := strings.Cut(line, ":"); ok {
		if t, ok := parsePromptType(name); ok {
			h.add(text, t, limit)
			return
		}
	}
	// An old file has no types.
	h.add(line, promptCommand, limit)
}

func (s *server) historyLimit() int { return int(s.options.Number("prompt-history-limit")) }

// historyPath returns the path of the history file, or an empty text when there
// is none.
func (s *server) historyPath() string {
	path := s.options.Text("history-file")
	if strings.HasPrefix(path, "/") {
		return path
	}
	if rest, ok := strings.CutPrefix(path, "~/"); ok && s.config.Home != "" {
		return s.config.Home + "/" + rest
	}
	return ""
}

func (s *server) loadHistory() {
	path := s.historyPath()
	if path == "" {
		return
	}
	s.log.Printf("loading history from %s", path)
	b, err := os.ReadFile(path)
	if err != nil {
		s.log.Printf("%s: %s", path, cerr.Text(err))
	}
	limit := s.historyLimit()
	for line := range strings.Lines(string(b)) {
		s.history.addTyped(strings.TrimSuffix(line, "\n"), limit)
	}
}

func (s *server) saveHistory() {
	path := s.historyPath()
	if path == "" {
		return
	}
	s.log.Printf("saving history to %s", path)
	var b strings.Builder
	for t := range promptType(promptTypes) {
		for _, line := range s.history[t] {
			b.WriteString(t.String() + ":" + line + "\n")
		}
	}
	if err := os.WriteFile(path, []byte(b.String()), 0o666); err != nil { //nolint:gosec // the mode of C tmux, less the umask
		s.log.Printf("%s: %s", path, cerr.Text(err))
	}
}
