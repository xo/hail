package expand

// This file follows src/expansion.rs of brush-core: the steps of the
// expansion of a word, in the order of bash.

import (
	"errors"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/xo/hail/arith"
	"github.com/xo/hail/pattern"
	"github.com/xo/hail/syntax"
	"github.com/xo/hail/vfs"
)

// DefaultIFS is the value that field splitting uses when IFS is unset: a
// space, a tab and a new line.
const DefaultIFS = " \t\n"

// Kind is the kind of value of a variable.
type Kind int

// The kinds of value.
const (
	// Scalar is a variable with one value.
	Scalar Kind = iota
	// Indexed is an array indexed by integers.
	Indexed
	// Associative is an array indexed by strings.
	Associative
)

// Var is a variable of the shell, as expansion reads it.
type Var interface {
	// Kind returns the kind of value of the variable.
	Kind() Kind
	// IsSet reports whether the variable has a value. An array that was
	// given a value is set, even when it holds no element.
	IsSet() bool
	// Index returns the element at the index i of an indexed array, or the
	// value of a scalar for the index 0. A negative i counts back from the
	// end of the array. bad is true when it counts back past the start.
	Index(i int64) (value string, ok, bad bool)
	// Key returns the element at the key k of an associative array.
	Key(k string) (string, bool)
	// Keys returns the indices or the keys of the elements, in order. A
	// scalar that is set has the one index 0.
	Keys() []string
	// Values returns the values of the elements, in order.
	Values() []string
	// Attrs returns the letters of the attributes of the variable, as
	// ${x@a} gives them, such as "ax".
	Attrs() string
}

// Counter is a Var that counts its elements without a copy of them, for
// ${#a[@]}. Expansion counts the values of a Var that does not implement
// it.
type Counter interface {
	// Len returns the number of elements, as len(Values()) does.
	Len() int
}

// Env gives expansion the parameters of the shell. Its methods of
// arith.Env give arithmetic the variables.
type Env interface {
	arith.Env
	// Param returns the value of the variable name, or of the special
	// parameter name, such as "?", "#", "$", "!", "-" or "0". For an array,
	// it returns the element 0. The bool is false when the parameter is
	// not set.
	Param(name string) (string, bool)
	// Positional returns the positional parameters, from $1 on.
	Positional() []string
	// Lookup returns the variable name, or nil when there is none.
	Lookup(name string) Var
	// Assign sets the variable name to value, as ${x:=value} does, with
	// the attributes of the variable.
	Assign(name, value string) error
	// AssignElement sets the element of the array name at key to value.
	// key is the decimal index of an indexed array, or a key.
	AssignElement(name, key, value string) error
	// Names returns the names of the variables that start with prefix and
	// are set, sorted, as ${!prefix*} gives them.
	Names(prefix string) []string
	// Home returns the home directory of the user user, or of the shell
	// for "", as ~ and ~user give it.
	Home(user string) (string, bool)
}

// NameRefs is an [Env] whose variables can be name references, as declare
// -n makes them. Env reads and assigns through a name reference itself.
// ${!name} of a name reference gives the name that it refers to.
type NameRefs interface {
	// RefName returns the value of the name reference name: the name of
	// the variable that it refers to. The bool is false when name is not
	// a name reference that is set.
	RefName(name string) (string, bool)
}

