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

// This file translates format_expand1 of format.c of tmux, and what splits the
// text of a format (D107).

package format

import (
	"fmt"
	"strings"
	"time"
)

const (
	// loopLimit is the largest depth of formats in formats.
	loopLimit = 100
	// timeLimit is the longest time for one format.
	timeLimit = 100 * time.Millisecond
	// checkEvery is how many characters go between two looks at the clock.
	checkEvery = 10000

	// maxTimeText is the size of the buffer that C has for a format after
	// strftime.
	maxTimeText = 8192
)

type stateFlags uint8

const (
	// withTime replaces the conversions of strftime.
	withTime stateFlags = 1 << iota
	withoutJobs
	withoutAnimation
)

// state is where the expansion of a format is.
type state struct {
	tree  *Tree
	loop  int
	start time.Time
	flags stateFlags

	// clock is the time that strftime writes. It is zero until a format needs it.
	clock time.Time
}

func (s *state) logging() bool {
	return s.tree.engine.Debug != nil || s.tree.Flags&Verbose != 0
}

func (s *state) log(format string, args ...any) {
	if !s.logging() {
		return
	}
	line := fmt.Sprintf(format, args...)
	if debug := s.tree.engine.Debug; debug != nil {
		debug("format: " + line)
	}
	if s.tree.Print != nil && s.tree.Flags&Verbose != 0 {
		s.tree.Print("#" + strings.Repeat(" ", min(s.loop, 10)) + line)
	}
}

// inTime reports whether there is time left. With steps, it looks at the clock
// only now and then.
func (s *state) inTime(steps *int) bool {
	if steps != nil {
		if *steps++; *steps%checkEvery != 0 {
			return true
		}
	}
	spent := s.tree.engine.now().Sub(s.start)
	if spent < timeLimit {
		return true
	}
	s.log("reached time limit (%d)", spent.Milliseconds())
	return false
}

// at returns the byte of s at i, or 0 after the end.
func at(s string, i int) byte {
	if i < len(s) {
		return s[i]
	}
	return 0
}

// escaped reports whether # before c is an escape.
func escaped(c byte) bool {
	switch c {
	case ',', '#', '{', '}', ':':
		return true
	}
	return false
}

// unescape removes the # before each escaped character outside #{}.
func (s *state) unescape(text string) string {
	out := make([]byte, 0, len(text))
	depth, steps := 0, 0
	for i := 0; i < len(text); i++ {
		if !s.inTime(&steps) {
			return ""
		}
		if text[i] == '#' && at(text, i+1) == '{' {
			depth++
		}
		if depth == 0 && text[i] == '#' && escaped(at(text, i+1)) {
			i++
			out = append(out, text[i])
			continue
		}
		if text[i] == '}' {
			depth--
		}
		out = append(out, text[i])
	}
	return string(out)
}

// strip is unescape for the format of a time. It looks at the character after
// an escape again, and it drops a # at the end, as C does.
func (s *state) strip(text string) string {
	out := make([]byte, 0, len(text))
	depth, steps := 0, 0
	for i := 0; i < len(text); i++ {
		if !s.inTime(&steps) {
			return ""
		}
		c, next := text[i], at(text, i+1)
		if c == '#' && next == '{' {
			depth++
		}
		if c == '#' && (escaped(next) || next == 0) {
			if depth != 0 {
				out = append(out, c)
			}
			continue
		}
		if c == '}' {
			depth--
		}
		out = append(out, c)
	}
	return string(out)
}

// Skip returns the place of the first character of text that is in end, outside
// #{} and not after a #. It returns -1 when there is none.
func Skip(text, end string) int {
	return skip(text, end, nil)
}

func skip(text, end string, inTime func(*int) bool) int {
	depth, steps := 0, 0
	for i := 0; i < len(text); i++ {
		if inTime != nil && !inTime(&steps) {
			return -1
		}
		c := text[i]
		if c == '#' && i+1 < len(text) && escaped(text[i+1]) {
			if text[i+1] == '{' {
				depth++
			}
			i++
			continue
		}
		if c == '}' {
			depth--
		}
		if depth == 0 && strings.IndexByte(end, c) >= 0 {
			return i
		}
	}
	return -1
}

// skip is Skip with the limit of time.
func (s *state) skip(text, end string) int {
	if !s.inTime(nil) {
		return -1
	}
	return skip(text, end, s.inTime)
}

// choose splits a text at its first comma.
func (s *state) choose(text string) (left, right string, ok bool) {
	i := s.skip(text, ",")
	if i < 0 {
		return "", "", false
	}
	return text[:i], text[i+1:], true
}

