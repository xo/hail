package syntax

// This file is not a port. brush-parser expands no alias, and brush expands
// one when it runs a simple command (tokenize_alias_body in
// brush-core/src/interp.rs). hail expands an alias while it reads, as bash
// does in read_token_word and alias_expand_token of parse.y (W24). This is
// a departure from brush, and docs/PORT.md names it.
//
// bash decides whether a word can be an alias from the last tokens that it
// read, and not from the state of its grammar. aliasExpander keeps those
// tokens as bash names them, such as WORD, ASSIGNMENT_WORD or a reserved
// word, and follows the rules of bash for each one. When a word is an
// alias, the tokenizer drops the word and reads the text of the alias in
// its place, as bash pushes the text onto its input.

import "strings"

// lexSym is a token as the lexer of bash names it, for the rules of alias
// expansion and of reserved words.
type lexSym int

// The tokens of bash that the rules name.
const (
	symStart lexSym = iota
	symWord
	symAssign
	// symRedirTarget is the target of a redirection that comes before the
	// name of a command, such as /dev/null in "2>/dev/null name". bash
	// expands an alias after it.
	symRedirTarget
	symNewline
	symSemi
	symAmp
	symPipe
	symPipeAmp
	symAndAnd
	symOrOr
	symLParen
	symRParen
	symSemiSemi
	symSemiAnd
	symSemiSemiAnd
	symRedir
	symArithCmd
	symArithForExprs
	symCondStart
	symCondEnd
	symIf
	symThen
	symElse
	symElif
	symFi
	symCase
	symEsac
	symFor
	symSelect
	symWhile
	symUntil
	symDo
	symDone
	symIn
	symFunction
	symTime
	symTimeOpt
	symTimeIgn
	symLBrace
	symRBrace
	symBang
	symCoproc
)

// reservedWords maps each reserved word of bash to its token.
var reservedWords = map[string]lexSym{
	"if": symIf, "then": symThen, "else": symElse, "elif": symElif, "fi": symFi,
	"case": symCase, "esac": symEsac, "for": symFor, "select": symSelect,
	"while": symWhile, "until": symUntil, "do": symDo, "done": symDone,
	"in": symIn, "function": symFunction, "time": symTime, "{": symLBrace,
	"}": symRBrace, "!": symBang, "[[": symCondStart, "]]": symCondEnd,
	"coproc": symCoproc,
}

// operatorSyms maps each operator that is not a redirection to its token.
var operatorSyms = map[string]lexSym{
	"\n": symNewline, ";": symSemi, "&": symAmp, "|": symPipe, "|&": symPipeAmp,
	"&&": symAndAnd, "||": symOrOr, "(": symLParen, ")": symRParen,
	";;": symSemiSemi, ";&": symSemiAnd, ";;&": symSemiSemiAnd,
}

// maxAliasDepth is the most aliases that can expand inside each other. An
// alias does not expand inside its own text, so the depth cannot pass the
// number of aliases. The limit is a guard.
const maxAliasDepth = 1024

// aliasFrame is the text of an alias that the tokenizer reads in place of
// the word that named it.
type aliasFrame struct {
	name string
	text []rune
	pos  int
	// expandNext is true when the text ends with a blank. The word after
	// the text can then be an alias too.
	expandNext bool
	// ended is true when endText looked at the end of the text.
	ended bool
}