// Config holds what an expansion needs from the shell.
type Config struct {
	// Env gives the parameters.
	Env Env
	// NoUnset makes the expansion of a parameter that is not set fail with
	// an [*UnsetError], as set -u asks.
	NoUnset bool
	// NoGlob turns off filename expansion, as set -f does.
	NoGlob bool
	// NoGlobIgnore keeps GLOBIGNORE without effect, as in a privileged shell.
	NoGlobIgnore bool
	// NoBrace turns off brace expansion, as set +B does.
	NoBrace bool
	// Options are the options of the parser of words.
	Options syntax.ParserOptions

	// Namespace and Dir give the files and the working directory for
	// filename expansion.
	Namespace vfs.Namespace
	Dir       string
	// ExtGlob, NullGlob, FailGlob, NoCaseGlob, DotGlob, GlobStar and
	// NoCaseMatch are the options of shopt of the same names.
	ExtGlob, NullGlob, FailGlob, NoCaseGlob, DotGlob, GlobStar, NoCaseMatch bool
	// GlobSkipDots is shopt globskipdots: a pattern never matches "." and
	// "..".
	GlobSkipDots bool
	// PatsubReplacement is shopt patsub_replacement: a "&" in the text of
	// ${x/pattern/text} stands for the match.
	PatsubReplacement bool
	// UTF8 is true when the locale of the shell uses UTF-8. ${#x} and
	// ${x:offset:length} then count characters, and not bytes, and a
	// pattern matches characters.
	UTF8 bool
	// Big5 is true when the locale of the shell uses Big5, as zh_TW.big5
	// does. A character is then a character of Big5, as UTF8 makes it a
	// character of UTF-8.
	Big5 bool
	// Warn reports a problem that does not stop the expansion, such as
	// "a: bad array subscript" for ${a[-9]}. A nil Warn drops it.
	Warn func(msg string)
	// ErrExit is true with set -e. A problem that Warn reports is then an
	// error that stops the expansion, as report_error of bash ends the
	// shell with set -e.
	ErrExit bool
	// Subst runs the command of a command substitution, $(command) or
	// `command`, and returns its output with the new lines at its end
	// removed. backquoted is true for `command`. An error of Subst stops
	// the expansion, and the expansion returns it as it is. With a nil
	// Subst, a command substitution fails with an [*UnsupportedError].
	Subst func(command string, backquoted bool) (string, error)
	// FuncSubst runs the command of the ${ command; } of bash 5.3 in the
	// shell itself, and returns its output without the new lines at its
	// end. With value true, for ${| command; }, it returns the value of
	// REPLY after the command instead. An error of FuncSubst stops the
	// expansion. Without FuncSubst, the expansion fails with an
	// [*UnsupportedError].
	FuncSubst func(command string, value bool) (string, error)
	// ProcSubst starts the command of a process substitution in a word, as
	// in x=<(command) or a<(command)b, and returns the name of the file
	// that the word gets, such as /dev/fd/63. An error of ProcSubst stops
	// the expansion, and the expansion returns it as it is. With a nil
	// ProcSubst, a process substitution fails with an [*UnsupportedError].
	ProcSubst func(kind syntax.ProcessSubstitutionKind, command string) (string, error)
	// Prompt expands a value as a prompt string, for ${x@P}: the escapes
	// of a prompt, such as \w, and then the second pass of [Prompt]. An
	// error of Prompt stops the expansion. With a nil Prompt, ${x@P}
	// expands only the escapes that need nothing from the shell, such as
	// \n and \e.
	Prompt func(text string) (string, error)
}

// Fields expands word and splits the result into fields: brace expansion,
// then tilde, parameter and arithmetic expansion, then field splitting,
// filename expansion and quote removal, in the order of bash.
func Fields(cfg *Config, word string) ([]string, error) {
	return fields(cfg, word, false)
}

// AssignmentFields expands a word as Fields does. But when the word has
// the form of an assignment, such as FOO=~/bin, a tilde after its first
// "=" and a tilde after a ":" expand too, as bash expands an argument or a
// word of a for loop outside the POSIX mode. A word that brace expansion
// changes no longer counts as an assignment, and expands as Fields
// expands it.
func AssignmentFields(cfg *Config, word string) ([]string, error) {
	return fields(cfg, word, assignmentShaped(word))
}

// assignmentShaped reports whether word has the form of an assignment: a
// name, a subscript in brackets or none, and "=" or "+=".
func assignmentShaped(word string) bool {
	i := 0
	for i < len(word) && isNameByte(word[i], i == 0) {
		i++
	}
	if i == 0 {
		return false
	}
	if i < len(word) && word[i] == '[' {
		end := strings.IndexByte(word[i:], ']')
		if end < 0 {
			return false
		}
		i += end + 1
	}
	rest := word[i:]
	return strings.HasPrefix(rest, "=") || strings.HasPrefix(rest, "+=")
}

// isNameByte reports whether c can be in the name of a variable. A digit
// cannot start a name.
func isNameByte(c byte, first bool) bool {
	return c == '_' || 'a' <= c && c <= 'z' || 'A' <= c && c <= 'Z' || !first && '0' <= c && c <= '9'
}

