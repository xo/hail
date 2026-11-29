package interp

// This file follows the history expansion of bash, which brush does not
// have: histexpand.c of the history library of readline, and
// bash_history_inhibit_expansion of bashhist.c. A word that starts with !
// names an entry of the history, a word designator picks words of the
// entry, and modifiers change them, as in !!:2 or !cat:$:h. A line that
// starts with ^ is a quick substitution, ^old^new^.

import (
	"strconv"
	"strings"
)

// histExpandError is an error of history expansion, with the text that it
// names, such as "!x" in "!x: event not found".
type histExpandError struct {
	text, msg string
}

// Error returns the message of bash.
func (e *histExpandError) Error() string {
	return e.text + ": " + e.msg
}

// The messages of the errors of history expansion.
const (
	errEventNotFound  = "event not found"
	errBadWordSpec    = "bad word specifier"
	errSubstFailed    = "substitution failed"
	errBadModifier    = "unrecognized history modifier"
	errNoPrevSubst    = "no previous substitution"
	histNoExpandChars = " \t\n\r="
)

// histExpander holds the state of one expansion of a line.
type histExpander struct {
	s *Shell
	// line is the line that expands.
	line string
	// printOnly is set by the modifier :p.
	printOnly bool
}

// ExpandHistory expands the history references of text, such as !!, as bash
// does before it runs a line that the user typed, when set -o histexpand
// is on. It expands each line of text by itself. When a line changes, it
// prints the expanded text on standard error, as bash does. run is false
// when the shell must not run the result: after an error, which it prints,
// and after the modifier :p, which prints the result instead. After :p,
// expanded holds the text that goes into the history.
func (s *Shell) ExpandHistory(text string) (expanded string, run bool) {
	if !s.opts.on("histexpand") || !strings.ContainsAny(text, "!^") {
		return text, true
	}
	lines := strings.SplitAfter(text, "\n")
	var b strings.Builder
	changed, printOnly := false, false
	for _, line := range lines {
		body, nl := strings.CutSuffix(line, "\n")
		out, status, err := s.expandHistoryLine(body)
		if err != nil {
			s.errorf("%s", err.Error())
			return "", false
		}
		if status > 0 {
			changed = true
		}
		if status == 2 {
			printOnly = true
		}
		b.WriteString(out)
		if nl {
			b.WriteByte('\n')
		}
	}
	expanded = b.String()
	if printOnly {
		s.histPrint(expanded)
		return expanded, false
	}
	if changed {
		s.histPrint(expanded)
	}
	return expanded, true
}

// histPrint writes text on standard error, with a new line at its end.
func (s *Shell) histPrint(text string) {
	if !strings.HasSuffix(text, "\n") {
		text += "\n"
	}
	_, _ = s.files.writer(2).Write([]byte(text))
}

// expandHistoryLine expands the history references of one line, as
// history_expand of readline does. The status is 0 when nothing changed, 1
// when the line changed, and 2 when the modifier :p asks to print it and
// not run it.
func (s *Shell) expandHistoryLine(line string) (string, int, error) {
	if line == "" {
		return line, 0, nil
	}
	x := &histExpander{s: s, line: line}
	src := line
	quick := false
	if src[0] == '^' {
		// A quick substitution: ^old^new^ is !!:s^old^new^.
		src = "!!:s" + src
		quick = true
	}
	var b strings.Builder
	changed := quick
	dquote := false
	for i := 0; i < len(src); i++ {
		c := src[i]
		switch {
		case c == '\\' && i+1 < len(src):
			b.WriteByte(c)
			i++
			b.WriteByte(src[i])
			continue
		case c == '\'' && !dquote:
			// Single quotes keep a ! as it is, as bash sets
			// history_quotes_inhibit_expansion.
			end := strings.IndexByte(src[i+1:], '\'')
			if end < 0 {
				b.WriteString(src[i:])
				i = len(src)
				continue
			}
			b.WriteString(src[i : i+end+2])
			i += end + 1
			continue
		case c == '"':
			dquote = !dquote
			b.WriteByte(c)
			continue
		case c != '!':
			b.WriteByte(c)
			continue
		}
		if i+1 >= len(src) || strings.IndexByte(histNoExpandChars, src[i+1]) >= 0 ||
			(dquote && src[i+1] == '"') || s.histInhibit(src, i) {
			b.WriteByte(c)
			continue
		}
		x.line = b.String()
		out, end, err := x.expandOne(src, i, dquote)
		if err != nil {
			return "", 0, err
		}
		b.WriteString(out)
		changed = true
		i = end - 1
	}
	if !changed {
		return line, 0, nil
	}
	if x.printOnly {
		return b.String(), 2, nil
	}
	return b.String(), 1, nil
}

