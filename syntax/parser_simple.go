package syntax

// This file ports src/parser/peg.rs of brush-parser.
//
// It holds the rules of simple commands, redirections and assignments.
// parser_peg.go says how the rules are ported.

import (
	"strconv"
	"strings"
)

// simpleCommand parses a simple command.
//
//	rule simple_command() -> ast::SimpleCommand =
//	    prefix:cmd_prefix() word_and_suffix:(word_or_name:cmd_word() suffix:cmd_suffix()? { (word_or_name, suffix) })? {
//	        match word_and_suffix {
//	            Some((word_or_name, suffix)) => {
//	                ast::SimpleCommand { prefix: Some(prefix), word_or_name: Some(ast::Word::from(word_or_name)), suffix }
//	            }
//	            None => {
//	                ast::SimpleCommand { prefix: Some(prefix), word_or_name: None, suffix: None }
//	            }
//	        }
//	    } /
//	    word_or_name:cmd_name() suffix:cmd_suffix()? {
//	        ast::SimpleCommand { prefix: None, word_or_name: Some(ast::Word::from(word_or_name)), suffix } } /
//	    expected!("simple command")
func (p *tokenParser) simpleCommand(pos int) (SimpleCommand, int, bool) {
	if prefix, next, ok := p.cmdPrefix(pos); ok {
		c := SimpleCommand{Prefix: &prefix}
		if w, end, ok := p.cmdWord(next); ok {
			word := wordFromToken(w)
			c.WordOrName = &word
			next = end
			if suffix, end, ok := p.cmdSuffix(next, w); ok {
				c.Suffix = &suffix
				next = end
			}
		}
		return c, next, true
	}
	if w, next, ok := p.cmdName(pos); ok {
		word := wordFromToken(w)
		c := SimpleCommand{WordOrName: &word}
		if suffix, end, ok := p.cmdSuffix(next, w); ok {
			c.Suffix = &suffix
			next = end
		}
		return c, next, true
	}
	p.fail(pos)
	return SimpleCommand{}, pos, false
}

// cmdName parses the name of a command that has no prefix.
//
//	rule cmd_name() -> &'input Token =
//	    non_reserved_word()
func (p *tokenParser) cmdName(pos int) (Token, int, bool) {
	return p.nonReservedWord(pos)
}

// cmdWord parses the name of a command after its prefix. It is not an
// assignment.
//
//	rule cmd_word() -> &'input Token =
//	    !assignment_word() w:non_reserved_word() { w }
//
// The port departs from brush. bash reads a reserved word only where a
// command can start, and not after an assignment or a redirection, as
// reserved_word_acceptable of bash says. "FOO=bar for" runs a command
// named for, and "a=1 }" runs a command named }. brush reads a syntax
// error.
func (p *tokenParser) cmdWord(pos int) (Token, int, bool) {
	if p.lookahead(func() bool { _, _, _, ok := p.assignmentWord(pos); return ok }) {
		return nil, pos, false
	}
	return p.word(pos)
}

// cmdPrefix parses the redirections and assignments before the name of a
// command.
//
//	rule cmd_prefix() -> ast::CommandPrefix =
//	    p:(
//	        i:io_redirect() { ast::CommandPrefixOrSuffixItem::IoRedirect(i) } /
//	        assignment_and_word:assignment_word() {
//	            let (assignment, word) = assignment_and_word;
//	            ast::CommandPrefixOrSuffixItem::AssignmentWord(assignment, word)
//	        }
//	    )+ { ast::CommandPrefix(p) }
func (p *tokenParser) cmdPrefix(pos int) (CommandPrefix, int, bool) {
	var items []CommandPrefixOrSuffixItem
	for {
		if r, next, ok := p.ioRedirect(pos); ok {
			items = append(items, &CommandPrefixOrSuffixItemIoRedirect{Redirect: r})
			pos = next
			continue
		}
		if a, w, next, ok := p.assignmentWord(pos); ok {
			items = append(items, &CommandPrefixOrSuffixItemAssignmentWord{Assignment: a, Word: w})
			pos = next
			continue
		}
		break
	}
	return CommandPrefix{Items: items}, pos, len(items) > 0
}