// fields expands word into fields, for Fields and AssignmentFields.
func fields(cfg *Config, word string, assignment bool) ([]string, error) {
	words := []string{word}
	var braceErr error
	if !cfg.NoBrace {
		words, braceErr = Braces(cfg, word)
	}
	var out []string
	for _, w := range words {
		var x *expander
		var err error
		if assignment && w == word {
			x, err = expandAssignmentWord(&expander{cfg: cfg}, w, cfg.Options)
		} else {
			x, err = expandWord(&expander{cfg: cfg}, w, cfg.Options)
		}
		if err != nil {
			return nil, err
		}
		for _, f := range split(x.out, x.ifs(), cfg.charMode()) {
			names, err := x.glob(f)
			if err != nil {
				return nil, err
			}
			out = append(out, names...)
		}
	}
	if braceErr != nil {
		return nil, braceErr
	}
	return out, nil
}

// expandAssignmentWord expands a word that has the form of an assignment
// with x, with a tilde after a ":" on. The first "=" of the text of the
// word that is not in quotes ends a part of the word, and a tilde at the
// start of the next part expands, as at the start of a word.
func expandAssignmentWord(x *expander, word string, opts syntax.ParserOptions) (*expander, error) {
	opts.TildeExpansionAfterColon = true
	pieces, err := parseWord(word, opts)
	if err != nil {
		return nil, &BadSubstitutionError{Text: word}
	}
	cut := -1
	for _, p := range pieces {
		if t, ok := p.Piece.(*syntax.WordPieceText); ok {
			if i := strings.IndexByte(t.Text, '='); i >= 0 && p.StartIndex+i > 0 {
				cut = p.StartIndex + i + 1
				break
			}
		}
	}
	if cut < 0 || cut == len(word) || word[cut] != '~' {
		x.opts = opts
		if err := x.pieces(pieces, word, false, false); err != nil {
			return nil, err
		}
		return x, nil
	}
	if _, err := expandWord(x, word[:cut], opts); err != nil {
		return nil, err
	}
	opts.TildeExpansionAtWordStart = true
	return expandWord(x, word[cut:], opts)
}

// Literal expands word to one string, with no field splitting and no
// filename expansion. It is the expansion of a here-string, of the word of
// a case command and of the target of a redirection. "$@" joins the
// parameters with a space.
func Literal(cfg *Config, word string) (string, error) {
	x, err := expandWord(&expander{cfg: cfg, literal: true}, word, cfg.Options)
	if err != nil {
		return "", err
	}
	return join(x.out), nil
}

// Assignment expands the value of an assignment, as Literal does, but a
// tilde after a ":" expands too, as in PATH=~/bin:~/sbin.
func Assignment(cfg *Config, word string) (string, error) {
	opts := cfg.Options
	opts.TildeExpansionAfterColon = true
	x, err := expandWord(&expander{cfg: cfg, literal: true}, word, opts)
	if err != nil {
		return "", err
	}
	return join(x.out), nil
}

// AssignmentStatement expands the value of an assignment statement, such as
// x=value, as Assignment does. There, as in bash, a substring of the
// parameters or of an array with "*", as in ${*:1} or ${a[*]:0}, keeps its
// internal quote marks, and the removal of quotes then takes them away
// (parameter_brace_substring of bash, with PF_ASSIGNRHS). The value of a
// declaration builtin, such as declare x=value, does not do this.
func AssignmentStatement(cfg *Config, word string) (string, error) {
	opts := cfg.Options
	opts.TildeExpansionAfterColon = true
	x, err := expandWord(&expander{cfg: cfg, literal: true, assignRHS: true}, word, opts)
	if err != nil {
		return "", err
	}
	return join(x.out), nil
}

// Pattern expands word to a pattern of package pattern. A character that
// came from a quote or an escape gets a backslash before it when it is
// special in a pattern, so that it matches only itself.
func Pattern(cfg *Config, word string) (string, error) {
	x, err := expandWord(&expander{cfg: cfg, literal: true}, word, cfg.Options)
	if err != nil {
		return "", err
	}
	return patternText(x.out, cfg.charMode()), nil
}

