package interp

// This file follows src/completion.rs of brush-core, and pcomplete.c and
// pcomplib.c of bash: the specifications of complete, and the completion
// of the word at the cursor when the user presses Tab.
//
// The line editor finds the simple command that holds the cursor and the
// word to complete, with transit (D5), and asks Complete. Complete does
// what bash does from there: it splits the command into COMP_WORDS, finds
// the specification of complete for the command, runs it, and falls back
// to the completion of bash: commands, variables and file names.

import (
	"io/fs"
	"maps"
	"slices"
	"strings"
)

// The names under which complete keeps the special specifications of -D,
// -E and -I, as bash names them.
const (
	compDefault = "_DefaultCmD_"
	compEmpty   = "_EmptycmD_"
	compInitial = "_InitialWorD_"
)

// completions holds the specifications of complete, by the name of the
// command, in the order that they were made. A subshell shares the table
// of its parent until one of them changes it.
type completions struct {
	specs map[string]*compSpec
	order []string
	// shared is true while another shell holds the same map and slice.
	shared bool
	// made is true once the shell made a specification, as bash makes its
	// table then.
	made bool
	// active is the completion that runs, while a function of complete -F
	// runs for the line editor, or nil. compopt changes it.
	active *activeCompletion
	// line is what readline found on the line, while a specification runs
	// for the line editor, or nil. A subshell keeps it, as a child of bash
	// keeps the state of readline.
	line *compLine
	// compgen is true while compgen generates its words.
	compgen bool
}

// compLine is what readline finds on the line before it runs a
// specification, as _rl_find_completion_word finds it.
type compLine struct {
	// text is the word to complete, as bash gives it to a function of
	// complete -F as $2 (pcomp_curtxt). It starts after a quote that is
	// not closed, and keeps its backslashes and closed quotes.
	text string
	// quote is the quote that is not closed before the cursor, or 0, as
	// rl_completion_quote_character.
	quote byte
	// foundQuote is true when a quote or a backslash comes before the
	// cursor anywhere on the line, as rl_completion_found_quote.
	foundQuote bool
}

// readlineWord returns what readline finds on line before point, for the
// word that starts at start. It scans the line from its start, as
// _rl_find_completion_word does with the quotes of bash.
func readlineWord(line string, point, start int) compLine {
	var l compLine
	quoteAt := -1
	for i := 0; i < point; i++ {
		c := line[i]
		switch {
		case l.quote != '\'' && c == '\\':
			l.foundQuote = true
			i++
		case l.quote != 0:
			if c == l.quote {
				l.quote, quoteAt = 0, -1
			}
		case c == '\'' || c == '"':
			l.quote, quoteAt = c, i
			l.foundQuote = true
		}
	}
	if l.quote != 0 {
		start = quoteAt + 1
	}
	l.text = line[start:point]
	return l
}

// activeCompletion is a completion that runs for the line editor.
type activeCompletion struct {
	// name is the name of the specification in use, as compopt prints it.
	name string
	// options are the options of the completion, which compopt changes
	// without a change to the specification.
	options compOptions
}

// newCompletions returns no specifications.
func newCompletions() *completions {
	return &completions{specs: make(map[string]*compSpec)}
}

// clone returns a copy of c, for a subshell. The two share the table until
// one of them changes it.
func (c *completions) clone() *completions {
	c.shared = true
	return &completions{specs: c.specs, order: c.order, shared: true, made: c.made, line: c.line}
}

// own makes the table of c its own, before a change. A specification does
// not change once made, so the copy shares them.
func (c *completions) own() {
	if !c.shared {
		return
	}
	c.specs = maps.Clone(c.specs)
	c.order = slices.Clone(c.order)
	c.shared = false
}

// get returns the specification of name, or nil.
func (c *completions) get(name string) *compSpec {
	return c.specs[name]
}

// set makes cs the specification of name.
func (c *completions) set(name string, cs *compSpec) {
	c.own()
	c.made = true
	if _, ok := c.specs[name]; !ok {
		c.order = append(c.order, name)
	}
	c.specs[name] = cs
}

// remove drops the specification of name, and reports whether there was
// one. Before the first specification, it reports true, as bash does
// before it makes its table.
func (c *completions) remove(name string) bool {
	if _, ok := c.specs[name]; !ok {
		return !c.made
	}
	c.own()
	delete(c.specs, name)
	c.order = slices.DeleteFunc(c.order, func(n string) bool { return n == name })
	return true
}

