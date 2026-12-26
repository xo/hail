package interp

// This file follows src/history.rs of brush-core: the history of the
// shell. brush keeps its own list, and bash keeps the list of the history
// library of readline, and adds to it in bashhist.c. hail follows bash,
// whose answers are the golden files:
//
//   - An interactive shell adds each command that the user types. A shell
//     that is not interactive adds each line that it reads from its
//     program, with set -o history on, but not the lines of -c, of eval, of
//     a file that . runs or of a command substitution.
//   - With shopt cmdhist on, the lines of one command make one entry,
//     joined as bash joins them. With shopt lithist on too, they keep their
//     new lines.
//   - HISTCONTROL, HISTIGNORE, HISTSIZE and HISTTIMEFORMAT take effect in
//     an interactive shell, and in any shell once a script assigns them.
//     A shell that is not interactive ignores the values of its
//     environment, as bash does.
//   - The shell appends the lines of the session to HISTFILE when it ends,
//     or writes the whole list when it lost track of what the file holds,
//     and then cuts the file to HISTFILESIZE entries.

import (
	"errors"
	"io"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/xo/hail/pattern"
	"github.com/xo/hail/syntax"
	"github.com/xo/hail/vfs"
)

// histEntry is one entry of the history.
type histEntry struct {
	line string
	// time is when the shell added the entry, or the time that the history
	// file gave it.
	time time.Time
	// stamped is true when the entry has a timestamp that the shell writes
	// to the history file, as readline gives one to an entry when the
	// comment character of the history is set.
	stamped bool
}

// history is the list of commands that the shell remembers.
//
// A subshell shares the list of its parent. Both copy the list before
// they change it, so a subshell never copies a history that it only reads.
type history struct {
	entries []histEntry
	// base is the number of the first entry, as history_base of readline.
	// It grows as HISTSIZE drops the oldest entries.
	base int
	// session counts the entries that the shell added since it last wrote
	// them to the history file, as history_lines_this_session of bash. It
	// can be wrong after history -d, as in bash.
	session int
	// inFile counts the entries of the history file that the shell read or
	// wrote, for history -n.
	inFile int
	// lastAdded is true when the line of the command that runs was added to
	// the history, as hist_last_line_added of bash. fc and history -s and -p
	// leave that entry out.
	lastAdded bool
	// pushed is true after history -s replaced the entry of its own line.
	pushed bool
	// comment is true once the history gives each new entry a timestamp to
	// write, as the comment character of readline does. An interactive
	// shell sets it, and so does an assignment to HISTTIMEFORMAT.
	comment bool
	// assigned holds the variables of the history that the shell assigned,
	// which take effect in a shell that is not interactive.
	assigned map[string]bool
	// started is true once the shell set the variables of the history.
	started bool
	// version counts the changes to the list that are not an entry added at
	// its end, for History.
	version int
	// substOld and substNew are the texts of the last substitution of
	// history expansion, for :& and for :s with no old text.
	substOld, substNew string
	// multiline is true once the shell read a history file with
	// timestamps while HISTTIMEFORMAT was set, as history_multiline_entries
	// of readline.
	multiline bool
	// searchString is the text of the last !?text? search, and
	// searchMatch the word of the entry that it found, for :%.
	searchString, searchMatch string
	// shared is true while a subshell and its parent share entries and
	// assigned.
	shared bool
}

// newHistory returns an empty history.
func newHistory() *history {
	return &history{base: 1}
}

// forSubshell returns the history of a subshell of the shell that has h.
// The two share the list until one of them changes it.
func (h *history) forSubshell() *history {
	h.shared = true
	c := *h
	return &c
}

// own makes the list of h its own, so that a change does not reach a
// subshell or a parent that shares it.
func (h *history) own() {
	if !h.shared {
		return
	}
	h.entries = append([]histEntry(nil), h.entries...)
	assigned := make(map[string]bool, len(h.assigned))
	for k, v := range h.assigned {
		assigned[k] = v
	}
	h.assigned = assigned
	h.shared = false
}