// cmdSuffix parses the words, redirections, assignments and process
// substitutions after the name of a command.
//
//	rule cmd_suffix() -> ast::CommandSuffix =
//	    s:(
//	        non_posix_extensions_enabled() sub:process_substitution() {
//	            let (kind, subshell) = sub;
//	            ast::CommandPrefixOrSuffixItem::ProcessSubstitution(kind, subshell)
//	        } /
//	        i:io_redirect() {
//	            ast::CommandPrefixOrSuffixItem::IoRedirect(i)
//	        } /
//	        assignment_and_word:assignment_word() {
//	            let (assignment, word) = assignment_and_word;
//	            ast::CommandPrefixOrSuffixItem::AssignmentWord(assignment, word)
//	        } /
//	        w:word() {
//	            ast::CommandPrefixOrSuffixItem::Word(ast::Word::from(w))
//	        }
//	    )+ { ast::CommandSuffix(s) }
//
// The port departs from brush in one place. bash reads the assignment of
// an array, such as a=(1 2), after the name of a command only when the
// name is one of the builtins in arrayAssignBuiltins, as the flag
// PST_ASSIGNOK of its parser does. After another name, such as in
// "echo a=(1)", the "(" is a syntax error. brush reads the assignment
// after any name.
func (p *tokenParser) cmdSuffix(pos int, name Token) (CommandSuffix, int, bool) {
	saved := p.noArrays
	p.noArrays = !arrayAssignBuiltins[name.Str()]
	defer func() { p.noArrays = saved }()
	var items []CommandPrefixOrSuffixItem
	for {
		if w, next, ok := p.procSubstWord(pos); ok {
			items = append(items, &CommandPrefixOrSuffixItemWord{Word: wordFromToken(w)})
			pos = next
			continue
		}
		if p.nonPosixExtensionsEnabled(pos) {
			if kind, sub, next, ok := p.processSubstitution(pos); ok {
				items = append(items, &CommandPrefixOrSuffixItemProcessSubstitution{Kind: kind, Command: sub})
				pos = next
				continue
			}
		}
		if r, next, ok := p.ioRedirect(pos); ok {
			items = append(items, &CommandPrefixOrSuffixItemIoRedirect{Redirect: r})
			pos = next
			continue
		}
		if a, w, next, ok := p.assignmentWord(pos); ok {
			items = append(items, &CommandPrefixOrSuffixItemAssignmentWord{Assignment: a, Word: w})
			pos = next
			continue
		}
		if w, next, ok := p.word(pos); ok {
			items = append(items, &CommandPrefixOrSuffixItemWord{Word: wordFromToken(w)})
			pos = next
			continue
		}
		break
	}
	return CommandSuffix{Items: items}, pos, len(items) > 0
}

// redirectList parses one or more redirections.
//
//	rule redirect_list() -> ast::RedirectList =
//	    r:io_redirect()+ { ast::RedirectList(r) } /
//	    expected!("redirect list")
func (p *tokenParser) redirectList(pos int) (RedirectList, int, bool) {
	var items []IoRedirect
	next := pos
	for {
		r, end, ok := p.ioRedirect(next)
		if !ok {
			break
		}
		items = append(items, r)
		next = end
	}
	if len(items) == 0 {
		p.fail(pos)
		return RedirectList{}, pos, false
	}
	return RedirectList{Items: items}, next, true
}