// histInhibit reports whether the ! at i of line is no history reference
// for the shell, as bash_history_inhibit_expansion of bash finds it: the
// ! of a bracket expression, of ${!name}, of $! and of the extglob !(...).
func (s *Shell) histInhibit(line string, i int) bool {
	switch {
	case i > 0 && line[i-1] == '[' && strings.Contains(line[i+1:], "]"):
		return true
	case i > 1 && line[i-1] == '{' && line[i-2] == '$' && strings.Contains(line[i+1:], "}"):
		return true
	case i > 0 && line[i-1] == '$':
		return true
	case s.opts.shopt["extglob"] && i+1 < len(line) && line[i+1] == '(' && strings.Contains(line[i+2:], ")"):
		return true
	}
	return false
}

// expandOne expands the history reference at the ! at start of src. It
// returns the text, and the index after the reference.
func (x *histExpander) expandOne(src string, start int, dquote bool) (string, int, error) {
	event, i, err := x.event(src, start, dquote)
	if err != nil {
		return "", 0, err
	}
	// The word designator.
	wordStart := i
	words, i, hasWords, err := x.wordSpec(src, i, event)
	if err != nil {
		return "", 0, &histExpandError{text: src[wordStart:i], msg: errBadWordSpec}
	}
	text := event
	if hasWords {
		text = words
	}
	// The modifiers.
	modStart := i
	global := false
	for i < len(src) && src[i] == ':' && i+1 < len(src) {
		c := src[i+1]
		if c == 'g' || c == 'a' || c == 'G' {
			global = true
			if i+2 >= len(src) {
				return "", 0, &histExpandError{text: src[modStart : i+2], msg: errBadModifier}
			}
			i++
			c = src[i+1]
			if c != 's' && c != '&' {
				return "", 0, &histExpandError{text: src[modStart : i+2], msg: errBadModifier}
			}
		}
		i += 2
		switch c {
		case 'p':
			x.printOnly = true
		case 't':
			if j := strings.LastIndexByte(text, '/'); j >= 0 {
				text = text[j+1:]
			}
		case 'h':
			if j := strings.LastIndexByte(text, '/'); j >= 0 {
				text = text[:j]
			}
		case 'r':
			if j := strings.LastIndexByte(text, '.'); j >= 0 && j > strings.LastIndexByte(text, '/') {
				text = text[:j]
			}
		case 'e':
			if j := strings.LastIndexByte(text, '.'); j >= 0 && j > strings.LastIndexByte(text, '/') {
				text = text[j:]
			}
		case 'q':
			text = singleQuoteHist(text)
		case 'x':
			text = quoteWordsHist(text)
		case 's', '&':
			var ok bool
			text, i, ok, err = x.substitute(src, i, c, text, global)
			if err != nil {
				return "", 0, err
			}
			if !ok {
				return "", 0, &histExpandError{text: src[modStart:i], msg: errSubstFailed}
			}
		default:
			return "", 0, &histExpandError{text: src[modStart:i], msg: errBadModifier}
		}
	}
	return text, i, nil
}