// AddHistory adds the text of one command that the user typed to the
// history, as bash does after it reads the command. The text can hold more
// than one line. It applies set -o history, HISTCONTROL, HISTIGNORE,
// HISTSIZE and shopt cmdhist and lithist.
func (s *Shell) AddHistory(text string) {
	if !s.opts.on("history") {
		return
	}
	text = strings.TrimSuffix(text, "\n")
	lines := strings.SplitAfter(text, "\n")
	s.recordLines(lines)
}

// History returns the entries of the history, the oldest first.
func (s *Shell) History() []string {
	out := make([]string, len(s.hist.entries))
	for i, e := range s.hist.entries {
		out[i] = e.line
	}
	return out
}

// HistoryVersion counts the changes to the history that are not an entry
// added at its end, such as history -c, -d and -r. A line editor that
// copies the history copies it again when the count changes.
func (s *Shell) HistoryVersion() int {
	return s.hist.version
}

// histOn reports whether the history variable name takes effect: in an
// interactive shell, or after the shell assigned it.
func (s *Shell) histOn(name string) bool {
	return s.opts.interactive || s.hist.assigned[name]
}

// histVar returns the value of the history variable name, when it takes
// effect and is set.
func (s *Shell) histVar(name string) (string, bool) {
	if !s.histOn(name) {
		return "", false
	}
	return s.vars.get(name)
}

// histAssigned records that the shell assigned the variable name, as the
// functions sv_histsize, sv_history_control and sv_histtimefmt of bash run
// when a variable of the history changes.
func (s *Shell) histAssigned(name string) {
	switch name {
	case "HISTSIZE", "HISTCONTROL", "HISTIGNORE", "HISTTIMEFORMAT":
	case "HISTFILESIZE":
		// sv_histsize of bash cuts the file in any shell.
		s.truncateHistFile(s.histFileName())
		return
	default:
		return
	}
	h := s.hist
	if !h.assigned[name] || (name == "HISTTIMEFORMAT" && !h.comment) {
		h.own()
		if h.assigned == nil {
			h.assigned = make(map[string]bool)
		}
		h.assigned[name] = true
		if name == "HISTTIMEFORMAT" {
			h.comment = true
		}
	}
	if name == "HISTSIZE" {
		s.stifleHistory()
	}
}

// histSize returns the most entries that the history keeps, or -1 for no
// limit, from HISTSIZE.
func (s *Shell) histSize() int {
	v, ok := s.histVar("HISTSIZE")
	if !ok || v == "" {
		return -1
	}
	n, err := strconv.ParseInt(strings.TrimSpace(v), 10, 64)
	if err != nil || n < 0 {
		return -1
	}
	return int(min(n, 1<<31-1))
}

// stifleHistory drops the oldest entries past HISTSIZE, as stifle_history
// of readline does when HISTSIZE changes. Like readline, it sets the number
// of the first entry to the count of entries that it dropped, and not past
// the old number.
func (s *Shell) stifleHistory() {
	h := s.hist
	limit := s.histSize()
	if limit < 0 || len(h.entries) <= limit {
		return
	}
	h.own()
	drop := len(h.entries) - limit
	h.entries = append(h.entries[:0:0], h.entries[drop:]...)
	h.base = drop
	h.version++
	h.session = min(h.session, len(h.entries))
}

// pushEntry adds e at the end of the history, as add_history of readline
// does: when the history holds HISTSIZE entries, the oldest one goes, and
// a HISTSIZE of 0 keeps nothing.
func (s *Shell) pushEntry(e histEntry) {
	h := s.hist
	h.own()
	if limit := s.histSize(); limit >= 0 && len(h.entries) >= limit {
		if limit == 0 {
			return
		}
		drop := len(h.entries) - limit + 1
		h.entries = append(h.entries[:0:0], h.entries[drop:]...)
		h.base += drop
		h.version++
	}
	h.entries = append(h.entries, e)
}