// clear drops every specification.
func (c *completions) clear() {
	c.specs = make(map[string]*compSpec)
	c.order = nil
	c.shared = false
}

// names returns the names of the specifications, in the order that they
// were made.
func (c *completions) names() []string {
	return slices.Clone(c.order)
}

// CompletionKind says what the word at the cursor is.
type CompletionKind int

// The kinds of words to complete.
const (
	// CompleteArgument is a word after the name of a command.
	CompleteArgument CompletionKind = iota
	// CompleteCommand is the name of a command, at the start of a simple
	// command.
	CompleteCommand
	// CompleteVariable is the name of a variable, after $ or ${.
	CompleteVariable
	// CompleteFile is the target of a redirection, such as the word after >.
	CompleteFile
	// CompleteUser is the name of a user, as complete-username of bash
	// completes it.
	CompleteUser
	// CompleteHost is the name of a host, as complete-hostname of bash
	// completes it.
	CompleteHost
	// CompleteGlob is a pattern, which the names of the files that it
	// matches complete, as glob-expand-word of bash completes it.
	CompleteGlob
)

// CompletionRequest is the word to complete, and the simple command around
// it, as the line editor found them.
type CompletionRequest struct {
	// Line is the text of the simple command that holds the cursor, as
	// COMP_LINE gives it. It can be empty, when the cursor starts a command.
	Line string
	// Point is the cursor in Line, as COMP_POINT gives it.
	Point int
	// Start is where the word to complete starts in Line. Line[Start:Point]
	// is the text to complete. For CompleteVariable it starts after the $ or
	// the ${.
	Start int
	// Kind says what the word is.
	Kind CompletionKind
}

// Completion is one way to complete a word.
type Completion struct {
	// Text replaces Line[Start:Point] of the request.
	Text string
	// Display is what a list of the completions shows. An empty Display
	// shows Text.
	Display string
	// Suffix goes after Text when it is the only completion, such as a
	// space after a word. A directory has no Suffix.
	Suffix string
	// Mode is the mode of the file that Text names, with fs.ModeSymlink
	// also set when the name is a symbolic link. The line editor puts "/"
	// after a directory, as mark-directories and
	// mark-symlinked-directories of readline say. The zero Mode gives no
	// mark.
	Mode fs.FileMode
}

// maxRestarts is the most times that Complete runs a specification again
// after a function of complete -F asks for it with status 124.
const maxRestarts = 32

// Complete returns the completions of the word that req names, as bash
// completes it when the user presses Tab: by the specification of complete
// for the command, or else by the kind of the word.
//
// keepOrder is true when the specification has the option nosort, as
// complete -o nosort and compopt -o nosort give it. The line editor then
// shows the completions in the order of list, and does not sort them.
//
// A function of complete -F that ends the shell, with exit, ends only the
// completion here, because the line editor has no way to end the shell.
func (s *Shell) Complete(req CompletionRequest) (list []Completion, keepOrder bool) {
	if req.Point < 0 || req.Point > len(req.Line) {
		req.Point = len(req.Line)
	}
	if req.Start < 0 || req.Start > req.Point {
		req.Start = req.Point
	}
	req = s.BreakWord(req)
	word := req.Line[req.Start:req.Point]
	savedStatus := s.status
	defer func() { s.status = savedStatus }()
	switch req.Kind {
	case CompleteVariable:
		return s.completeVariable(req, word), false
	case CompleteFile:
		return s.finish(word, s.fileCompletions(dequoteWord(word), false), coptFilenames), false
	case CompleteUser, CompleteHost, CompleteGlob:
		return s.CompleteAs(req), false
	}
	if !s.opts.shopt["progcomp"] {
		return s.bashDefault(req, word), false
	}
	words, cword := splitCompWords(req.Line, req.Point, s.wordBreaks())
	if req.Kind == CompleteCommand {
		name := compInitial
		if strings.TrimSpace(req.Line[:req.Point]) == "" && strings.TrimSpace(req.Line) == "" {
			name = compEmpty
		}
		if s.comp.get(name) != nil {
			if out, opts, ok := s.runSpecs(req, words, cword, name, word, false); ok {
				return s.finishSpec(req, word, out, opts), opts&coptNoSort != 0
			}
		}
		return s.bashDefault(req, word), false
	}
	cmd := ""
	if len(words) > 0 {
		cmd = firstWord(req.Line)
	}
	out, opts, ok := s.runSpecs(req, words, cword, cmd, word, true)
	if !ok {
		return s.bashDefault(req, word), false
	}
	return s.finishSpec(req, word, out, opts), opts&coptNoSort != 0
}