// chooseExpanded is choose, and expands both sides.
func (s *state) chooseExpanded(text string) (left, right string, ok bool) {
	left, right, ok = s.choose(text)
	if ok {
		left = s.expand(left)
		right = s.expand(right)
	}
	return left, right, ok
}

// alias returns the variable that a letter after # stands for.
func alias(c byte) string {
	switch c {
	case 'D':
		return "pane_id"
	case 'F':
		return "window_flags"
	case 'H':
		return "host"
	case 'I':
		return "window_index"
	case 'P':
		return "pane_index"
	case 'S':
		return "session_name"
	case 'T':
		return "pane_title"
	case 'W':
		return "window_name"
	case 'h':
		return "host_short"
	}
	return ""
}

func (s *state) expand(text string) string {
	text = cut(text)
	if text == "" || !s.inTime(nil) {
		return ""
	}
	if s.loop == loopLimit {
		s.log("reached loop limit (%d)", loopLimit)
		return ""
	}
	s.loop++
	s.log("expanding format: %s", text)

	if s.flags&withTime != 0 && strings.Contains(text, "%") {
		if s.clock.IsZero() {
			s.clock = s.tree.engine.now()
		}
		expanded := timeText(text, s.clock, maxTimeText)
		if expanded == "" {
			// C forgets to go back in depth here, so a format with many such
			// parts reaches the limit of the depth.
			s.log("format is too long")
			return ""
		}
		if expanded != text {
			s.log("after time expanded: %s", expanded)
		}
		text = expanded
	}

	out := s.expandParts(text)
	s.log("result is: %s", out)
	s.loop--
	return string(out)
}

// expandParts expands the parts of a text that start with #. A part that is not
// valid ends the result.
func (s *state) expandParts(text string) []byte {
	out := make([]byte, 0, max(len(text), 64))
	// styleEnd is the place of the ] of the last style. No letter in a style is
	// an alias.
	styleEnd := -1
	for i := 0; i < len(text); {
		if text[i] != '#' {
			n := strings.IndexByte(text[i:], '#')
			if n < 0 {
				n = len(text) - i
			}
			out = append(out, text[i:i+n]...)
			i += n
			continue
		}
		start := i
		if start+1 == len(text) {
			break
		}
		c := text[start+1]
		i += 2

		switch c {
		case '(':
			n := closing(text[i:])
			if n < 0 {
				return out
			}
			out = append(out, s.job(text[i:i+n])...)
			i += n + 1

		case '{':
			n := s.skip(text[start:], "}")
			if n < 0 {
				return out
			}
			key := text[i : start+n]
			s.log("found #{}: %s", key)
			value, ok := s.replace(key)
			if !ok {
				return out
			}
			out = append(out, value...)
			i = start + n + 1

		case '[', '#':
			// A style, also one with more than one # before it, stays for
			// Draw.
			rest := strings.TrimLeft(text[start:], "#")
			n := len(text) - start - len(rest)
			if strings.HasPrefix(rest, "[") {
				styleEnd = s.skip(text[start:], "]")
				if styleEnd >= 0 {
					styleEnd += start
				}
				s.log("found #*%d[", n)
				i = start + n + 1
				out = append(out, text[start:i]...)
				continue
			}
			for range n / 2 {
				out = append(out, '#')
			}
			// An odd # at the end starts a part of its own.
			i = start + n - n%2

		case '}', ',':
			s.log("found #%c", c)
			out = append(out, c)

		default:
			name := ""
			if i > styleEnd {
				name = alias(c)
			}
			if name == "" {
				out = append(out, '#', c)
				continue
			}
			s.log("found #%c: %s", c, name)
			value, ok := s.replace(name)
			if !ok {
				return out
			}
			out = append(out, value...)
		}
	}
	return out
}

// closing returns the place of the ) that ends a command, or -1.
func closing(text string) int {
	depth := 1
	for i := 0; i < len(text); i++ {
		switch text[i] {
		case '(':
			depth++
		case ')':
			if depth--; depth == 0 {
				return i
			}
		}
	}
	return -1
}

// job returns the output of a command.
func (s *state) job(command string) string {
	s.log("found #(): %s", command)
	if s.tree.Jobs == nil || s.tree.Flags&NoJobs != 0 || s.flags&withoutJobs != 0 {
		s.log("#() is disabled")
		return ""
	}
	out := s.tree.Jobs.get(s, command)
	s.log("#() result: %s", out)
	return out
}