// startHistory sets the variables of the history that bash sets when it
// starts with the history on: HISTFILE, HISTSIZE and HISTFILESIZE, each
// unless it is set already. An interactive shell calls it before it reads
// its startup files, and a shell that is not interactive before it reads
// its program with set -o history on.
func (s *Shell) startHistory() {
	if s.hist.started {
		return
	}
	s.hist.started = true
	if _, ok := s.vars.get("HISTFILE"); !ok && s.vars.lookup("HISTFILE") == nil {
		if name := s.defaultHistFile(); name != "" {
			s.setVar("HISTFILE", name)
		}
	}
	if _, ok := s.vars.get("HISTSIZE"); !ok {
		s.setVar("HISTSIZE", "500")
	}
	if _, ok := s.vars.get("HISTFILESIZE"); !ok {
		// An interactive shell takes the value of HISTSIZE, and another
		// shell 500, as bash does.
		size := "500"
		if s.opts.interactive {
			size, _ = s.vars.get("HISTSIZE")
		}
		s.setVar("HISTFILESIZE", size)
	}
	if s.opts.interactive {
		s.hist.comment = true
	}
}

// histFileName returns the value of HISTFILE, or "" when it is not set.
func (s *Shell) histFileName() string {
	v, _ := s.vars.get("HISTFILE")
	return v
}

// loadHistory reads the history file, as an interactive shell does when it
// starts, after its startup files. A startup file that added an entry with
// history -s keeps the file from being read, as in bash.
func (s *Shell) loadHistory() {
	s.startHistory()
	name := s.histFileName()
	if name == "" || len(s.hist.entries) > 0 {
		return
	}
	s.truncateHistFile(name)
	_ = s.readHistoryFile(name, 0)
}

// enableHistory does what set -o history does in bash, in
// bash_set_history, bash_history_enable and load_history. HISTCONTROL and
// HISTIGNORE take effect, even from the environment. When the session
// added no entry yet, the shell reads the history file. It sets HISTSIZE
// to 500 and HISTFILESIZE to the value of HISTSIZE when they are not set,
// and cuts the file to HISTFILESIZE entries first.
func (s *Shell) enableHistory() {
	s.histAssigned("HISTCONTROL")
	s.histAssigned("HISTIGNORE")
	if s.hist.session != 0 {
		return
	}
	if _, ok := s.vars.get("HISTSIZE"); !ok {
		s.setVar("HISTSIZE", "500")
	}
	if _, ok := s.vars.get("HISTFILESIZE"); !ok {
		size, _ := s.vars.get("HISTSIZE")
		s.setVar("HISTFILESIZE", size)
	}
	name := s.histFileName()
	if name == "" {
		return
	}
	s.truncateHistFile(name)
	_ = s.readHistoryFile(name, 0)
}

// saveHistory writes the history file, as the shell does when it ends: it
// appends the entries of the session, or writes the whole list when the
// session holds more entries than the list, and then cuts the file to
// HISTFILESIZE entries.
func (s *Shell) saveHistory() {
	h := s.hist
	if !s.opts.on("history") && !h.started || h.session <= 0 {
		return
	}
	name := s.histFileName()
	if name == "" {
		return
	}
	var err error
	if h.session <= len(h.entries) || s.opts.shopt["histappend"] {
		err = s.appendHistoryFile(name, h.session)
		if err == nil {
			h.inFile += h.session
		}
	} else {
		err = s.writeHistoryFile(name, false)
	}
	h.session = 0
	if err == nil {
		s.truncateHistFile(name)
	}
}

// historyNumber returns the number that the next entry of the history gets,
// for \! of a prompt.
func (s *Shell) historyNumber() int {
	return s.hist.base + len(s.hist.entries)
}

// histCmd returns the value of HISTCMD: the number of the command that
// runs, or 0 when the history is off.
func (s *Shell) histCmd() int {
	if !s.opts.on("history") {
		return 0
	}
	return s.historyNumber() - 1
}

// recordsHistory reports whether the shell adds the lines that its program
// reads to the history: set -o history is on, and the program is not the
// text of -c.
func (s *Shell) recordsHistory() bool {
	return s.opts.on("history") && !s.commandString
}