// lexState is the part of aliasExpander that a process substitution saves
// while the tokenizer reads the command inside it.
type lexState struct {
	// last and beforeLast are the last two tokens, as last_read_token and
	// token_before_that of bash.
	last, beforeLast lexSym
	// expandNext is PST_ALEXPNEXT of bash: the next word can be an alias,
	// because the text of an alias ended with a blank.
	expandNext bool
	// casePat is PST_CASEPAT: the words are patterns of a case. caseStmt
	// is PST_CASESTMT, and esacsNeeded counts the case commands that are
	// open.
	casePat     bool
	caseStmt    bool
	esacsNeeded int
	// expectingIn counts the for, select and case commands that wait for
	// their "in".
	expectingIn int
	// openBraces counts the "{" that are open.
	openBraces int
	// forHeader is true after for or select, until the do or the "{" that
	// starts the body. A "}" closes a body that starts with "{", so such a
	// "{" opens nothing more.
	forHeader bool
	// condCmd is true inside [[ ]]. condPattern is true after its ==, =
	// or !=, for the word of the pattern, which bash reads with extended
	// globs on, as PST_EXTPAT asks.
	condCmd, condPattern bool
	// redirPure is true when the last redirection came where the name of a
	// command can come, with no assignment before it.
	redirPure bool
	// arith is true inside a ((...)) command, and array inside the
	// parentheses of an array assignment, where it counts the "(" open.
	arith bool
	array int
	// lastOp is the text of the last operator, and lastEnd the end of the
	// last token, to find a process substitution and an array.
	lastOp      string
	lastEnd     int
	assignOpens bool
	// declCmd is true in a command whose name takes the assignment of an
	// array as an argument, as declare does (arrayAssignBuiltins).
	// declAssign is true when the last token is an argument of it in the
	// form of an assignment, so that a "(" right after it opens an array,
	// as PST_ASSIGNOK of bash allows.
	declCmd, declAssign bool
	// saved is the state before the last redirection, for a "<" or ">"
	// that turns out to start a process substitution.
	saved *lexState
}

// aliasExpander expands aliases while the tokenizer reads, as bash does.
// Reader also asks it how deep the constructs that are open go.
type aliasExpander struct {
	lookup func(name string) (string, bool)
	posix  bool
	// big5 reads the text of an alias as characters of Big5.
	big5   bool
	frames []*aliasFrame
	// depth counts the constructs that are open, such as if, a loop or a
	// "(". A command cannot end while one is open.
	depth int
	// openers holds the compound commands that are open, the innermost
	// last. line is the line of the token that the tokenizer gives to the
	// expander, for them.
	openers []Opener
	line    int
	lexState
	// procSubst holds the states that the process substitutions being read
	// saved, with the parentheses open in each.
	procSubst []procSubstState
}

// procSubstState is the state of the command around a process
// substitution, and the parentheses open inside it.
type procSubstState struct {
	outer  lexState
	parens int
}

// newAliasExpander returns an expander that finds aliases with lookup. In
// POSIX mode, a reserved word is never an alias.
func newAliasExpander(lookup func(string) (string, bool), posix bool) *aliasExpander {
	return &aliasExpander{lookup: lookup, posix: posix}
}

// next returns the next character of the text of an alias, and consumes
// it. It drops the texts that ended first. ok is false when no text of an
// alias is left.
func (a *aliasExpander) next() (rune, bool) {
	for len(a.frames) > 0 {
		f := a.frames[len(a.frames)-1]
		if f.pos < len(f.text) {
			c := f.text[f.pos]
			f.pos++
			return c, true
		}
		// bash drops the text of an alias when it reads past it. The word
		// after it can be an alias if the text ended with a blank, even
		// when the text of an alias around it did not, as for the a2 of
		// "alias a1='echo ' a2=a1".
		a.frames = a.frames[:len(a.frames)-1]
		if f.expandNext {
			a.expandNext = true
		}
	}
	return 0, false
}

// endingText returns the text of an alias that the tokenizer read to its
// end, and that endText has not ended. It returns nil when there is none.
func (a *aliasExpander) endingText() *aliasFrame {
	for i := len(a.frames) - 1; i >= 0; i-- {
		f := a.frames[i]
		if f.pos < len(f.text) {
			return nil
		}
		if !f.ended {
			return f
		}
		// The tokenizer reads past the text, and then the text under it.
	}
	return nil
}

// endText ends the text f of an alias, which the tokenizer read to its
// end. next is the character after it. bash adds a blank after the text,
// as shell_getc does at the end of an alias, to end its last word. So the
// "0" of "alias a='echo 0'" stays a word in "a>&2", and names no
// descriptor. bash adds no blank when the text ends with a blank, a new
// line, a "\" or an operator. The parser reads the blank only where a "<"
// or ">" comes next, and endText adds it only then, so that the text of
// the command keeps the blanks that it had.
func (f *aliasFrame) endText(next rune) {
	f.ended = true
	if n := len(f.text); n > 0 && (next == '<' || next == '>') &&
		!strings.ContainsRune(" \t\n\\()<>;&|", f.text[n-1]) {
		f.text = append(f.text, ' ')
	}
}