// CompleteAs returns the completions of the word that req names as
// req.Kind says, whatever the word is, as complete-filename,
// complete-command and their kin of bash complete it. It runs no
// specification of complete. A word to complete as a variable can start
// with $ or ${, a word to complete as a user with ~, and a word to complete
// as a host with @, and each completion keeps that start. CompleteArgument
// completes a file name, as CompleteFile does.
func (s *Shell) CompleteAs(req CompletionRequest) []Completion {
	if req.Point < 0 || req.Point > len(req.Line) {
		req.Point = len(req.Line)
	}
	if req.Start < 0 || req.Start > req.Point {
		req.Start = req.Point
	}
	word := req.Line[req.Start:req.Point]
	savedStatus := s.status
	defer func() { s.status = savedStatus }()
	switch req.Kind {
	case CompleteCommand:
		if word == "" && s.opts.shopt["no_empty_cmd_completion"] {
			return nil
		}
		w := dequoteWord(word)
		if strings.Contains(w, "/") {
			return s.finish(word, s.commandFiles(w), coptFilenames)
		}
		return s.finish(word, s.commandNames(w), 0)
	case CompleteVariable:
		prefix, name := "", word
		switch {
		case strings.HasPrefix(word, "${"):
			prefix, name = "${", word[2:]
		case strings.HasPrefix(word, "$"):
			prefix, name = "$", word[1:]
		}
		if prefix == "" {
			// The word can start after the $ or the ${, as Complete
			// gives it.
			return s.completeVariable(req, word)
		}
		var out []Completion
		for _, v := range s.variableNames(name) {
			suffix := " "
			if prefix == "${" {
				suffix = "}"
			}
			out = append(out, Completion{Text: prefix + v, Suffix: suffix})
		}
		return out
	case CompleteUser:
		// A name that starts with ~ names the home directory of the user,
		// which the line editor marks with "/", as in bash.
		if strings.HasPrefix(word, "~") {
			return s.tildeUsers(word[1:])
		}
		var out []Completion
		for _, u := range s.userNames(word) {
			out = append(out, Completion{Text: u, Suffix: " "})
		}
		return out
	case CompleteHost:
		prefix, name := "", word
		if strings.HasPrefix(word, "@") {
			prefix, name = "@", word[1:]
		}
		var out []Completion
		hosts := s.hostNames()
		slices.Sort(hosts)
		for _, h := range slices.Compact(hosts) {
			if strings.HasPrefix(h, name) {
				out = append(out, Completion{Text: prefix + h, Suffix: " "})
			}
		}
		return out
	case CompleteGlob:
		return s.finish(word, s.globMatches(expandTildePath(s, word)), coptFilenames)
	}
	return s.finish(word, s.fileCompletions(dequoteWord(word), false), coptFilenames)
}

// runSpecs finds the specification for cmd and runs it, again while its
// function asks for a restart. With fallback, a command with no
// specification of its own takes the one of its base name, and then the
// one of -D. It reports false when no specification applies.
func (s *Shell) runSpecs(req CompletionRequest, words []string, cword int, cmd, word string, fallback bool) ([]string, compOptions, bool) {
	for range maxRestarts {
		name := cmd
		cs := s.comp.get(name)
		if cs == nil && fallback {
			if i := strings.LastIndexByte(cmd, '/'); i >= 0 && i+1 < len(cmd) {
				name = cmd[i+1:]
				cs = s.comp.get(name)
			}
			if cs == nil {
				name = compDefault
				cs = s.comp.get(name)
			}
		}
		if cs == nil {
			return nil, 0, false
		}
		active := &activeCompletion{name: name, options: cs.options}
		rl := readlineWord(req.Line, req.Point, req.Start)
		saved, savedLine := s.comp.active, s.comp.line
		s.comp.active, s.comp.line = active, &rl
		ctx := &compContext{
			line: req.Line, point: req.Point, words: words, cword: cword,
			key: 9, typ: 9, cmd: cmd, interactive: true, text: rl.text,
		}
		out, restart, err := s.genSpec(cs, ctx, dequoteWord(word))
		s.comp.active, s.comp.line = saved, savedLine
		if err != nil {
			return nil, 0, false
		}
		if restart {
			continue
		}
		opts := active.options
		if len(out) == 0 && opts&coptBashDefault != 0 {
			return nil, opts, false
		}
		if len(out) == 0 && opts&coptDefault != 0 {
			return s.fileCompletions(dequoteWord(word), false), opts | coptFilenames, true
		}
		return out, opts, true
	}
	return nil, 0, false
}