// PatternTrace expands word as Pattern does, and also returns the pattern
// as set -x shows it, as quote_string_for_globbing of bash writes it: a
// backslash goes before a character that came from a quote or an escape
// only when it is special in a pattern of bash, or is "%" or "#".
func PatternTrace(cfg *Config, word string) (pat, trace string, err error) {
	x, err := expandWord(&expander{cfg: cfg, literal: true}, word, cfg.Options)
	if err != nil {
		return "", "", err
	}
	var b strings.Builder
	for n, c := range x.out {
		switch {
		case c.brk:
			b.WriteByte(' ')
		case c.quoted:
			for i := 0; i < len(c.text); i++ {
				q := globQuoteChar(c.text[i])
				if c.text[i] == '+' || c.text[i] == '@' {
					// They are special before a "(" that no quote holds.
					q = i == len(c.text)-1 && n+1 < len(x.out) && !x.out[n+1].quoted && strings.HasPrefix(x.out[n+1].text, "(")
				}
				if q {
					b.WriteByte('\\')
				}
				b.WriteByte(c.text[i])
			}
		default:
			b.WriteString(c.text)
		}
	}
	return patternText(x.out, x.cfg.charMode()), b.String(), nil
}

// globQuoteChar reports whether the byte c needs a backslash in a pattern
// that bash shows, as glob_quote_char of bash does.
func globQuoteChar(c byte) bool {
	switch c {
	case '(', '|', ')', '!', '^', '-', '.', ':', '=', '*', '[', ']', '?', '\\', '%', '#':
		return true
	}
	return false
}

// Regex expands word to a regular expression, as the right side of =~ in
// [[ ]] is expanded. A character that came from a quote or an escape gets
// a backslash before it when it is special in an extended regular
// expression, so that it matches only itself.
func Regex(cfg *Config, word string) (string, error) {
	x, err := expandWord(&expander{cfg: cfg, literal: true}, word, cfg.Options)
	if err != nil {
		return "", err
	}
	var chars []regexChar
	for _, c := range x.out {
		if c.brk {
			chars = append(chars, regexChar{c: ' '})
			continue
		}
		for i := 0; i < len(c.text); i++ {
			chars = append(chars, regexChar{c: c.text[i], quoted: c.quoted})
		}
	}
	return quoteRegexChars(chars), nil
}