// peek returns the character n places after the next one in the texts of
// the aliases, and does not consume it. When the texts hold fewer
// characters, it returns false and the number of characters that they
// hold.
func (a *aliasExpander) peek(n int) (rune, bool, int) {
	held := 0
	for i := len(a.frames) - 1; i >= 0; i-- {
		rest := a.frames[i].text[a.frames[i].pos:]
		if n < len(rest) {
			return rest[n], true, 0
		}
		n -= len(rest)
		held += len(rest)
	}
	return 0, false, held
}

// reading returns true if the next character comes from the text of an
// alias.
func (a *aliasExpander) reading() bool {
	_, ok, _ := a.peek(0)
	return ok
}

// inUse returns true if the tokenizer reads the text of the alias name. A
// text that the tokenizer read to its end is in use until the tokenizer
// reads past it, so that its last word does not expand again, as in
// "alias ls='ls -l'".
func (a *aliasExpander) inUse(name string) bool {
	for _, f := range a.frames {
		if f.name == name {
			return true
		}
	}
	return false
}

// push makes the tokenizer read the text of the alias name next.
func (a *aliasExpander) push(name, text string) {
	a.frames = append(a.frames, &aliasFrame{
		name:       name,
		text:       decodeChars(text, a.big5),
		expandNext: strings.HasSuffix(text, " ") || strings.HasSuffix(text, "\t"),
	})
}

// word takes the word text, which the tokenizer read from the top level of
// a command. It returns the text of the alias that replaces the word, and
// true, when the word is an alias. Otherwise it notes the word, as a token
// of bash. beforeRedir tells if a "<" or ">" follows the word with no space,
// so that a number or {name} names a descriptor. end is the end offset of
// the word.
func (a *aliasExpander) word(text string, beforeRedir bool, end int) (string, bool) {
	quoted := strings.ContainsAny(text, "\\'\"")
	switch {
	case a.arith || a.array > 0:
		return "", false
	case beforeRedir && !quoted && isDescriptorWord(text):
		// A descriptor, such as the 2 of "2>", is no word for bash.
		return "", false
	case a.last == symRedir:
		// The target of a redirection, or the tag of a here-document. It
		// is an alias only after the blank at the end of an alias, as the
		// file of "alias c='< '; c file" is.
		if a.expandNext && !quoted && a.lookup != nil && len(a.frames) < maxAliasDepth && !a.inUse(text) {
			if value, ok := a.lookup(text); ok {
				return value, true
			}
		}
		a.expandNext = false
		if a.redirPure {
			a.note(symRedirTarget, end)
		} else {
			a.note(symWord, end)
		}
		return "", false
	case a.condCmd:
		// Inside [[ ]], only "]]" counts. bash expands no alias there.
		if text == "]]" && !quoted {
			a.condCmd = false
			a.note(symCondEnd, end)
		}
		a.condPattern = !quoted && (text == "==" || text == "=" || text == "!=")
		return "", false
	}
	if !quoted {
		if sym, ok := a.specialWord(text); ok {
			a.note(sym, end)
			return "", false
		}
		if a.posix {
			if sym, ok := a.reservedWord(text); ok {
				// The word after it is not an alias for the blank at the
				// end of an alias before it.
				a.expandNext = false
				a.note(sym, end)
				return "", false
			}
		}
	}
	eligible := a.expandNext || (a.commandPosition() && !a.casePat)
	if eligible && !quoted && a.lookup != nil && len(a.frames) < maxAliasDepth && !a.inUse(text) {
		if value, ok := a.lookup(text); ok {
			return value, true
		}
	}
	a.expandNext = false
	if !quoted && !a.posix {
		if sym, ok := a.reservedWord(text); ok {
			a.note(sym, end)
			return "", false
		}
	}
	if a.commandPosition() && !a.casePat && isAssignmentWord(text) {
		a.note(symAssign, end)
		a.assignOpens = strings.HasSuffix(text, "=")
		return "", false
	}
	declArg := false
	switch {
	case a.commandPosition() && !a.casePat:
		a.declCmd = !quoted && arrayAssignBuiltins[text]
	case a.declCmd && !a.casePat && isAssignmentWord(text):
		declArg = true
		a.assignOpens = strings.HasSuffix(text, "=")
	}
	a.note(symWord, end)
	a.declAssign = declArg
	return "", false
}

