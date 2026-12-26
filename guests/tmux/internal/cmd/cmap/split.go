package main

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"slices"
	"strings"
)

// part is a function, a table, a type or a macro of a C file.
type part struct {
	path string
	name string
	hash string
}

// token is a word, a number, a text or a sign of C. A line of the preprocessor
// is one token.
type token struct {
	text string
	word bool
	line bool // a line of the preprocessor
}

// scan returns the tokens of C code, without its comments and spaces.
func scan(src string) []token {
	src = strings.ReplaceAll(src, "\\\n", " ")
	var list []token
	start := true // nothing but spaces so far on this line
	for i := 0; i < len(src); {
		c := src[i]
		switch {
		case c == '\n':
			start = true
			i++
		case c == ' ' || c == '\t' || c == '\r' || c == '\f':
			i++
		case strings.HasPrefix(src[i:], "/*"):
			i = after(src, i+2, "*/")
		case strings.HasPrefix(src[i:], "//"):
			i = after(src, i, "\n") - 1
		case c == '#' && start:
			line, next := directive(src, i)
			list = append(list, token{text: line, line: true})
			i = next
		case c == '"' || c == '\'':
			end := closing(src, i)
			list = append(list, token{text: src[i:end]})
			i, start = end, false
		case isWord(c):
			end := i
			for end < len(src) && isWord(src[end]) {
				end++
			}
			list = append(list, token{text: src[i:end], word: c < '0' || c > '9'})
			i, start = end, false
		default:
			list = append(list, token{text: src[i : i+1]})
			i++
			start = false
		}
	}
	return list
}

func isWord(c byte) bool {
	return c == '_' || c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
}

// after returns the index after the next end, or the length of src.
func after(src string, from int, end string) int {
	if n := strings.Index(src[from:], end); n >= 0 {
		return from + n + len(end)
	}
	return len(src) + 1 - len(end)%2
}

// closing returns the index after the text that starts at i.
func closing(src string, i int) int {
	for end := i + 1; end < len(src); end++ {
		switch src[end] {
		case '\\':
			end++
		case src[i], '\n':
			return end + 1
		}
	}
	return len(src)
}

// directive returns a line of the preprocessor with single spaces and without
// comments, and the index of its end.
func directive(src string, i int) (string, int) {
	var b strings.Builder
	for i < len(src) && src[i] != '\n' {
		switch {
		case strings.HasPrefix(src[i:], "/*"):
			i = min(after(src, i+2, "*/"), len(src))
			b.WriteByte(' ')
		case strings.HasPrefix(src[i:], "//"):
			for i < len(src) && src[i] != '\n' {
				i++
			}
		case src[i] == '"' || src[i] == '\'':
			end := closing(src, i)
			b.WriteString(strings.TrimSuffix(src[i:end], "\n"))
			if i = end; src[end-1] == '\n' {
				i--
			}
		default:
			b.WriteByte(src[i])
			i++
		}
	}
	return strings.Join(strings.Fields(b.String()), " "), i
}

// split returns the parts of a C file. It reads only the outer level, so it
// needs no types. A declaration of a function is no part, because a change of
// it comes with a change of the function.
func split(path, src string) ([]part, error) {
	if strings.HasSuffix(path, ".y") {
		return splitGrammar(path, src)
	}
	s := splitter{path: path, seen: make(map[string]int)}
	s.code(scan(src))
	return s.done()
}

// splitGrammar reads a file of yacc: C code, the declarations, the rules, and C
// code again.
func splitGrammar(path, src string) ([]part, error) {
	head, rest, ok := strings.Cut(src, "%}")
	rules, tail, ok2 := strings.Cut(rest, "\n%%\n")
	if ok2 {
		decl := rules
		rules, tail, ok2 = strings.Cut(tail, "\n%%\n")
		if ok && ok2 {
			s := splitter{path: path, seen: make(map[string]int)}
			s.code(scan(strings.Replace(head, "%{", "", 1)))
			s.add("(declarations of yacc)", scan(decl))
			s.rules(scan(rules))
			s.code(scan(tail))
			return s.done()
		}
	}
	return nil, fmt.Errorf("%s is not a grammar of yacc", path)
}

type splitter struct {
	path  string
	seen  map[string]int
	parts []part
	setup []token // the lines of the preprocessor at the outer level
	err   error
}

func (s *splitter) done() ([]part, error) {
	if s.err != nil {
		return nil, s.err
	}
	if len(s.setup) > 0 {
		s.add("(includes and conditions)", s.setup)
	}
	return s.parts, nil
}

func (s *splitter) add(name string, list []token) {
	h := sha256.New()
	for _, t := range list {
		_, _ = h.Write([]byte(t.text + "\n"))
	}
	// A name can come twice, for two systems.
	if s.seen[name]++; s.seen[name] > 1 {
		name = fmt.Sprintf("%s (%d)", name, s.seen[name])
	}
	s.parts = append(s.parts, part{path: s.path, name: name, hash: hex.EncodeToString(h.Sum(nil))[:12]})
}

