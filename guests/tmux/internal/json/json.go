/*
 * Copyright (c) 2026 Dane Jensen <dhcjensen@gmail.com>
 *
 * Permission to use, copy, modify, and distribute this software for any
 * purpose with or without fee is hereby granted, provided that the above
 * copyright notice and this permission notice appear in all copies.
 *
 * THE SOFTWARE IS PROVIDED "AS IS" AND THE AUTHOR DISCLAIMS ALL WARRANTIES
 * WITH REGARD TO THIS SOFTWARE INCLUDING ALL IMPLIED WARRANTIES OF
 * MERCHANTABILITY AND FITNESS. IN NO EVENT SHALL THE AUTHOR BE LIABLE FOR
 * ANY SPECIAL, DIRECT, INDIRECT, OR CONSEQUENTIAL DAMAGES OR ANY DAMAGES
 * WHATSOEVER RESULTING FROM LOSS OF MIND, USE, DATA OR PROFITS, WHETHER
 * IN AN ACTION OF CONTRACT, NEGLIGENCE OR OTHER TORTIOUS ACTION, ARISING
 * OUT OF OR IN CONNECTION WITH THE USE OR PERFORMANCE OF THIS SOFTWARE.
 */

// This file translates json.c of tmux (D107).

// Package json reads and writes the part of JSON that tmux uses:
//
//   - The outermost value is an object.
//   - An array holds only objects.
//   - A number is a signed integer of 64 bits in base 10.
//   - There is no null, and a text is not empty.
//   - Escapes must be valid, but they stay as they are. So "a" and "\u0061" are
//     two keys.
//   - A key is in an object only once.
//   - Objects are at most 200 deep.
//
// encoding/json reads another language, and has other errors. On 2026-12-26 it
// took 8,023 of 100,000 random texts that C tmux refuses, and wrote 6,005 others
// in another way. So the port keeps this package (W285).
package json

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
)

const (
	// contextLen is how much of the input an error shows.
	contextLen = 8
	// maxDepth is how many objects can be inside each other.
	maxDepth = 200
)

// Kind is the type of a node.
type Kind uint8

// The types of a node.
const (
	String Kind = iota
	Number
	Boolean
	Object
	Array
)

// expected returns the kind with its article, for an error.
func (k Kind) expected() string {
	switch k {
	case String:
		return "a string"
	case Number:
		return "a number"
	case Boolean:
		return "a boolean"
	case Object:
		return "an object"
	}
	return "an array"
}

// Node is a value of JSON.
type Node struct {
	kind Kind

	str     string
	num     int64
	boolean bool
	fields  map[string]*Node
	members []*Node
}

// Kind returns the type of the node.
func (n *Node) Kind() Kind {
	return n.kind
}

// Text returns the value of a string, with its escapes as they were. ok is
// false for a node of another kind.
func (n *Node) Text() (s string, ok bool) {
	return n.str, n.kind == String
}

// Int returns the value of a number. ok is false for a node of another kind.
func (n *Node) Int() (i int64, ok bool) {
	return n.num, n.kind == Number
}

// Bool returns the value of a boolean. ok is false for a node of another kind.
func (n *Node) Bool() (b, ok bool) {
	return n.boolean, n.kind == Boolean
}

// Members returns the values of an array, or nil for a node of another kind.
func (n *Node) Members() []*Node {
	return n.members
}

// Find returns the value of a key of an object. It returns nil when there is
// none, or when the node is not an object.
func (n *Node) Find(key string) *Node {
	return n.fields[key]
}

func (n *Node) find(key string, kind Kind) (*Node, error) {
	switch v := n.Find(key); {
	case v == nil:
		return nil, fmt.Errorf("key \"%s\" not found", key) //nolint:gocritic // %q changes the key.
	case v.kind != kind:
		return nil, fmt.Errorf("key \"%s\" expected %s", key, kind.expected()) //nolint:gocritic // %q changes the key.
	default:
		return v, nil
	}
}

// FindText returns the string of a key of an object.
func (n *Node) FindText(key string) (string, error) {
	v, err := n.find(key, String)
	if err != nil {
		return "", err
	}
	return v.str, nil
}

// FindInt returns the number of a key of an object.
func (n *Node) FindInt(key string) (int64, error) {
	v, err := n.find(key, Number)
	if err != nil {
		return 0, err
	}
	return v.num, nil
}

