package bc

import (
	"fmt"
	"strings"
)

// mode says what the applet does with a construct that POSIX does not have.
type mode int

const (
	modeExtended mode = iota
	modeWarn
	modeStandard
)

// parser reads a program, emits its code, and runs each block when its
// last line ends. grammar.go holds its rules, and calls Lex and Error.
type parser struct {
	src  *source
	m    *machine
	mode mode

	// block is the code outside of functions, main is where it waits while
	// a function gets its code, fn is that function, and code is the one
	// that grows.
	block code
	main  *code
	fn    *function
	code  *code

	// loops, choices and calls hold the constructs that are open.
	loops   []loop
	choices []choice
	calls   [][]argument

	// failed is true after an error in the block that the parser reads,
	// and done when the program has ended.
	failed bool
	done   bool

	variables map[string]int
	arrays    map[string]int
	functions map[string]int
}

// newParser returns a parser that reads src and runs its code on m.
func newParser(src *source, m *machine, md mode) *parser {
	p := &parser{
		src: src, m: m, mode: md,
		variables: make(map[string]int),
		arrays:    make(map[string]int),
		functions: make(map[string]int),
	}
	p.code = &p.block
	return p
}

// keywords holds the words of the language.
var keywords = map[string]int{
	"auto": AUTO, "break": BREAK, "continue": CONTINUE, "define": DEFINE, "else": ELSE, "for": FOR,
	"halt": HALT, "history": SPECIAL, "ibase": SPECIAL, "if": IF, "last": SPECIAL, "length": LENGTH,
	"limits": LIMITS, "obase": SPECIAL, "print": PRINT, "quit": QUIT, "random": RANDOM, "read": READ,
	"return": RETURN, "scale": SCALE, "sqrt": SQRT, "void": VOID, "warranty": WARRANTY, "while": WHILE,
}

// specials holds the variables that have a meaning.
var specials = map[string]int{"ibase": varIbase, "obase": varObase, "history": varHistory, "last": varLast}

// Lex returns the next token, or 0 at the end of the program.
func (p *parser) Lex(v *yySymType) int {
	for {
		if p.done || p.m.stop() {
			return 0
		}
		c := p.src.peek(0)
		switch {
		case c < 0:
			if !p.src.next() {
				return 0
			}
		case c == ' ' || c == '\t':
			p.src.skip(1)
		case c == '\n':
			p.src.skip(1)
			p.src.line++
			return NEWLINE
		case c == '\\' && p.src.peek(1) == '\n':
			p.src.skip(2)
			p.src.line++
		case c == '#' && p.mode != modeStandard:
			for c := p.src.peek(0); c >= 0 && c != '\n'; c = p.src.peek(0) {
				p.src.skip(1)
			}
		case c == '/' && p.src.peek(1) == '*':
			if !p.comment() {
				p.Error("EOF encountered in a comment.")
			}
		case c == '"':
			if s, ok := p.str(); ok {
				v.text = s
				return STRING
			}
			p.illegal(c)
		case c >= 'a' && c <= 'z':
			return p.word(v)
		case isDigit(c) || c == '.':
			return p.number(v)
		default:
			if t := p.operator(v, c); t != 0 {
				return t
			}
			p.illegal(c)
		}
	}
}

// isDigit reports whether c is a digit of a number.
func isDigit(c int) bool {
	return c >= '0' && c <= '9' || c >= 'A' && c <= 'Z'
}

// illegal reports the character c, and skips it.
func (p *parser) illegal(c int) {
	p.src.skip(1)
	s := string(rune(c))
	switch {
	case c < ' ':
		s = "^" + string(rune(c+'@'))
	case c >= 0x7f:
		s = fmt.Sprintf("\\%03o", c)
	}
	p.Error("illegal character: " + s)
}

// comment skips a comment, and returns false when it has no end.
func (p *parser) comment() bool {
	p.src.skip(2)
	for {
		switch c := p.src.peek(0); {
		case c < 0:
			return false
		case c == '*' && p.src.peek(1) == '/':
			p.src.skip(2)
			return true
		case c == '\n':
			p.src.line++
		}
		p.src.skip(1)
	}
}

// str reads a string without its quotes. It returns false, and reads
// nothing, when the string has no end.
func (p *parser) str() (string, bool) {
	n := 1
	for ; ; n++ {
		c := p.src.peek(n)
		if c < 0 {
			return "", false
		}
		if c == '"' {
			break
		}
	}
	s := p.src.take(n + 1)[1:n]
	p.src.line += strings.Count(s, "\n")
	if strings.IndexByte(s, 0) >= 0 {
		p.Error("NUL character in string.")
	}
	return s, true
}

// word reads a name or a keyword.
func (p *parser) word(v *yySymType) int {
	n := 1
	for c := p.src.peek(n); c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '_'; c = p.src.peek(n) {
		n++
	}
	s := p.src.take(n)
	if t, ok := keywords[s]; ok {
		if t == SPECIAL {
			v.num = specials[s]
		}
		return t
	}
	v.text = s
	return NAME
}

// number reads a number. A newline after a backslash can be inside it. A
// point alone is the variable last.
func (p *parser) number(v *yySymType) int {
	var b []byte
	digits := 0
	point := false
	for {
		c := p.src.peek(0)
		n := 0
		for p.src.peek(n) == '\\' && p.src.peek(n+1) == '\n' {
			n += 2
		}
		if n > 0 {
			c = p.src.peek(n)
			if !isDigit(c) && (c != '.' || point) {
				break
			}
			p.src.line += n / 2
			p.src.skip(n)
		}
		if c == '.' && !point {
			point = true
		} else if isDigit(c) {
			digits++
		} else {
			break
		}
		b = append(b, byte(c))
		p.src.skip(1)
	}
	if digits == 0 {
		v.num = varLast
		return SPECIAL
	}
	s := strings.TrimSuffix(strings.TrimLeft(string(b), "0"), ".")
	if s == "" {
		s = "0"
	}
	v.text = s
	return NUMBER
}

