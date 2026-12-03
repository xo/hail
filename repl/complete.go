package repl

// This file finds what the cursor completes, with the bash grammar of
// transit, and asks the shell for the completions. It follows completion.rs
// of brush-interactive, which finds the same with the tokenizer of brush.
// transit parses the line and runs nothing (D5). Shell.Complete in package
// interp gives the completions, by the specifications of complete.
//
// The tree of a line that is not complete holds errors, so the context comes
// from its leaves, the tokens, read as bash reads the line for completion:
// a token that ends a command, such as ";" or "|", or a keyword that starts
// one, such as "then", puts the next word in command position.

import (
	"context"
	"strings"

	"github.com/xo/hail/interp"
	"github.com/xo/rline"
	"github.com/xo/transit"
	"github.com/xo/transit/grammars/bash"
)

// commandStarts are the tokens after which a word is the name of a command.
var commandStarts = map[string]bool{
	";": true, ";;": true, ";&": true, ";;&": true, "&": true, "&&": true,
	"|": true, "||": true, "|&": true, "(": true, "{": true, "$(": true,
	"`": true, "!": true, "if": true, "then": true, "else": true,
	"elif": true, "do": true, "while": true, "until": true, "time": true,
	"((": false, "\n": true,
}

// commandEnds are the tokens that end a simple command.
var commandEnds = map[string]bool{
	";": true, ";;": true, ";&": true, ";;&": true, "&": true, "&&": true,
	"|": true, "||": true, "|&": true, "(": true, ")": true, "{": true,
	"}": true, "$(": true, "`": true, "\n": true,
}

// redirections are the operators whose next word names a file.
var redirections = map[string]bool{
	"<": true, ">": true, ">>": true, "&>": true, "&>>": true, ">|": true,
	"<>": true, ">&": true, "<&": true,
}

// leaf is a token of the line: a node of the tree with no children.
type leaf struct {
	kind       string
	start, end int
}

// leaves parses src with the bash grammar and returns its tokens, in the
// order of the text. A new line between two tokens is a token of its own,
// because it ends a command. A comment is left out.
func leaves(src string) []leaf {
	parser := transit.NewParser()
	if err := parser.SetLanguage(bash.Language()); err != nil {
		return nil
	}
	tree, err := parser.Parse(context.Background(), []byte(src), nil)
	if err != nil {
		return nil
	}
	var out []leaf
	var walk func(n transit.Node)
	walk = func(n transit.Node) {
		if n.ChildCount() == 0 {
			if n.Kind() != "comment" && n.EndByte() > n.StartByte() {
				out = append(out, leaf{kind: n.Kind(), start: n.StartByte(), end: n.EndByte()})
			}
			return
		}
		for c := range n.Children() {
			walk(c)
		}
	}
	walk(tree.RootNode())
	// Add the new lines that separate tokens.
	var all []leaf
	last := 0
	for _, l := range out {
		if i := strings.IndexByte(src[last:l.start], '\n'); i >= 0 && !continued(src, last+i) {
			all = append(all, leaf{kind: "\n", start: last + i, end: last + i + 1})
		}
		all = append(all, l)
		last = l.end
	}
	if i := strings.IndexByte(src[last:], '\n'); i >= 0 && !continued(src, last+i) {
		all = append(all, leaf{kind: "\n", start: last + i, end: last + i + 1})
	}
	return all
}

// continued reports whether the new line at i follows a backslash, which
// joins the two lines.
func continued(src string, i int) bool {
	return i > 0 && src[i-1] == '\\'
}

// request finds the word that the cursor at point in src completes, and the
// simple command around it.
func request(src string, point int) interp.CompletionRequest {
	toks := leaves(src)
	// The word at the cursor: the tokens that touch each other and end at
	// the cursor, after any operator.
	wordStart := point
	last := -1
	for i, t := range toks {
		if t.start < point {
			last = i
		}
	}
	if last >= 0 && toks[last].end >= point && !isOperator(toks[last].kind) {
		// The cursor is in or at the end of a token.
		first := last
		for first > 0 && toks[first-1].end == toks[first].start && !isOperator(toks[first-1].kind) {
			first--
		}
		wordStart = toks[first].start
		last = first - 1
	}
	if last >= 0 && toks[last].kind == "\n" && toks[last].start >= point {
		last--
	}
	// last is now the token before the word, or -1.
	kind := interp.CompleteArgument
	switch {
	case isVariable(src, toks, wordStart, point):
		kind = interp.CompleteVariable
		wordStart = varStart(src, wordStart, point)
	case last < 0 || commandStarts[toks[last].kind] || assignmentsOnly(src, toks, last):
		kind = interp.CompleteCommand
	case redirections[toks[last].kind]:
		kind = interp.CompleteFile
	}
	// The simple command: from after the token that starts it to before
	// the token that ends it.
	cmdStart := wordStart
	for i := last; i >= 0; i-- {
		if commandEnds[toks[i].kind] || commandStarts[toks[i].kind] && keyword(toks[i].kind) {
			break
		}
		cmdStart = toks[i].start
	}
	cmdEnd := len(src)
	for _, t := range toks {
		if t.start >= point && commandEnds[t.kind] {
			cmdEnd = t.start
			break
		}
	}
	cmdEnd = max(cmdEnd, point)
	return interp.CompletionRequest{
		Line:  src[cmdStart:cmdEnd],
		Point: point - cmdStart,
		Start: wordStart - cmdStart,
		Kind:  kind,
	}
}