// recordLines adds the lines of one command to the history, as bash adds
// each line that it reads with maybe_add_history. Each line keeps its new
// line, except perhaps the last.
func (s *Shell) recordLines(lines []string) {
	h := s.hist
	h.lastAdded = false
	h.pushed = false
	var saved, afterComment bool
	var prev []string
	first := true
	for _, raw := range lines {
		line := strings.TrimSuffix(raw, "\n")
		if line == "" && first {
			prev = append(prev, raw)
			continue
		}
		if first {
			first = false
			prev = append(prev, raw)
			saved = s.checkAddHistory(line)
			continue
		}
		state := lineState(strings.Join(prev, ""), s.parserOptions())
		prev = append(prev, raw)
		if line == "" && !state.heredoc && state.quote == 0 {
			continue
		}
		comment := isComment(line)
		if !saved {
			continue
		}
		cmdhist := s.opts.shopt["cmdhist"]
		lithist := s.opts.shopt["lithist"]
		if !(state.heredoc || lithist || state.quote != 0 || !comment) {
			// A comment on a later line of a command is left out, and the
			// next line starts on a new line, as in bash.
			afterComment = true
			continue
		}
		if state.heredoc {
			line = raw
			if !strings.HasSuffix(line, "\n") {
				line += "\n"
			}
		}
		if !cmdhist {
			s.addEntry(line)
			continue
		}
		var join string
		switch {
		case state.heredoc:
			// The lines of the body keep their new lines, so only the
			// first one needs one before it.
			join = "\n"
			if n := len(h.entries); n > 0 && strings.HasSuffix(h.entries[n-1].line, "\n") {
				join = ""
			}
		case afterComment, lithist:
			join = "\n"
		default:
			join = state.delimiter(line)
		}
		afterComment = false
		s.appendToLast(line, join, state.quote != 0)
	}
}

// checkAddHistory adds line as a new entry when HISTCONTROL and HISTIGNORE
// let it in, as check_add_history of bash does. It reports whether it
// added the line.
func (s *Shell) checkAddHistory(line string) bool {
	h := s.hist
	control, _ := s.histVar("HISTCONTROL")
	var ignoreSpace, ignoreDups, eraseDups bool
	for c := range strings.SplitSeq(control, ":") {
		switch c {
		case "ignorespace":
			ignoreSpace = true
		case "ignoredups":
			ignoreDups = true
		case "ignoreboth":
			ignoreSpace, ignoreDups = true, true
		case "erasedups":
			eraseDups = true
		}
	}
	if ignoreSpace && line != "" && line[0] == ' ' {
		return false
	}
	if ignoreDups && len(h.entries) > 0 && h.entries[len(h.entries)-1].line == line {
		return false
	}
	if s.histIgnored(line) {
		return false
	}
	if eraseDups {
		h.own()
		kept := h.entries[:0]
		for _, e := range h.entries {
			if e.line != line {
				kept = append(kept, e)
			}
		}
		if len(kept) != len(h.entries) {
			h.version++
		}
		h.entries = kept
	}
	s.addEntry(line)
	return true
}

// histIgnored reports whether line matches a pattern of HISTIGNORE. A "&"
// stands for the entry before it.
func (s *Shell) histIgnored(line string) bool {
	ignore, _ := s.histVar("HISTIGNORE")
	if ignore == "" {
		return false
	}
	mode := pattern.Mode(0)
	if s.opts.shopt["extglob"] {
		mode |= pattern.ExtGlob
	}
	// With no entry before it, "&" matches only an empty line, which the
	// history never takes.
	previous := ""
	if n := len(s.hist.entries); n > 0 {
		previous = s.hist.entries[n-1].line
	}
	return pattern.MatchHistIgnore(ignore, line, previous, mode)
}

// addEntry adds line at the end of the history, as really_add_history of
// bash does.
func (s *Shell) addEntry(line string) {
	h := s.hist
	s.pushEntry(histEntry{line: line, time: time.Now(), stamped: h.comment || s.opts.interactive})
	h.session++
	h.lastAdded = true
}

