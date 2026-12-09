package interp

// This file follows src/completion.rs of brush-core, and pcomplete.c of
// bash: how a specification of complete generates its words. compgen and
// the completion of the line editor both use it.

import (
	"bufio"
	"bytes"
	"io/fs"
	"slices"
	"strconv"
	"strings"

	"github.com/xo/hail/expand"
	"github.com/xo/hail/glob"
	"github.com/xo/hail/pattern"
	"github.com/xo/hail/vfs"
)

// compContext is the command around the word to complete, as the
// variables COMP_LINE, COMP_POINT, COMP_WORDS, COMP_CWORD, COMP_KEY and
// COMP_TYPE give it to a function of complete -F.
type compContext struct {
	line     string
	point    int
	words    []string
	cword    int
	key, typ int
	// cmd is the name of the command, the first argument of a function of
	// complete -F. compgen gives "compgen".
	cmd string
	// interactive is true for the completion of the line editor.
	interactive bool
	// text is the word that a function or a command of the specification
	// gets as $2, for the line editor. bash gives the text that readline
	// found, with its backslashes.
	text string
}

// genSpec generates the words of the specification cs for word, as
// gen_compspec_completions of bash does: the actions, the matches of -G,
// the words of -W, the replies of -F and the output of -C, then the
// filter of -X, then the prefix and the suffix, and then the directories
// of -o dirnames or -o plusdirs. restart is true when the function of -F
// asked for the completion to start again, with status 124. An error is
// one that changes the flow of the shell, such as exit.
func (s *Shell) genSpec(cs *compSpec, ctx *compContext, word string) (out []string, restart bool, err error) {
	out = s.genActions(cs.actions, word)
	if cs.has&cargGlob != 0 {
		out = append(out, s.globMatches(cs.globPat)...)
	}
	if cs.has&cargWords != 0 {
		// compgen matches the words with its word dequoted, as
		// gen_wordlist_matches of bash does. A specification of the line
		// editor has its word dequoted already.
		match := word
		if s.comp.compgen {
			match = dequoteText(word)
		}
		words, err := s.wordList(cs.words, match)
		if err != nil {
			return nil, false, err
		}
		out = append(out, words...)
	}
	if cs.has&cargFunc != 0 {
		replies, again, err := s.compFunction(cs.funcName, ctx, word)
		if err != nil {
			return nil, false, err
		}
		if again {
			return nil, true, nil
		}
		out = append(out, replies...)
	}
	if cs.has&cargCommand != 0 {
		lines, err := s.compCommand(cs.command, ctx, word)
		if err != nil {
			return nil, false, err
		}
		out = append(out, lines...)
	}
	if cs.has&cargFilter != 0 {
		out = s.filterMatches(out, cs.filterPat, word)
	}
	if cs.has&(cargPrefix|cargSuffix) != 0 {
		for i, m := range out {
			out[i] = cs.prefix + m + cs.suffix
		}
	}
	switch {
	case len(out) == 0 && cs.options&coptDirnames != 0:
		out = s.fileCompletions(word, true)
	case cs.options&coptPlusDirs != 0:
		out = append(out, s.fileCompletions(word, true)...)
	}
	return out, false, nil
}

// genOrder lists the actions in the order that gen_action_completions of
// bash generates them: the lists of names first, then the commands, the
// files, the users, the groups and the services, and the directories last.
var genOrder = []compActions{
	cactAlias, cactArrayVar, cactBinding, cactBuiltin, cactDisabled, cactEnabled, cactExport,
	cactFunction, cactHelpTopic, cactHostname, cactJob, cactKeyword, cactRunning, cactSetopt,
	cactShopt, cactSignal, cactStopped, cactVariable, cactCommand, cactFile, cactUser, cactGroup,
	cactService, cactDirectory,
}

