/*
 * Copyright (c) 2011 Nicholas Marriott <nicholas.marriott@gmail.com>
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

// This file translates the parts of format.c of tmux that match a pattern, and
// regsub.c (D107).

package format

import (
	"strconv"
	"strings"

	"github.com/xo/hail/regex"

	"github.com/xo/hail/guests/tmux/internal/fnmatch"
	"github.com/xo/hail/guests/tmux/internal/fuzzy"
	"github.com/xo/hail/guests/tmux/internal/grid"
	"github.com/xo/hail/guests/tmux/internal/style"
)

// match returns whether a pattern matches a text. The letters of the argument
// say how: i for either case, r for a regular expression, z for the fuzzy
// matcher and p for the columns that it matched.
func (s *state) match(m *modifier, pattern, text string) string {
	switch {
	case m.has('p'):
		return s.matchColumns(pattern, text)
	case m.has('z'):
		_, ok := s.matcher().Match(pattern, text, 1)
		return flag(ok)
	case !m.has('r'):
		return flag(fnmatch.Match(pattern, text, m.has('i')))
	}
	re := compile(pattern, m.has('i'))
	if re == nil {
		return flag(false)
	}
	ok, err := re.Match(text)
	if err != nil {
		s.log("matching '%s': %s", pattern, err)
	}
	return flag(ok)
}

func (s *state) matcher() fuzzy.Matcher {
	return fuzzy.Matcher{Width: s.tree.engine.Chars.RuneWidth, Style: alignment}
}

// matchColumns returns the columns of the text that a fuzzy pattern matches,
// with commas between them.
func (s *state) matchColumns(pattern, text string) string {
	r, ok := s.matcher().Match(pattern, text, max(Width(s.tree.engine.Chars, text), 1))
	if !ok {
		return ""
	}
	var out []byte
	for i, set := range r.Columns {
		if !set {
			continue
		}
		if len(out) > 0 {
			out = append(out, ',')
		}
		out = strconv.AppendInt(out, int64(i), 10)
	}
	return string(out)
}

// alignment returns the alignment after a style.
func alignment(text string, align fuzzy.Align) fuzzy.Align {
	st := style.NewDefault()
	base := grid.DefaultCell()
	if !st.Parse(&base, text) {
		return align
	}
	switch st.Align {
	case style.AlignLeft:
		return fuzzy.Left
	case style.AlignCentre:
		return fuzzy.Centre
	case style.AlignRight:
		return fuzzy.Right
	case style.AlignAbsoluteCentre:
		return fuzzy.AbsoluteCentre
	}
	return align
}

// compile returns an extended expression, or nil when it is not valid.
func compile(pattern string, ignoreCase bool) *regex.Regexp {
	flags := regex.Extended | regex.UTF8
	if ignoreCase {
		flags |= regex.ICase
	}
	re, err := regex.Compile(pattern, flags)
	if err != nil {
		return nil
	}
	re.Limit(maxSteps)
	return re
}

// maxSteps is the limit of a search with an expression that has a back
// reference. It is about a third of a second. The server does nothing else in
// that time.
const maxSteps = 50_000_000

// substitute replaces each match of a regular expression in a text. A text
// stays as it is when the expression is not valid, or takes too many steps.
func (s *state) substitute(text, pattern, with string, ignoreCase bool) string {
	if text == "" || pattern == "" {
		return text
	}
	re := compile(pattern, ignoreCase)
	if re == nil {
		return text
	}

	f := finder{re: re, text: text, whole: re.Prepare(text), start: strings.Contains(pattern, "^")}
	var out []byte
	start, last := 0, 0
	// After an empty match, the next match can be empty too. C lets an
	// expression that starts with ^ match nothing at the start.
	empty := pattern[0] == '^'
	for start <= len(text) {
		m, err := f.find(start)
		if err != nil {
			s.log("replacing '%s': %s", pattern, err)
			return text
		}
		if m == nil {
			out = append(out, text[last:]...)
			break
		}
		out = append(out, text[last:m[0]]...)
		last = m[1]
		if empty || m[0] != start || m[0] != m[1] {
			out = appendWith(out, with, text, m)
			start = last
			empty = false
			continue
		}
		// The next search starts one byte later and not one character, so an
		// empty match can split a character, as in C.
		start = last + 1
		empty = true
	}
	return string(out)
}

// finder finds the matches of an expression in the parts at the end of a text.
type finder struct {
	re    *regex.Regexp
	text  string
	whole *regex.Input
	// start says that the expression can have a ^.
	start bool
}

// find returns the first match at or after a place, with places in the whole
// text. The text before the place does not count, but only the start of the
// whole text matches ^.
func (f *finder) find(start int) ([]int, error) {
	if start == 0 || !f.start {
		return f.re.FindIn(f.whole, start, len(f.text))
	}
	// The newline takes the place of the start of the text, so that no ^ matches
	// and no word goes on.
	const before = "\n"
	part := f.re.Prepare(before + f.text[start:])
	size := len(before) + len(f.text) - start
	for i := len(before); i <= size; i++ {
		m, err := f.re.MatchAt(part, i, size)
		if err != nil {
			return nil, err
		}
		if m == nil {
			continue
		}
		for j := range m {
			if m[j] >= 0 {
				m[j] += start - len(before)
			}
		}
		return m, nil
	}
	return nil, nil
}

// appendWith adds what replaces a match. \0 to \9 stand for the match and its
// groups. A group that matched nothing leaves the digit.
func appendWith(out []byte, with, text string, m []int) []byte {
	for i := 0; i < len(with); i++ {
		if with[i] == '\\' && i+1 < len(with) {
			i++
			if n := 2 * (int(with[i]) - '0'); n >= 0 && n <= 18 && n+1 < len(m) && m[n] != m[n+1] {
				out = append(out, text[m[n]:m[n+1]]...)
				continue
			}
		}
		out = append(out, with[i])
	}
	return out
}