// completeVariable completes the name of a variable after $ or ${.
func (s *Shell) completeVariable(req CompletionRequest, word string) []Completion {
	suffix := " "
	if req.Start > 0 && req.Line[req.Start-1] == '{' {
		suffix = "}"
	}
	// A list of the completions shows each name after its $ or ${, as
	// bash shows it.
	prefix := ""
	switch {
	case strings.HasSuffix(req.Line[:req.Start], "${"):
		prefix = "${"
	case strings.HasSuffix(req.Line[:req.Start], "$"):
		prefix = "$"
	}
	var out []Completion
	for _, name := range s.variableNames(word) {
		c := Completion{Text: name, Suffix: suffix}
		if prefix != "" {
			c.Display = prefix + name
		}
		out = append(out, c)
	}
	return out
}

// bashDefault completes word as bash does when no specification applies:
// a variable after $, a user after ~, a command at the start of a simple
// command, and a file name otherwise.
func (s *Shell) bashDefault(req CompletionRequest, word string) []Completion {
	switch {
	case strings.HasPrefix(word, "$") && !strings.ContainsAny(word, "/"):
		prefix, name := "$", word[1:]
		if strings.HasPrefix(name, "{") {
			prefix, name = "${", name[1:]
		}
		var out []Completion
		for _, v := range s.variableNames(name) {
			suffix := " "
			if prefix == "${" {
				suffix = "}"
			}
			out = append(out, Completion{Text: prefix + v, Suffix: suffix})
		}
		return out
	case strings.HasPrefix(word, "~") && !strings.Contains(word, "/"):
		return s.tildeUsers(word[1:])
	case req.Kind == CompleteCommand:
		if word == "" && s.opts.shopt["no_empty_cmd_completion"] {
			return nil
		}
		w := dequoteWord(word)
		if strings.Contains(w, "/") {
			return s.finish(word, s.commandFiles(w), coptFilenames)
		}
		return s.finish(word, s.commandNames(w), 0)
	}
	return s.finish(word, s.fileCompletions(dequoteWord(word), false), coptFilenames)
}

// tildeUsers completes ~name with the users whose names start with name.
// Each one gets the mode of the home directory of the user, so that the
// line editor marks it with "/", and no suffix. A user with no home
// directory gets a space.
func (s *Shell) tildeUsers(name string) []Completion {
	var out []Completion
	for _, u := range s.userNames(name) {
		c := Completion{Text: "~" + u, Suffix: " "}
		c.Mode = s.fileMode(expandTildePath(s, c.Text))
		if c.Mode.IsDir() {
			c.Suffix = ""
		}
		out = append(out, c)
	}
	return out
}

// finishSpec turns the words that a specification generated into
// completions, by the options of the specification.
func (s *Shell) finishSpec(req CompletionRequest, word string, out []string, opts compOptions) []Completion {
	return s.finish(word, out, opts)
}