// operator takes the operator text, which the tokenizer read from the top
// level of a command, with its start and end offsets. arithParens is the
// count of the parentheses of a ((...)) command that are open after it.
func (a *aliasExpander) operator(text string, start, end, arithParens int) {
	a.expandNext = false
	switch {
	case a.arith:
		if arithParens == 0 {
			a.arith = false
			if a.last == symFor {
				// The for of for ((...)) waits for no "in".
				if a.expectingIn > 0 {
					a.expectingIn--
				}
				a.note(symArithForExprs, end)
			} else {
				a.note(symArithCmd, end)
			}
		}
		return
	case text == "(" && arithParens > 0:
		a.arith = true
		return
	case a.array > 0:
		switch text {
		case "(":
			a.array++
		case ")":
			a.array--
		}
		a.lastEnd = end
		return
	case text == "(" && (a.last == symAssign || a.declAssign) && a.assignOpens && start == a.lastEnd:
		// The value of an array assignment, as in "a=(1 2)". bash reads
		// it as a part of the word.
		a.array = 1
		return
	case text == "(" && a.last == symRedir && start == a.lastEnd && (a.lastOp == "<" || a.lastOp == ">"):
		// A process substitution. The "<" or ">" was no redirection. The
		// command inside starts as a command does.
		outer := *a.saved
		a.procSubst = append(a.procSubst, procSubstState{outer: outer})
		a.lexState = lexState{last: symLParen, lastEnd: end}
		a.depth++
		return
	case a.condCmd:
		return
	}
	if n := len(a.procSubst); n > 0 {
		ps := &a.procSubst[n-1]
		switch text {
		case "(":
			ps.parens++
		case ")":
			if ps.parens == 0 {
				// The end of the process substitution, which is a word of
				// the command around it.
				a.lexState = ps.outer
				a.procSubst = a.procSubst[:n-1]
				a.depth--
				a.note(symWord, end)
				return
			}
			ps.parens--
		}
	}
	sym, ok := operatorSyms[text]
	if ok {
		a.declCmd = false
	}
	if !ok {
		// A redirection.
		saved := a.lexState
		saved.saved = nil
		a.redirPure = (a.last != symSemiSemi && a.last != symSemiAnd && a.last != symSemiSemiAnd &&
			reservedWordAcceptable(a.last, a.beforeLast)) || a.last == symRedirTarget
		a.saved = &saved
		a.lastOp = text
		a.note(symRedir, end)
		return
	}
	switch {
	case sym == symSemiSemi || sym == symSemiAnd || sym == symSemiSemiAnd:
		// bash sets PST_CASEPAT at each of the three, whether a case is
		// open or not. After the esac of a case inside an item of another
		// case, the words after the ";;" of the outer item are patterns
		// too.
		a.casePat = true
	case sym == symRParen && a.casePat:
		// The end of a pattern, which closes no "(".
		a.casePat = false
	case sym == symLParen && !a.casePat:
		a.depth++
		a.pushOpener(sym)
	case sym == symRParen:
		a.depth--
		a.popOpener()
	}
	a.lastOp = text
	a.note(sym, end)
}

// open returns true if the command read so far cannot end at the new line
// that the tokenizer read last: a construct is open, such as if, a loop, a
// "(" or the "(" of an array, or the line ends with |, |&, && or ||. A
// command that is not open can still be cut short, as after "f()", where
// the body of the function comes on the next line.
func (a *aliasExpander) open() bool {
	if a.depth > 0 || a.array > 0 {
		return true
	}
	if a.last != symNewline {
		return false
	}
	switch a.beforeLast {
	case symPipe, symPipeAmp, symAndAnd, symOrOr:
		return true
	}
	return false
}

// note records the token sym, which ends at the offset end.
func (a *aliasExpander) note(sym lexSym, end int) {
	a.beforeLast, a.last = a.last, sym
	a.declAssign = false
	a.lastEnd = end
	switch sym {
	case symFor, symSelect:
		a.depth++
		a.forHeader = true
		a.pushOpener(sym)
	case symDo:
		a.forHeader = false
	case symLBrace:
		if a.forHeader {
			// The body of a for or a select, as in "for x in a; { :; }".
			// Its "}" closes the for.
			a.forHeader = false
		} else {
			a.depth++
			a.pushOpener(sym)
		}
	case symIf, symCase, symWhile, symUntil, symCondStart:
		a.depth++
		a.pushOpener(sym)
	case symFi, symEsac, symDone, symRBrace, symCondEnd:
		a.depth--
		a.popOpener()
	}
}

