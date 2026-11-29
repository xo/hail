package interp

// This file follows the history expansion of bash, which brush does not
// have: histexpand.c of the history library of readline, and
// bash_history_inhibit_expansion of bashhist.c. A word that starts with !
// names an entry of the history, a word designator picks words of the
// entry, and modifiers change them, as in !!:2 or !cat:$:h. A line that
// starts with ^ is a quick substitution, ^old^new^.

import (
	"bytes"
	"io"
	"math"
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
	errEventNotFound = "event not found"
	errBadWordSpec   = "bad word specifier"
	errSubstFailed   = "substitution failed"
	errBadModifier   = "unrecognized history modifier"
	errNoPrevSubst   = "no previous substitution"
)

// The sets of characters of history expansion, as bash and readline set
// them. A ! before a character of histNoExpandChars is no reference.
// histWordDelims ends a word, and histQuoteChars start a quoted part of
// one. histEventDelims end the text of an event that is searched for.
const (
	histNoExpandChars = " \t\n\r=;&|()<>"
	histWordDelims    = " \t\n;&()|<>"
	histQuoteChars    = "\"'`"
	histEventDelims   = "^$*%-"
	histSearchDelims  = ";&()|<>"
)

// histExpander holds the state of one expansion of a line.
type histExpander struct {
	s *Shell
	// exp is the character that starts a reference, ! by default, and
	// comment the one that starts a comment, # by default.
	exp, comment byte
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
	return s.expandHistory(text, 0)
}