// finish turns matches into completions. With coptFilenames, each match
// gets the mode of the file it names, so that the line editor marks a
// directory. A directory gets no suffix, and the others a space. Each one is quoted as
// readline quotes a file name, unless coptNoQuote. The directories that
// the user typed in word stay as typed, and a quote that word leaves open
// closes after a match that is not a directory. A match that is no file name
// keeps a quote that opens word, and gets no other quotes.
func (s *Shell) finish(word string, matches []string, opts compOptions) []Completion {
	if opts&coptNoSort == 0 {
		matches = slices.Clone(matches)
		slices.Sort(matches)
	}
	matches = dedupe(matches)
	rawDir := ""
	if i := strings.LastIndexByte(word, '/'); i >= 0 {
		rawDir = word[:i+1]
	}
	typedDir := dequoteWord(rawDir)
	quote := openQuote(word)
	opened := quote != 0 && word[0] == quote && strings.IndexByte(word[1:], quote) < 0
	out := make([]Completion, 0, len(matches))
	for _, m := range matches {
		c := Completion{Text: m, Suffix: " "}
		if opts&coptFilenames != 0 {
			name := strings.TrimSuffix(m, "/")
			if i := strings.LastIndexByte(name, '/'); i >= 0 {
				c.Display = m[i+1:]
			}
			mode := s.fileMode(s.matchPath(m))
			if mode.IsDir() {
				c.Suffix = ""
			}
			// A match that ends in "/" already has its mark, and readline
			// adds none after it.
			if !strings.HasSuffix(m, "/") {
				c.Mode = mode
			}
			if opts&coptNoQuote == 0 {
				prefix, rest := "", m
				switch {
				case rawDir != "" && strings.HasPrefix(m, typedDir):
					prefix, rest = rawDir, m[len(typedDir):]
				case quote != 0:
					prefix = string(quote)
				}
				c.Text = prefix + s.quoteFilename(m, rest, prefix == "", quote, opts&coptFullQuote != 0)
				if quote != 0 && c.Suffix == " " {
					c.Text += string(quote)
				}
				// A list shows the name as it is, not as it is quoted, as
				// readline shows a match.
				if c.Display == "" && c.Text != m {
					c.Display = m
				}
			}
		} else if opened {
			c.Text, c.Display = string(quote)+m+string(quote), m
		}
		if opts&coptNoSpace != 0 && c.Suffix == " " {
			c.Suffix = ""
		}
		out = append(out, c)
	}
	return out
}

// matchPath returns the path of the file that a match of file completion
// names, with a ~ and the variables of its directories expanded.
func (s *Shell) matchPath(m string) string {
	i := strings.LastIndexByte(m, '/')
	if i < 0 {
		return m
	}
	return s.expandDirname(m[:i+1]) + m[i+1:]
}

// dedupe drops each string that repeats the one before it.
func dedupe(list []string) []string {
	out := list[:0:0]
	seen := make(map[string]bool, len(list))
	for _, m := range list {
		if seen[m] {
			continue
		}
		seen[m] = true
		out = append(out, m)
	}
	return out
}

// isDir reports whether path names a directory, after symbolic links.
func (s *Shell) isDir(path string) bool {
	info, err := s.stat(path, false)
	return err == nil && info.IsDir()
}

// fileMode returns the mode of the file at path after a symbolic link is
// followed, with fs.ModeSymlink also set when path is a symbolic link. It
// is zero when there is no such file.
func (s *Shell) fileMode(path string) fs.FileMode {
	info, err := s.stat(path, false)
	if err != nil {
		return 0
	}
	mode := info.Mode()
	if l, err := s.stat(path, true); err == nil && l.Mode()&fs.ModeSymlink != 0 {
		mode |= fs.ModeSymlink
	}
	return mode
}

// expandTildePath expands a ~ or ~user at the start of path, for a look
// at the file that it names.
func expandTildePath(s *Shell, path string) string {
	if !strings.HasPrefix(path, "~") {
		return path
	}
	user, rest, _ := strings.Cut(path[1:], "/")
	home, ok := s.Home(user)
	if !ok {
		return path
	}
	if rest == "" && !strings.Contains(path, "/") {
		return home
	}
	return strings.TrimSuffix(home, "/") + "/" + rest
}

// openQuote returns the quote that word leaves open at its end, or 0.
func openQuote(word string) byte {
	var quote byte
	for i := 0; i < len(word); i++ {
		c := word[i]
		switch {
		case quote == '\'':
			if c == '\'' {
				quote = 0
			}
		case c == '\\':
			i++
		case quote == '"':
			if c == '"' {
				quote = 0
			}
		case c == '\'' || c == '"':
			quote = c
		}
	}
	return quote
}

// dequoteWord removes the quotes and the backslashes of a word that the
// user is typing, as readline does before it completes a file name. A
// quote that is not closed ends with the word.
func dequoteWord(word string) string {
	return dequoteIn(word, 0)
}