// isOperator reports whether the kind of a token is an operator, which is
// never a part of a word.
func isOperator(kind string) bool {
	return commandEnds[kind] || redirections[kind] || kind == "\n" || kind == "<<" || kind == "<<-" || kind == "<<<"
}

// keyword reports whether the kind of a token is a word of the grammar.
func keyword(kind string) bool {
	return kind != "" && kind[0] >= 'a' && kind[0] <= 'z'
}

// isVariable reports whether the word from start to point is the name of a
// variable after $ or ${, outside single quotes. A $ that a backslash
// quotes starts no name.
func isVariable(src string, toks []leaf, start, point int) bool {
	at := varStart(src, start, point)
	if at == start && (at == 0 || src[at-1] != '$' && src[at-1] != '{') {
		return false
	}
	for _, t := range toks {
		if t.start <= at && at <= t.end && (t.kind == "raw_string" || t.kind == "ERROR" && strings.HasPrefix(src[t.start:], "'")) {
			return false
		}
	}
	if at == 0 {
		return false
	}
	dollar := at - 1
	if src[dollar] == '{' {
		dollar--
	}
	return dollar >= 0 && src[dollar] == '$' && !escaped(src, dollar)
}

// escaped reports whether a backslash quotes the byte at i of src: an odd
// count of backslashes comes before it.
func escaped(src string, i int) bool {
	n := 0
	for i-n > 0 && src[i-n-1] == '\\' {
		n++
	}
	return n%2 == 1
}

// varStart returns where the name of a variable that ends at point starts:
// after the last $ or ${ of the word from start, or point when there is
// none.
func varStart(src string, start, point int) int {
	i := point
	for i > start && isNameByte(src[i-1]) {
		i--
	}
	if i > 0 && (src[i-1] == '$' || src[i-1] == '{' && i > 1 && src[i-2] == '$') {
		return i
	}
	return point
}

// isNameByte reports whether c can be part of the name of a variable.
func isNameByte(c byte) bool {
	return c == '_' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9'
}

// assignmentsOnly reports whether the tokens of the simple command up to
// and with the token at last are all assignments, such as x=1, so that the
// next word is the name of the command.
func assignmentsOnly(src string, toks []leaf, last int) bool {
	start := last
	for start >= 0 && !commandEnds[toks[start].kind] && !commandStarts[toks[start].kind] {
		start--
	}
	if start == last {
		return false
	}
	words := strings.Fields(src[toks[start+1].start:toks[last].end])
	for _, w := range words {
		name, _, ok := strings.Cut(w, "=")
		if !ok || name == "" || !validName(strings.TrimSuffix(name, "+")) {
			return false
		}
	}
	return len(words) > 0
}

// validName reports whether name is the name of a variable.
func validName(name string) bool {
	if name == "" || name[0] >= '0' && name[0] <= '9' {
		return false
	}
	for i := 0; i < len(name); i++ {
		if !isNameByte(name[i]) {
			return false
		}
	}
	return true
}

// complete is the completer of rline: it finds the word at the cursor and
// offers what the shell completes it with.
func (t *terminal) complete(c *rline.Completion, _ string) {
	src, point := c.Text(), c.Cursor()
	// The word that a completion replaces starts at Start of the command,
	// after the last character of COMP_WORDBREAKS in it.
	req := t.sh.BreakWord(request(src, point))
	del := req.Point - req.Start
	list, keepOrder := t.sh.Complete(req)
	if keepOrder {
		// complete -o nosort: readline shows the completions in the order
		// that the specification gave them.
		c.KeepOrder()
	}
	for _, comp := range list {
		cand := rline.Candidate{
			Replacement:  comp.Text,
			Display:      comp.Display,
			DeleteBefore: del,
			Suffix:       comp.Suffix,
			Mode:         comp.Mode,
		}
		if !c.AddCandidate(cand) {
			return
		}
	}
}