// genActions generates the words of the actions acts that start with
// word, each action once, in the order of bash.
func (s *Shell) genActions(acts compActions, word string) []string {
	var out []string
	add := func(list []string) {
		for _, w := range list {
			if strings.HasPrefix(w, word) {
				out = append(out, w)
			}
		}
	}
	for _, act := range genOrder {
		if acts&act == 0 {
			continue
		}
		switch act {
		case cactAlias:
			add(sortedKeys(s.aliases))
		case cactArrayVar:
			add(s.variablesWhere(func(v *variable) bool {
				return v.kind == expand.Indexed || v.kind == expand.Associative
			}))
		case cactBinding:
			add(bindingNames())
		case cactBuiltin:
			add(s.builtinNames(func(name string) bool { return true }))
		case cactCommand:
			out = append(out, s.commandNames(word)...)
		case cactDirectory:
			out = append(out, s.compgenDirs(word)...)
		case cactDisabled:
			add(s.builtinNames(func(name string) bool { return s.disabled[name] }))
		case cactEnabled:
			add(s.builtinNames(func(name string) bool { return !s.disabled[name] }))
		case cactExport:
			add(s.variablesWhere(func(v *variable) bool { return v.exported && v.set }))
		case cactFile:
			out = append(out, s.compgenFiles(word)...)
		case cactFunction:
			add(sortedKeys(s.funcs))
		case cactGroup:
			add(s.fileField("/etc/group", 0))
		case cactHelpTopic:
			add(helpTopicNames())
		case cactHostname:
			add(s.hostNames())
		case cactKeyword:
			add(keywordOrder)
		case cactService:
			out = append(out, s.serviceNames(word)...)
		case cactSetopt:
			for _, o := range setOptions {
				add([]string{o.name})
			}
		case cactShopt:
			add(s.opts.names())
		case cactSignal:
			add(signalNames())
		case cactUser:
			add(s.fileField("/etc/passwd", 0))
		case cactVariable:
			add(s.variableNames(""))
		case cactJob:
			add(s.jobNames(nil))
		case cactRunning:
			add(s.jobNames(func(j *job) bool {
				stopped, _ := j.stopped()
				return !stopped && !j.ended()
			}))
		case cactStopped:
			add(s.jobNames(func(j *job) bool {
				stopped, _ := j.stopped()
				return stopped
			}))
		}
	}
	return out
}

// sortedKeys returns the keys of m, sorted.
func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}

// keywordOrder lists the reserved words in the order that bash keeps
// them, which compgen -k gives.
var keywordOrder = []string{
	"if", "then", "else", "elif", "fi", "case", "esac", "for", "select",
	"while", "until", "do", "done", "in", "function", "time", "{", "}", "!",
	"[[", "]]", "coproc",
}

// variableNames returns the names of the variables that are set and start
// with prefix, sorted.
func (s *Shell) variableNames(prefix string) []string {
	return slices.DeleteFunc(s.variablesWhere(func(v *variable) bool { return v.set }), func(n string) bool {
		return !strings.HasPrefix(n, prefix)
	})
}

// variablesWhere returns the names of the variables for which keep is true,
// sorted.
func (s *Shell) variablesWhere(keep func(*variable) bool) []string {
	var names []string
	for name, v := range s.vars.visible() {
		if keep(v) {
			names = append(names, name)
		}
	}
	slices.Sort(names)
	return names
}

// builtinNames returns the names of the builtins for which keep is true,
// sorted.
func (s *Shell) builtinNames(keep func(string) bool) []string {
	var names []string
	for name := range builtins {
		if keep(name) {
			names = append(names, name)
		}
	}
	for _, name := range s.loadedNames() {
		if keep(name) {
			names = append(names, name)
		}
	}
	slices.Sort(names)
	return names
}

// helpTopicNames returns the topics of help, as bash names them: the
// builtins, and the compound commands that help describes, sorted.
func helpTopicNames() []string {
	names := sortedKeys(helpTopics)
	for _, t := range []string{"!", "%", "(( ... ))", "[[ ... ]]", "case", "coproc", "for", "for ((",
		"function", "if", "select", "time", "until", "variables", "while", "{ ... }"} {
		if _, ok := helpTopics[t]; !ok {
			names = append(names, t)
		}
	}
	slices.Sort(names)
	return slices.Compact(names)
}

// bindingNames returns the names of the commands of the line editor, as
// bind -l lists them. A user binds a key to each one.
func bindingNames() []string {
	return readlineFuncs
}

// signalNames returns the names of the signals, as compgen -A signal gives
// them: EXIT, the signals by number, and then DEBUG, ERR and RETURN.
func signalNames() []string {
	names := []string{"EXIT"}
	for _, e := range signalTable() {
		names = append(names, e.name)
	}
	return append(names, "DEBUG", "ERR", "RETURN")
}