// appendToLast adds line to the end of the newest entry, after join, as
// bash_add_history of bash does for a later line of a command. inQuote is
// true when the new line starts inside a quote.
func (s *Shell) appendToLast(line, join string, inQuote bool) {
	h := s.hist
	if len(h.entries) == 0 {
		s.addEntry(line)
		return
	}
	h.own()
	last := &h.entries[len(h.entries)-1]
	cur := last.line
	n := len(cur)
	// A new line that a backslash escapes goes away, as the parser removes
	// it.
	if !inQuote && n > 0 && cur[n-1] == '\\' && (n < 2 || cur[n-2] != '\\') {
		cur = cur[:n-1]
		join = ""
	} else if !inQuote && n > 0 && cur[n-1] == '\n' && strings.HasPrefix(join, ";") {
		join = join[1:]
	}
	last.line = cur + join + line
	h.version++
}

// isComment reports whether line holds only a comment, as shell_comment of
// bash does.
func isComment(line string) bool {
	t := strings.TrimLeft(line, " \t")
	return strings.HasPrefix(t, "#")
}

// histLineState is where the parser stands at the end of the lines of a
// command so far, as history_delimiting_chars of bash reads it.
type histLineState struct {
	// quote is the quote that is open, or 0.
	quote byte
	// heredoc is true inside the body of a here-document.
	heredoc bool
	// last and before are the last two tokens.
	last, before string
	// lastWord and beforeWord are true when last and before are words, and
	// lastKeyword and beforeKeyword when they are reserved words.
	lastWord, beforeWord       bool
	lastKeyword, beforeKeyword bool
	// inCase is true inside a case command, and inArray inside the
	// parentheses of an array assignment, as a=(.
	inCase, inArray bool
	// comment is true when the last line ends with a comment.
	comment bool
}

// lineState finds where the parser stands at the end of text, the lines of
// a command read so far.
func lineState(text string, opts syntax.ParserOptions) histLineState {
	var st histLineState
	_, err := syntax.NewParser(strings.NewReader(text), opts).ParseProgram()
	var tok syntax.ErrTokenizing
	if errors.As(err, &tok) {
		switch tok.Inner.(type) {
		case syntax.ErrUnterminatedHereDocuments:
			st.heredoc = true
			return st
		case syntax.ErrUnterminatedSingleQuote, syntax.ErrUnterminatedAnsiCQuote:
			st.quote = '\''
			return st
		case syntax.ErrUnterminatedDoubleQuote:
			st.quote = '"'
			return st
		case syntax.ErrUnterminatedBackquote:
			st.quote = '`'
			return st
		}
		if tok.Inner.IsIncomplete() {
			st.quote = '('
			return st
		}
	}
	tokens, terr := syntax.TokenizeStr(text)
	if terr != nil {
		return st
	}
	// Leave out the new lines at the end, which end the last line.
	for len(tokens) > 0 && tokens[len(tokens)-1].Str() == "\n" {
		tokens = tokens[:len(tokens)-1]
	}
	st.comment = lineHasComment(lastLine(text))
	depth, arrays := 0, 0
	keyword := make([]bool, len(tokens))
	for i, t := range tokens {
		_, word := t.(syntax.WordToken)
		keyword[i] = word && isReservedAt(tokens, keyword, i)
		switch {
		case word && strings.HasSuffix(t.Str(), "=") && i+1 < len(tokens) && tokens[i+1].Str() == "(" &&
			tokens[i+1].Location().Start.Offset == t.Location().End.Offset:
			arrays++
		case !word && t.Str() == ")" && arrays > 0:
			arrays--
		}
		if keyword[i] && t.Str() == "case" {
			depth++
		}
		if keyword[i] && t.Str() == "esac" {
			depth--
		}
	}
	st.inCase = depth > 0
	st.inArray = arrays > 0
	if n := len(tokens); n > 0 {
		st.last = tokens[n-1].Str()
		st.lastWord = isWordToken(tokens[n-1])
		st.lastKeyword = keyword[n-1]
		if n > 1 {
			st.before = tokens[n-2].Str()
			st.beforeWord = isWordToken(tokens[n-2])
			st.beforeKeyword = keyword[n-2]
		}
	}
	return st
}