// ioRedirect parses a redirection. The here-string and the redirections of
// both output and error are syntax that sh does not have.
//
//	rule io_redirect() -> ast::IoRedirect =
//	    n:io_number()? f:io_file() {
//	            let (kind, target) = f;
//	            ast::IoRedirect::File(n, kind, target)
//	        } /
//	    non_posix_extensions_enabled() specific_operator("&>>") target:filename() { ast::IoRedirect::OutputAndError(ast::Word::from(target), true) } /
//	    non_posix_extensions_enabled() specific_operator("&>") target:filename() { ast::IoRedirect::OutputAndError(ast::Word::from(target), false) } /
//	    non_posix_extensions_enabled() n:io_number()? specific_operator("<<<") w:word() { ast::IoRedirect::HereString(n, ast::Word::from(w)) } /
//	    n:io_number()? h:io_here() { ast::IoRedirect::HereDocument(n, h) } /
//	    expected!("I/O redirect")
func (p *tokenParser) ioRedirect(pos int) (IoRedirect, int, bool) {
	// Each alternative starts with an operator, or with a number before
	// one. Any other word fails each of them at pos, so the rule fails at
	// once, with the same failure.
	if pos >= len(p.tokens) {
		p.fail(pos)
		return nil, pos, false
	}
	if w, ok := p.tokens[pos].(WordToken); ok && !isAllASCIIDigits(w.Text) {
		// A name in braces before the operator, as in {fd}>file, is a
		// form of bash that brush does not read.
		return p.ioRedirectVar(pos)
	}
	n, next := p.optIoNumber(pos)
	if kind, target, end, ok := p.ioFile(next); ok {
		return &IoRedirectFile{Fd: n, Kind: kind, Target: target}, end, true
	}
	if p.nonPosixExtensionsEnabled(pos) {
		if _, next, ok := p.specificOperator(pos, "&>>"); ok {
			if target, end, ok := p.filename(next); ok {
				return &IoRedirectOutputAndError{Target: wordFromToken(target), Append: true}, end, true
			}
		}
	}
	if p.nonPosixExtensionsEnabled(pos) {
		if _, next, ok := p.specificOperator(pos, "&>"); ok {
			if target, end, ok := p.filename(next); ok {
				return &IoRedirectOutputAndError{Target: wordFromToken(target)}, end, true
			}
		}
	}
	if p.nonPosixExtensionsEnabled(pos) {
		n, next := p.optIoNumber(pos)
		if _, next, ok := p.specificOperator(next, "<<<"); ok {
			if w, end, ok := p.word(next); ok {
				return &IoRedirectHereString{Fd: n, Word: wordFromToken(w)}, end, true
			}
		}
	}
	n, next = p.optIoNumber(pos)
	if h, end, ok := p.ioHere(next); ok {
		return &IoRedirectHereDocument{Fd: n, Doc: h}, end, true
	}
	p.fail(pos)
	return nil, pos, false
}

// ioRedirectVar parses a redirection that starts with a name in braces, as
// {fd}>file, {fd}<<EOF and {fd}<<<word do. The name must touch the
// operator, as a number must. brush has no such rule.
func (p *tokenParser) ioRedirectVar(pos int) (IoRedirect, int, bool) {
	name, ok := p.fdVar(pos)
	if !ok {
		p.fail(pos)
		return nil, pos, false
	}
	next := pos + 1
	if kind, target, end, ok := p.ioFile(next); ok {
		return &IoRedirectFile{FdVar: name, Kind: kind, Target: target}, end, true
	}
	if p.nonPosixExtensionsEnabled(pos) {
		if _, next, ok := p.specificOperator(next, "<<<"); ok {
			if w, end, ok := p.word(next); ok {
				return &IoRedirectHereString{FdVar: name, Word: wordFromToken(w)}, end, true
			}
		}
	}
	if h, end, ok := p.ioHere(next); ok {
		return &IoRedirectHereDocument{FdVar: name, Doc: h}, end, true
	}
	p.fail(pos)
	return nil, pos, false
}

// fdVar returns the name of the word at pos when it is a name in braces,
// or an element of an array in braces, such as {fd} or {fd[1]}, with a
// "<" or ">" right after it.
func (p *tokenParser) fdVar(pos int) (string, bool) {
	w, ok := p.tokens[pos].(WordToken)
	if !ok || pos+1 >= len(p.tokens) {
		return "", false
	}
	o, ok := p.tokens[pos+1].(OperatorToken)
	if !ok || !strings.HasPrefix(o.Text, "<") && !strings.HasPrefix(o.Text, ">") || !locationsAreContiguous(w.Span, o.Span) {
		return "", false
	}
	name, ok := strings.CutPrefix(w.Text, "{")
	if !ok {
		return "", false
	}
	if name, ok = strings.CutSuffix(name, "}"); !ok {
		return "", false
	}
	base := name
	if i := strings.IndexByte(name, '['); i > 0 {
		if !strings.HasSuffix(name, "]") || len(name) < i+3 {
			return "", false
		}
		base = name[:i]
	}
	if !isVarName(base) {
		return "", false
	}
	return name, true
}