// fileField returns the field n of each line of a file of the form of
// /etc/passwd, in the order of the file, as getpwent and getgrent of C
// read it.
func (s *Shell) fileField(path string, n int) []string {
	data, err := s.readFile(path)
	if err != nil {
		return nil
	}
	var out []string
	sc := bufio.NewScanner(bytes.NewReader(data))
	for sc.Scan() {
		line := sc.Text()
		if line == "" || line[0] == '#' {
			continue
		}
		f := strings.Split(line, ":")
		if n < len(f) && f[n] != "" {
			out = append(out, f[n])
		}
	}
	return out
}

// userNames returns the names of the users that start with prefix, from
// /etc/passwd, sorted, for the completion of a line.
func (s *Shell) userNames(prefix string) []string {
	out := slices.DeleteFunc(s.fileField("/etc/passwd", 0), func(n string) bool {
		return !strings.HasPrefix(n, prefix)
	})
	slices.Sort(out)
	return slices.Compact(out)
}

// hostNames returns the names of the hosts in the file that HOSTFILE
// names, or else in /etc/hosts, in the order of the file, as
// snarf_hosts_from_file of bash reads it: a line skips its first word when
// it starts with a digit, a word that starts with # ends the line, and
// "$include file" reads another file.
func (s *Shell) hostNames() []string {
	path, ok := s.vars.get("HOSTFILE")
	if !ok {
		path, ok = s.vars.get("hostname_completion_file")
	}
	if !ok {
		path = "/etc/hosts"
	}
	var out []string
	s.readHosts(vfs.Abs(s.dir, path), &out, 0)
	return out
}

// readHosts adds the names of the hosts in the file path to out. depth
// counts the files of $include, so that a file that includes itself ends.
func (s *Shell) readHosts(path string, out *[]string, depth int) {
	data, err := s.readFile(path)
	if err != nil || depth > 16 {
		return
	}
	for _, line := range strings.Split(string(data), "\n") {
		f := strings.Fields(line)
		if len(f) == 0 || f[0][0] == '#' {
			continue
		}
		if f[0] == "$include" && strings.HasPrefix(strings.TrimLeft(line, " \t\r"), "$include ") {
			if len(f) > 1 {
				s.readHosts(vfs.Abs(s.dir, f[1]), out, depth+1)
			}
			continue
		}
		if f[0][0] >= '0' && f[0][0] <= '9' {
			f = f[1:]
		}
		for _, name := range f {
			if name[0] == '#' {
				break
			}
			*out = append(*out, name)
		}
	}
}

// serviceNames returns the names of the services of /etc/services that
// start with word, in the order of the file, as getservent of C reads it.
// A line gives its name, or else its first alias that starts with word.
func (s *Shell) serviceNames(word string) []string {
	data, err := s.readFile("/etc/services")
	if err != nil {
		return nil
	}
	var out []string
	for _, line := range strings.Split(string(data), "\n") {
		line, _, _ = strings.Cut(line, "#")
		f := strings.Fields(line)
		if len(f) < 2 {
			continue
		}
		if strings.HasPrefix(f[0], word) {
			out = append(out, f[0])
			continue
		}
		for _, alias := range f[2:] {
			if strings.HasPrefix(alias, word) {
				out = append(out, alias)
				break
			}
		}
	}
	return out
}

// commandNames returns the commands whose names start with word, as the
// completion of a command name in bash finds them: the aliases, the
// reserved words, the functions and the builtins that are on, and then
// the files that can run in each directory of PATH. A word with a "/"
// gives the files that can run, and the directories.
func (s *Shell) commandNames(word string) []string {
	if strings.Contains(word, "/") {
		return s.commandFiles(word)
	}
	var out []string
	add := func(list []string) {
		for _, w := range list {
			if strings.HasPrefix(w, word) {
				out = append(out, w)
			}
		}
	}
	add(sortedKeys(s.aliases))
	add(keywordOrder)
	add(sortedKeys(s.funcs))
	add(s.builtinNames(func(name string) bool { return !s.disabled[name] }))
	path, ok := s.vars.get("PATH")
	if !ok {
		return out
	}
	for _, dir := range s.splitPath(path) {
		if dir == "" {
			dir = "."
		}
		abs := vfs.Abs(s.dir, dir)
		fsys, name, err := s.ns.Resolve(abs)
		if err != nil {
			continue
		}
		entries, err := fs.ReadDir(fsys, name)
		if err != nil {
			continue
		}
		for _, e := range entries {
			n := e.Name()
			if !strings.HasPrefix(n, word) {
				continue
			}
			full := strings.TrimSuffix(abs, "/") + "/" + n
			if s.canRun(full) {
				out = append(out, n)
			}
		}
	}
	return out
}