// isReservedAt reports whether the word at i of tokens is a reserved word
// of the shell: a reserved word where a command starts, or the "in" of for
// and case. keyword holds the answer for the tokens before i.
func isReservedAt(tokens []syntax.Token, keyword []bool, i int) bool {
	w := tokens[i].Str()
	if w == "in" {
		return i >= 2 && keyword[i-2] && (tokens[i-2].Str() == "for" || tokens[i-2].Str() == "case")
	}
	if !histReserved[w] {
		return false
	}
	if i == 0 {
		return true
	}
	prev := tokens[i-1]
	if !isWordToken(prev) {
		return prev.Str() != "<" && prev.Str() != ">" && prev.Str() != ">>" && prev.Str() != "<<"
	}
	return keyword[i-1] && commandFollows[prev.Str()]
}

// histReserved holds the reserved words of the shell.
var histReserved = map[string]bool{
	"if": true, "then": true, "else": true, "elif": true, "fi": true,
	"case": true, "esac": true, "for": true, "while": true, "until": true,
	"do": true, "done": true, "{": true, "}": true, "!": true,
	"function": true, "select": true, "time": true, "[[": true,
}

// commandFollows holds the reserved words that a command can follow.
var commandFollows = map[string]bool{
	"then": true, "else": true, "elif": true, "if": true, "while": true,
	"until": true, "do": true, "{": true, "!": true, "time": true,
}

// lastLine returns the last line of text, without its new line.
func lastLine(text string) string {
	text = strings.TrimSuffix(text, "\n")
	if i := strings.LastIndexByte(text, '\n'); i >= 0 {
		return text[i+1:]
	}
	return text
}

// lineHasComment reports whether line ends with a comment: a # that starts
// a word outside quotes.
func lineHasComment(line string) bool {
	var quote byte
	for i := 0; i < len(line); i++ {
		c := line[i]
		switch {
		case quote != 0:
			if c == '\\' && quote == '"' {
				i++
			} else if c == quote {
				quote = 0
			}
		case c == '\\':
			i++
		case c == '\'' || c == '"' || c == '`':
			quote = c
		case c == '#' && (i == 0 || strings.IndexByte(" \t;&|()<>", line[i-1]) >= 0):
			return true
		}
	}
	return false
}

// isWordToken reports whether t is a word.
func isWordToken(t syntax.Token) bool {
	_, ok := t.(syntax.WordToken)
	return ok
}

// noSemicolonAfter holds the tokens after which bash joins the next line of
// a command with a space and not with "; ".
var noSemicolonAfter = map[string]bool{
	"{": true, "(": true, ")": true, ";": true, "&": true, "|": true,
	"case": true, "do": true, "else": true, "if": true, ";;": true,
	";&": true, ";;&": true, "then": true, "until": true, "while": true,
	"&&": true, "||": true, "in": true, "|&": true,
}

// delimiter returns the text that joins line to the lines before it in an
// entry of the history, as history_delimiting_chars of bash does.
func (st histLineState) delimiter(line string) string {
	switch {
	case st.quote != 0, st.comment:
		return "\n"
	case st.inArray:
		return " "
	}
	if st.last == ")" && !st.lastWord {
		switch {
		case st.before == "(":
			// A function definition, name().
			return " "
		case st.inCase:
			return " "
		}
		return "; "
	}
	if st.lastWord && st.beforeKeyword && st.before == "function" {
		return " "
	}
	if st.lastWord && st.beforeKeyword && st.before == "for" {
		t := strings.TrimLeft(line, " \t")
		if strings.HasPrefix(t, "in") {
			return " "
		}
		return ";"
	}
	if st.lastWord && st.beforeKeyword && st.before == "case" && st.inCase {
		return " "
	}
	if noSemicolonAfter[st.last] && (!st.lastWord || st.lastKeyword) {
		return " "
	}
	if strings.TrimSpace(line) == "" {
		return ""
	}
	return "; "
}

// readHistoryData reads the history file name. A relative name is relative
// to the directory of the shell.
func (s *Shell) readHistoryData(name string) ([]byte, error) {
	return s.readFile(name)
}

