package nano

import (
	"fmt"
	"strconv"
	"unicode/utf8"

	"github.com/xo/hail/regex"
)

// This file holds the search, the replace and the move to a line. A search
// finds a text, or with M-R an extended regular expression of POSIX of the
// package regex of hail (W93), on one line at a time. It reads case only
// after M-C, as GNU nano does.

// checkLines is how many lines a search reads between two checks of the
// context, so that a signal ends a search in a large file.
const checkLines = 1024

// searchLabel returns the label of the prompt of a search, with its modes
// and the last text that it searched for.
func (e *editor) searchLabel(what string) string {
	s := what
	if e.matchCase {
		s += " [Case Sensitive]"
	}
	if e.regexp {
		s += " [Regexp]"
	}
	if e.goBack {
		s += " [Backwards]"
	}
	if e.pattern != "" {
		s += " [" + cutWidth(e.pattern, 20) + "]"
	}
	return s + ": "
}

// askPattern asks for the text of a search, and takes the keys that change
// its modes. It returns the text, or the last text when the user types
// none.
func (e *editor) askPattern(what string) (string, bool) {
	toggle := func(p *prompt, k key) bool {
		switch k.name {
		case "M-c":
			e.matchCase = !e.matchCase
		case "M-r":
			e.regexp = !e.regexp
		case "M-b":
			e.goBack = !e.goBack
		default:
			return false
		}
		p.label = e.searchLabel(what)
		return true
	}
	s, ok := e.ask(e.searchLabel(what), "", searchKeys, toggle)
	if !ok {
		return "", false
	}
	if s == "" {
		if e.pattern == "" {
			e.msg = "Cancelled"
			return "", false
		}
		s = e.pattern
	}
	e.pattern = s
	return s, true
}

// compile compiles the text of a search with its modes.
func (e *editor) compile(s string) (*regex.Regexp, error) {
	flags := regex.Extended | regex.UTF8
	if !e.matchCase {
		flags |= regex.ICase
	}
	if !e.regexp {
		flags |= regex.Fixed
	}
	return regex.Compile(s, flags)
}

// search asks for a text and finds it, back when back is true.
func (e *editor) search(back bool) {
	e.goBack = back
	if _, ok := e.askPattern("Search"); !ok {
		return
	}
	e.findAgain(e.goBack)
}

// findAgain finds the last text again, back when back is true.
func (e *editor) findAgain(back bool) {
	if e.pattern == "" {
		e.msg = "No current search pattern"
		return
	}
	re, err := e.compile(e.pattern)
	if err != nil {
		e.msg = fmt.Sprintf("Bad regex %q: %s", e.pattern, err)
		return
	}
	off := e.offset()
	var start int
	var wrapped, ok bool
	if back {
		start, _, wrapped, ok = e.findBack(re, off)
	} else {
		start, _, wrapped, ok = e.findForward(re, off+1, true)
	}
	switch {
	case e.searchErr != nil:
		e.msg = e.searchErr.Error()
		return
	case !ok:
		e.msg = fmt.Sprintf("%q not found", cutWidth(e.pattern, 40))
		return
	case start == off:
		e.msg = "This is the only occurrence"
	case wrapped:
		e.msg = "Search Wrapped"
	}
	e.setOffset(start)
	e.center = true
}

// lineMatches returns the matches of re in the line n, with the offsets
// in the text.
func (e *editor) lineMatches(re *regex.Regexp, n int) [][]int {
	b, _ := e.t.Line(n)
	ms, err := re.FindAll(string(b), -1)
	if err != nil {
		e.searchErr = err
	}
	if len(ms) == 0 {
		return nil
	}
	base := e.t.LineStart(n)
	for _, m := range ms {
		for i := range m {
			if m[i] >= 0 {
				m[i] += base
			}
		}
	}
	return ms
}

// findForward finds the first match of re that starts at the offset from
// or after it. With wrap, it then goes on from the start of the text up
// to from. It returns the match and its groups in m.
func (e *editor) findForward(re *regex.Regexp, from int, wrap bool) (start int, m []int, wrapped, ok bool) {
	e.searchErr = nil
	lines := e.t.Lines()
	from = min(from, e.t.Len()+1)
	first := e.t.LineOf(min(from, e.t.Len()))
	for i := 0; i <= lines; i++ {
		if i%checkLines == checkLines-1 && e.ctx.Err() != nil {
			return 0, nil, false, false
		}
		n := first + i
		if n >= lines {
			if !wrap {
				break
			}
			n -= lines
			wrapped = true
		}
		ms := e.lineMatches(re, n)
		if e.searchErr != nil {
			return 0, nil, false, false
		}
		for _, mm := range ms {
			s := mm[0]
			if !wrapped && s < from || wrapped && n == first && s >= from {
				continue
			}
			return s, mm, wrapped, true
		}
	}
	return 0, nil, false, false
}