// optIoNumber parses io_number()?. It returns nil and pos when there is no
// number of a file descriptor at pos.
func (p *tokenParser) optIoNumber(pos int) (*IoFd, int) {
	if n, next, ok := p.ioNumber(pos); ok {
		return &n, next
	}
	return nil, pos
}

// ioFile parses a redirection to or from a file, or a duplication of a file
// descriptor. The process substitution is syntax that sh does not have.
//
//	rule io_file() -> (ast::IoFileRedirectKind, ast::IoFileRedirectTarget) =
//	    specific_operator("<")  f:io_filename() { (ast::IoFileRedirectKind::Read, f) } /
//	    specific_operator("<&") f:io_fd_duplication_source() { (ast::IoFileRedirectKind::DuplicateInput, f) } /
//	    specific_operator(">")  f:io_filename() { (ast::IoFileRedirectKind::Write, f) } /
//	    specific_operator(">&") f:io_fd_duplication_source() { (ast::IoFileRedirectKind::DuplicateOutput, f) } /
//	    specific_operator(">>") f:io_filename() { (ast::IoFileRedirectKind::Append, f) } /
//	    specific_operator("<>") f:io_filename() { (ast::IoFileRedirectKind::ReadAndWrite, f) } /
//	    specific_operator(">|") f:io_filename() { (ast::IoFileRedirectKind::Clobber, f) }
func (p *tokenParser) ioFile(pos int) (IoFileRedirectKind, IoFileRedirectTarget, int, bool) {
	alternatives := []struct {
		op          string
		kind        IoFileRedirectKind
		duplication bool
	}{
		{"<", IoFileRedirectKindRead, false},
		{"<&", IoFileRedirectKindDuplicateInput, true},
		{">", IoFileRedirectKindWrite, false},
		{">&", IoFileRedirectKindDuplicateOutput, true},
		{">>", IoFileRedirectKindAppend, false},
		{"<>", IoFileRedirectKindReadAndWrite, false},
		{">|", IoFileRedirectKindClobber, false},
	}
	for _, alt := range alternatives {
		_, next, ok := p.specificOperator(pos, alt.op)
		if !ok {
			continue
		}
		var target IoFileRedirectTarget
		if alt.duplication {
			target, next, ok = p.ioFdDuplicationSource(next)
		} else {
			target, next, ok = p.ioFilename(next)
		}
		if ok {
			return alt.kind, target, next, true
		}
	}
	return 0, nil, pos, false
}

// ioFdDuplicationSource parses the word after <& or >&.
//
//	rule io_fd_duplication_source() -> ast::IoFileRedirectTarget =
//	    w:word() { ast::IoFileRedirectTarget::Duplicate(ast::Word::from(w)) }
func (p *tokenParser) ioFdDuplicationSource(pos int) (IoFileRedirectTarget, int, bool) {
	w, next, ok := p.word(pos)
	if !ok {
		return nil, pos, false
	}
	return &IoFileRedirectTargetDuplicate{Word: wordFromToken(w)}, next, true
}

// ioFilename parses the file of a redirection: a process substitution, or a
// word.
//
//	rule io_filename() -> ast::IoFileRedirectTarget =
//	    non_posix_extensions_enabled() sub:process_substitution() {
//	        let (kind, subshell) = sub;
//	        ast::IoFileRedirectTarget::ProcessSubstitution(kind, subshell)
//	    } /
//	    f:filename() { ast::IoFileRedirectTarget::Filename(ast::Word::from(f)) }
func (p *tokenParser) ioFilename(pos int) (IoFileRedirectTarget, int, bool) {
	if w, next, ok := p.procSubstWord(pos); ok {
		return &IoFileRedirectTargetFilename{Word: wordFromToken(w)}, next, true
	}
	if p.nonPosixExtensionsEnabled(pos) {
		if kind, sub, next, ok := p.processSubstitution(pos); ok {
			return &IoFileRedirectTargetProcessSubstitution{Kind: kind, Command: sub}, next, true
		}
	}
	f, next, ok := p.filename(pos)
	if !ok {
		return nil, pos, false
	}
	return &IoFileRedirectTargetFilename{Word: wordFromToken(f)}, next, true
}