// readHistoryFile reads the entries of the history file name from the
// entry skip on, and adds them to the history. A line of "#" and digits
// before an entry gives its time, when the history keeps timestamps.
func (s *Shell) readHistoryFile(name string, skip int) error {
	data, err := s.readHistoryData(name)
	if err != nil {
		return err
	}
	h := s.hist
	entries := s.parseHistory(string(data))
	if skip < len(entries) {
		for _, e := range entries[skip:] {
			s.pushEntry(e)
		}
	}
	// Like history_lines_read_from_file of readline, the count is of the
	// entries of the file, with those that the read skipped.
	h.inFile = len(entries)
	h.version++
	return nil
}

// parseHistory reads the entries of the text of a history file.
func (s *Shell) parseHistory(text string) []histEntry {
	h := s.hist
	comment := h.comment || s.opts.interactive
	now := time.Now()
	var out []histEntry
	var stamp time.Time
	stamped := false
	text = strings.TrimSuffix(text, "\n")
	if text == "" {
		return nil
	}
	// As readline does, a file with timestamps, read while the history
	// writes them, makes the entries of each later file span lines: a
	// line with no timestamp before it goes on the entry before it. Blank
	// lines are kept then, except after a timestamp, and dropped
	// otherwise.
	if _, ok := s.vars.get("HISTTIMEFORMAT"); ok && comment && isTimestampLine(text) {
		h.multiline = true
	}
	skipBlanks := !h.multiline
	for line := range strings.SplitSeq(text, "\n") {
		if line == "" && skipBlanks {
			continue
		}
		if comment && isTimestampLine(line) {
			if n, err := strconv.ParseInt(line[1:], 10, 64); err == nil {
				stamp, stamped = time.Unix(n, 0), true
			}
			skipBlanks = true
			continue
		}
		skipBlanks = !h.multiline
		if !stamped && h.multiline && len(out) > 0 {
			out[len(out)-1].line += "\n" + line
			continue
		}
		e := histEntry{line: line, time: now, stamped: comment}
		if stamped {
			e.time = stamp
			stamped = false
		}
		out = append(out, e)
	}
	return out
}

// isTimestampLine reports whether line is a timestamp of a history file: a
// "#" and a digit.
func isTimestampLine(line string) bool {
	return len(line) > 1 && line[0] == '#' && line[1] >= '0' && line[1] <= '9'
}

// formatEntries returns the text of entries in a history file, with the
// timestamps when HISTTIMEFORMAT is set.
func (s *Shell) formatEntries(entries []histEntry) string {
	_, stamps := s.vars.get("HISTTIMEFORMAT")
	var b strings.Builder
	for _, e := range entries {
		if stamps && e.stamped {
			b.WriteString("#" + strconv.FormatInt(e.time.Unix(), 10) + "\n")
		}
		b.WriteString(e.line + "\n")
	}
	return b.String()
}

// openHistFile opens the history file name with flag.
func (s *Shell) openHistFile(name string, flag int) (vfs.File, error) {
	fsys, n, err := s.resolve(name)
	if err != nil {
		return nil, err
	}
	return s.createFile(fsys, n, flag, 0o600&^s.umask)
}

// writeHistData writes text to the history file name, opened with flag. It
// makes the state directory of hail for the default file (D116).
func (s *Shell) writeHistData(name string, flag int, text string) error {
	if flag&vfs.O_CREATE != 0 && s.asHail && name == s.defaultHistFile() {
		s.makeStateDir(filepath.Dir(name))
	}
	f, err := s.openHistFile(name, flag)
	if err != nil {
		return err
	}
	_, err = io.WriteString(f, text)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	return err
}

// appendHistoryFile appends the newest n entries to the history file name,
// and creates it when it does not exist.
func (s *Shell) appendHistoryFile(name string, n int) error {
	entries := s.hist.entries
	n = min(n, len(entries))
	if n < 0 {
		n = 0
	}
	return s.writeHistData(name, vfs.O_WRONLY|vfs.O_CREATE|vfs.O_APPEND, s.formatEntries(entries[len(entries)-n:]))
}