// operator reads an operator or a mark. It returns 0 when c starts none.
func (p *parser) operator(v *yySymType, c int) int {
	next := p.src.peek(1)
	take := func(n, token int, op opcode) int {
		p.src.skip(n)
		v.num = int(op)
		return token
	}
	switch c {
	case '+', '-':
		switch next {
		case c:
			t := take(2, INCR, 0)
			v.num = ',' - c
			return t
		case '=':
			return take(2, ASSIGN, map[int]opcode{'+': opAdd, '-': opSub}[c])
		}
	case '*', '/', '%', '^':
		if next == '=' {
			return take(2, ASSIGN, map[int]opcode{'*': opMul, '/': opDiv, '%': opMod, '^': opPow}[c])
		}
	case '=':
		if next == '=' {
			return take(2, RELATION, opEqual)
		}
		return take(1, ASSIGN, opHalt)
	case '!':
		if next == '=' {
			return take(2, RELATION, opNotEqual)
		}
		return take(1, NOT, 0)
	case '<':
		if next == '=' {
			return take(2, RELATION, opLessEqual)
		}
		return take(1, RELATION, opLess)
	case '>':
		if next == '=' {
			return take(2, RELATION, opMoreEqual)
		}
		return take(1, RELATION, opMore)
	case '&':
		if next == '&' {
			return take(2, AND, 0)
		}
	case '|':
		if next != '|' {
			return 0
		}
		return take(2, OR, 0)
	case ';', '(', ')', '{', '}', '[', ']', ',':
	default:
		return 0
	}
	p.src.skip(1)
	return c
}

// Error reports an error in the program. The block with the error does not
// run.
func (p *parser) Error(msg string) {
	p.failed = true
	p.report(msg)
}

// report writes a message with the file and the line that the parser
// reached.
func (p *parser) report(msg string) {
	if p.src.bad || p.m.stop() {
		return
	}
	p.m.message(fmt.Sprintf("%s %d: %s\n", p.src.name, p.src.line, msg))
}

// warn reports a construct that POSIX does not have: as an error with -s,
// as a warning with -w, and not at all without them.
func (p *parser) warn(msg string) {
	switch p.mode {
	case modeStandard:
		p.Error("Error: " + msg)
	case modeWarn:
		p.report("(Warning) " + msg)
	}
}

// id returns the number of name in the table ids, whose first number is
// first, and adds it when it is new.
func (p *parser) id(ids map[string]int, name string, first int) int {
	if len(name) > 1 {
		p.warn("multiple letter name - " + name)
	}
	n, ok := ids[name]
	if !ok {
		n = len(ids) + first
		ids[name] = n
	}
	return n
}

// variableID returns the number of the simple variable name.
func (p *parser) variableID(name string) int {
	n := p.id(p.variables, name, varFirst)
	for len(p.m.vars) <= n {
		p.m.vars = append(p.m.vars, num{})
	}
	return n
}

// arrayID returns the number of the array name.
func (p *parser) arrayID(name string) int {
	n := p.id(p.arrays, name, 1)
	for len(p.m.arrays) <= n {
		p.m.arrays = append(p.m.arrays, nil)
		p.m.arrayNames = append(p.m.arrayNames, name)
	}
	return n
}

// functionID returns the number of the function name.
func (p *parser) functionID(name string) int {
	n := p.id(p.functions, name, 1)
	for len(p.m.funcs) <= n {
		p.m.funcs = append(p.m.funcs, &function{name: name})
	}
	return n
}

// special returns the number of the special variable v.
func (p *parser) special(v int) int {
	switch v {
	case varLast:
		p.warn("Last variable")
	case varHistory:
		p.warn("History variable")
	}
	return v
}

// run runs the block that the parser read. It returns false when the
// program has ended.
func (p *parser) run() bool {
	if p.failed {
		return true
	}
	p.block.link()
	if p.m.run(&p.block) {
		p.done = true
	}
	return !p.done
}

// endItem prepares the next block. It returns false when the program has
// ended.
func (p *parser) endItem() bool {
	p.block.reset()
	p.code, p.main, p.fn = &p.block, nil, nil
	p.loops, p.choices, p.calls = p.loops[:0], p.choices[:0], p.calls[:0]
	p.failed = false
	return !p.done && !p.m.stop()
}

// quit ends the program while the parser reads it.
func (p *parser) quit() {
	p.done = true
}

// limits writes the limits of bc.
func (p *parser) limits() {
	for _, l := range [...]struct {
		name  string
		value int64
	}{
		{"BC_BASE_MAX", maxScale},
		{"BC_DIM_MAX", maxIndex},
		{"BC_SCALE_MAX", maxScale},
		{"BC_STRING_MAX", maxScale},
		{"MAX Exponent", 1<<63 - 1},
		{"Number of vars", 32767},
	} {
		p.m.out.raw(fmt.Sprintf("%-15s = %d\n", l.name, l.value))
	}
}

// warranty writes the terms of hail.
func (p *parser) warranty() {
	p.m.out.raw("\nThis bc is an applet of hail, which is under the MIT license.\nIt comes with no warranty of any kind.\n\n")
}