// filename parses the name of a file.
//
//	rule filename() -> &'input Token =
//	    word()
func (p *tokenParser) filename(pos int) (Token, int, bool) {
	return p.word(pos)
}

// ioHere parses a here-document: the operator, the tag, the body, and the
// tag again. The tokenizer gives the body as one token, and the closing tag
// as a word token. The body is expanded when the tag has no quote and no
// backslash.
//
//	pub(crate) rule io_here() -> ast::IoHereDocument =
//	   specific_operator("<<-") here_tag:here_tag() doc:[_] closing_tag:here_tag() {
//	        let requires_expansion = !here_tag.to_str().contains(['\'', '"', '\\']);
//	        ast::IoHereDocument {
//	            remove_tabs: true,
//	            requires_expansion,
//	            here_end: ast::Word::from(here_tag),
//	            doc: ast::Word::from(doc)
//	        }
//	    } /
//	    specific_operator("<<") here_tag:here_tag() doc:[_] closing_tag:here_tag() {
//	        ...
//	            remove_tabs: false,
//	        ...
//	    }
func (p *tokenParser) ioHere(pos int) (IoHereDocument, int, bool) {
	for _, alt := range []struct {
		op         string
		removeTabs bool
	}{{"<<-", true}, {"<<", false}} {
		_, next, ok := p.specificOperator(pos, alt.op)
		if !ok {
			continue
		}
		tag, next, ok := p.hereTag(next)
		if !ok {
			continue
		}
		doc, next, ok := p.anyToken(next)
		if !ok {
			continue
		}
		if _, next, ok = p.hereTag(next); !ok {
			continue
		}
		return IoHereDocument{
			RemoveTabs:        alt.removeTabs,
			RequiresExpansion: !strings.ContainsAny(tag.Str(), "'\"\\"),
			HereEnd:           wordFromToken(tag),
			Doc:               wordFromToken(doc),
		}, next, true
	}
	return IoHereDocument{}, pos, false
}

// hereTag parses the tag of a here-document.
//
//	rule here_tag() -> &'input Token =
//	    word()
func (p *tokenParser) hereTag(pos int) (Token, int, bool) {
	return p.word(pos)
}

// processSubstitution parses <(list) or >(list). The tokens of "<" and "("
// do not have to touch.
//
//	rule process_substitution() -> (ast::ProcessSubstitutionKind, ast::SubshellCommand) =
//	    specific_operator("<") s:subshell() { (ast::ProcessSubstitutionKind::Read, s) } /
//	    specific_operator(">") s:subshell() { (ast::ProcessSubstitutionKind::Write, s) }
func (p *tokenParser) processSubstitution(pos int) (ProcessSubstitutionKind, SubshellCommand, int, bool) {
	if _, next, ok := p.specificOperator(pos, "<"); ok {
		if s, end, ok := p.subshell(next); ok {
			return ProcessSubstitutionKindRead, s, end, true
		}
	}
	if _, next, ok := p.specificOperator(pos, ">"); ok {
		if s, end, ok := p.subshell(next); ok {
			return ProcessSubstitutionKindWrite, s, end, true
		}
	}
	return 0, SubshellCommand{}, pos, false
}