// openerWords holds the word of each token that opens a compound command.
var openerWords = map[lexSym]string{
	symFor: "for", symSelect: "select", symLBrace: "{", symIf: "if", symCase: "case",
	symWhile: "while", symUntil: "until", symCondStart: "[[", symLParen: "(",
}

// pushOpener records that the token sym, on the line a.line, opens a
// compound command.
func (a *aliasExpander) pushOpener(sym lexSym) {
	a.openers = append(a.openers, Opener{Word: openerWords[sym], Line: a.line})
}

// popOpener records that the innermost compound command that is open ends.
func (a *aliasExpander) popOpener() {
	if n := len(a.openers); n > 0 {
		a.openers = a.openers[:n-1]
	}
}

// assignmentAcceptable returns true if a word after the last token can be
// an assignment, as assignment_acceptable of bash: where a command can
// start, and not in a pattern of case, in [[ ]] or in ((...)).
func (a *aliasExpander) assignmentAcceptable() bool {
	return a.commandPosition() && !a.casePat && !a.condCmd && !a.arith && a.array == 0
}

// commandPosition returns true if a word after the last token can be the
// name of a command, as command_token_position of bash.
func (a *aliasExpander) commandPosition() bool {
	switch a.last {
	case symAssign, symRedirTarget:
		return true
	case symSemiSemi, symSemiAnd, symSemiSemiAnd:
		return false
	}
	return reservedWordAcceptable(a.last, a.beforeLast)
}

// reservedWordAcceptable returns true if a reserved word can follow the
// token last, with beforeLast before it, as reserved_word_acceptable of
// bash.
func reservedWordAcceptable(last, beforeLast lexSym) bool {
	switch last {
	case symStart, symNewline, symSemi, symLParen, symRParen, symPipe, symAmp,
		symLBrace, symRBrace, symAndAnd, symArithCmd, symBang, symPipeAmp,
		symCondEnd, symDo, symDone, symElif, symElse, symEsac, symFi, symIf,
		symOrOr, symSemiSemi, symSemiAnd, symSemiSemiAnd, symThen, symTime,
		symTimeOpt, symTimeIgn, symCoproc, symUntil, symWhile:
		return true
	}
	return last == symWord && (beforeLast == symCoproc || beforeLast == symFunction)
}

// specialWord returns the token of a word that bash reads as a reserved
// word by the tokens before it, as special_case_tokens of bash.
func (a *aliasExpander) specialWord(text string) (lexSym, bool) {
	last, before := a.last, a.beforeLast
	switch {
	case text == "in" && last == symWord && (before == symFor || before == symCase || before == symSelect):
		if before == symCase {
			a.casePat = true
			a.esacsNeeded++
		}
		if a.expectingIn > 0 {
			a.expectingIn--
		}
		return symIn, true
	case text == "in" && a.expectingIn > 0 && (last == symWord || last == symNewline):
		if a.caseStmt {
			a.casePat = true
			a.esacsNeeded++
		}
		a.expectingIn--
		return symIn, true
	case text == "do" && a.expectingIn > 0 && (last == symNewline || last == symSemi):
		a.expectingIn--
		return symDo, true
	case text == "do" && last == symWord && (before == symFor || before == symSelect):
		if a.expectingIn > 0 {
			a.expectingIn--
		}
		return symDo, true
	case text == "esac" && a.esacsNeeded > 0 && last == symIn:
		a.esacsNeeded--
		a.casePat = false
		return symEsac, true
	case last == symArithForExprs && text == "do":
		return symDo, true
	case last == symArithForExprs && text == "{":
		a.openBraces++
		return symLBrace, true
	case text == "}" && a.openBraces > 0 && reservedWordAcceptable(last, before):
		a.openBraces--
		return symRBrace, true
	case last == symTime && text == "-p":
		return symTimeOpt, true
	case (last == symTime || last == symTimeOpt) && text == "--":
		return symTimeIgn, true
	}
	return 0, false
}