// dequoteText removes the quotes and the backslashes of text, as
// bash_dequote_text does: a text that starts with a quote is read as if
// that quote were open before it.
func dequoteText(text string) string {
	var quote byte
	if text != "" && (text[0] == '"' || text[0] == '\'') {
		quote = text[0]
	}
	return dequoteIn(text, quote)
}

// dequoteIn removes the quotes and the backslashes of word, which starts
// inside quote when quote is not 0, as bash_dequote_filename does.
func dequoteIn(word string, quote byte) string {
	if !strings.ContainsAny(word, `'"\`) {
		return word
	}
	var b strings.Builder
	for i := 0; i < len(word); i++ {
		c := word[i]
		switch {
		case quote == '\'':
			if c == '\'' {
				quote = 0
				continue
			}
		case c == '\\' && i+1 < len(word) && (quote == 0 || strings.IndexByte("$`\"\\\n", word[i+1]) >= 0):
			i++
			c = word[i]
		case c == '\\' && i+1 == len(word):
			continue
		case quote == '"' && c == '"':
			quote = 0
			continue
		case quote == 0 && (c == '\'' || c == '"'):
			quote = c
			continue
		}
		b.WriteByte(c)
	}
	return b.String()
}

// quoteFilename quotes name, the end of the match m that the line editor
// puts in, as bash quotes a file name: inside the quote that the word
// leaves open, or in single quotes with fullquote. Otherwise readline
// quotes m only when it holds one of filenameQuoteChars. bash then puts a
// backslash before each character of backslashQuoteChars, before a # that
// starts the word, and before each character of COMP_WORDBREAKS, as
// bash_quote_filename does with complete_fullquote. start is true when
// name starts the word. A ~ that starts the word gets a backslash only
// when a file of that name exists, so that ~/x still expands.
func (s *Shell) quoteFilename(m, name string, start bool, quote byte, fullquote bool) string {
	switch quote {
	case '\'':
		return strings.ReplaceAll(name, "'", `'\''`)
	case '"':
		var b strings.Builder
		for i := 0; i < len(name); i++ {
			if strings.IndexByte("\"$`\\", name[i]) >= 0 {
				b.WriteByte('\\')
			}
			b.WriteByte(name[i])
		}
		return b.String()
	}
	if fullquote && name != "" {
		return singleQuote(name)
	}
	if !strings.ContainsAny(m, filenameQuoteChars) {
		return name
	}
	breaks := s.wordBreaks()
	var b strings.Builder
	for i := 0; i < len(name); i++ {
		c := name[i]
		switch {
		case strings.IndexByte(backslashQuoteChars, c) >= 0,
			c == '#' && start && i == 0,
			strings.IndexByte(breaks, c) >= 0:
			b.WriteByte('\\')
		case c == '~' && start && i == 0:
			if _, err := s.stat(name, true); err == nil {
				b.WriteByte('\\')
			}
		}
		b.WriteByte(c)
	}
	return b.String()
}

// filenameQuoteChars are the characters that make readline quote a file
// name under bash, rl_filename_quote_characters.
const filenameQuoteChars = " \t\n\\\"'@<>=;|&()#$`?*[!:{~"

// backslashQuoteChars are the characters that bash quotes with a backslash
// in a file name, the default table of sh_backslash_quote.
const backslashQuoteChars = "\t\n !\"$&'()*,;<>?[\\]^`{|}"

// firstWord returns the first word of a command, the name of the command,
// as bash finds it for completion: up to the first blank that no quote
// holds.
func firstWord(line string) string {
	line = strings.TrimLeft(line, " \t\n")
	var quote byte
	for i := 0; i < len(line); i++ {
		c := line[i]
		switch {
		case quote != 0:
			if c == quote {
				quote = 0
			} else if c == '\\' && quote == '"' {
				i++
			}
		case c == '\\':
			i++
		case c == '\'' || c == '"':
			quote = c
		case c == ' ' || c == '\t' || c == '\n':
			return line[:i]
		}
	}
	return line
}