// assignmentWord parses an assignment, and returns it with the word of its
// text. The assignment of an array, such as a=(1 2), takes several tokens.
// Its word joins the texts of the elements with one space.
//
//	pub(crate) rule assignment_word() -> (ast::Assignment, ast::Word) =
//	    non_posix_extensions_enabled() [Token::Word(w, l)] specific_operator("(") elements:array_elements() end:specific_operator(")") {?
//	        let mut parsed = word::parse_array_assignment(w.as_str(), elements.as_slice(), parser_options)?;
//	        ...
//	        let loc = SourceSpan::within(l, end.location());
//	        parsed.loc = loc.clone();
//	        Ok((parsed, ast::Word::with_location(&all_as_word, &loc)))
//	    } /
//	    [Token::Word(w, l)] {?
//	        let mut parsed = word::parse_scalar_assignment(w.as_str(), parser_options).map_err(|_| "not assignment word")?;
//	        parsed.loc = l.clone();
//	        Ok((parsed, ast::Word::with_location(w, l)))
//	    }
func (p *tokenParser) assignmentWord(pos int) (Assignment, Word, int, bool) {
	if p.nonPosixExtensionsEnabled(pos) {
		if a, w, next, ok := p.arrayAssignmentWord(pos); ok {
			return a, w, next, true
		}
	}
	t, next, ok := p.word(pos)
	if !ok {
		return Assignment{}, Word{}, pos, false
	}
	// Most words are not assignments. A word that cannot start with a
	// name and "=" fails as the grammar of words would fail it, without
	// a parse.
	text := t.Str()
	if _, reserved := reservedWords[text]; reserved {
		// A reserved word is no assignment, and bash finds a syntax error
		// at it, as at the done of "echo a; done". brush records the
		// failure at the token after it. The port departs from it here.
		return Assignment{}, Word{}, pos, false
	}
	if !mayBeAssignment(text) {
		p.fail(next)
		return Assignment{}, Word{}, pos, false
	}
	parsed, ok := parseScalarAssignment(text, p.options)
	if !ok {
		p.fail(next)
		return Assignment{}, Word{}, pos, false
	}
	parsed.Loc = t.Location()
	return parsed, wordFromToken(t), next, true
}

// arrayAssignBuiltins are the names of commands after which bash reads
// the assignment of an array, such as a=(1 2): the builtins that bash marks
// ASSIGNMENT_BUILTIN, and eval and let. The name must be written without
// quotes.
var arrayAssignBuiltins = map[string]bool{
	"alias": true, "declare": true, "export": true, "local": true, "readonly": true, "typeset": true,
	"eval": true, "let": true,
}

// mayBeAssignment returns false if text cannot be an assignment: it does
// not start with a letter or "_", or it has no "=". The rule name_equals
// of the grammar of words needs both.
func mayBeAssignment(text string) bool {
	return text != "" && isAlphaOrUnderscore(rune(text[0])) && strings.IndexByte(text, '=') > 0
}

// arrayAssignmentWord parses the first alternative of assignment_word, after
// non_posix_extensions_enabled().
func (p *tokenParser) arrayAssignmentWord(pos int) (Assignment, Word, int, bool) {
	t, next, ok := p.word(pos)
	if !ok {
		return Assignment{}, Word{}, pos, false
	}
	if _, reserved := reservedWords[t.Str()]; reserved {
		// A reserved word starts no array. bash finds a syntax error at the
		// token after it, as in "for()". brush looks for a "(" after it,
		// and records a failure further on. The port departs from it here.
		return Assignment{}, Word{}, pos, false
	}
	paren := next
	if _, next, ok = p.specificOperator(next, "("); !ok {
		return Assignment{}, Word{}, pos, false
	}
	if _, ok := arrayNameEquals(t.Str(), p.options); !ok {
		// A word that is no name and "=" opens no array, as in ''=(a).
		// bash finds the syntax error at the "(", or after it where a
		// function can be defined. brush parses the elements, and records
		// the failure further on. The port departs from it here.
		p.fail(paren)
		return Assignment{}, Word{}, pos, false
	}
	assignShaped := strings.HasSuffix(t.Str(), "=") && mayBeAssignment(t.Str())
	if assignShaped && !locationsAreContiguous(t.Location(), p.tokens[paren].Location()) {
		// bash reads the value of an array only when the "(" touches the
		// "=". In "a= (1)", the word a= assigns the empty string, and the
		// "(" is a syntax error. brush reads the array. The port departs
		// from it here.
		p.fail(paren)
		return Assignment{}, Word{}, pos, false
	}
	if p.noArrays && assignShaped {
		// After a name that takes no array (see cmdSuffix), the "(" is a
		// syntax error. The parse goes on as in brush, so that it records
		// the same failures, and ParseTokens reports the error at the
		// "(".
		p.arrayRejects = append(p.arrayRejects, paren)
	}
	elements, next := p.arrayElements(next)
	end, after, ok := p.specificOperator(next, ")")
	if !ok {
		if next >= len(p.tokens) && assignShaped && p.arrayOpen == nil &&
			locationsAreContiguous(t.Location(), p.tokens[paren].Location()) {
			start := p.tokens[paren].Location().Start
			p.arrayOpen = &start
		}
		if next < len(p.tokens) && assignShaped {
			if _, op := p.tokens[next].(OperatorToken); op {
				p.arrayBreaks = append(p.arrayBreaks, next)
			}
		}
		return Assignment{}, Word{}, pos, false
	}
	next = after
	if p.noArrays && assignShaped {
		return Assignment{}, Word{}, pos, false
	}
	if a, w, wordEnd, ok := p.joinedArrayWord(pos, after); ok {
		return a, w, wordEnd, true
	}
	parsed, err := parseArrayAssignment(t.Str(), elements, p.options)
	if err != nil {
		p.fail(next)
		return Assignment{}, Word{}, pos, false
	}
	allAsWord := t.Str() + "(" + strings.Join(elements, " ") + ")"
	loc := spanWithin(t.Location(), end.Location())
	parsed.Loc = loc
	return parsed, NewWordWithLocation(allAsWord, loc), next, true
}

