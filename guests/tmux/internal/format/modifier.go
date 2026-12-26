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

// This file translates format_replace of format.c of tmux, and what reads and
// applies the modifiers (D107).

package format

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/xo/hail/guests/tmux/internal/colour"
)

const (
	maxWidth      = 10000
	maxRepeat     = 10000
	maxRepeatSize = 65536
	maxPrecision  = 100
	maxFrameSteps = 100

	// frameTime is the shortest time of a frame of an animation, in
	// milliseconds.
	frameTime = 100
)

// modifier is one modifier with its arguments, such as =/5/... in
// #{=/5/...:pane_title}.
type modifier struct {
	name string
	args []string
}

// has reports whether the first argument has a letter.
func (m *modifier) has(c byte) bool {
	return len(m.args) > 0 && strings.IndexByte(m.args[0], c) >= 0
}

func endsModifier(c byte) bool { return c == ';' || c == ':' }

func isPunct(c byte) bool {
	return c >= '!' && c <= '/' || c >= ':' && c <= '@' || c >= '[' && c <= '`' || c >= '{' && c <= '~'
}

// modifiers reads the modifiers at the start of a key and returns the rest. A
// key whose modifiers are not valid has none, and all of it is the rest.
func (s *state) modifiers(key string) (list []modifier, rest string) {
	i := 0
	for i < len(key) && key[i] != ':' {
		if key[i] == ';' {
			i++
		}
		if i == len(key) {
			break
		}
		c := key[i]

		if strings.IndexByte("labdnwETSWPOVL!<>A", c) >= 0 && endsModifier(at(key, i+1)) {
			list = append(list, modifier{name: key[i : i+1]})
			i++
			continue
		}
		if i+2 < len(key) && endsModifier(key[i+2]) {
			switch key[i : i+2] {
			case "||", "&&", "!!", "!=", "==", "<=", ">=":
				list = append(list, modifier{name: key[i : i+2]})
				i += 2
				continue
			}
		}

		if strings.IndexByte("ImCLNPSOVst=pReqWcA", c) < 0 {
			break
		}
		name := key[i : i+1]
		i++
		if endsModifier(at(key, i)) {
			list = append(list, modifier{name: name})
			continue
		}

		// One argument without a character around it.
		if !isPunct(at(key, i)) || key[i] == '-' {
			n := s.skip(key[i:], ":;")
			if n < 0 {
				return nil, key
			}
			list = append(list, modifier{name, []string{s.expand(s.unescape(key[i : i+n]))}})
			i += n
			continue
		}

		// Arguments with a character of the user between them.
		var args []string
		ends := key[i:i+1] + ";:"
		for {
			if key[i] == ends[0] && endsModifier(at(key, i+1)) {
				i++
				break
			}
			n := s.skip(key[i+1:], ends)
			if n < 0 {
				break
			}
			i++
			args = append(args, s.expand(s.unescape(key[i:i+n])))
			i += n
			if endsModifier(key[i]) {
				break
			}
		}
		list = append(list, modifier{name, args})
	}
	if at(key, i) != ':' {
		return nil, key
	}
	return list, key[i+1:]
}

// action is what the modifiers of a key ask for.
type action struct {
	lookup

	literal, character bool
	width, length      bool
	expand, expandTime bool
	not, isTrue        bool
	repeat             bool

	colour, foreground, background bool
	capability, feature, environ   bool

	animate bool
	steps   int

	// loops says which loops there are. The first one in the order of the
	// constants wins.
	loops     [loopCount]bool
	loopFlags string
	sort      Sort

	windowName, sessionName bool

	compare, search, logic, arithmetic *modifier
	substitute                         []*modifier

	limit  int
	marker string
	pad    int
}

// loop is what a format can walk.
type loop uint8

const (
	loopSessions loop = iota
	loopWindows
	loopPanes
	loopClients
	loopOptions
	loopEnviron

	loopCount
)

// sorted sets the order of a loop from the letters of its first argument. The
// first letter of orders that the argument has wins.
func (a *action) sorted(m *modifier, fallback SortOrder, letters string, orders ...SortOrder) {
	a.sort = Sort{Order: fallback, Reversed: m.has('r')}
	for i, order := range orders {
		if m.has(letters[i]) {
			a.sort.Order = order
			return
		}
	}
}