// reservedWord returns the token of text when it is a reserved word where
// it stands, as CHECK_FOR_RESERVED_WORD of bash.
func (a *aliasExpander) reservedWord(text string) (lexSym, bool) {
	if !reservedWordAcceptable(a.last, a.beforeLast) {
		return 0, false
	}
	sym, ok := reservedWords[text]
	if !ok {
		return 0, false
	}
	if a.casePat && (sym != symEsac || a.last == symPipe || a.last == symLParen) {
		return 0, false
	}
	switch sym {
	case symEsac:
		a.casePat, a.caseStmt = false, false
		a.esacsNeeded--
	case symCase:
		a.caseStmt = true
		a.expectingIn++
	case symFor, symSelect:
		a.expectingIn++
	case symCondStart:
		a.condCmd = true
	case symLBrace:
		a.openBraces++
	case symRBrace:
		if a.openBraces > 0 {
			a.openBraces--
		}
	}
	return sym, true
}

// isDescriptorWord returns true if text names a descriptor before a
// redirection: a number, or a name in braces such as {fd}.
func isDescriptorWord(text string) bool {
	if text == "" {
		return false
	}
	if strings.Trim(text, "0123456789") == "" {
		return true
	}
	name, ok := strings.CutPrefix(text, "{")
	if !ok {
		return false
	}
	name, ok = strings.CutSuffix(name, "}")
	return ok && isVarName(name)
}

// isAssignmentWord returns true if text has the form of an assignment: a
// name, an optional subscript in brackets, and "=" or "+=".
func isAssignmentWord(text string) bool {
	i := 0
	for i < len(text) && (isAlphaOrUnderscore(rune(text[i])) || (i > 0 && isDigit(rune(text[i])))) {
		i++
	}
	if i == 0 {
		return false
	}
	if i < len(text) && text[i] == '[' {
		end := strings.IndexByte(text[i:], ']')
		if end < 0 {
			return false
		}
		i += end + 1
	}
	rest := text[i:]
	return strings.HasPrefix(rest, "=") || strings.HasPrefix(rest, "+=")
}

// isVarName returns true if s is a name of a variable.
func isVarName(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if !isAlphaOrUnderscore(rune(s[i])) && (i == 0 || !isDigit(rune(s[i]))) {
			return false
		}
	}
	return true
}

// delimit ends the token in progress, for the reason, as
// delimitCurrentToken does. With aliases, it first shows the token to the
// expander. A word that is an alias is dropped, and the tokenizer reads
// the text of the alias in its place: delimit then returns nil, and the
// caller reads on.
func (t *tokenizer) delimit(state *tokenParseState, reason tokenEndReason) (*tokenizeResult, error) {
	t.aliasPushed = false
	frame := &t.crossState.frame
	if t.alias == nil || frame.hasExpansion && !frame.aliases || !state.startedToken() || isInHereDocs(frame.hereState) {
		// Only the tokens of the commands count. A nested expansion is a
		// part of a word, and the body of a here-document is no command.
		return state.delimitCurrentToken(reason, &t.crossState)
	}
	start, end := state.startPosition.Offset, t.crossState.cursor.Offset
	text := state.currentToken()
	// The tokens of a nested expansion keep the blanks before them, which
	// the text of an alias does not replace.
	blanks := text[:len(text)-len(strings.TrimLeft(text, " \t"))]
	if blanks == text {
		return state.delimitCurrentToken(reason, &t.crossState)
	}
	text = text[len(blanks):]
	start += len(blanks)
	t.alias.line = state.startPosition.Line
	if state.tokenIsOperator {
		t.alias.operator(text, start, end, frame.arithmeticCommandParens)
		return state.delimitCurrentToken(reason, &t.crossState)
	}
	beforeRedir := false
	if reason == reasonOperatorStart {
		next, ok, err := t.peekChar()
		if err != nil {
			return nil, err
		}
		beforeRedir = ok && (next == '<' || next == '>')
	}
	value, ok := t.alias.word(text, beforeRedir, end)
	if !ok {
		return state.delimitCurrentToken(reason, &t.crossState)
	}

	// Drop the word, from the recorded text too, and read the text of the
	// alias from where the word started.
	startPosition := state.startPosition
	state.pop(t.crossState.cursor)
	t.crossState.cursor.Offset = start
	if t.recording && start <= len(t.recorded) {
		t.recorded = t.recorded[:start]
	}
	state.startPosition = t.crossState.cursor
	if blanks != "" {
		state.startPosition = startPosition
		state.appendStr(blanks)
	}
	t.alias.push(text, value)
	t.aliasPushed = true
	return nil, nil
}