// event finds the entry that the reference at start of src names: !!, !n,
// !-n, !string, !?string?, !# or a word designator after a bare !. It
// returns the line of the entry, and the index after the event.
func (x *histExpander) event(src string, start int, dquote bool) (string, int, error) {
	s := x.s
	i := start + 1
	entries := s.hist.entries
	last := func() (string, error) {
		if len(entries) == 0 {
			return "", &histExpandError{text: src[start:i], msg: errEventNotFound}
		}
		return entries[len(entries)-1].line, nil
	}
	c := src[i]
	switch {
	case c == '!':
		i++
		line, err := last()
		return line, i, err
	case c == '#':
		i++
		return x.line, i, nil
	case strings.IndexByte(":^$*%-", c) >= 0 && !(c == '-' && i+1 < len(src) && isDigit(src[i+1])):
		// A bare ! before a word designator names the entry before.
		line, err := last()
		return line, i, err
	case c == '-' || isDigit(c):
		neg := c == '-'
		if neg {
			i++
		}
		j := i
		for j < len(src) && isDigit(src[j]) {
			j++
		}
		n, _ := strconv.Atoi(src[i:j])
		i = j
		var idx int
		if neg {
			idx = len(entries) - n
		} else {
			idx = n - s.hist.base
		}
		if idx < 0 || idx >= len(entries) {
			return "", i, &histExpandError{text: src[start:i], msg: errEventNotFound}
		}
		return entries[idx].line, i, nil
	case c == '?':
		i++
		j := i
		for j < len(src) && src[j] != '?' && src[j] != '\n' {
			j++
		}
		needle := src[i:j]
		i = j
		if i < len(src) && src[i] == '?' {
			i++
		}
		for k := len(entries) - 1; k >= 0; k-- {
			if strings.Contains(entries[k].line, needle) {
				return entries[k].line, i, nil
			}
		}
		return "", i, &histExpandError{text: src[start:i], msg: errEventNotFound}
	}
	j := i
	for j < len(src) {
		ch := src[j]
		if ch == ' ' || ch == '\t' || ch == '\n' || ch == ':' || strings.IndexByte(";&()|<>", ch) >= 0 || (dquote && ch == '"') {
			break
		}
		j++
	}
	prefix := src[i:j]
	i = j
	for k := len(entries) - 1; k >= 0; k-- {
		if strings.HasPrefix(entries[k].line, prefix) {
			return entries[k].line, i, nil
		}
	}
	return "", i, &histExpandError{text: src[start:i], msg: errEventNotFound}
}

// isDigit reports whether c is an ASCII digit.
func isDigit(c byte) bool {
	return c >= '0' && c <= '9'
}

// wordSpec reads the word designator at i of src, for the line event. It
// returns the words that it picks, the index after it, and whether there
// was one. An error is a designator that names words that are not there.
func (x *histExpander) wordSpec(src string, i int, event string) (string, int, bool, error) {
	if i >= len(src) {
		return "", i, false, nil
	}
	c := src[i]
	if c == ':' {
		if i+1 >= len(src) || strings.IndexByte("^$*%-0123456789", src[i+1]) < 0 {
			return "", i, false, nil
		}
		i++
		c = src[i]
	} else if strings.IndexByte("^$*%", c) < 0 && !(c == '-' && i+1 < len(src)) {
		return "", i, false, nil
	}
	words := histTokenize(event)
	lastWord := len(words) - 1
	first, lastIdx := -1, -1
	switch {
	case c == '%':
		// The word that the last !?string? search matched is not kept.
		i++
		return "", i, true, &histExpandError{msg: errBadWordSpec}
	case c == '*':
		i++
		if lastWord < 1 {
			return "", i, true, nil
		}
		return strings.Join(words[1:], " "), i, true, nil
	case c == '^':
		first = 1
		i++
	case c == '$':
		first = lastWord
		i++
	case isDigit(c):
		j := i
		for j < len(src) && isDigit(src[j]) {
			j++
		}
		first, _ = strconv.Atoi(src[i:j])
		i = j
	case c == '-':
		first = 0
	}
	lastIdx = first
	if i < len(src) && src[i] == '*' {
		i++
		lastIdx = lastWord
		if first > lastWord {
			return "", i, true, nil
		}
	} else if i < len(src) && src[i] == '-' {
		i++
		switch {
		case i < len(src) && src[i] == '$':
			lastIdx = lastWord
			i++
		case i < len(src) && src[i] == '^':
			lastIdx = 1
			i++
		case i < len(src) && isDigit(src[i]):
			j := i
			for j < len(src) && isDigit(src[j]) {
				j++
			}
			lastIdx, _ = strconv.Atoi(src[i:j])
			i = j
		default:
			lastIdx = lastWord - 1
		}
	}
	if first < 0 || first > lastWord || lastIdx > lastWord || lastIdx < first {
		return "", i, true, &histExpandError{msg: errBadWordSpec}
	}
	return strings.Join(words[first:lastIdx+1], " "), i, true, nil
}

// substitute reads the substitution :s/old/new/ or :& at i of src, after
// the s or the &, and applies it to text. It reports whether old was found.
func (x *histExpander) substitute(src string, i int, c byte, text string, global bool) (string, int, bool, error) {
	h := x.s.hist
	var old, repl string
	if c == 's' {
		if i >= len(src) {
			return "", i, false, &histExpandError{text: src[i-2 : i], msg: errSubstFailed}
		}
		delim := src[i]
		i++
		old, i = readSubstPart(src, i, delim, false)
		repl, i = readSubstPart(src, i, delim, true)
		if old == "" {
			old = h.substOld
			if old == "" {
				return "", i, false, &histExpandError{text: src[:i], msg: errNoPrevSubst}
			}
		}
		h.substOld, h.substNew = old, repl
	} else {
		old, repl = h.substOld, h.substNew
		if old == "" {
			return "", i, false, &histExpandError{text: src[:i], msg: errNoPrevSubst}
		}
	}
	newText := expandAmp(repl, old)
	if !strings.Contains(text, old) {
		return text, i, false, nil
	}
	if global {
		return strings.ReplaceAll(text, old, newText), i, true, nil
	}
	return strings.Replace(text, old, newText, 1), i, true, nil
}