// findBack finds the last match of re that starts before the offset from,
// and then goes on from the end of the text.
func (e *editor) findBack(re *regex.Regexp, from int) (start int, m []int, wrapped, ok bool) {
	e.searchErr = nil
	lines := e.t.Lines()
	first := e.t.LineOf(from)
	for i := 0; i <= lines; i++ {
		if i%checkLines == checkLines-1 && e.ctx.Err() != nil {
			return 0, nil, false, false
		}
		n := first - i
		if n < 0 {
			n += lines
			wrapped = true
		}
		ms := e.lineMatches(re, n)
		if e.searchErr != nil {
			return 0, nil, false, false
		}
		for j := len(ms) - 1; j >= 0; j-- {
			s := ms[j][0]
			if !wrapped && s >= from || wrapped && n == first && s < from {
				continue
			}
			return s, ms[j], wrapped, true
		}
	}
	return 0, nil, false, false
}

// replace asks for a text and the text to put in its place, and asks at
// each match from the cursor on whether to replace it.
func (e *editor) replace() {
	if !e.canEdit() {
		return
	}
	e.goBack = false
	pat, ok := e.askPattern("Search (to replace)")
	if !ok {
		return
	}
	with, ok := e.ask("Replace with: ", "", cancelKeys, nil)
	if !ok {
		return
	}
	e.replaceText = with
	re, err := e.compile(pat)
	if err != nil {
		e.msg = fmt.Sprintf("Bad regex %q: %s", pat, err)
		return
	}
	e.mark = -1
	origin := e.offset()
	stop, pos := origin, origin
	wrapped, all := false, false
	count := 0
	defer func() { e.hl = nil }()
	// Each turn moves pos forward or ends, so the bound holds.
	for steps := 0; steps <= 2*e.t.Len()+2; steps++ {
		start, m, w, found := e.findForward(re, pos, !wrapped)
		if !found || e.end != endNone {
			break
		}
		if w {
			wrapped = true
		}
		if wrapped && start >= stop {
			break
		}
		end := m[1]
		if !all {
			e.hl = []int{start, end}
			e.setOffset(start)
			e.center = true
			switch e.askYesNo("Replace this instance?", true) {
			case 'y':
			case 'a':
				all = true
			case 'n':
				pos = next(e, start, end)
				continue
			default:
				e.hl = nil
				e.finishReplace(count)
				return
			}
			e.hl = nil
		}
		line := e.t.Slice(e.t.LineStart(e.t.LineOf(start)), end)
		repl := e.expand(with, m, line, e.t.LineStart(e.t.LineOf(start)))
		if !e.change(start, end-start, repl, false, start+len(repl)) {
			break
		}
		count++
		if wrapped {
			stop += len(repl) - (end - start)
		}
		pos = start + len(repl)
		if end == start {
			pos = next(e, pos, pos)
		}
	}
	e.finishReplace(count)
}

// next returns the offset after a match from start to end that is not
// replaced: its end, or one character after an empty match.
func next(e *editor, start, end int) int {
	if end > start {
		return end
	}
	b := e.t.Slice(start, start+utf8.UTFMax)
	if len(b) == 0 {
		return start + 1
	}
	_, n := utf8.DecodeRune(b)
	return start + n
}

// finishReplace says how many matches a replace replaced.
func (e *editor) finishReplace(count int) {
	if count == 1 {
		e.msg = "Replaced 1 occurrence"
	} else {
		e.msg = fmt.Sprintf("Replaced %d occurrences", count)
	}
	if e.searchErr != nil {
		e.msg += ", and stopped: " + e.searchErr.Error()
	}
}

// expand returns the text with that replaces the match m. With a regular
// expression, \1 to \9 give the groups of the match. line holds the text
// from the offset base to the end of the match.
func (e *editor) expand(with string, m []int, line []byte, base int) []byte {
	if !e.regexp {
		return []byte(with)
	}
	var out []byte
	for i := 0; i < len(with); i++ {
		c := with[i]
		if c == '\\' && i+1 < len(with) && with[i+1] >= '0' && with[i+1] <= '9' {
			g := int(with[i+1] - '0')
			if 2*g+1 < len(m) && m[2*g] >= 0 {
				out = append(out, line[m[2*g]-base:m[2*g+1]-base]...)
			}
			i++
			continue
		}
		out = append(out, c)
	}
	return out
}

// goToPrompt asks for a line and a column, and moves the cursor there.
func (e *editor) goToPrompt() {
	s, ok := e.ask("Enter line number, column number: ", "", cancelKeys, nil)
	if !ok {
		return
	}
	line, col, err := parsePlace(s)
	if err != nil || s == "" {
		e.msg = "Invalid line or column number"
		return
	}
	e.goTo(line, col)
}

// lineCount returns how many lines the bytes b hold, for the messages of a
// read and a write.
func lineCount(b []byte, sep byte) int {
	n := 0
	for _, c := range b {
		if c == sep {
			n++
		}
	}
	if len(b) > 0 && b[len(b)-1] != sep {
		n++
	}
	return n
}

// linesText returns "1 line" or "N lines".
func linesText(n int) string {
	if n == 1 {
		return "1 line"
	}
	return strconv.Itoa(n) + " lines"
}
