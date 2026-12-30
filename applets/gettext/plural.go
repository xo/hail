package gettext

import (
	"strconv"
	"strings"
)

const (
	// maxExpression is the length of the longest expression that counts.
	maxExpression = 4096
	// maxDepth is how deep an expression can go.
	maxDepth = 100
)

// plural gives the form of a message for a number.
type plural struct {
	// forms is the number of forms.
	forms uint64
	expr  string
}

// parsePluralForms reads the line Plural-Forms of the header of a catalog. It
// gives the rule of English when the line is not there or not valid: one form
// for 1, and one for each other number.
func parsePluralForms(header string) plural {
	english := plural{forms: 2, expr: "n!=1"}
	_, forms, ok := strings.Cut(header, "nplurals=")
	if !ok {
		return english
	}
	_, expr, ok := strings.Cut(header, "plural=")
	if !ok {
		return english
	}
	expr, _, _ = strings.Cut(expr, "\n")
	expr, _, _ = strings.Cut(expr, ";")
	forms = strings.TrimLeft(forms, " \t")
	end := 0
	for end < len(forms) && forms[end] >= '0' && forms[end] <= '9' {
		end++
	}
	p := plural{expr: expr}
	var err error
	if p.forms, err = strconv.ParseUint(forms[:end], 10, 32); err != nil || len(expr) > maxExpression {
		return english
	}
	if _, ok := evaluate(expr, 0); !ok {
		return english
	}
	return p
}

// index returns the form for the number n. It is 0 when the expression gives a
// form that does not exist.
func (p plural) index(n uint64) uint64 {
	v, ok := evaluate(p.expr, n)
	if !ok || v.failed || v.n >= p.forms {
		return 0
	}
	return v.n
}

// value is the value of an expression. failed is true after a division by 0.
type value struct {
	n      uint64
	failed bool
}

// evaluator reads an expression of C with the variable n, and computes its
// value at the same time. It cannot loop, and its depth has a limit.
type evaluator struct {
	s     string
	pos   int
	n     uint64
	depth int
	// bad is true when the expression is not valid.
	bad bool
}

// evaluate returns the value of the expression s for the number n. It returns
// false when s is not valid.
func evaluate(s string, n uint64) (value, bool) {
	e := &evaluator{s: s, n: n}
	v := e.condition()
	return v, !e.bad && e.peek() == 0
}

// peek returns the next byte that is not a blank, or 0 at the end.
func (e *evaluator) peek() byte {
	for e.pos < len(e.s) && (e.s[e.pos] == ' ' || e.s[e.pos] == '\t') {
		e.pos++
	}
	if e.pos == len(e.s) {
		return 0
	}
	return e.s[e.pos]
}

// take takes one of the operators, which have a blank between them. It returns
// "" when none of them is next.
func (e *evaluator) take(operators string) string {
	if e.peek() == 0 {
		return ""
	}
	for op := range strings.FieldsSeq(operators) {
		if strings.HasPrefix(e.s[e.pos:], op) {
			e.pos += len(op)
			return op
		}
	}
	return ""
}

// condition reads an expression with ? and :.
func (e *evaluator) condition() value {
	if e.depth++; e.depth > maxDepth {
		e.bad = true
	}
	defer func() { e.depth-- }()
	if e.bad {
		return value{}
	}
	c := e.binary(0)
	if e.take("?") == "" {
		return c
	}
	yes := e.condition()
	if e.take(":") == "" {
		e.bad = true
	}
	no := e.condition()
	switch {
	case c.failed:
		return c
	case c.n != 0:
		return yes
	}
	return no
}

// levels holds the operators with two sides, from those that bind the least to
// those that bind the most. A longer operator comes before its start.
var levels = []string{"||", "&&", "== !=", "<= >= < >", "+ -", "* / %"}

// binary reads an expression with the operators of the level level and above.
func (e *evaluator) binary(level int) value {
	if level == len(levels) {
		return e.unary()
	}
	a := e.binary(level + 1)
	for !e.bad {
		op := e.take(levels[level])
		if op == "" {
			break
		}
		a = apply(op, a, e.binary(level+1))
	}
	return a
}

// apply returns the value of a op b.
func apply(op string, a, b value) value {
	truth := func(v bool) value {
		if v {
			return value{n: 1}
		}
		return value{}
	}
	switch {
	case a.failed:
		return a
	case op == "||" && a.n != 0:
		return truth(true)
	case op == "&&" && a.n == 0:
		return truth(false)
	case b.failed:
		return b
	}
	switch op {
	case "||", "&&":
		return truth(b.n != 0)
	case "==":
		return truth(a.n == b.n)
	case "!=":
		return truth(a.n != b.n)
	case "<=":
		return truth(a.n <= b.n)
	case ">=":
		return truth(a.n >= b.n)
	case "<":
		return truth(a.n < b.n)
	case ">":
		return truth(a.n > b.n)
	case "+":
		return value{n: a.n + b.n}
	case "-":
		return value{n: a.n - b.n}
	case "*":
		return value{n: a.n * b.n}
	}
	if b.n == 0 {
		return value{failed: true}
	}
	if op == "/" {
		return value{n: a.n / b.n}
	}
	return value{n: a.n % b.n}
}

// unary reads a number, the variable n, an expression in parentheses, or one of
// these after !.
func (e *evaluator) unary() value {
	not := false
	seen := false
	for e.peek() == '!' {
		e.pos++
		not, seen = !not, true
	}
	var v value
	switch c := e.peek(); {
	case c == 'n':
		e.pos++
		v.n = e.n
	case c == '(':
		e.pos++
		v = e.condition()
		if e.take(")") == "" {
			e.bad = true
		}
	case c >= '0' && c <= '9':
		start := e.pos
		for e.pos < len(e.s) && e.s[e.pos] >= '0' && e.s[e.pos] <= '9' {
			e.pos++
		}
		var err error
		if v.n, err = strconv.ParseUint(e.s[start:e.pos], 10, 64); err != nil {
			e.bad = true
		}
	default:
		e.bad = true
	}
	if seen && !v.failed {
		v = value{n: b2n((v.n != 0) != not)}
	}
	return v
}

// b2n returns 1 for true, and 0 for false.
func b2n(b bool) uint64 {
	if b {
		return 1
	}
	return 0
}