// add applies one modifier.
func (a *action) add(s *state, m *modifier) {
	hasArg := len(m.args) > 0
	switch m.name {
	case "m", "<", ">", "==", "!=", ">=", "<=":
		a.compare = m
	case "||", "&&":
		a.logic = m
	case "!":
		a.not = true
	case "!!":
		a.isTrue = true
	case "C":
		a.search = m
	case "s":
		if len(m.args) >= 2 {
			a.substitute = append(a.substitute, m)
		}
	case "=":
		if hasArg {
			n, _ := number(m.args[0], -maxWidth, maxWidth)
			a.limit = int(n)
			if len(m.args) >= 2 {
				a.marker = m.args[1]
			}
		}
	case "p":
		if hasArg {
			n, _ := number(m.args[0], -maxWidth, maxWidth)
			a.pad = int(n)
		}
	case "A":
		a.animate = true
		if hasArg {
			n, err := number(m.args[0], 1, maxFrameSteps)
			if err != nil {
				n = 1
			}
			a.steps = int(n)
		}
	case "w":
		a.width = true
	case "e":
		if hasArg && len(m.args) <= 3 {
			a.arithmetic = m
		}
	case "l":
		a.literal = true
	case "a":
		a.character = true
	case "b":
		a.base = true
	case "c":
		a.colour = true
		a.foreground = a.foreground || m.has('f')
		a.background = a.background || m.has('b')
	case "d":
		a.dir = true
	case "n":
		a.length = true
	case "I":
		a.feature = a.feature || m.has('f')
		a.capability = a.capability || m.has('c')
		a.environ = a.environ || m.has('e')
	case "t":
		a.addTime(s, m)
	case "q":
		switch {
		case !hasArg:
			a.quote |= quoteShell
		case m.has('s'):
			a.quote |= quoteSingle
		case m.has('e'), m.has('h'):
			a.quote |= quoteStyle
		case m.has('a'):
			a.quote |= quoteArgument
		}
	case "E":
		a.expand = true
	case "T":
		a.expandTime = true
	case "N":
		if !hasArg || m.has('w') {
			a.windowName = true
		} else if m.has('s') {
			a.sessionName = true
		}
	case "S":
		a.loops[loopSessions] = true
		a.sorted(m, ByIndex, "int", ByIndex, ByName, ByActivity)
	case "W":
		a.loops[loopWindows] = true
		a.sorted(m, ByOrder, "int", ByOrder, ByName, ByActivity)
	case "P":
		a.loops[loopPanes] = true
		a.sorted(m, ByCreation, "iz", ByIndex, ByZ)
	case "L":
		a.loops[loopClients] = true
		a.sorted(m, ByOrder, "int", ByOrder, ByName, ByActivity)
	case "O", "V":
		a.loops[loopOptions] = a.loops[loopOptions] || m.name == "O"
		a.loops[loopEnviron] = a.loops[loopEnviron] || m.name == "V"
		if len(m.args) == 1 {
			a.loopFlags = m.args[0]
		}
	case "R":
		a.repeat = true
	}
}

// addTime applies the modifier t. More than one of them add up, and then a
// relative time wins over a difference, and that one over a pretty time.
func (a *action) addTime(s *state, m *modifier) {
	a.time = true
	form := timeFull
	switch {
	case m.has('p'):
		form = timePretty
	case m.has('r'):
		form = timeRelative
	case m.has('d'):
		form = timeDifference
	case len(m.args) >= 2 && m.has('f'):
		a.timeFormat = s.strip(m.args[1])
		a.hasTimeFormat = true
	}
	rank := [...]int{timeFull: 0, timePretty: 1, timeDifference: 2, timeRelative: 3}
	if rank[form] > rank[a.timeForm] {
		a.timeForm = form
	}
}

// replace returns the value of the text in #{}. It reports false when the text
// is not valid, which ends the whole format.
func (s *state) replace(key string) (string, bool) {
	list, text := s.modifiers(key)
	a := action{steps: 1}
	for i := range list {
		m := &list[i]
		s.log("modifier %d is %s", i, m.name)
		for j, arg := range m.args {
			s.log("modifier %d argument %d: %s", i, j, arg)
		}
		a.add(s, m)
	}

	value, ok := s.evaluate(&a, text)
	if !ok {
		s.log("failed %s", key)
		return "", false
	}
	value = s.finish(&a, value)
	s.log("replaced '%s' with '%s'", key, value)
	return value, true
}