// expandHistory is ExpandHistory for text that starts inside the quote
// quote, a ' or a ", or 0 for none, as history_quoting_state of readline.
func (s *Shell) expandHistory(text string, quote byte) (expanded string, run bool) {
	exp, sub, _ := s.histChars()
	if !s.opts.on("histexpand") || exp == 0 || !strings.ContainsAny(text, string([]byte{exp, sub})) {
		return text, true
	}
	lines := strings.SplitAfter(text, "\n")
	var b strings.Builder
	changed, printOnly := false, false
	for _, line := range lines {
		body, nl := strings.CutSuffix(line, "\n")
		out, status, err := s.expandHistoryQuoted(body, quote)
		quote = 0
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

// histChars returns the characters of history expansion that histchars
// sets: the one that starts a reference, the one of a quick substitution,
// and the one that starts a comment, as sv_histchars of bash. A histchars
// that is not set gives !, ^ and #.
func (s *Shell) histChars() (exp, sub, comment byte) {
	v, ok := s.vars.get("histchars")
	if !ok {
		return '!', '^', '#'
	}
	exp, sub, comment = 0, '^', '#'
	if len(v) > 0 {
		exp = v[0]
	}
	if len(v) > 1 {
		sub = v[1]
	}
	if len(v) > 2 {
		comment = v[2]
	}
	return exp, sub, comment
}

// histReader expands the history references of each line of the program of
// a shell that is not interactive, as shell_getc of bash does with set -o
// history and set -H on. It reads one line of its input at a time, and no
// byte past the new line, so that a command that reads the same input finds
// the rest. The reader drops a line with an error of expansion, or with the
// modifier :p.
type histReader struct {
	s *Shell
	r io.Reader
	// line counts the lines that the reader gave.
	line int
	// out holds the rest of the line to give.
	out []byte
	// midLine is true when the reader gave part of a line without a look
	// at it, and must give the rest of it the same way.
	midLine bool
	// cmd holds the lines of the command that the shell reads now, which
	// tell whether the next line is in a quote or a here-document.
	cmd []byte
	one [1]byte
}

// commandRead tells h that the shell read a whole command, so that the
// next line starts a new one.
func (h *histReader) commandRead() {
	h.cmd = h.cmd[:0]
}

// Read gives the next bytes of the program.
func (h *histReader) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	if len(h.out) == 0 && (h.midLine || !h.s.opts.on("histexpand") || !h.s.recordsHistory()) {
		n, err := h.r.Read(p)
		if n > 0 {
			h.midLine = p[n-1] != '\n'
			h.line += bytes.Count(p[:n], []byte{'\n'})
		}
		return n, err
	}
	for len(h.out) == 0 {
		line, err := h.readLine()
		if len(line) == 0 {
			return 0, err
		}
		h.out = h.expand(line)
	}
	n := copy(p, h.out)
	h.out = h.out[n:]
	return n, nil
}

// readLine reads one line of the input, with its new line when it has one.
func (h *histReader) readLine() ([]byte, error) {
	var line []byte
	for {
		n, err := h.r.Read(h.one[:])
		if n == 1 {
			line = append(line, h.one[0])
			if h.one[0] == '\n' {
				return line, nil
			}
		}
		if err != nil {
			return line, err
		}
	}
}

// expand returns line with its history references expanded. It prints
// the expanded line, or the error, on standard error.
func (h *histReader) expand(line []byte) []byte {
	h.line++
	s := h.s
	var quote byte
	if len(h.cmd) > 0 {
		// bash reads the body of a here-document with no expansion, and
		// a line in a quote starts in that quote.
		st := lineState(string(h.cmd), s.parserOptions())
		if st.heredoc {
			h.cmd = append(h.cmd, line...)
			return line
		}
		if st.quote == '\'' || st.quote == '"' {
			quote = st.quote
		}
	}
	saved := s.line
	s.line = h.line
	expanded, run := s.expandHistory(string(line), quote)
	s.line = saved
	if run {
		h.cmd = append(h.cmd, expanded...)
	}
	if !run {
		// bash adds the line of :p to the history. It drops the line, and
		// does not count it in the numbers of the lines.
		if body := strings.TrimSuffix(expanded, "\n"); body != "" {
			s.recordLines([]string{body})
		}
		h.line--
		return nil
	}
	return []byte(expanded)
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
	return s.expandHistoryQuoted(line, 0)
}

// expandHistoryQuoted is expandHistoryLine for a line that starts inside
// the quote quote, a ' or a ", or 0 for none. Inside a ' the line expands
// only after the quote ends.
func (s *Shell) expandHistoryQuoted(line string, quote byte) (string, int, error) {
	exp, sub, comment := s.histChars()
	if line == "" || exp == 0 {
		return line, 0, nil
	}
	x := &histExpander{s: s, exp: exp, comment: comment}
	src := line
	if quote != '\'' && line[0] == sub {
		// A quick substitution: ^old^new^ is !!:s^old^new^.
		src = string([]byte{exp, exp}) + ":s" + line
	} else if !s.histExpands(line, quote, exp, comment) {
		return line, 0, nil
	}
	var b strings.Builder
	dquote := quote == '"'
	i := 0
	if quote == '\'' {
		i = histSingleQuoted(src, 0, false)
		if i < len(src) {
			i++
		}
		b.WriteString(src[:i])
	}
	modified := false
	for ; i < len(src); i++ {
		c := src[i]
		switch {
		case c == exp:
			var next byte
			if i+1 < len(src) {
				next = src[i+1]
			}
			if next == 0 || strings.IndexByte(histNoExpandChars, next) >= 0 || dquote && next == '"' {
				b.WriteByte(c)
				continue
			}
			// bash decides on the text expanded so far, with the ! and the
			// character after it.
			if s.histInhibit(b.String()+string([]byte{c, next}), b.Len(), quote) {
				b.WriteByte(c)
				continue
			}
			var qc byte
			if dquote {
				qc = '"'
			}
			out, end, err := x.expandOne(src, i, qc, b.String())
			if err != nil {
				return "", 0, err
			}
			modified = true
			b.WriteString(out)
			i = end - 1
		case c == comment:
			if !dquote && (i == 0 || strings.IndexByte(histWordDelims, src[i-1]) >= 0) {
				b.WriteString(src[i:])
				i = len(src)
				continue
			}
			b.WriteByte(c)
		case c == '\\':
			b.WriteByte(c)
			if i+1 < len(src) {
				i++
				b.WriteByte(src[i])
			}
		case c == '"':
			dquote = !dquote
			b.WriteByte(c)
		case c == '\'' && !dquote:
			start := i
			i = histSingleQuoted(src, i+1, i > 0 && src[i-1] == '$')
			b.WriteString(src[start:min(i+1, len(src))])
		default:
			b.WriteByte(c)
		}
	}
	if !modified {
		return line, 0, nil
	}
	if x.printOnly {
		return b.String(), 2, nil
	}
	return b.String(), 1, nil
}

// histExpands reports whether line holds a history reference that expands,
// as the first pass of history_expand of readline finds it.
func (s *Shell) histExpands(line string, quote, exp, comment byte) bool {
	dquote := quote == '"'
	i := 0
	if quote == '\'' {
		i = histSingleQuoted(line, 0, false)
		if i < len(line) {
			i++
		}
	}
	for ; i < len(line); i++ {
		c := line[i]
		var next byte
		if i+1 < len(line) {
			next = line[i+1]
		}
		switch {
		case c == comment && !dquote && (i == 0 || strings.IndexByte(histWordDelims, line[i-1]) >= 0):
			return false
		case c == exp:
			if next == 0 || strings.IndexByte(histNoExpandChars, next) >= 0 || dquote && next == '"' ||
				s.histInhibit(line, i, quote) {
				continue
			}
			return true
		case dquote && c == '\\' && next == '"':
			i++
		case c == '"':
			dquote = !dquote
		case !dquote && c == '\'':
			i = histSingleQuoted(line, i+1, i > 0 && line[i-1] == '$')
			if i >= len(line) {
				return false
			}
		case c == '\\' && (next == '\'' || next == exp):
			i++
		}
	}
	return false
}

// histSingleQuoted returns the index of the ' that ends the quoted text
// that starts at i of s, or len(s) when no ' ends it. With dollar, the
// text is of $'...', where a backslash escapes the next character.
func histSingleQuoted(s string, i int, dollar bool) int {
	for ; i < len(s) && s[i] != '\''; i++ {
		if dollar && s[i] == '\\' && i+1 < len(s) {
			i++
		}
	}
	return i
}

// histInhibit reports whether the ! at i of line is no history reference
// for the shell, as bash_history_inhibit_expansion of bash finds it: the
// ! of a bracket expression, of ${!name}, of $! and of the extglob !(...),
// and a ! that a quote or a command substitution hides. quote is the quote
// that the line starts in.
func (s *Shell) histInhibit(line string, i int, quote byte) bool {
	switch {
	case i > 0 && line[i-1] == '[' && strings.IndexByte(line[i+1:], ']') >= 0:
		return true
	case i > 1 && line[i-1] == '{' && line[i-2] == '$' && strings.IndexByte(line[i+1:], '}') >= 0:
		return true
	case i > 1 && line[i-1] == '$':
		return true
	case s.opts.shopt["extglob"] && i > 1 && i+1 < len(line) && line[i+1] == '(' && strings.IndexByte(line[i+2:], ')') >= 0:
		return true
	}
	start := 0
	if quote == '\'' {
		start = strings.IndexByte(line, '\'')
		if start < 0 || start >= i {
			return true
		}
		start++
	}
	posix := s.opts.on("posix")
	t := histSkip(line, start, line[i], posix)
	if t <= 0 {
		return false
	}
	for t < i {
		t = histSkip(line, t+1, line[i], posix)
		if t <= 0 {
			return false
		}
	}
	return t > i
}

// histSkip returns the index of the next exp in s from start that no quote
// and no command substitution hides, or len(s) when there is none, as
// skip_to_histexp of bash does. In POSIX mode, double quotes hide it too.
func histSkip(s string, start int, exp byte, posix bool) int {
	var passNext, backq, dquote, oldDquote bool
	comsub := 0
	i := start
	for i < len(s) {
		c := s[i]
		switch {
		case passNext:
			passNext = false
			i++
		case c == '\\':
			passNext = true
			i++
		case backq && c == '`':
			backq = false
			dquote = oldDquote
			i++
		case c == '`':
			backq = true
			oldDquote, dquote = dquote, false
			i++
		case dquote && c == exp && i+1 < len(s) && s[i+1] == '"':
			i++
		case c == exp:
			return i
		case dquote && c == '\'':
			i++
		case c == '\'':
			i = histSingleQuoted(s, i+1, false)
			if i < len(s) {
				i++
			}
		case !posix && c == '"':
			dquote = !dquote
			i++
		case c == '"':
			i = histSkipDouble(s, i+1)
		case (c == '$' || c == '<' || c == '>') && i+1 < len(s) && s[i+1] == '(' && (i+2 >= len(s) || s[i+2] != '('):
			if i+2 >= len(s) {
				return i + 2
			}
			i += 2
			comsub++
			oldDquote, dquote = dquote, false
		case comsub > 0 && c == ')':
			comsub--
			dquote = oldDquote
			i++
		default:
			i++
		}
	}
	return i
}

// histSkipDouble returns the index after the " that ends the double-quoted
// text that starts at i of s, or len(s), as skip_double_quoted of bash. A
// command substitution, a parameter expansion and a backquote inside it
// can hold quotes of their own.
func histSkipDouble(s string, i int) int {
	backq := false
	for i < len(s) {
		c := s[i]
		switch {
		case c == '\\':
			i += 2
			continue
		case backq:
			backq = c != '`'
		case c == '`':
			backq = true
		case c == '$' && i+1 < len(s) && (s[i+1] == '(' || s[i+1] == '{'):
			open, close := s[i+1], byte(')')
			if open == '{' {
				close = '}'
			}
			depth := 1
			i += 2
			for i < len(s) && depth > 0 {
				switch s[i] {
				case '\\':
					i++
				case open:
					depth++
				case close:
					depth--
				}
				i++
			}
			continue
		case c == '"':
			return i + 1
		}
		i++
	}
	return len(s)
}

// expandOne expands the history reference at the ! at start of src, as
// history_expand_internal of readline does. qc is a quote that ends the
// text of an event that is searched for. current is the line expanded so
// far, for !#. It returns the text, and the index after the reference.
func (x *histExpander) expandOne(src string, start int, qc byte, current string) (string, int, error) {
	s := x.s
	i := start
	var event string
	ok := true
	switch {
	case i+1 < len(src) && strings.IndexByte(":$*%^", src[i+1]) >= 0:
		// A bare ! before a word designator names the entry before.
		i++
		event, ok = s.histLast()
	case i+1 < len(src) && src[i+1] == '#':
		i += 2
		event = current
	default:
		event, i, ok = x.event(src, i, qc)
	}
	if !ok {
		return "", 0, histError(src, start, i, errEventNotFound)
	}
	wordStart := i
	words, i, found, err := x.wordSpec(src, i, event)
	if err != nil {
		return "", 0, histError(src, wordStart, i, errBadWordSpec)
	}
	text := event
	if found {
		text = words
	}
	return x.modifiers(src, i, text)
}

// histLast returns the newest entry of the history.
func (s *Shell) histLast() (string, bool) {
	entries := s.hist.entries
	if len(entries) == 0 {
		return "", false
	}
	return entries[len(entries)-1].line, true
}

// histError returns the error msg about the text from start to end of s,
// as hist_error of readline.
func histError(s string, start, end int, msg string) error {
	text := ""
	if start < len(s) {
		text = s[start:min(end, len(s))]
	}
	return &histExpandError{text: text, msg: msg}
}

// event finds the entry that the reference at start of src names, as
// get_history_event of readline does: !!, !n, !-n, !text or !?text?. It
// returns the line of the entry, the index after the event, and whether
// the entry was found.
func (x *histExpander) event(src string, start int, qc byte) (string, int, bool) {
	s := x.s
	h := s.hist
	entries := h.entries
	at := func(i int) byte {
		if i < len(src) {
			return src[i]
		}
		return 0
	}
	i := start + 1
	if at(i) == x.exp {
		line, ok := s.histLast()
		return line, i + 1, ok
	}
	neg := false
	if at(i) == '-' && isDigit(at(i+1)) {
		neg = true
		i++
	}
	if isDigit(at(i)) {
		n := 0
		for isDigit(at(i)) {
			// The number stops growing at the largest int of 32 bits,
			// which no history holds, so that it does not overflow.
			if n < math.MaxInt32/10 {
				n = n*10 + int(at(i)-'0')
			} else {
				n = math.MaxInt32
			}
			i++
		}
		idx := n - h.base
		if neg {
			idx = len(entries) - n
		}
		if idx < 0 || idx >= len(entries) {
			return "", i, false
		}
		return entries[idx].line, i, true
	}
	substring := false
	if at(i) == '?' {
		substring = true
		i++
	}
	from := i
	for ; i < len(src); i++ {
		c := src[i]
		if c == '\n' || substring && c == '?' {
			break
		}
		if !substring && (c == ' ' || c == '\t' || c == ':' ||
			i > from && c == '-' ||
			c != '-' && strings.IndexByte(histEventDelims, c) >= 0 ||
			strings.IndexByte(histSearchDelims, c) >= 0 ||
			qc != 0 && c == qc) {
			break
		}
	}
	text := src[from:i]
	if substring && at(i) == '?' {
		i++
	}
	if text == "" && substring {
		if h.searchString == "" {
			return "", i, false
		}
		text = h.searchString
	}
	for k := len(entries) - 1; k >= 0; k-- {
		line := entries[k].line
		if !substring {
			if strings.HasPrefix(line, text) {
				return line, i, true
			}
			continue
		}
		if j := strings.LastIndex(line, text); j >= 0 {
			h.searchString = text
			h.searchMatch = histFindWord(line, j, x.comment)
			return line, i, true
		}
	}
	return "", i, false
}

// isDigit reports whether c is an ASCII digit.
func isDigit(c byte) bool {
	return c >= '0' && c <= '9'
}

// histDollar stands for $, the last word, in a range of words, as readline
// uses the character '$' itself.
const histDollar = '$'

// wordSpec reads the word designator at i of src, for the line event, as
// get_history_word_specifier of readline does. It returns the words that
// it picks, the index after it, and whether there was one. An error is a
// designator that names words that are not there.
func (x *histExpander) wordSpec(src string, i int, event string) (string, int, bool, error) {
	h := x.s.hist
	at := func(i int) byte {
		if i < len(src) {
			return src[i]
		}
		return 0
	}
	start := i
	colon := false
	if at(i) == ':' {
		i++
		colon = true
	}
	switch at(i) {
	case '%':
		return h.searchMatch, i + 1, true, nil
	case '*':
		words, _ := histArgs(1, histDollar, event, x.comment)
		return words, i + 1, true, nil
	case '$':
		words, ok := histArgs(histDollar, histDollar, event, x.comment)
		return words, i + 1, ok, nil
	}
	var first int
	switch c := at(i); {
	case c == '-':
		first = 0
	case c == '^':
		first = 1
		i++
	case isDigit(c) && colon:
		for isDigit(at(i)) {
			first = min(first*10+int(at(i)-'0'), 1<<20)
			i++
		}
	default:
		return "", start, false, nil
	}
	var last int
	switch c := at(i); {
	case c == '^':
		last = 1
		i++
	case c == '*':
		last = histDollar
		i++
	case c != '-':
		last = first
	default:
		i++
		switch c := at(i); {
		case isDigit(c):
			for isDigit(at(i)) {
				last = min(last*10+int(at(i)-'0'), 1<<20)
				i++
			}
		case c == '$':
			last = histDollar
			i++
		case c == '^':
			last = 1
			i++
		default:
			// x- is x-$ without the last word.
			last = -1
		}
	}
	if last >= first || last == histDollar || last < 0 {
		if words, ok := histArgs(first, last, event, x.comment); ok {
			return words, i, true, nil
		}
	}
	return "", i, true, &histExpandError{msg: errBadWordSpec}
}

// histArgs returns the words from first to last of line, joined by
// blanks, as history_arg_extract of readline does. A negative number
// counts from the end, and histDollar is the last word. It reports false
// when the words are not there. comment starts a comment.
func histArgs(first, last int, line string, comment byte) (string, bool) {
	words := histTokenize(line, comment, -1, nil)
	if words == nil {
		return "", false
	}
	n := len(words)
	if last < 0 {
		last = n + last - 1
	}
	if first < 0 {
		first = n + first - 1
	}
	if last == histDollar {
		last = n - 1
	}
	if first == histDollar {
		first = n - 1
	}
	last++
	if first >= n || last > n || first < 0 || last < 0 || first > last {
		return "", false
	}
	return strings.Join(words[first:last], " "), true
}

// modifiers applies the modifiers at i of src, such as :h and :s/old/new/,
// to text, as history_expand_internal of readline does. It returns the
// text and the index after the modifiers.
func (x *histExpander) modifiers(src string, i int, text string) (string, int, error) {
	h := x.s.hist
	at := func(i int) byte {
		if i < len(src) {
			return src[i]
		}
		return 0
	}
	start := i
	var global, byWords bool
	var quotes byte
	for at(i) == ':' {
		c := at(i + 1)
		switch c {
		case 'g', 'a':
			global = true
			i++
			c = at(i + 1)
		case 'G':
			byWords = true
			i++
			c = at(i + 1)
		}
		switch c {
		case 'q', 'x':
			quotes = c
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
			if j := strings.LastIndexByte(text, '.'); j >= 0 {
				text = text[:j]
			}
		case 'e':
			if j := strings.LastIndexByte(text, '.'); j >= 0 {
				text = text[j:]
			}
		case 's', '&':
			if c == 's' {
				if i+2 >= len(src) {
					// readline ignores an :s with no delimiter.
					break
				}
				delim := src[i+2]
				i += 3
				old, ok := histSubstPart(src, &i, delim, false)
				switch {
				case ok:
					h.substOld = old
				case h.substOld == "":
					h.substOld = h.searchString
				}
				h.substNew, _ = histSubstPart(src, &i, delim, true)
				if h.substOld != "" && strings.IndexByte(h.substNew, '&') >= 0 {
					h.substNew = histAmp(h.substNew, h.substOld)
				}
			} else {
				i += 2
			}
			if h.substOld == "" {
				return "", 0, histError(src, start, i, errNoPrevSubst)
			}
			var done bool
			text, done = histReplace(text, h.substOld, h.substNew, global, byWords)
			if !done {
				return "", 0, histError(src, start, i, errSubstFailed)
			}
			global = false
			continue
		default:
			return "", 0, histError(src, i+1, i+2, errBadModifier)
		}
		i += 2
	}
	switch quotes {
	case 'q':
		text = singleQuoteHist(text)
	case 'x':
		text = quoteBreaks(text)
	}
	return text, i, nil
}

// histSubstPart reads one part of a substitution at *i of src, up to
// delim, which a backslash escapes, as get_subst_pattern of readline. It
// moves *i past the delimiter. An empty old text is no text, and ok is
// false for it.
func histSubstPart(src string, i *int, delim byte, repl bool) (string, bool) {
	var b strings.Builder
	j := *i
	for j < len(src) && src[j] != delim {
		if src[j] == '\\' && j+1 < len(src) && src[j+1] == delim {
			j++
		}
		b.WriteByte(src[j])
		j++
	}
	empty := j == *i
	if j < len(src) {
		j++
	}
	*i = j
	if empty && !repl {
		return "", false
	}
	return b.String(), true
}

// histAmp replaces each & of repl with old, as postproc_subst_rhs of
// readline. A backslash before a & makes it a plain &.
func histAmp(repl, old string) string {
	var b strings.Builder
	for i := 0; i < len(repl); i++ {
		switch {
		case repl[i] == '&':
			b.WriteString(old)
		case repl[i] == '\\' && i+1 < len(repl) && repl[i+1] == '&':
			i++
			b.WriteByte('&')
		default:
			b.WriteByte(repl[i])
		}
	}
	return b.String()
}

// histReplace replaces old with repl in text: the first one, each one with
// global, or the first one of each word with byWords. It reports whether
// it found old.
func histReplace(text, old, repl string, global, byWords bool) (string, bool) {
	if len(old) > len(text) {
		return text, false
	}
	found := false
	wordEnd := 0
	for si := 0; si+len(old) <= len(text); si++ {
		if byWords && si > wordEnd {
			for si < len(text) && (text[si] == ' ' || text[si] == '\t' || text[si] == '\n') {
				si++
			}
			wordEnd = histWordEnd(text, si)
		}
		if !strings.HasPrefix(text[si:], old) {
			continue
		}
		text = text[:si] + repl + text[si+len(old):]
		found = true
		switch {
		case global:
			si += len(repl) - 1
		case byWords:
			si = wordEnd
		default:
			return text, true
		}
	}
	return text, found
}

// singleQuoteHist quotes s for :q, in single quotes.
func singleQuoteHist(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// quoteBreaks quotes s for :x as quote_breaks of readline: in single
// quotes, with each blank and new line outside them, so that the words
// stay apart.
func quoteBreaks(s string) string {
	var b strings.Builder
	b.WriteByte('\'')
	for i := 0; i < len(s); i++ {
		switch c := s[i]; c {
		case '\'':
			b.WriteString(`'\''`)
		case ' ', '\t', '\n':
			b.WriteByte('\'')
			b.WriteByte(c)
			b.WriteByte('\'')
		default:
			b.WriteByte(c)
		}
	}
	b.WriteByte('\'')
	return b.String()
}

// histTokenize splits line into words as history_tokenize of readline
// does: at blanks, with quotes, command substitutions and extended
// patterns kept in their word, and with the operators of the shell as
// words of their own. A word that starts with comment ends the words.
// With want at 0 or more, *wordAt gets the index of the word that holds
// the byte at want, or -1.
func histTokenize(line string, comment byte, want int, wordAt *int) []string {
	if wordAt != nil {
		*wordAt = -1
	}
	var words []string
	i := 0
	for i < len(line) {
		for i < len(line) && (line[i] == ' ' || line[i] == '\t' || line[i] == '\n') {
			i++
		}
		if i >= len(line) || line[i] == comment {
			return words
		}
		start := i
		i = histWordEnd(line, start)
		if i == start {
			i++
			for i < len(line) && strings.IndexByte(histWordDelims, line[i]) >= 0 {
				i++
			}
		}
		if wordAt != nil && want >= start && want < i {
			*wordAt = len(words)
		}
		words = append(words, line[start:i])
	}
	return words
}

// histFindWord returns the word of line that holds the byte at i, or "".
func histFindWord(line string, i int, comment byte) string {
	var at int
	words := histTokenize(line, comment, i, &at)
	if at < 0 {
		return ""
	}
	return words[at]
}

// histWordEnd returns the index after the word that starts at i of s, as
// history_tokenize_word of readline does.
func histWordEnd(s string, i int) int {
	at := func(i int) byte {
		if i < len(s) {
			return s[i]
		}
		return 0
	}
	var delim, open byte
	nest := 0
	if c := at(i); c == '(' || c == ')' || c == '\n' {
		return i + 1
	}
	if isDigit(at(i)) {
		j := i
		for isDigit(at(j)) {
			j++
		}
		if j >= len(s) {
			return j
		}
		i = j
		if c := at(j); c != '<' && c != '>' {
			// The digits are part of a word.
			return histWordRest(s, i, delim, open, nest)
		}
	}
	if c := at(i); c != 0 && strings.IndexByte("<>;&|", c) >= 0 {
		next := at(i + 1)
		switch {
		case next == c:
			if next == '<' && (at(i+2) == '-' || at(i+2) == '<') {
				i++
			}
			return i + 2
		case next == '&' && (c == '>' || c == '<'):
			j := i + 2
			for isDigit(at(j)) {
				j++
			}
			if at(j) == '-' {
				j++
			}
			return j
		case next == '>' && c == '&' || next == '|' && c == '>':
			return i + 2
		case next == '(' && (c == '>' || c == '<'):
			return histWordRest(s, i+2, ')', '(', 1)
		}
		return i + 1
	}
	return histWordRest(s, i, delim, open, nest)
}

// histWordRest reads the rest of a word from i of s, inside the quote or
// the parentheses delim, with nest levels of open, as the end of
// history_tokenize_word of readline.
func histWordRest(s string, i int, delim, open byte, nest int) int {
	if delim == 0 && i < len(s) && strings.IndexByte(histQuoteChars, s[i]) >= 0 {
		delim = s[i]
		i++
	}
	for ; i < len(s); i++ {
		c := s[i]
		if c == '\\' && i+1 < len(s) && s[i+1] == '\n' {
			i++
			continue
		}
		if c == '\\' && delim != '\'' && (delim != '"' || strings.IndexByte("\\`\"$", c) >= 0) {
			i++
			if i >= len(s) {
				break
			}
			continue
		}
		if nest > 0 && c == open {
			nest++
			continue
		}
		if nest > 0 && c == delim {
			nest--
			if nest == 0 {
				delim = 0
			}
			continue
		}
		if delim != 0 && c == delim {
			delim = 0
			continue
		}
		if nest == 0 && delim == 0 && strings.IndexByte("<>$!@?+*", c) >= 0 && i+1 < len(s) && s[i+1] == '(' {
			i++
			if i+1 >= len(s) {
				break
			}
			open, delim, nest = '(', ')', 1
			continue
		}
		if delim == 0 && strings.IndexByte(histWordDelims, c) >= 0 {
			break
		}
		if delim == 0 && strings.IndexByte(histQuoteChars, c) >= 0 {
			delim = c
		}
	}
	return i
}