// FindBool returns the boolean of a key of an object.
func (n *Node) FindBool(key string) (bool, error) {
	v, err := n.find(key, Boolean)
	if err != nil {
		return false, err
	}
	return v.boolean, nil
}

// FindObject returns the object of a key of an object.
func (n *Node) FindObject(key string) (*Node, error) {
	return n.find(key, Object)
}

// FindArray returns the array of a key of an object.
func (n *Node) FindArray(key string) (*Node, error) {
	return n.find(key, Array)
}

// String returns the node as JSON without spaces, with the keys of each object
// in the order of their bytes.
func (n *Node) String() string {
	var b strings.Builder
	n.write(&b)
	return b.String()
}

func (n *Node) write(b *strings.Builder) {
	switch n.kind {
	case String:
		b.WriteString(`"` + n.str + `"`)
	case Number:
		b.WriteString(strconv.FormatInt(n.num, 10))
	case Boolean:
		b.WriteString(strconv.FormatBool(n.boolean))
	case Object:
		b.WriteByte('{')
		for i, key := range slices.Sorted(maps.Keys(n.fields)) {
			if i > 0 {
				b.WriteByte(',')
			}
			b.WriteString(`"` + key + `":`)
			n.fields[key].write(b)
		}
		b.WriteByte('}')
	case Array:
		b.WriteByte('[')
		for i, m := range n.members {
			if i > 0 {
				b.WriteByte(',')
			}
			m.write(b)
		}
		b.WriteByte(']')
	}
}

type tokenKind uint8

const (
	openObject tokenKind = iota
	closeObject
	openArray
	closeArray
	comma
	colon
	quote
	value
	end
)

// token is a part of the input.
type token struct {
	kind        tokenKind
	offset, len int
}

// Parse reads the object in input. As in C, a NUL is the end of the input.
func Parse(input string) (*Node, error) {
	input, _, _ = strings.Cut(input, "\x00")
	if input == "" {
		return nil, errors.New("empty input")
	}
	p := parser{input: input}
	if err := p.tokenize(); err != nil {
		return nil, err
	}
	if p.tokens[0].kind != openObject {
		return nil, p.fail("expected object")
	}
	n, err := p.object()
	if err != nil {
		return nil, err
	}
	if p.tokens[0].kind != end {
		return nil, p.fail("unexpected trailing data")
	}
	return n, nil
}

type parser struct {
	input string
	// tokens are the tokens that are not read yet. The last one is end.
	tokens []token
	depth  int
}

// errorAt returns an error with the start of the input at offset.
func (p *parser) errorAt(reason string, offset int) error {
	context, dots := p.input[offset:], ""
	if context == "" {
		return errors.New(reason)
	}
	if len(context) > contextLen {
		context, dots = context[:contextLen], "..."
	}
	return errors.New(reason + ": " + context + dots)
}

// fail returns an error at the next token.
func (p *parser) fail(reason string) error {
	return p.errorAt(reason, p.tokens[0].offset)
}

func (p *parser) next() {
	p.tokens = p.tokens[1:]
}

// at returns the byte of the input at i, or 0 after its end.
func (p *parser) at(i int) byte {
	if i < len(p.input) {
		return p.input[i]
	}
	return 0
}

func (p *parser) tokenize() error {
	inString := false
	last := 0
	for i := 0; i < len(p.input); {
		last = i
		kind, n := value, 1
		if !inString || p.input[i] == '"' {
			switch p.input[i] {
			case ' ', '\t', '\n', '\r':
				i++
				continue
			case '{':
				kind = openObject
			case '}':
				kind = closeObject
			case '[':
				kind = openArray
			case ']':
				kind = closeArray
			case ',':
				kind = comma
			case ':':
				kind = colon
			case '"':
				kind = quote
				inString = !inString
			}
		}
		if kind == value {
			if n = p.scan(i); n < 0 {
				return p.errorAt("tokenization error", i)
			}
		}
		p.tokens = append(p.tokens, token{kind, i, n})
		i += n
	}
	p.tokens = append(p.tokens, token{kind: end, offset: last})
	return nil
}

// scan returns the length of the value at start, or -1. What comes before the
// value says whether it is a text. A text ends at a quote.
func (p *parser) scan(start int) int {
	if len(p.tokens) == 0 {
		return -1
	}
	switch p.tokens[len(p.tokens)-1].kind {
	case quote:
		return p.scanText(start)
	case colon:
		i := start + 1
		for i < len(p.input) && !strings.ContainsRune("]},\t\n\v\f\r ", rune(p.input[i])) {
			i++
		}
		if i == len(p.input) {
			return -1
		}
		return i - start
	}
	return -1
}

