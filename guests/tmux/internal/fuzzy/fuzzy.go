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

// This file translates fuzzy.c of tmux (D107).

// Package fuzzy matches a pattern with a text as tmux does in its lists, which
// is close to fzf.
//
// A pattern has groups with | between them, and a group has terms with spaces
// between them. A text matches when all terms of one group match. The
// characters of a term are in the text in the same order, but other characters
// can be between them. Some characters change that:
//
//	'term   the text has the term as it is
//	^term   the text starts with the term
//	term$   the text ends with the term
//	!term   the text does not have the term as it is
//
// The case of ASCII letters matters only when the pattern has a capital
// letter. Styles in the text, such as #[align=right], are not part of it, but an
// alignment moves the text after it.
package fuzzy

import (
	"strings"
	"time"
	"unicode/utf8"

	"github.com/xo/hail/guests/tmux/internal/width"
)

// The parts of a score.
const (
	bonusExact        = 1000
	bonusPrefix       = 200
	bonusSuffix       = 100
	bonusStart        = 12
	bonusBoundary     = 8
	bonusConsecutive  = 6
	penaltyLeadingMax = 10
)

const (
	// timeLimit is the longest time for one match.
	timeLimit = 100 * time.Millisecond
	// checkEvery is how many steps go between two looks at the clock.
	checkEvery = 10000
)

// Align is the part of a line that a text is in.
type Align uint8

// The alignments.
const (
	Left Align = iota
	Centre
	Right
	// AbsoluteCentre is the middle of the line, over the other parts.
	AbsoluteCentre

	alignCount
)

// Matcher holds what a match needs from other parts of tmux. The zero value
// matches with the default widths, and no style changes the alignment.
type Matcher struct {
	// Width returns the width of a character. Without it, the width is the one
	// of the package width, which is right for the default options.
	Width func(r rune) int
	// Style returns the alignment after a style, which is the text between #[
	// and ]. It gets the alignment before the style, and returns that one when
	// the style is not valid or does not name one. The default alignment is
	// Left.
	Style func(style string, align Align) Align
}

// Result is a match.
type Result struct {
	// Columns is true for each column that has a part of a character that
	// matched.
	Columns []bool
	// Score is higher for a better match.
	Score int
}

// Match matches the text, which is drawn in a line of columns columns. It
// returns false when the text does not match, when there are no columns, or when
// the match takes too long. A pattern without a term matches each text.
func (m Matcher) Match(pattern, text string, columns int) (Result, bool) {
	if columns <= 0 {
		return Result{}, false
	}
	if strings.Trim(pattern, " |") == "" {
		return Result{Columns: make([]bool, columns)}, true
	}

	s := state{
		start: time.Now(),
		fold:  !strings.ContainsFunc(pattern, func(r rune) bool { return r >= 'A' && r <= 'Z' }),
	}
	s.scan(m, text)
	if s.stopped {
		return Result{}, false
	}

	s.matched = make([]bool, len(s.chars))
	best := make([]bool, len(s.chars))
	bestScore, found := 0, false
	for group := range strings.SplitSeq(pattern, "|") {
		clear(s.matched)
		score, ok := s.matchGroup(group)
		if s.stopped {
			return Result{}, false
		}
		if ok && (!found || score > bestScore) {
			found = true
			bestScore = score
			copy(best, s.matched)
		}
	}
	if !found {
		return Result{}, false
	}
	return Result{Columns: s.columns(best, columns), Score: max(bestScore, 0)}, true
}

// char is a character that the text shows.
type char struct {
	text  string
	align Align
	width int
	// offset is the column in the part of the alignment.
	offset int
}

type state struct {
	start   time.Time
	steps   int
	stopped bool

	chars  []char
	widths [alignCount]int
	fold   bool

	// term is the characters of the term that is being matched.
	term    []string
	matched []bool
}

// step counts a step. It returns false when the match has taken too long.
func (s *state) step() bool {
	if s.steps++; s.steps%checkEvery == 0 && time.Since(s.start) >= timeLimit {
		s.stopped = true
	}
	return !s.stopped
}