// evaluate returns the value of a text without the changes that finish makes.
func (s *state) evaluate(a *action, text string) (string, bool) {
	switch {
	case a.capability || a.feature || a.environ:
		return s.terminal(a, text), true
	case a.animate:
		value := s.animation(text, a.steps)
		s.log("cycle '%s' is: %s", text, value)
		return value, true
	case a.literal:
		s.log("literal string is '%s'", text)
		return s.unescape(text), true
	case a.character:
		n, err := number(s.expand(text), 32, 126)
		if err != nil {
			return "", true
		}
		return string(rune(n)), true
	case a.colour:
		return s.colour(a, s.expand(text)), true
	}

	for which, wanted := range a.loops {
		if !wanted {
			continue
		}
		switch loop(which) {
		case loopSessions:
			return s.loopObjects(Sessions, a.sort, text)
		case loopWindows:
			return s.loopObjects(Windows, a.sort, text)
		case loopPanes:
			return s.loopObjects(Panes, a.sort, text)
		case loopClients:
			return s.loopObjects(Clients, a.sort, text)
		case loopOptions:
			return s.loopOptions(text, a.loopFlags), true
		default:
			return s.loopEnviron(text, a.loopFlags), true
		}
	}

	switch {
	case a.windowName:
		if _, ok := s.tree.Source.HasWindow(""); !ok {
			s.log("window name but no session")
			return "", false
		}
		found, _ := s.tree.Source.HasWindow(s.expand(text))
		return flag(found), true
	case a.sessionName:
		return flag(s.tree.Source.HasSession(s.expand(text))), true
	case a.search != nil:
		text = s.expand(text)
		pane := s.tree.Source.Pane()
		if pane == nil {
			s.log("search '%s' but no pane", text)
			return "0", true
		}
		s.log("search '%s' pane %%%d", text, pane.ID())
		return strconv.FormatUint(uint64(pane.Search(text, a.search.has('r'), a.search.has('i'))), 10), true
	case a.repeat:
		return s.repeat(text)
	case a.not:
		return flag(!True(s.expand(text))), true
	case a.isTrue:
		return flag(True(s.expand(text))), true
	case a.logic != nil:
		return flag(s.logic(text, a.logic.name)), true
	case a.compare != nil:
		return s.compare(a.compare, text)
	case strings.HasPrefix(text, "?"):
		return s.condition(a, text[1:]), true
	case a.arithmetic != nil:
		return s.arithmetic(a.arithmetic, text), true
	case strings.Contains(text, "#{"):
		s.log("expanding inner format '%s'", text)
		return s.expand(text), true
	}
	value, ok := s.tree.find(text, &a.lookup)
	if !ok {
		s.log("format '%s' not found", text)
		return "", true
	}
	s.log("format '%s' found: %s", text, value)
	return value, true
}

// finish applies the modifiers that change a value, in the order of C.
func (s *state) finish(a *action, value string) string {
	if a.expand {
		value = s.expand(value)
	} else if a.expandTime {
		next := *s
		next.flags |= withTime
		value = next.expand(value)
	}

	for _, m := range a.substitute {
		pattern, with := s.expand(m.args[0]), s.expand(m.args[1])
		value = s.substitute(value, pattern, with, len(m.args) >= 3 && strings.Contains(m.args[2], "i"))
		s.log("substitute '%s' to '%s': %s", pattern, with, value)
	}

	chars := s.tree.engine.Chars
	if a.limit > 0 {
		if short := TrimLeft(chars, value, a.limit); short != value {
			value = short + a.marker
		}
		s.log("applied length limit %d: %s", a.limit, value)
	} else if a.limit < 0 {
		if short := TrimRight(chars, value, -a.limit); short != value {
			value = a.marker + short
		}
		s.log("applied length limit %d: %s", a.limit, value)
	}

	if a.pad > 0 {
		value = chars.PadRight(value, a.pad)
		s.log("applied padding width %d: %s", a.pad, value)
	} else if a.pad < 0 {
		value = chars.PadLeft(value, -a.pad)
		s.log("applied padding width %d: %s", a.pad, value)
	}

	if a.length {
		value = strconv.Itoa(len(value))
		s.log("replacing with length: %s", value)
	}
	if a.width {
		value = strconv.Itoa(Width(chars, value))
		s.log("replacing with width: %s", value)
	}
	return value
}

// terminal returns what the client of the tree says about a name. The last of
// the three questions wins.
func (s *state) terminal(a *action, name string) string {
	term := s.tree.Source.Terminal()
	switch {
	case term == nil:
		return ""
	case a.environ:
		if env := s.tree.Source.Environ(ClientEnviron); env != nil {
			if e, ok := env.Find(name); ok && !e.Cleared {
				return cut(e.Value)
			}
		}
		return ""
	case a.feature:
		return flag(term.HasFeature(name))
	}
	return flag(term.HasCapability(name))
}