// QuoteRegex returns s with a backslash before each byte that is special in
// an extended regular expression, so that the expression matches s and
// nothing else.
func QuoteRegex(s string) string {
	if !strings.ContainsAny(s, `\^$.|?*+()[]{}`) {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if strings.IndexByte(`\^$.|?*+()[]{}`, s[i]) >= 0 {
			b.WriteByte('\\')
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

// Heredoc expands the body of a here-document whose delimiter was not
// quoted. Only "$", "`" and "\" are special in it.
func Heredoc(cfg *Config, body string) (string, error) {
	pieces, err := syntax.ParseHeredoc(body, cfg.Options)
	if err != nil {
		return "", unparsedText(body, cfg.Options, func(text string) error {
			_, err := syntax.ParseHeredoc(text, cfg.Options)
			return err
		})
	}
	x := &expander{cfg: cfg, literal: true, opts: cfg.Options, heredoc: true, body: true}
	if err := x.pieces(pieces, body, true, false); err != nil {
		return "", err
	}
	if x.sawAt && slices.ContainsFunc(x.out, func(c chunk) bool { return c.star }) {
		return x.splitStars(), nil
	}
	return join(x.out), nil
}

// splitStars returns the result of the expansion of the body of a
// here-document that holds a $* and a list such as $@. bash does not quote
// the text of $* there, and with such a list, it splits the result into
// fields, where only that text can split, and joins the fields with
// spaces. So the spaces in each parameter of $* become one. With an empty
// IFS, the text splits on spaces, as an unquoted $* does.
func (x *expander) splitStars() string {
	ifs := x.ifs()
	if ifs == "" {
		ifs = " "
	}
	chunks := make([]chunk, len(x.out))
	for i, c := range x.out {
		chunks[i] = chunk{text: c.text, quoted: !c.star && !c.brk, split: c.star, brk: c.brk}
	}
	fields := split(chunks, ifs, x.cfg.charMode())
	texts := make([]string, len(fields))
	for i, f := range fields {
		texts[i] = f.text
	}
	return strings.Join(texts, " ")
}

// unparsedConfig returns a copy of cfg for the expansion of a prompt. bash
// does not parse a prompt, and reads the words in it only when it expands
// them, so the words of its ${...}, such as a pattern, read $'...' and
// $"..." as a "$" and a quoted string (W49). In the body of a
// here-document, bash 5.2 and later decode them in a pattern and in a
// replacement, and only the word of ${x:-word} reads them so.
func unparsedConfig(cfg *Config) *Config {
	c := *cfg
	c.Options.NoDollarQuotes = true
	return &c
}

// unparsedText returns the error of text, which parse cannot read. When a
// $( in text starts a command that nothing closes, and parse reads the
// text before it, the error is an *UnclosedSubstError. bash parses that
// command when it expands the text. Any other text is a bad substitution.
func unparsedText(text string, opts syntax.ParserOptions, parse func(string) error) error {
	for i := strings.LastIndex(text, "$("); i >= 0; i = strings.LastIndex(text[:i], "$(") {
		prefix, rest := text[:i], text[i+2:]
		escaped := (len(prefix)-len(strings.TrimRight(prefix, `\`)))%2 == 1
		if escaped || strings.HasPrefix(rest, "(") || syntax.CommandSubstitutionCloses(rest, opts) {
			continue
		}
		if parse(prefix) == nil {
			return &UnclosedSubstError{Text: text, Command: rest}
		}
	}
	return &BadSubstitutionError{Text: text}
}

// Prompt expands text as bash expands a prompt string after it decodes
// its escapes, with shopt promptvars on: as the body of a here-document,
// but \" stands for '"' and a backslash before a new line removes both.
// There is no field splitting, no filename expansion and no tilde
// expansion, and "$@" joins the parameters with a space.
func Prompt(cfg *Config, text string) (string, error) {
	pieces, err := parseDoubleQuotedText(text, syntax.DoubleQuotedTextPrompt, cfg.Options)
	if err != nil {
		return "", unparsedText(text, cfg.Options, func(text string) error {
			_, err := parseDoubleQuotedText(text, syntax.DoubleQuotedTextPrompt, cfg.Options)
			return err
		})
	}
	cfg = unparsedConfig(cfg)
	x := &expander{cfg: cfg, literal: true, opts: cfg.Options, heredoc: true}
	if err := x.pieces(pieces, text, true, false); err != nil {
		return "", err
	}
	return join(x.out), nil
}

// Arith expands the text of an arithmetic expression, as in double quotes
// with the double quotes removed, and evaluates it, as $((expr)), ((expr))
// and the arithmetic for loop do.
func Arith(cfg *Config, expr string) (int64, error) {
	text, err := ArithText(cfg, expr)
	if err != nil {
		return 0, err
	}
	return arith.Eval(cfg.Env, text)
}

// ArithText expands the text of an arithmetic expression, as [Arith] does,
// without evaluating it. A subscript of an array, as in a[$k], expands on
// its own and is quoted, as bash 5.3 does (see arithSubscripts).
func ArithText(cfg *Config, expr string) (string, error) {
	if strings.IndexByte(expr, '[') >= 0 && strings.ContainsAny(expr, "$`~") {
		return arithSubscripts(cfg, expr)
	}
	return arithPlain(cfg, expr)
}

// arithPlain expands the text of an arithmetic expression as in double
// quotes, with the double quotes removed.
func arithPlain(cfg *Config, expr string) (string, error) {
	if !strings.ContainsAny(expr, "$`\"\\") {
		return expr, nil
	}
	pieces, err := parseDoubleQuotedText(expr, syntax.DoubleQuotedTextWordInDoubleQuotes, cfg.Options)
	if err != nil {
		return "", &BadSubstitutionError{Text: expr}
	}
	x := &expander{cfg: cfg, literal: true, opts: cfg.Options}
	if err := x.pieces(pieces, expr, true, false); err != nil {
		return "", err
	}
	return join(x.out), nil
}

// chunk is a part of the result of an expansion, before field splitting.
type chunk struct {
	// text is the text of the chunk, with its quotes removed.
	text string
	// quoted is true when the text came from a quote or an escape. A quoted
	// chunk is never split, and it makes a field even when it is empty.
	quoted bool
	// split is true when the text came from an unquoted expansion, and so is
	// split on IFS.
	split bool
	// brk is true for a break between two fields, such as between two
	// parameters of "$@". A break has no text.
	brk bool
	// star is true for the text of a $* in the body of a here-document
	// (expander.body).
	star bool
}

// expander expands one word into chunks.
type expander struct {
	cfg *Config
	out []chunk
	// emptyAt is set when "$@" expanded to no field in double quotes, so
	// that the quotes around it make no empty field.
	emptyAt bool
	// literal is true for an expansion that makes one string and no
	// fields, as for the value of an assignment. There, $* joins the
	// parameters with the first character of IFS, as "$*" does.
	literal bool
	// opts are the options that the word was parsed with. The word of
	// ${x:-word} takes them, so that a tilde after a colon expands in it
	// in the value of an assignment.
	opts syntax.ParserOptions
	// heredoc is true in the body of a here-document, where the word of
	// ${x:-word} reads $'...' as text.
	heredoc bool
	// rhs counts the unquoted words of ${x:-word} and ${x:+word} that the
	// expansion is in.
	rhs int
	// noProcSubst makes a process substitution text, as in a subscript.
	noProcSubst bool
	// assignRHS is true in the value of an assignment statement, and in the
	// unquoted word of ${x=word}. See AssignmentStatement.
	assignRHS bool
	// splitSpaces is set when an unquoted $* expanded with an empty IFS.
	// Field splitting then splits the word on spaces, whatever IFS holds
	// by then, as in bash.
	splitSpaces bool
	// body is true in the body of a here-document, and sawAt is set when
	// a list such as $@ or ${a[@]} expanded there (Heredoc).
	body, sawAt bool
	// inWord counts the words of ${x:-word} in double quotes, in a
	// here-document or in a prompt that the expansion is in. splitList is
	// true for the replacement of ${x/pattern/text} in such a word, where
	// bash splits each value of $@ and joins the fields with spaces.
	inWord    int
	splitList bool
}

// expandWord parses word with the options opts and expands its pieces
// with x.
func expandWord(x *expander, word string, opts syntax.ParserOptions) (*expander, error) {
	x.opts = opts
	pieces, err := parseWord(word, opts)
	if err != nil {
		return nil, &BadSubstitutionError{Text: word}
	}
	if err := x.pieces(pieces, word, false, false); err != nil {
		return nil, err
	}
	return x, nil
}

// ifs returns the characters that split the word into fields: the value
// of IFS, or DefaultIFS when it is not set. After an unquoted $* with an
// empty IFS, they are a space, or DefaultIFS when IFS is not set.
func (x *expander) ifs() string {
	v, ok := x.cfg.Env.Param("IFS")
	switch {
	case !ok:
		return DefaultIFS
	case x.splitSpaces:
		return " "
	}
	return v
}

// add appends text to the result. As in bash, text that expands while IFS
// is empty is not split, even when the word changes IFS after it, as in
// $x${IFS=" "}.
func (x *expander) add(text string, quoted, split bool) {
	if split && text != "" {
		if v, ok := x.cfg.Env.Param("IFS"); ok && v == "" {
			split = false
		}
	}
	x.out = append(x.out, chunk{text: text, quoted: quoted, split: split})
}

// brk appends a break between two fields.
func (x *expander) brk() {
	x.out = append(x.out, chunk{brk: true})
}

// pieces expands the pieces of a word. word is the text that the offsets of
// the pieces point into. quoted is true inside double quotes. splitText is
// true for the word of an unquoted expansion, such as the y of ${x:-y},
// whose unquoted text is split as the result of an expansion is.
func (x *expander) pieces(pieces []syntax.WordPieceWithSource, word string, quoted, splitText bool) error {
	for _, p := range pieces {
		raw := word[p.StartIndex:p.EndIndex]
		switch piece := p.Piece.(type) {
		case *syntax.WordPieceText:
			x.add(piece.Text, quoted, splitText && !quoted)
		case *syntax.WordPieceBadSubstitution:
			return &BadSubstitutionError{Text: piece.Text}
		case *syntax.WordPieceSingleQuotedText:
			x.add(piece.Text, true, false)
		case *syntax.WordPieceAnsiCQuotedText:
			x.add(syntax.ANSICWith(piece.Text, x.cfg.codeset()), true, false)
		case *syntax.WordPieceDoubleQuotedSequence:
			if err := x.doubleQuoted(piece.Pieces, word); err != nil {
				return err
			}
		case *syntax.WordPieceGettextDoubleQuotedSequence:
			if err := x.doubleQuoted(piece.Pieces, word); err != nil {
				return err
			}
		case *syntax.WordPieceEscapeSequence:
			// A backslash and a new line join two lines, and leave nothing.
			if c := piece.Text[1:]; c != "\n" {
				x.add(c, true, false)
			}
		case *syntax.WordPieceTildeExpansion:
			x.add(x.tilde(piece.Expr, raw), true, false)
		case *syntax.WordPieceParameterExpansion:
			if err := x.param(piece.Expr, raw, quoted); err != nil {
				return err
			}
		case *syntax.WordPieceArithmeticExpression:
			v, err := Arith(x.cfg, syntax.ArithQuotes(piece.Expr.Value))
			if err != nil {
				var ae *arith.Error
				if errors.As(err, &ae) {
					return &ArithExpansionError{Err: err}
				}
				return err
			}
			x.add(formatInt(v), quoted, !quoted)
		case *syntax.WordPieceCommandSubstitution:
			if err := x.subst(piece.Command, raw, quoted, false); err != nil {
				return err
			}
		case *syntax.WordPieceBackquotedCommandSubstitution:
			if err := x.subst(piece.Command, raw, quoted, true); err != nil {
				return err
			}
		case *syntax.WordPieceFunctionSubstitution:
			if x.cfg.FuncSubst == nil {
				return &UnsupportedError{Text: raw, What: "command substitution"}
			}
			out, err := x.cfg.FuncSubst(piece.Command, piece.Value)
			if err != nil {
				return err
			}
			x.add(out, quoted, !quoted)
		case *syntax.WordPieceProcessSubstitution:
			if err := x.procSubst(piece, raw, quoted); err != nil {
				return err
			}
		default:
			return &UnsupportedError{Text: raw, What: "this expansion"}
		}
	}
	return nil
}

// subst expands a command substitution, whose text in the word is raw. Its
// output is split into fields when it is not in double quotes.
func (x *expander) subst(command, raw string, quoted, backquoted bool) error {
	if x.cfg.Subst == nil {
		return &UnsupportedError{Text: raw, What: "command substitution"}
	}
	out, err := x.cfg.Subst(command, backquoted)
	if err != nil {
		return err
	}
	x.add(out, quoted, !quoted)
	return nil
}

// procSubst expands a process substitution, whose text in the word is raw,
// to the name of the file that ProcSubst gives. In double quotes, as in the
// word of "${x:-<(command)}", it is text, as in bash.
func (x *expander) procSubst(piece *syntax.WordPieceProcessSubstitution, raw string, quoted bool) error {
	if x.noProcSubst {
		x.add(raw, false, false)
		return nil
	}
	if quoted {
		x.add(raw, true, false)
		return nil
	}
	if x.cfg.ProcSubst == nil {
		return &UnsupportedError{Text: raw, What: "process substitution"}
	}
	name, err := x.cfg.ProcSubst(piece.Kind, piece.Command)
	if err != nil {
		return err
	}
	x.add(name, true, false)
	return nil
}

// doubleQuoted expands the pieces in a pair of double quotes. Empty quotes
// make an empty field, unless they hold a "$@" with no parameters. As in
// bash, the pair then makes nothing when the rest of what it holds expands
// to nothing too, as in "$x$@" with x empty.
func (x *expander) doubleQuoted(pieces []syntax.WordPieceWithSource, word string) error {
	n := len(x.out)
	x.emptyAt = false
	if err := x.pieces(pieces, word, true, false); err != nil {
		return err
	}
	if x.emptyAt && !slices.ContainsFunc(x.out[n:], func(c chunk) bool { return c.brk || c.text != "" }) {
		x.out = x.out[:n]
		return nil
	}
	if len(x.out) == n && !x.emptyAt {
		x.add("", true, false)
	}
	return nil
}

// join returns the text of the chunks, with a space for each break.
func join(chunks []chunk) string {
	var b strings.Builder
	for _, c := range chunks {
		if c.brk {
			b.WriteByte(' ')
			continue
		}
		b.WriteString(c.text)
	}
	return b.String()
}

// patternText returns the chunks as a pattern: quoted text is quoted for
// package pattern, with the characters of mode, and other text keeps its
// pattern characters.
func patternText(chunks []chunk, mode pattern.Mode) string {
	var b strings.Builder
	for _, c := range chunks {
		switch {
		case c.brk:
			b.WriteByte(' ')
		case c.quoted:
			b.WriteString(pattern.QuoteChars(c.text, mode))
		default:
			b.WriteString(c.text)
		}
	}
	return b.String()
}

// field is a field after splitting: its text, and the same text as a
// pattern for filename expansion.
type field struct {
	text, pattern string
}

// split splits the chunks into fields on the characters of ifs, as bash
// does. Only a chunk from an unquoted expansion is split. A run of the
// white space of ifs ends a field. Each other character of ifs ends a field
// too, with the white space around it, so two such characters in a row make
// an empty field. White space at the start and at the end makes no field.
// With chars, a character is a UTF-8 sequence, as in bash in a UTF-8
// locale, so a byte of ifs inside a longer character does not split.
func split(chunks []chunk, ifs string, chars pattern.Mode) []field {
	var fields []field
	var text, pat strings.Builder
	// started is true when the field has begun, even if it is empty.
	// afterSpace is true when white space of ifs ended the last field, so
	// that one other character of ifs that follows it belongs to the same
	// break.
	started, afterSpace := false, false
	emit := func() {
		fields = append(fields, field{text: text.String(), pattern: pat.String()})
		text.Reset()
		pat.Reset()
		started = false
	}
	for _, c := range chunks {
		switch {
		case c.brk:
			if started {
				emit()
			}
			afterSpace = false
			continue
		case !c.split:
			text.WriteString(c.text)
			if c.quoted {
				pat.WriteString(pattern.QuoteChars(c.text, chars))
			} else {
				pat.WriteString(c.text)
			}
			if c.quoted || c.text != "" {
				started, afterSpace = true, false
			}
			continue
		}
		for i := 0; i < len(c.text); {
			size := charLen(c.text, i, chars)
			ch := c.text[i : i+size]
			i += size
			switch {
			case !hasChar(ifs, ch, chars):
				text.WriteString(ch)
				pat.WriteString(ch)
				started, afterSpace = true, false
			case size == 1 && isSpace(ch[0]):
				if started {
					emit()
					afterSpace = true
				}
			case afterSpace:
				afterSpace = false
			default:
				emit()
			}
		}
	}
	if started {
		emit()
	}
	return fields
}

// charLen returns the length of the character at the offset i of s: one
// byte, or one character of the mode chars, UTF-8 or Big5. A byte that
// starts no valid character is a character of its own.
func charLen(s string, i int, chars pattern.Mode) int {
	if chars == 0 || s[i] < utf8.RuneSelf {
		return 1
	}
	_, size := pattern.DecodeRune(s[i:], chars)
	return size
}

// hasChar reports whether the character ch is one of the characters of
// set, read as charLen reads them.
func hasChar(set, ch string, chars pattern.Mode) bool {
	if chars == 0 || ch[0] < utf8.RuneSelf {
		return strings.IndexByte(set, ch[0]) >= 0
	}
	for i := 0; i < len(set); {
		size := charLen(set, i, chars)
		if set[i:i+size] == ch {
			return true
		}
		i += size
	}
	return false
}

// isSpace reports whether c is white space, which field splitting treats
// apart from the other characters of IFS. As in bash, this is the white
// space of the C locale, with the carriage return, the vertical tab and the
// form feed.
func isSpace(c byte) bool {
	return c == ' ' || c >= '\t' && c <= '\r'
}