// readSubstPart reads one part of a substitution up to delim, which a
// backslash escapes. In the new text, an escaped & stays a plain &, which
// expandAmp keeps. It returns the part and the index after the delimiter.
func readSubstPart(src string, i int, delim byte, repl bool) (string, int) {
	var b strings.Builder
	for i < len(src) && src[i] != delim {
		if src[i] == '\\' && i+1 < len(src) && (src[i+1] == delim || src[i+1] == '&' && repl || src[i+1] == '\\') {
			if src[i+1] == '&' {
				b.WriteString("\x00&")
			} else {
				b.WriteByte(src[i+1])
			}
			i += 2
			continue
		}
		b.WriteByte(src[i])
		i++
	}
	if i < len(src) {
		i++
	}
	return b.String(), i
}

// expandAmp replaces each & of repl with old. A & that a backslash escaped
// is a plain &.
func expandAmp(repl, old string) string {
	var b strings.Builder
	for i := 0; i < len(repl); i++ {
		switch {
		case repl[i] == '\x00' && i+1 < len(repl) && repl[i+1] == '&':
			b.WriteByte('&')
			i++
		case repl[i] == '&':
			b.WriteString(old)
		default:
			b.WriteByte(repl[i])
		}
	}
	return b.String()
}

// singleQuoteHist quotes s for :q, in single quotes.
func singleQuoteHist(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// quoteWordsHist quotes each word of s for :x, split at blanks and new
// lines.
func quoteWordsHist(s string) string {
	var b strings.Builder
	start := 0
	for i := 0; i <= len(s); i++ {
		if i == len(s) || s[i] == ' ' || s[i] == '\t' || s[i] == '\n' {
			b.WriteString(singleQuoteHist(s[start:i]))
			if i < len(s) {
				b.WriteByte(s[i])
			}
			start = i + 1
		}
	}
	return b.String()
}

// histTokenize splits line into words as history_tokenize of readline
// does: at blanks, with quotes kept in their word, and with the operators
// of the shell as words of their own.
func histTokenize(line string) []string {
	var words []string
	i := 0
	for i < len(line) {
		for i < len(line) && (line[i] == ' ' || line[i] == '\t' || line[i] == '\n') {
			i++
		}
		if i >= len(line) {
			break
		}
		start := i
		// A number before < or > is the descriptor of a redirection, as
		// in 2>&1.
		if isDigit(line[i]) {
			j := i
			for j < len(line) && isDigit(line[j]) {
				j++
			}
			if j < len(line) && (line[j] == '<' || line[j] == '>') {
				i = j
			}
		}
		c := line[i]
		if strings.IndexByte("()\n", c) >= 0 && i == start {
			words = append(words, line[i:i+1])
			i++
			continue
		}
		if strings.IndexByte("<>;&|", c) >= 0 {
			i++
			if i < len(line) {
				n := line[i]
				switch {
				case n == c:
					i++
					if c == '<' && i < len(line) && line[i] == '-' {
						i++
					}
				case n == '&' && (c == '<' || c == '>'):
					i++
					for i < len(line) && isDigit(line[i]) {
						i++
					}
					if i < len(line) && line[i] == '-' {
						i++
					}
				case n == '>' && c == '&':
					i++
				case n == '|' && c == '>':
					i++
				}
			}
			words = append(words, line[start:i])
			continue
		}
		var quote byte
		for i < len(line) {
			c := line[i]
			if quote != 0 {
				if c == '\\' && quote != '\'' && i+1 < len(line) {
					i += 2
					continue
				}
				if c == quote {
					quote = 0
				}
				i++
				continue
			}
			if c == '\\' && i+1 < len(line) {
				i += 2
				continue
			}
			if c == '\'' || c == '"' || c == '`' {
				quote = c
				i++
				continue
			}
			if c == ' ' || c == '\t' || c == '\n' || strings.IndexByte("()<>;&|", c) >= 0 {
				break
			}
			i++
		}
		words = append(words, line[start:i])
	}
	return words
}