// BreakWord moves the start of the word of req past the last character
// of COMP_WORDBREAKS in it that no quote holds, as readline does with
// rl_completer_word_break_characters, so that the text after the = of
// KUBECONFIG=$HOME/Down or of --file=Down completes. The text after the =
// of an assignment in the place of a command completes as the name of a
// file, as in bash. The line editor calls it before it takes the start of
// the word that a completion replaces, and Complete calls it again, which
// changes nothing.
func (s *Shell) BreakWord(req CompletionRequest) CompletionRequest {
	if req.Kind != CompleteArgument && req.Kind != CompleteCommand && req.Kind != CompleteFile {
		return req
	}
	at := breakAt(req.Line[req.Start:req.Point], s.wordBreaks())
	if at == 0 {
		return req
	}
	if prefix := req.Line[req.Start : req.Start+at]; req.Kind == CompleteCommand && strings.HasSuffix(prefix, "=") {
		name := strings.TrimSuffix(strings.TrimSuffix(prefix, "="), "+")
		if base, _, ok := splitSubscript(name); ok {
			name = base
		}
		if validName(name) {
			req.Kind = CompleteFile
		}
	}
	req.Start += at
	return req
}

// breakAt returns the index in word just past its last character of breaks
// that is neither a blank nor a quote, and that no quote or backslash
// holds, or 0 when there is none.
func breakAt(word, breaks string) int {
	last := 0
	var quote byte
	for i := 0; i < len(word); i++ {
		c := word[i]
		switch {
		case quote == '\'':
			if c == '\'' {
				quote = 0
			}
		case quote == '"':
			if c == '\\' {
				i++
			} else if c == '"' {
				quote = 0
			}
		case c == '\\':
			i++
		case c == '\'' || c == '"':
			quote = c
		case c == ' ' || c == '\t' || c == '\n':
		case strings.IndexByte(breaks, c) >= 0:
			last = i + 1
		}
	}
	return last
}

// wordBreaks returns the characters that split COMP_WORDS: the value of
// COMP_WORDBREAKS, or the default of bash when it is not set.
func (s *Shell) wordBreaks() string {
	if v, ok := s.vars.get("COMP_WORDBREAKS"); ok {
		return v
	}
	return " \t\n\"'><=;|&(:"
}

// splitCompWords splits a command into the words of COMP_WORDS, as
// split_at_delims of bash does: the blanks of breaks separate words, and
// a run of the other characters of breaks is a word of its own. A quote
// keeps its characters in one word. It returns the words and the index of
// the word that holds the cursor at point. A cursor after a blank starts a
// new, empty word.
func splitCompWords(line string, point int, breaks string) ([]string, int) {
	isBlank := func(c byte) bool {
		return (c == ' ' || c == '\t' || c == '\n') && strings.IndexByte(breaks, c) >= 0
	}
	isBreak := func(c byte) bool {
		return strings.IndexByte(breaks, c) >= 0 && !isBlank(c) && c != '"' && c != '\''
	}
	var words []string
	cword := -1
	i := 0
	for {
		for i < len(line) && isBlank(line[i]) {
			i++
		}
		if i >= len(line) {
			break
		}
		start := i
		if isBreak(line[i]) {
			for i < len(line) && isBreak(line[i]) {
				i++
			}
		} else {
			i = skipCompWord(line, i, isBlank, isBreak)
		}
		if cword < 0 && point >= start && point <= i {
			cword = len(words)
		}
		words = append(words, line[start:i])
	}
	if cword < 0 {
		// The cursor is in blanks, or past the end: it starts a new word.
		n := 0
		for n < len(words) && wordEnd(line, words, n) < point {
			n++
		}
		words = slices.Insert(words, n, "")
		cword = n
	}
	return words, cword
}

// wordEnd returns where the word n of words ends in line.
func wordEnd(line string, words []string, n int) int {
	at := 0
	for i := 0; i <= n; i++ {
		j := strings.Index(line[at:], words[i])
		if j < 0 {
			return len(line)
		}
		at += j + len(words[i])
	}
	return at
}

// skipCompWord returns where the word that starts at i in line ends: at a
// blank or a break that no quote holds.
func skipCompWord(line string, i int, isBlank, isBreak func(byte) bool) int {
	var quote byte
	for ; i < len(line); i++ {
		c := line[i]
		switch {
		case quote == '\'':
			if c == '\'' {
				quote = 0
			}
		case quote == '"':
			if c == '\\' {
				i++
			} else if c == '"' {
				quote = 0
			}
		case c == '\\':
			i++
		case c == '\'' || c == '"':
			quote = c
		case isBlank(c) || isBreak(c):
			return i
		}
	}
	if i > len(line) {
		i = len(line)
	}
	return i
}