// joinedArrayWord reads the tokens from pos to after, an assignment of an
// array such as a=(4*3), and the words that touch its ")", as in
// a=(4*3)/2, as one word, as bash reads them. The value is then not in
// parentheses, and the assignment is one of a scalar. It matches only
// where the text of the input is known, and only when a word touches the
// ")". brush ends the word at the ")". The port departs from it here.
func (p *tokenParser) joinedArrayWord(pos, after int) (Assignment, Word, int, bool) {
	if p.text == "" || after >= len(p.tokens) {
		return Assignment{}, Word{}, pos, false
	}
	end := after
	for end < len(p.tokens) && locationsAreContiguous(p.tokens[end-1].Location(), p.tokens[end].Location()) {
		if _, isWord := p.tokens[end].(WordToken); !isWord {
			break
		}
		end++
	}
	if end == after {
		return Assignment{}, Word{}, pos, false
	}
	start, stop := p.tokens[pos].Location().Start, p.tokens[end-1].Location().End
	if start.Offset < 0 || stop.Offset > len(p.text) || start.Offset > stop.Offset {
		return Assignment{}, Word{}, pos, false
	}
	text := p.text[start.Offset:stop.Offset]
	parsed, ok := parseScalarAssignment(text, p.options)
	if !ok {
		return Assignment{}, Word{}, pos, false
	}
	loc := Span{Start: start, End: stop}
	parsed.Loc = loc
	return parsed, NewWordWithLocation(text, loc), end, true
}

// compoundAssignmentValue parses the value of an assignment of an array, in
// its parentheses, alone. It reads text that is the value of an array only
// after it is expanded.
//
//	pub(crate) rule compound_assignment_value() -> Vec<&'input String> =
//	    non_posix_extensions_enabled() specific_operator("(") elements:array_elements() specific_operator(")") {
//	        elements
//	    }
func (p *tokenParser) compoundAssignmentValue(pos int) ([]string, int, bool) {
	if !p.nonPosixExtensionsEnabled(pos) {
		return nil, pos, false
	}
	_, next, ok := p.specificOperator(pos, "(")
	if !ok {
		return nil, pos, false
	}
	elements, next := p.arrayElements(next)
	if _, next, ok = p.specificOperator(next, ")"); !ok {
		return nil, pos, false
	}
	return elements, next, true
}

// arrayElements parses the words of the elements of an array, and the new
// lines around them. It always matches.
//
//	rule array_elements() -> Vec<&'input String> =
//	     linebreak() e:array_element()* { e }
func (p *tokenParser) arrayElements(pos int) ([]string, int) {
	saved := p.inArray
	p.inArray = true
	defer func() { p.inArray = saved }()
	pos = p.linebreak(pos)
	var elements []string
	for {
		e, next, ok := p.arrayElement(pos)
		if !ok {
			return elements, pos
		}
		elements = append(elements, e)
		pos = next
	}
}

// arrayElement parses the word of one element of an array, and the new
// lines around it.
//
//	rule array_element() -> &'input String =
//	    linebreak() [Token::Word(e, _)] linebreak() { e }
func (p *tokenParser) arrayElement(pos int) (string, int, bool) {
	pos = p.linebreak(pos)
	if w, next, ok := p.procSubstWord(pos); ok {
		return w.Str(), p.linebreak(next), true
	}
	w, next, ok := p.word(pos)
	if !ok {
		return "", pos, false
	}
	return w.Str(), p.linebreak(next), true
}