// canRun reports whether path names a file, not a directory, that the user
// can run.
func (s *Shell) canRun(path string) bool {
	fsys, name, err := s.ns.Resolve(path)
	if err != nil {
		return false
	}
	info, err := fs.Stat(fsys, name)
	if err != nil || info.IsDir() {
		return false
	}
	return s.canExec(fsys, name)
}

// commandFiles returns the files that start with the path word and that
// can run, and the directories, for the name of a command with a "/".
func (s *Shell) commandFiles(word string) []string {
	var out []string
	for _, m := range s.fileCompletions(word, false) {
		p := vfs.Abs(s.dir, expandTildePath(s, m))
		if s.isDir(p) || s.canRun(p) {
			out = append(out, m)
		}
	}
	return out
}

// compgenFiles returns the files for the action -f, as
// pcomp_filename_completion_function of bash and then
// rl_filename_completion_function of readline find them.
//
// A specification of the line editor gets word dequoted already. compgen
// in an interactive shell with line editing removes the quotes and the
// backslashes of word, as bash_dequote_filename does, so that the word
// '\~/Dow' that bash-completion quotes with %q completes as ~/Dow. A shell
// with no line editor completes the word as it is, as bash does.
//
// While a specification runs for the line editor, compgen dequotes word
// only when it is a quoted empty string for an empty text, or when a
// function gives it with quotes in place of the text, as bash-completion
// does. Then readline dequotes the directory and the name again, when a
// quote or a backslash came before the cursor.
func (s *Shell) compgenFiles(word string) []string {
	l := s.comp.line
	switch {
	case !s.comp.compgen:
		return s.fileCompletions(word, false)
	case l == nil:
		if s.opts.interactive && (s.opts.on("emacs") || s.opts.on("vi")) {
			word = dequoteWord(word)
		}
		return s.fileCompletions(word, false)
	case l.text == "" && (word == "''" || word == `""`),
		word != l.text && s.funcDepth > 0 && strings.ContainsAny(word, `'"\`):
		word = dequoteIn(word, l.quote)
	}
	if !l.foundQuote {
		return s.fileCompletions(word, false)
	}
	return s.readlineFiles(word, l.quote, false)
}

// compgenDirs returns the directories for the action -d, as
// bash_directory_completion_matches of bash finds them. While a
// specification runs for the line editor, compgen removes the quotes and
// the backslashes of word when the line holds none before the cursor.
// Otherwise readline removes them from the directory and the name.
// Elsewhere compgen completes the word as it is.
func (s *Shell) compgenDirs(word string) []string {
	l := s.comp.line
	switch {
	case !s.comp.compgen || l == nil:
		return s.fileCompletions(word, true)
	case !l.foundQuote:
		return s.fileCompletions(dequoteIn(word, l.quote), true)
	}
	return s.readlineFiles(word, l.quote, true)
}

// readlineFiles returns the files whose paths start with word, or only the
// directories with dirsOnly, as fileCompletions does, after readline
// removes the quotes and the backslashes of the directory and the name in
// word, with quote open at their start. The directory is read as word
// names it.
func (s *Shell) readlineFiles(word string, quote byte, dirsOnly bool) []string {
	dirPart, base := "", word
	if i := strings.LastIndexByte(word, '/'); i >= 0 {
		dirPart, base = word[:i+1], word[i+1:]
	}
	shown := dequoteIn(dirPart, quote)
	var out []string
	for _, m := range s.fileCompletions(dirPart+dequoteIn(base, quote), dirsOnly) {
		out = append(out, shown+m[len(dirPart):])
	}
	return out
}

// fileCompletions returns the files whose paths start with word, as
// rl_filename_completion_function of readline finds them, or only the
// directories with dirsOnly. The part of word up to its last "/" is kept
// as the user typed it, and a ~ or a variable in it is expanded only to
// read the directory, as bash does. An empty name lists every file but "."
// and "..".
func (s *Shell) fileCompletions(word string, dirsOnly bool) []string {
	dirPart, base := "", word
	if i := strings.LastIndexByte(word, '/'); i >= 0 {
		dirPart, base = word[:i+1], word[i+1:]
	}
	dir := s.dir
	if dirPart != "" {
		dir = vfs.Abs(s.dir, s.expandDirname(dirPart))
	}
	fsys, name, err := s.ns.Resolve(dir)
	if err != nil {
		return nil
	}
	entries, err := fs.ReadDir(fsys, name)
	if err != nil {
		return nil
	}
	names := []string{".", ".."}
	for _, e := range entries {
		names = append(names, e.Name())
	}
	var out []string
	for _, n := range names {
		switch {
		case base == "":
			if n == "." || n == ".." {
				continue
			}
		case !strings.HasPrefix(n, base):
			continue
		}
		if dirsOnly && !s.isDir(strings.TrimSuffix(dir, "/")+"/"+n) {
			continue
		}
		out = append(out, dirPart+n)
	}
	return out
}

// expandDirname gives the directory part of a word to complete, as the
// directory hook of bash gives it, to read the directory. A ~ at its start,
// a variable, or a ${...} with its closing brace makes the hook expand
// the directory, unless the directory exists as it is written. A command
// substitution in it does not run. Otherwise the hook only removes the
// quotes and the backslashes, with the quote that the line leaves open.
func (s *Shell) expandDirname(dir string) string {
	var quote byte
	if l := s.comp.line; l != nil {
		quote = l.quote
	}
	plain := dequoteIn(dir, quote)
	if !dirExpands(dir) {
		return plain
	}
	if _, err := s.stat(strings.TrimSuffix(plain, "/"), true); err == nil {
		return plain
	}
	if strings.Contains(dir, "$(") || strings.Contains(dir, "`") {
		return dir
	}
	cfg := s.expandConfig()
	cfg.NoUnset = false
	cfg.Subst = func(string, bool) (string, error) { return "", nil }
	v, err := expand.Literal(cfg, dir)
	if err != nil {
		return dir
	}
	return v
}

// dirExpands reports whether the directory hook of bash expands dir, as
// bash_check_expchar finds it: a $ that does not start a ${ or a $( with
// no closer, a ~ at the start, or a backquote.
func dirExpands(dir string) bool {
	if i := strings.IndexByte(dir, '$'); i >= 0 {
		closer := byte(0)
		if i+1 < len(dir) {
			switch dir[i+1] {
			case '{':
				closer = '}'
			case '(':
				closer = ')'
			}
		}
		return closer == 0 || strings.IndexByte(dir[i+2:], closer) >= 0
	}
	return strings.HasPrefix(dir, "~") || strings.Contains(dir, "`")
}

// globMatches returns the files that the pattern of complete -G matches.
func (s *Shell) globMatches(pat string) []string {
	cfg := s.expandConfig()
	gc := &glob.Config{
		Namespace: s.ns,
		Dir:       s.dir,
		DotGlob:   cfg.DotGlob,
		GlobStar:  cfg.GlobStar,
		MatchDots: !cfg.GlobSkipDots,
	}
	if cfg.ExtGlob {
		gc.Mode |= pattern.ExtGlob
	}
	if cfg.NoCaseGlob {
		gc.Mode |= pattern.NoCase
	}
	return glob.Expand(pat, gc)
}

// filterMatches drops the matches that the pattern of complete -X matches.
// A "&" in the pattern stands for word, and "\&" for a "&". A pattern that
// starts with "!" keeps only the matches instead, unless extglob reads the
// "!" as the start of !(...).
func (s *Shell) filterMatches(list []string, pat, word string) []string {
	ext := s.opts.shopt["extglob"]
	not := strings.HasPrefix(pat, "!") && (!ext || !strings.HasPrefix(pat, "!("))
	if not {
		pat = pat[1:]
	}
	if strings.Contains(pat, "&") {
		var b strings.Builder
		for i := 0; i < len(pat); i++ {
			switch {
			case pat[i] == '\\' && i+1 < len(pat) && pat[i+1] == '&':
				b.WriteString(`\&`)
				i++
			case pat[i] == '&':
				b.WriteString(pattern.Quote(word))
			default:
				b.WriteByte(pat[i])
			}
		}
		pat = b.String()
	}
	var mode pattern.Mode
	if ext {
		mode |= pattern.ExtGlob
	}
	if s.opts.shopt["nocasematch"] {
		mode |= pattern.NoCase
	}
	return slices.DeleteFunc(list, func(m string) bool {
		return pattern.Match(pat, m, mode) != not
	})
}

// wordList returns the words of the list of complete -W that start with
// word. The list splits at the characters of IFS, with quotes kept, and
// then each piece expands as a word does, with no filename expansion. A
// quote left open closes at the end of the list.
func (s *Shell) wordList(list, word string) ([]string, error) {
	ifs, ok := s.vars.get("IFS")
	if !ok {
		ifs = " \t\n"
	}
	cfg := s.expandConfig()
	cfg.NoGlob = true
	var out []string
	for _, w := range splitWordList(list, ifs) {
		fields, err := expand.Fields(cfg, closeWord(w))
		if err != nil {
			return nil, s.expandFailed(err)
		}
		for _, f := range fields {
			if strings.HasPrefix(f, word) {
				out = append(out, f)
			}
		}
	}
	return out, nil
}

// splitWordList splits the list of complete -W at the characters of ifs,
// as split_at_delims of bash does. A blank of ifs separates words, and
// each other character of ifs ends a word. A quote, $'...', $(...),
// ${...} and `...` keep their characters in one word. Empty words are
// dropped.
func splitWordList(list, ifs string) []string {
	var words []string
	var b strings.Builder
	flush := func() {
		if b.Len() > 0 {
			words = append(words, b.String())
			b.Reset()
		}
	}
	for i := 0; i < len(list); {
		c := list[i]
		if strings.IndexByte(ifs, c) >= 0 {
			flush()
			i++
			continue
		}
		end := skipQuoted(list, i)
		b.WriteString(list[i:end])
		i = end
	}
	flush()
	return words
}

// skipQuoted returns where the piece of text that starts at i ends: after
// one character, or after a whole quote, escape or substitution.
func skipQuoted(text string, i int) int {
	n := len(text)
	switch c := text[i]; {
	case c == '\\':
		return min(i+2, n)
	case c == '\'':
		if j := strings.IndexByte(text[i+1:], '\''); j >= 0 {
			return i + j + 2
		}
		return n
	case c == '"':
		for j := i + 1; j < n; j++ {
			switch text[j] {
			case '\\':
				j++
			case '"':
				return j + 1
			case '`':
				j = skipQuoted(text, j) - 1
			case '$':
				// $'...' is no quote inside double quotes.
				if j+1 < n && (text[j+1] == '(' || text[j+1] == '{') {
					j = skipQuoted(text, j) - 1
				}
			}
		}
		return n
	case c == '`':
		for j := i + 1; j < n; j++ {
			switch text[j] {
			case '\\':
				j++
			case '`':
				return j + 1
			}
		}
		return n
	case c == '$' && i+1 < n && text[i+1] == '\'':
		for j := i + 2; j < n; j++ {
			switch text[j] {
			case '\\':
				j++
			case '\'':
				return j + 1
			}
		}
		return n
	case c == '$' && i+1 < n && (text[i+1] == '(' || text[i+1] == '{'):
		open, closer := text[i+1], byte(')')
		if open == '{' {
			closer = '}'
		}
		depth := 0
		for j := i + 1; j < n; {
			switch text[j] {
			case open:
				depth++
			case closer:
				depth--
				if depth == 0 {
					return j + 1
				}
			case '\'', '"', '`', '\\':
				j = skipQuoted(text, j)
				continue
			case '$':
				if j+1 < n && (text[j+1] == '(' || text[j+1] == '{' || text[j+1] == '\'') {
					j = skipQuoted(text, j)
					continue
				}
			}
			j++
		}
		return n
	}
	return i + 1
}

// closeWord closes a quote that word leaves open at its end, as bash does
// for a word of complete -W. A backslash that ends the word is dropped,
// except in single quotes.
func closeWord(word string) string {
	var quote string
	for i := 0; i < len(word); i++ {
		c := word[i]
		switch {
		case quote == "'":
			if c == '\'' {
				quote = ""
			}
		case quote == "$'":
			if c == '\\' {
				i++
			} else if c == '\'' {
				quote = ""
			}
		case quote == `"`:
			if c == '\\' {
				i++
			} else if c == '"' {
				quote = ""
			}
		case c == '\\':
			i++
		case c == '$' && i+1 < len(word) && word[i+1] == '\'':
			quote = "$'"
			i++
		case c == '\'' || c == '"':
			quote = string(c)
		}
	}
	trailing := strings.HasSuffix(word, `\`) && !strings.HasSuffix(word, `\\`)
	switch quote {
	case "'":
		return word + "'"
	case "$'":
		if trailing {
			word = word[:len(word)-1]
		}
		return word + "'"
	case `"`:
		if trailing {
			word = word[:len(word)-1]
		}
		return word + `"`
	}
	if trailing {
		word = word[:len(word)-1]
	}
	return word
}

// compVarNames are the variables that a function of complete -F or a
// command of complete -C gets.
var compVarNames = []string{"COMP_LINE", "COMP_POINT", "COMP_KEY", "COMP_TYPE", "COMP_WORDS", "COMP_CWORD"}

// bindCompVars sets the variables of the completion ctx. With export, the
// scalars are exported, for a command of complete -C.
func (s *Shell) bindCompVars(ctx *compContext, export bool) {
	set := func(name, value string) {
		v := s.vars.declare(name)
		if v.readonly {
			return
		}
		v.kind, v.idx, v.assoc = expand.Scalar, nil, nil
		v.value, v.set, v.exported = value, true, export
	}
	set("COMP_LINE", ctx.line)
	set("COMP_POINT", strconv.Itoa(ctx.point))
	set("COMP_KEY", strconv.Itoa(ctx.key))
	set("COMP_TYPE", strconv.Itoa(ctx.typ))
	if export {
		return
	}
	v := s.vars.declare("COMP_WORDS")
	if !v.readonly {
		v.kind, v.value, v.assoc = expand.Indexed, "", nil
		v.idx = &indexedArray{}
		for i, w := range ctx.words {
			v.idx.set(int64(i), w)
		}
		v.set = true
	}
	set("COMP_CWORD", strconv.Itoa(ctx.cword))
}

// unbindCompVars unsets the variables of a completion, as bash does after
// the function or the command of a specification runs.
func (s *Shell) unbindCompVars() {
	for _, name := range compVarNames {
		_ = s.vars.unset(name)
	}
}

// compFunction runs the function of complete -F with the name of the
// command, the word, and the word before it, and returns the words of
// COMPREPLY. again is true when the function ends with status 124, which
// asks for the completion to start again.
func (s *Shell) compFunction(name string, ctx *compContext, word string) (replies []string, again bool, err error) {
	fn := s.funcs[name]
	if fn == nil {
		s.errorf("completion: function `%s' not found", name)
		return nil, false, nil
	}
	prev := ""
	if ctx.cword > 0 && ctx.cword-1 < len(ctx.words) {
		prev = ctx.words[ctx.cword-1]
	}
	s.bindCompVars(ctx, false)
	if ctx.interactive {
		word = ctx.text
	}
	err = s.call(fn, []string{name, ctx.cmd, word, prev})
	s.unbindCompVars()
	defer func() { _ = s.vars.unset("COMPREPLY") }()
	if err != nil {
		return nil, false, err
	}
	if s.status == 124 {
		// compgen does not start again, and gives no word.
		return nil, ctx.interactive, nil
	}
	v := s.vars.lookup("COMPREPLY")
	if v == nil || !v.set {
		return nil, false, nil
	}
	if v.kind == expand.Scalar {
		return []string{v.value}, false, nil
	}
	return v.Values(), false, nil
}

// compCommand runs the command of complete -C with the name of the
// command, the word, and the word before it, in a command substitution,
// and returns the lines of its output. A backslash before a new line joins
// two lines.
func (s *Shell) compCommand(command string, ctx *compContext, word string) ([]string, error) {
	prev := ""
	if ctx.cword > 0 && ctx.cword-1 < len(ctx.words) {
		prev = ctx.words[ctx.cword-1]
	}
	if ctx.interactive {
		word = ctx.text
	}
	text := command + " " + singleQuote(ctx.cmd) + " " + singleQuote(word) + " " + singleQuote(prev)
	s.bindCompVars(ctx, true)
	out, err := s.substitute(text, false)
	s.unbindCompVars()
	if err != nil {
		return nil, err
	}
	var lines []string
	var b strings.Builder
	for i := 0; i < len(out); i++ {
		switch {
		case out[i] == '\\' && i+1 < len(out) && out[i+1] == '\n':
			i++
		case out[i] == '\n':
			lines = append(lines, b.String())
			b.Reset()
		default:
			b.WriteByte(out[i])
		}
	}
	if b.Len() > 0 {
		lines = append(lines, b.String())
	}
	return lines, nil
}