// writeHistoryFile writes the whole history to the file name. With
// builtin, it does not change the count of the entries in the file, as
// history -w of bash.
func (s *Shell) writeHistoryFile(name string, builtin bool) error {
	err := s.writeHistData(name, vfs.O_WRONLY|vfs.O_CREATE|vfs.O_TRUNC, s.formatEntries(s.hist.entries))
	if err == nil && !builtin {
		s.hist.inFile = len(s.hist.entries)
	}
	return err
}

// truncateHistFile cuts the history file name to its newest HISTFILESIZE
// entries, as history_truncate_file of readline does. A value that is not a
// number, or is negative, leaves the file as it is.
func (s *Shell) truncateHistFile(name string) {
	if name == "" {
		return
	}
	v, ok := s.vars.get("HISTFILESIZE")
	if !ok {
		return
	}
	limit, err := strconv.ParseInt(strings.TrimSpace(v), 10, 64)
	if err != nil || limit < 0 {
		return
	}
	data, err := s.readHistoryData(name)
	if err != nil {
		return
	}
	_, stamps := s.vars.get("HISTTIMEFORMAT")
	if kept, ok := truncateLines(string(data), limit, stamps); ok {
		_ = s.writeHistData(name, vfs.O_WRONLY|vfs.O_TRUNC, kept)
	}
	if int(limit) < s.hist.inFile {
		s.hist.inFile = int(limit)
	}
}

// truncateLines returns the end of the text of a history file that
// history_truncate_file of readline keeps for limit lines, and false when
// it keeps the whole file. It counts the new lines from the end, but not
// one before a timestamp, and starts the text at the line where the count
// ends. With stamps, as when HISTTIMEFORMAT is set, it counts one line
// more, and starts the text at a timestamp.
func truncateLines(text string, limit int64, stamps bool) (string, bool) {
	if limit == 0 {
		return "", true
	}
	if text == "" {
		return "", false
	}
	// stampAt reports whether a timestamp starts at i, as
	// HIST_TIMESTAMP_START of readline, which reads past the end as NUL.
	stampAt := func(i int) bool {
		return i+1 < len(text) && text[i] == '#' && text[i+1] >= '0' && text[i+1] <= '9'
	}
	n := limit
	if stamps {
		n++
	}
	bp := len(text) - 1
	bp1 := bp
	for ; n > 0 && bp > 0; bp-- {
		if text[bp] == '\n' && !stampAt(bp1) {
			n--
		}
		bp1 = bp
	}
	for ; bp > 0; bp-- {
		if text[bp] == '\n' && (!stamps || stampAt(bp1)) {
			bp++
			break
		}
		bp1 = bp
	}
	if bp <= 0 {
		return "", false
	}
	return text[bp:], true
}

// clearHistory empties the history, as history -c does.
func (s *Shell) clearHistory() {
	h := s.hist
	h.own()
	h.entries = nil
	h.base = 1
	h.session = 0
	h.version++
}

// deleteEntry removes the entry at the index i, as bash_delete_histent of
// bash does.
func (s *Shell) deleteEntry(i int) bool {
	h := s.hist
	if i < 0 || i >= len(h.entries) {
		return false
	}
	h.own()
	h.entries = append(h.entries[:i:i], h.entries[i+1:]...)
	h.session--
	h.version++
	return true
}

// deleteLastEntry removes the newest entry, as bash_delete_last_history of
// bash does. It reports whether there was one.
func (s *Shell) deleteLastEntry() bool {
	return s.deleteEntry(len(s.hist.entries) - 1)
}

// replaceLastEntry replaces the newest entry with line, as fc does for the
// command that it runs.
func (s *Shell) replaceLastEntry(line string) {
	h := s.hist
	if len(h.entries) == 0 {
		return
	}
	h.own()
	h.entries[len(h.entries)-1].line = line
	h.version++
}

// histTime returns the time of the entry e in the format HISTTIMEFORMAT,
// or "" when it is not set or empty.
func (s *Shell) histTime(e histEntry) string {
	format, ok := s.vars.get("HISTTIMEFORMAT")
	if !ok || format == "" {
		return ""
	}
	return strftime(format, e.time.In(s.location(e.time)))
}