func (p *parser) scanText(start int) int {
	i := start
	for p.at(i) != '"' {
		if p.at(i) < ' ' {
			return -1
		}
		if p.at(i) != '\\' {
			i++
			continue
		}
		i++
		switch p.at(i) {
		case '"', '\\', '/', 'b', 'f', 'n', 'r', 't':
			i++
		case 'u':
			for j := 1; j <= 4; j++ {
				if !isHex(p.at(i + j)) {
					return -1
				}
			}
			i += 5
		default:
			return -1
		}
	}
	return i - start
}

func isDigit(c byte) bool {
	return c >= '0' && c <= '9'
}

func isHex(c byte) bool {
	return isDigit(c) || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F'
}

// text returns the part of the input of the next token.
func (p *parser) text() string {
	t := p.tokens[0]
	return p.input[t.offset : t.offset+t.len]
}

// quoted reads a key or a string, which is a value between two quotes.
func (p *parser) quoted(reason string) (string, error) {
	start := p.tokens[0].offset
	if p.tokens[0].kind != quote {
		return "", p.errorAt(reason, start)
	}
	p.next()
	if p.tokens[0].kind != value {
		return "", p.errorAt(reason, start)
	}
	s := p.text()
	p.next()
	if p.tokens[0].kind != quote {
		return "", p.errorAt(reason, start)
	}
	p.next()
	return s, nil
}

func (p *parser) object() (*Node, error) {
	p.depth++
	if p.depth > maxDepth {
		return nil, p.fail("parse depth exceeded")
	}
	p.next()

	n := &Node{kind: Object, fields: map[string]*Node{}}
	for p.tokens[0].kind != closeObject {
		key, err := p.quoted("invalid key")
		if err != nil {
			return nil, err
		}
		if n.fields[key] != nil {
			return nil, p.fail("duplicate key")
		}
		if p.tokens[0].kind != colon {
			return nil, p.fail("missing colon")
		}
		p.next()
		if n.fields[key], err = p.field(); err != nil {
			return nil, err
		}
		if err := p.separator(closeObject, "invalid object"); err != nil {
			return nil, err
		}
	}
	p.next()
	p.depth--
	return n, nil
}

// field reads the value of a key.
func (p *parser) field() (*Node, error) {
	switch p.tokens[0].kind {
	case quote:
		s, err := p.quoted("invalid string")
		if err != nil {
			return nil, err
		}
		return &Node{kind: String, str: s}, nil
	case value:
		s := p.text()
		if isDigit(s[0]) || s[0] == '-' && len(s) > 1 && isDigit(s[1]) {
			return p.number()
		}
		return p.boolean()
	case openObject:
		return p.object()
	case openArray:
		return p.array()
	}
	return nil, p.fail("unexpected value when parsing object")
}

// separator reads the comma after a value. It leaves the token last, which can
// follow the value but not the comma.
func (p *parser) separator(last tokenKind, reason string) error {
	switch p.tokens[0].kind {
	case last:
		return nil
	case comma:
		if p.tokens[1].kind != last {
			p.next()
			return nil
		}
	}
	return p.fail(reason)
}

func (p *parser) array() (*Node, error) {
	p.next()
	n := &Node{kind: Array}
	for p.tokens[0].kind != closeArray {
		if p.tokens[0].kind != openObject {
			return nil, p.fail("invalid array member")
		}
		m, err := p.object()
		if err != nil {
			return nil, err
		}
		n.members = append(n.members, m)
		if err := p.separator(closeArray, "invalid array"); err != nil {
			return nil, err
		}
	}
	p.next()
	return n, nil
}

func (p *parser) number() (*Node, error) {
	s := p.text()
	digits := strings.TrimPrefix(s, "-")
	i, err := strconv.ParseInt(s, 10, 64)
	if err != nil || digits[0] == '0' && len(digits) > 1 {
		return nil, p.fail("invalid number")
	}
	p.next()
	return &Node{kind: Number, num: i}, nil
}

func (p *parser) boolean() (*Node, error) {
	s := p.text()
	if s != "true" && s != "false" {
		return nil, p.fail("invalid boolean")
	}
	p.next()
	return &Node{kind: Boolean, boolean: s == "true"}, nil
}