// code splits C code.
func (s *splitter) code(list []token) {
	depth, from := 0, 0
	var open []int // the depth at each #if that is open
	for i, t := range list {
		if t.line {
			// Each branch of a condition can open the same bracket.
			switch n := len(open); {
			case strings.HasPrefix(t.text, "#if"):
				open = append(open, depth)
			case n > 0 && strings.HasPrefix(t.text, "#el"):
				depth = open[n-1]
			case n > 0 && strings.HasPrefix(t.text, "#endif"):
				open = open[:n-1]
			}
			if depth == 0 && from == i {
				s.directive(t)
				from = i + 1
			}
			continue
		}
		switch t.text {
		case "(", "[", "{":
			depth++
		case ")", "]", "}":
			depth--
		}
		if depth < 0 {
			s.err = fmt.Errorf("%s: a bracket closes that did not open, after %q", s.path, name(list[from:i]))
			return
		}
		if depth > 0 {
			continue
		}
		item := list[from : i+1]
		if t.text == ";" || t.text == "}" && isFunction(item) {
			from = i + 1
			if n := name(item); n != "" {
				s.add(n, item)
			}
		}
	}
	if from != len(list) {
		s.err = fmt.Errorf("%s: the file ends inside %q", s.path, name(list[from:]))
	}
}

func (s *splitter) directive(t token) {
	if rest, ok := strings.CutPrefix(t.text, "#define "); ok {
		end := 0
		for end < len(rest) && isWord(rest[end]) {
			end++
		}
		s.add("#define "+rest[:end], []token{t})
		return
	}
	s.setup = append(s.setup, t)
}

// rules splits the rules of a grammar.
func (s *splitter) rules(list []token) {
	depth, from := 0, 0
	for i, t := range list {
		switch t.text {
		case "{":
			depth++
		case "}":
			depth--
		case ":":
			// The semicolon after a rule is optional, so the next name ends it.
			if depth == 0 && i-1 > from {
				s.add("rule "+list[from].text, list[from:i-1])
				from = i - 1
			}
		}
	}
	if depth != 0 || from == len(list) {
		s.err = fmt.Errorf("%s: the grammar does not end", s.path)
		return
	}
	s.add("rule "+list[from].text, list[from:])
}

// isFunction reports whether an item that ends with a brace is a function: its
// first brace follows a parenthesis.
func isFunction(item []token) bool {
	for i, t := range item {
		if t.text == "{" {
			before := slices.DeleteFunc(slices.Clone(item[:i]), func(t token) bool { return t.line })
			return len(before) > 0 && before[len(before)-1].text == ")"
		}
	}
	return false
}

// name returns the name of an item of the outer level, or nothing for a
// declaration that is no part.
func name(item []token) string {
	depth, last, first := 0, "", ""
	body := false
	for i, t := range item {
		switch {
		case t.line:
		case t.text == "(" && depth == 0 && last != "" && !attributes[last]:
			if item[len(item)-1].text == "}" {
				return last + "()"
			}
			// The macros of queue.h and tree.h make functions, and all capital
			// letters are their sign.
			if last == strings.ToUpper(last) && first == last {
				if i+1 < len(item) {
					return last + "(" + item[i+1].text + ")"
				}
				return last
			}
			if first == "typedef" {
				return "typedef " + typedefName(item)
			}
			return ""
		case t.text == "{" && depth == 0:
			kind := item[0].text
			if first == "typedef" && len(item) > 1 {
				kind = item[1].text
			}
			if (kind == "struct" || kind == "union" || kind == "enum") && !assigned(item[:i]) {
				if first == "typedef" {
					return "typedef " + typedefName(item)
				}
				if last != kind {
					return kind + " " + last
				}
				return kind + " of " + item[i+1].text
			}
			return last
		case t.text == "[" && depth == 0 && len(item) == i+3:
			return "" // a declaration of a table that comes later
		case (t.text == "=" || t.text == "[") && depth == 0:
			return last
		}
		switch t.text {
		case "(", "[", "{":
			depth++
			body = true
		case ")", "]", "}":
			depth--
		}
		if t.word && depth == 0 {
			if first == "" {
				first = t.text
			}
			last = t.text
		}
	}
	switch {
	case first == "typedef":
		return "typedef " + last
	case first == "extern", !body && first == "struct" && len(item) == 3:
		return "" // a declaration only
	}
	return last
}

// attributes are the words that take brackets and are not the name of a
// function.
var attributes = map[string]bool{"__attribute__": true, "printflike": true}

func assigned(item []token) bool {
	for _, t := range item {
		if t.text == "=" || t.text == "[" {
			return true
		}
	}
	return false
}

// typedefName returns the last name of a typedef, or the one of a pointer to a
// function.
func typedefName(item []token) string {
	depth, last := 0, ""
	for i, t := range item {
		switch t.text {
		case "(", "[", "{":
			if t.text == "(" && depth == 0 && i+2 < len(item) && item[i+1].text == "*" {
				return item[i+2].text
			}
			depth++
		case ")", "]", "}":
			depth--
		}
		if t.word && depth == 0 {
			last = t.text
		}
	}
	return last
}