// procSubstWord parses a word that starts with a process substitution, as
// bash reads it: the process substitution and the text that touches it,
// as in <(a)b, <(a)<(b) or the element <(a) of an array, are one word. It
// matches only where the text of the input is known, and only when more
// text follows the process substitution, or in an array. Otherwise the
// process substitution is a CommandPrefixOrSuffixItemProcessSubstitution,
// as in brush. brush ends the word after the ")", and reads no process
// substitution in an array. The port departs from it here (W41).
func (p *tokenParser) procSubstWord(pos int) (Token, int, bool) {
	return p.procSubstText(pos, p.inArray)
}

// procSubstWordAlone parses a word that starts with a process substitution,
// as procSubstWord does, and also a process substitution alone, as the word
// of a for loop or of case, where bash reads it as a word.
func (p *tokenParser) procSubstWordAlone(pos int) (Token, int, bool) {
	return p.procSubstText(pos, true)
}

// procSubstText is procSubstWord. alone is true when a process
// substitution with no text that touches it is a word too.
func (p *tokenParser) procSubstText(pos int, alone bool) (Token, int, bool) {
	if p.text == "" || !p.nonPosixExtensionsEnabled(pos) {
		return nil, pos, false
	}
	p.suppressFail++
	defer func() { p.suppressFail-- }()
	_, _, end, ok := p.processSubstitution(pos)
	if !ok {
		return nil, pos, false
	}
	joined := alone
	for end < len(p.tokens) && locationsAreContiguous(p.tokens[end-1].Location(), p.tokens[end].Location()) {
		if _, _, next, ok := p.processSubstitution(end); ok {
			end, joined = next, true
			continue
		}
		if _, isWord := p.tokens[end].(WordToken); isWord {
			end, joined = end+1, true
			continue
		}
		break
	}
	if !joined {
		return nil, pos, false
	}
	start, stop := p.tokens[pos].Location().Start, p.tokens[end-1].Location().End
	if start.Offset < 0 || stop.Offset > len(p.text) || start.Offset > stop.Offset {
		return nil, pos, false
	}
	return WordToken{Text: p.text[start.Offset:stop.Offset], Span: Span{Start: start, End: stop}}, end, true
}

// ioNumber parses the number of a file descriptor before a redirection, such
// as the 2 of 2>&1. It is a word of digits only. A "<" or ">" operator comes
// right after it, with no space between, and the rule does not consume it.
// A number too large for an IoFd, such as the one of
// "echo 99999999999999999999>&1", does not match, and the parser reads it as
// a word.
//
//	rule io_number() -> ast::IoFd =
//	    [Token::Word(w, num_loc) if w.chars().all(|c: char| c.is_ascii_digit())]
//	    &([Token::Operator(o, redir_loc) if
//	            o.starts_with(['<', '>']) &&
//	            locations_are_contiguous(num_loc, redir_loc)]) {?
//	        w.parse().map_err(|_| "io number out of range")
//	    }
func (p *tokenParser) ioNumber(pos int) (IoFd, int, bool) {
	var w WordToken
	ok := false
	if pos < len(p.tokens) {
		w, ok = p.tokens[pos].(WordToken)
		ok = ok && isAllASCIIDigits(w.Text)
	}
	if !ok {
		p.fail(pos)
		return 0, pos, false
	}
	next := pos + 1
	if !p.lookahead(func() bool {
		if next < len(p.tokens) {
			if o, ok := p.tokens[next].(OperatorToken); ok &&
				(strings.HasPrefix(o.Text, "<") || strings.HasPrefix(o.Text, ">")) &&
				locationsAreContiguous(w.Span, o.Span) {
				return true
			}
		}
		p.fail(next)
		return false
	}) {
		return 0, pos, false
	}
	n, err := strconv.ParseInt(w.Text, 10, 32)
	if err != nil {
		p.fail(next)
		return 0, pos, false
	}
	return IoFd(n), next, true
}

// isAllASCIIDigits returns true if every character of s is an ASCII digit.
// It returns true for the empty string.
func isAllASCIIDigits(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}