// first returns the first character of s, or its first byte when s does not
// start with a character of UTF-8.
func first(s string) (rune, string) {
	r, n := utf8.DecodeRuneInString(s)
	return r, s[:n]
}

// scan reads the characters of the text, and the alignment of each.
func (s *state) scan(m Matcher, text string) {
	widthOf := m.Width
	if widthOf == nil {
		widthOf = width.Rune
	}
	align := Left
	add := func(text string, width int) {
		s.chars = append(s.chars, char{text, align, width, s.widths[align]})
		s.widths[align] += width
	}
	hashes := func(n int) {
		for range n {
			if !s.step() {
				return
			}
			add("#", 1)
		}
	}

	for text != "" && s.step() {
		if text[0] != '#' {
			r, c := first(text)
			text = text[len(c):]
			switch {
			case len(c) > 1:
				add(c, widthOf(r))
			case c[0] >= ' ' && c[0] < 0x7f:
				add(c, 1)
			}
			continue
		}

		rest := strings.TrimLeft(text, "#")
		n := len(text) - len(rest)
		switch {
		case !strings.HasPrefix(rest, "["):
			// Two of them stand for one.
			hashes((n + 1) / 2)
			text = rest
		case n%2 == 0:
			hashes(n / 2)
			add("[", 1)
			text = rest[1:]
		default:
			hashes(n / 2)
			end := styleEnd(rest[1:])
			if end < 0 {
				return
			}
			if m.Style != nil {
				align = m.Style(rest[1:1+end], align)
			}
			text = rest[1+end+1:]
		}
	}
}

// equal compares two characters. It folds only the case of ASCII.
func (s *state) equal(a, b string) bool {
	if s.fold && len(a) == 1 && len(b) == 1 {
		return lower(a[0]) == lower(b[0])
	}
	return a == b
}

func lower(c byte) byte {
	if c >= 'A' && c <= 'Z' {
		return c + 'a' - 'A'
	}
	return c
}

// afterBoundary reports whether a word can start at the character i.
func (s *state) afterBoundary(i int) bool {
	switch s.chars[i-1].text {
	case " ", "-", "_", "/", ".", ":":
		return true
	}
	return false
}

// term is a part of a pattern between two spaces.
type term struct {
	text                           string
	inverse, exact, prefix, suffix bool
}

// parseTerm reads the characters around a term. It returns false when nothing is
// between them.
func parseTerm(s string) (term, bool) {
	var t term
	s, t.inverse = strings.CutPrefix(s, "!")
	if rest, ok := strings.CutPrefix(s, "'"); ok {
		s, t.exact = rest, true
	} else if rest, ok := strings.CutPrefix(s, "^"); ok {
		s, t.exact, t.prefix = rest, true, true
	}
	if rest, ok := strings.CutSuffix(s, "$"); ok {
		s, t.exact, t.suffix = rest, true, true
	}
	t.exact = t.exact || t.inverse
	t.text = s
	return t, s != ""
}

// matchGroup matches terms that must all match.
func (s *state) matchGroup(group string) (score int, ok bool) {
	for part := range strings.SplitSeq(group, " ") {
		if part == "" {
			continue
		}
		t, valid := parseTerm(part)
		if !valid {
			return 0, false
		}
		value, matched := s.matchTerm(t)
		if s.stopped || matched == t.inverse {
			return 0, false
		}
		if !t.inverse {
			score += value
		}
		ok = true
	}
	return score, ok
}

func (s *state) matchTerm(t term) (score int, ok bool) {
	s.term = s.term[:0]
	for text := t.text; text != ""; {
		// A term that is longer than the text cannot match.
		if len(s.term) == len(s.chars) {
			return 0, false
		}
		_, c := first(text)
		s.term = append(s.term, c)
		text = text[len(c):]
	}
	if t.exact {
		return s.matchExact(t)
	}
	return s.matchFuzzy()
}