// animation returns the frame of now. The frames have commas between them, and
// each stays for steps times 100 milliseconds. Only a status line has
// animations, and the command and the output of a job have none, because the job
// would run again for each frame.
func (s *state) animation(text string, steps int) string {
	if s.tree.Flags&Status == 0 || s.flags&withoutAnimation != 0 || text == "" {
		return ""
	}
	frames := strings.Split(text, ",")
	if len(frames) > 1 && s.tree.Animate != nil {
		s.tree.Animate()
	}
	step := uint64(s.start.UnixMilli()) / uint64(steps*frameTime)
	return frames[step%uint64(len(frames))]
}

// colour returns a colour as six hexadecimal digits, or as the escape sequence
// that selects it.
func (s *state) colour(a *action, name string) string {
	escape := a.foreground || a.background
	if escape && equalFold(name, "none") {
		return "\x1b[0m"
	}
	c, ok := colour.Parse(name)
	if !ok || c == colour.None {
		return ""
	}
	if escape {
		return c.SGR(s.tree.Source.Output(), a.background)
	}
	if c = c.ForceRGB(); c == colour.None {
		return ""
	}
	return fmt.Sprintf("%06x", uint32(c)&0xffffff)
}

// equalFold compares two texts without the case of ASCII letters.
func equalFold(a, b string) bool {
	return len(a) == len(b) && strings.EqualFold(a, b)
}

// repeat returns the left side as often as the right side says.
func (s *state) repeat(text string) (string, bool) {
	left, right, ok := s.chooseExpanded(text)
	if !ok {
		s.log("repeat syntax error: %s", text)
		return "", false
	}
	n, err := number(right, 1, maxRepeat)
	if err != nil {
		return "", true
	}
	if left != "" && int(n) > maxRepeatSize/len(left) {
		s.log("repeat is too long: %s", text)
		return "", true
	}
	return strings.Repeat(left, int(n)), true
}

// logic returns the result of && or || for any number of operands. It expands
// no operand after the one that decides.
func (s *state) logic(text, operator string) bool {
	and := operator == "&&"
	for {
		operand := text
		n := s.skip(text, ",")
		if n >= 0 {
			operand = text[:n]
		}
		value := s.expand(operand)
		s.log("operator %s has operand: %s", operator, value)
		if True(value) != and {
			return !and
		}
		if n < 0 {
			return and
		}
		text = text[n+1:]
	}
}

// compare compares the two sides of a text, byte by byte or with a pattern.
func (s *state) compare(m *modifier, text string) (string, bool) {
	left, right, ok := s.chooseExpanded(text)
	if !ok {
		s.log("compare %s syntax error: %s", m.name, text)
		return "", false
	}
	s.log("compare %s left is: %s", m.name, left)
	s.log("compare %s right is: %s", m.name, right)

	order := strings.Compare(left, right)
	switch m.name {
	case "==":
		return flag(order == 0), true
	case "!=":
		return flag(order != 0), true
	case "<":
		return flag(order < 0), true
	case ">":
		return flag(order > 0), true
	case "<=":
		return flag(order <= 0), true
	case ">=":
		return flag(order >= 0), true
	}
	return s.match(m, left, right), true
}

// condition returns the value after the first condition that is true. Without
// one, it returns the last value if that has no condition before it.
func (s *state) condition(a *action, text string) string {
	rest := text
	for {
		n := s.skip(rest, ",")
		if n < 0 {
			s.log("no condition matched in '%s'; using last arg", text)
			return s.expand(rest)
		}
		condition := rest[:n]
		rest = rest[n+1:]
		s.log("condition is: %s", condition)

		value, ok := s.tree.find(condition, &a.lookup)
		if ok {
			s.log("condition '%s' found: %s", condition, value)
		} else if value = s.expand(condition); value == condition {
			// A name that nothing expands is an unknown variable.
			value = ""
			s.log("condition '%s' not found; assuming false", condition)
		}

		n = s.skip(rest, ",")
		if True(value) {
			s.log("condition '%s' is true", condition)
			if n >= 0 {
				rest = rest[:n]
			}
			return s.expand(rest)
		}
		s.log("condition '%s' is false", condition)
		if n < 0 {
			s.log("no condition matched in '%s'; using empty string", text)
			return ""
		}
		rest = rest[n+1:]
	}
}