// matchFuzzy finds the characters of the term in their order.
func (s *state) matchFuzzy() (score int, ok bool) {
	places := make([]int, len(s.term))
	i := 0
	for n, c := range s.term {
		for i < len(s.chars) && !s.equal(c, s.chars[i].text) {
			if !s.step() {
				return 0, false
			}
			i++
		}
		if i == len(s.chars) {
			return 0, false
		}
		places[n] = i
		i++
	}

	// Going back from the last one gives a shorter match.
	i = places[len(places)-1]
	for n := len(s.term) - 1; n >= 0; n-- {
		for !s.equal(s.term[n], s.chars[i].text) {
			if !s.step() {
				return 0, false
			}
			i--
		}
		places[n] = i
		i--
	}

	for _, p := range places {
		s.matched[p] = true
	}
	return s.scorePlaces(places), true
}

func (s *state) scorePlaces(places []int) int {
	score := s.scoreStart(places[0])
	for i := 1; i < len(places); i++ {
		if places[i] == places[i-1]+1 {
			score += bonusConsecutive
		} else if s.afterBoundary(places[i]) {
			score += bonusBoundary
		}
	}
	span := places[len(places)-1] - places[0] + 1
	return score - (span - len(places))
}

// scoreStart returns the score for a match that starts at the character i.
func (s *state) scoreStart(i int) int {
	switch {
	case i == 0:
		return bonusStart
	case s.afterBoundary(i):
		return bonusBoundary - min(i, penaltyLeadingMax)
	}
	return -min(i, penaltyLeadingMax)
}

// matchExact finds the best place that has all characters of the term together.
func (s *state) matchExact(t term) (score int, ok bool) {
	last := len(s.chars) - len(s.term)
	from, to := 0, last
	if t.prefix {
		to = 0
	}
	if t.suffix {
		from = last
	}

	best := 0
	for i := from; i <= to; i++ {
		if !s.termAt(i) {
			if s.stopped {
				return 0, false
			}
			continue
		}
		if v := s.scoreExact(t, i); !ok || v > score {
			best, score, ok = i, v, true
		}
	}
	if ok && !t.inverse {
		for i := range s.term {
			s.matched[best+i] = true
		}
	}
	return score, ok
}

// termAt reports whether the term is in the text at the character i.
func (s *state) termAt(i int) bool {
	for j, c := range s.term {
		if !s.step() || !s.equal(c, s.chars[i+j].text) {
			return false
		}
	}
	return true
}

func (s *state) scoreExact(t term, i int) int {
	score := bonusExact + len(s.term)*bonusConsecutive + s.scoreStart(i)
	if t.prefix {
		score += bonusPrefix
	}
	if t.suffix {
		score += bonusSuffix
	}
	if !t.prefix && !t.suffix {
		score -= len(s.chars) - (i + len(s.term))
	}
	return score
}

// columns returns the columns of the characters that matched. The layout is the
// one of a line without a list in format-draw.c.
func (s *state) columns(matched []bool, columns int) []bool {
	// What is too wide is cut from the centre, then the right, then the left.
	visible := s.widths
	over := visible[Left] + visible[Centre] + visible[Right] - columns
	for _, a := range [...]Align{Centre, Right, Left} {
		cut := min(max(over, 0), visible[a])
		visible[a] -= cut
		over -= cut
	}
	visible[AbsoluteCentre] = min(visible[AbsoluteCentre], columns)

	// The right part loses its start, and the centre loses both ends.
	left, centre, right := visible[Left], visible[Centre], visible[Right]
	start := [alignCount]int{
		Right:          columns - right,
		Centre:         left + (columns-right-left)/2 - centre/2,
		AbsoluteCentre: (columns - visible[AbsoluteCentre]) / 2,
	}
	skip := [alignCount]int{
		Right:  s.widths[Right] - right,
		Centre: s.widths[Centre]/2 - centre/2,
	}

	out := make([]bool, columns)
	for i, c := range s.chars {
		offset := c.offset - skip[c.align]
		if !matched[i] || offset < 0 || offset >= visible[c.align] {
			continue
		}
		at := start[c.align] + offset
		for j := at; j < min(at+c.width, columns); j++ {
			out[j] = true
		}
	}
	return out
}
