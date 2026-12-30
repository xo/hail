package parallel

import (
	"fmt"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// scalar is a value of an expression: a text, or a number when num is true.
type scalar struct {
	s   string
	f   float64
	num bool
}

// str returns the scalar of the text s, and number that of the number f.
func str(s string) scalar     { return scalar{s: s} }
func number(f float64) scalar { return scalar{f: f, num: true} }

// truth returns the scalar of the truth b.
func truth(b bool) scalar {
	if b {
		return number(1)
	}
	return str("")
}

// String returns the text of v, as Perl writes a number.
func (v scalar) String() string {
	if !v.num {
		return v.s
	}
	switch {
	case math.IsNaN(v.f):
		return "NaN"
	case math.IsInf(v.f, 0):
		return map[bool]string{true: "Inf", false: "-Inf"}[v.f > 0]
	case v.f == math.Trunc(v.f) && math.Abs(v.f) < 1e18:
		return strconv.FormatInt(int64(v.f), 10)
	}
	return general(v.f, 15)
}

// general writes f as %.*g of printf does.
func general(f float64, prec int) string {
	s := strconv.FormatFloat(f, 'e', prec-1, 64)
	mant, exp, _ := strings.Cut(s, "e")
	e, _ := strconv.Atoi(exp)
	if e < -4 || e >= prec {
		if strings.Contains(mant, ".") {
			mant = strings.TrimRight(strings.TrimRight(mant, "0"), ".")
		}
		return fmt.Sprintf("%se%+03d", mant, e)
	}
	s = strconv.FormatFloat(f, 'f', max(prec-1-e, 0), 64)
	if strings.Contains(s, ".") {
		s = strings.TrimRight(strings.TrimRight(s, "0"), ".")
	}
	return s
}

// Float returns the number at the start of v, or 0.
func (v scalar) Float() float64 {
	if v.num {
		return v.f
	}
	s := strings.TrimLeft(v.s, " \t\r\n\f")
	n, seen := 0, false
	if n < len(s) && (s[n] == '-' || s[n] == '+') {
		n++
	}
	for n < len(s) && (digit(s[n]) || s[n] == '.' && !strings.Contains(s[:n], ".")) {
		seen = seen || digit(s[n])
		n++
	}
	if !seen {
		return 0
	}
	if n < len(s) && (s[n] == 'e' || s[n] == 'E') {
		m := n + 1
		if m < len(s) && (s[m] == '-' || s[m] == '+') {
			m++
		}
		if m < len(s) && digit(s[m]) {
			for m < len(s) && digit(s[m]) {
				m++
			}
			n = m
		}
	}
	f, _ := strconv.ParseFloat(s[:n], 64)
	return f
}

// Bool reports whether v is true for Perl.
func (v scalar) Bool() bool {
	if v.num {
		return v.f != 0
	}
	return v.s != "" && v.s != "0"
}

// scope is what an expression sees and changes.
type scope struct {
	// cur is the value of $_.
	cur scalar
	// arg holds the arguments of the job: arg[0] is $arg[1].
	arg []string
	// seq and slot are the numbers of the job. total and maxJobs give the
	// numbers of all jobs and of the slots.
	seq, slot int
	total     func() int
	maxJobs   int
	quoter    *quoter
	now       func() time.Time
	zone      *time.Location
	// plain is true after uq, and skip after skip.
	plain, skip bool
	vars        map[string]scalar
	groups      []string
}

// node is a part of an expression.
type node struct {
	eval func(c *scope) scalar
	// assign sets the variable of the node, or is nil.
	assign func(c *scope, v scalar)
}

// exprParser reads tokens.
type exprParser struct {
	toks  []token
	depth int
	// usesTotal is true when the expression asks for the number of jobs.
	usesTotal bool
}

// expression is an expression that hail runs itself.
type expression struct {
	run       func(c *scope) scalar
	usesTotal bool
}

// parseExpr reads the Perl of code. It fails with errNotSimple when the code
// needs perl.
func parseExpr(code string) (*expression, error) {
	toks, err := lex(code, false)
	if err != nil {
		return nil, err
	}
	p := &exprParser{toks: toks}
	var list []node
	for p.peek().kind != tokEnd {
		if p.take(";") {
			continue
		}
		n, err := p.low()
		if err != nil {
			return nil, err
		}
		list = append(list, n)
		if p.peek().kind != tokEnd && !p.take(";") {
			return nil, errNotSimple
		}
	}
	return &expression{usesTotal: p.usesTotal, run: func(c *scope) scalar {
		var v scalar
		for _, n := range list {
			v = n.eval(c)
		}
		return v
	}}, nil
}

// parseNumber computes the number s, such as 1M-12*2.024*2k.
func parseNumber(s string) (float64, error) {
	toks, err := lex(s, true)
	if err != nil {
		return 0, err
	}
	p := &exprParser{toks: toks}
	n, err := p.ternary()
	if err != nil {
		return 0, err
	}
	if p.peek().kind != tokEnd {
		return 0, errNotSimple
	}
	return n.eval(&scope{}).Float(), nil
}

// maxDepth is the most levels of an expression.
const maxDepth = 200

// peek returns the next token.
func (p *exprParser) peek() token {
	return p.toks[0]
}

// is reports whether the next token is the operator op.
func (p *exprParser) is(op string) bool {
	return p.toks[0].kind == tokOp && p.toks[0].text == op
}

// take takes the operator op when it is next.
func (p *exprParser) take(op string) bool {
	if p.is(op) {
		p.toks = p.toks[1:]
		return true
	}
	return false
}

// takeAny takes the next operator when it is one of ops.
func (p *exprParser) takeAny(ops ...string) (string, bool) {
	for _, op := range ops {
		if p.take(op) {
			return op, true
		}
	}
	return "", false
}

// low reads the operators and, or and not.
func (p *exprParser) low() (node, error) {
	if p.depth++; p.depth > maxDepth {
		return node{}, errNotSimple
	}
	defer func() { p.depth-- }()
	left, err := p.lowAnd()
	for err == nil && p.take("or") {
		var right node
		right, err = p.lowAnd()
		left = shortCut(left, right, false)
	}
	return left, err
}

// lowAnd reads the operators and and not.
func (p *exprParser) lowAnd() (node, error) {
	left, err := p.lowNot()
	for err == nil && p.take("and") {
		var right node
		right, err = p.lowNot()
		left = shortCut(left, right, true)
	}
	return left, err
}

// lowNot reads the operator not.
func (p *exprParser) lowNot() (node, error) {
	nots := 0
	for p.take("not") {
		nots++
	}
	n, err := p.assignment()
	if nots == 0 || err != nil {
		return n, err
	}
	return node{eval: func(c *scope) scalar { return truth(n.eval(c).Bool() == (nots%2 == 0)) }}, nil
}

// shortCut joins two nodes. The right one runs only when the truth of the
// left one is want.
func shortCut(left, right node, want bool) node {
	return node{eval: func(c *scope) scalar {
		if v := left.eval(c); v.Bool() != want {
			return v
		}
		return right.eval(c)
	}}
}

// assignment reads an assignment, or an expression without one.
func (p *exprParser) assignment() (node, error) {
	left, err := p.ternary()
	if err != nil {
		return left, err
	}
	op, ok := p.takeAny("=", "+=", "-=", "*=", "/=", ".=", "%=", "**=", "||=", "//=", "&&=")
	if !ok {
		return left, nil
	}
	if left.assign == nil {
		return node{}, errNotSimple
	}
	if p.depth++; p.depth > maxDepth {
		return node{}, errNotSimple
	}
	defer func() { p.depth-- }()
	right, err := p.assignment()
	if err != nil {
		return node{}, err
	}
	value := right.eval
	switch op {
	case "=":
	case "||=", "//=":
		value = shortCut(left, right, false).eval
		if op == "//=" {
			value = left.eval // a value is always defined here
		}
	case "&&=":
		value = shortCut(left, right, true).eval
	default:
		f := binary(strings.TrimSuffix(op, "="))
		value = func(c *scope) scalar { return f(left.eval(c), right.eval(c)) }
	}
	return node{assign: left.assign, eval: func(c *scope) scalar {
		v := value(c)
		left.assign(c, v)
		return v
	}}, nil
}

// ternary reads the operator ?:.
func (p *exprParser) ternary() (node, error) {
	cond, err := p.level(0)
	if err != nil || !p.take("?") {
		return cond, err
	}
	if p.depth++; p.depth > maxDepth {
		return node{}, errNotSimple
	}
	defer func() { p.depth-- }()
	yes, err := p.assignment()
	if err != nil {
		return node{}, err
	}
	if !p.take(":") {
		return node{}, errNotSimple
	}
	no, err := p.assignment()
	return node{eval: func(c *scope) scalar {
		if cond.eval(c).Bool() {
			return yes.eval(c)
		}
		return no.eval(c)
	}}, err
}

// additive is the level of + in precedence.
const additive = 4

// precedence returns the operators with two sides of the level i, from the
// weakest to the strongest, or nil after the last level.
func precedence(i int) []string {
	switch i {
	case 0:
		return []string{"||", "//"}
	case 1:
		return []string{"&&"}
	case 2:
		return []string{"==", "!=", "<=>", "eq", "ne", "cmp"}
	case 3:
		return []string{"<=", ">=", "<", ">", "lt", "gt", "le", "ge"}
	case 4:
		return []string{"+", "-", "."}
	case 5:
		return []string{"*", "/", "%", "x"}
	}
	return nil
}

// level reads the operators of the level i and stronger ones.
func (p *exprParser) level(i int) (node, error) {
	ops := precedence(i)
	if ops == nil {
		return p.bind()
	}
	left, err := p.level(i + 1)
	for err == nil {
		op, ok := p.takeAny(ops...)
		if !ok {
			return left, nil
		}
		var right node
		if right, err = p.level(i + 1); err != nil {
			break
		}
		l, r := left, right
		switch op {
		case "||":
			left = shortCut(l, r, false)
		case "//":
			left = l
		case "&&":
			left = shortCut(l, r, true)
		default:
			f := binary(op)
			left = node{eval: func(c *scope) scalar { return f(l.eval(c), r.eval(c)) }}
		}
	}
	return left, err
}

// binary returns the function of the operator op.
func binary(op string) func(a, b scalar) scalar {
	switch op {
	case "==":
		return func(a, b scalar) scalar { return truth(a.Float() == b.Float()) }
	case "!=":
		return func(a, b scalar) scalar { return truth(a.Float() != b.Float()) }
	case "<=>":
		return func(a, b scalar) scalar { return number(compare(a.Float(), b.Float())) }
	case "<":
		return func(a, b scalar) scalar { return truth(a.Float() < b.Float()) }
	case ">":
		return func(a, b scalar) scalar { return truth(a.Float() > b.Float()) }
	case "<=":
		return func(a, b scalar) scalar { return truth(a.Float() <= b.Float()) }
	case ">=":
		return func(a, b scalar) scalar { return truth(a.Float() >= b.Float()) }
	case "eq":
		return func(a, b scalar) scalar { return truth(a.String() == b.String()) }
	case "ne":
		return func(a, b scalar) scalar { return truth(a.String() != b.String()) }
	case "lt":
		return func(a, b scalar) scalar { return truth(a.String() < b.String()) }
	case "gt":
		return func(a, b scalar) scalar { return truth(a.String() > b.String()) }
	case "le":
		return func(a, b scalar) scalar { return truth(a.String() <= b.String()) }
	case "ge":
		return func(a, b scalar) scalar { return truth(a.String() >= b.String()) }
	case "cmp":
		return func(a, b scalar) scalar { return number(float64(strings.Compare(a.String(), b.String()))) }
	case "+":
		return func(a, b scalar) scalar { return number(a.Float() + b.Float()) }
	case "-":
		return func(a, b scalar) scalar { return number(a.Float() - b.Float()) }
	case "*":
		return func(a, b scalar) scalar { return number(a.Float() * b.Float()) }
	case "/":
		return func(a, b scalar) scalar { return number(a.Float() / b.Float()) }
	case "**":
		return func(a, b scalar) scalar { return number(math.Pow(a.Float(), b.Float())) }
	case "%":
		return modulo
	case "x":
		return func(a, b scalar) scalar {
			s := a.String()
			n := min(max(b.Float(), 0), maxText)
			if float64(len(s))*n > maxText {
				n = 0
			}
			return str(strings.Repeat(s, int(n)))
		}
	}
	return func(a, b scalar) scalar { return str(a.String() + b.String()) }
}

// maxText is the longest text that an expression makes.
const maxText = 16 << 20

// compare returns -1, 0 or 1.
func compare(a, b float64) float64 {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	}
	return 0
}

// modulo returns the rest of a/b with the sign of b, as Perl does. The rest
// of a division by 0 is not a number.
func modulo(a, b scalar) scalar {
	x, y := math.Trunc(a.Float()), math.Trunc(b.Float())
	m := math.Mod(x, y)
	if m != 0 && (m < 0) != (y < 0) {
		m += y
	}
	return number(m)
}

// bind reads the operators =~ and !~.
func (p *exprParser) bind() (node, error) {
	left, err := p.unary()
	if err != nil {
		return left, err
	}
	op, ok := p.takeAny("=~", "!~")
	if !ok {
		return left, nil
	}
	t := p.peek()
	if t.kind != tokMatch && t.kind != tokSubst && t.kind != tokTrans {
		return node{}, errNotSimple
	}
	p.toks = p.toks[1:]
	if left.assign == nil && t.kind != tokMatch {
		return node{}, errNotSimple
	}
	n, err := pattern(t, left)
	if err != nil || op == "=~" {
		return n, err
	}
	return node{eval: func(c *scope) scalar { return truth(!n.eval(c).Bool()) }}, nil
}

// unary reads the operators with one side.
func (p *exprParser) unary() (node, error) {
	if p.depth++; p.depth > maxDepth {
		return node{}, errNotSimple
	}
	defer func() { p.depth-- }()
	op, ok := p.takeAny("!", "-", "+")
	if ok {
		n, err := p.unary()
		switch op {
		case "!":
			return node{eval: func(c *scope) scalar { return truth(!n.eval(c).Bool()) }}, err
		case "-":
			return node{eval: func(c *scope) scalar { return number(0 - n.eval(c).Float()) }}, err
		}
		return node{eval: n.eval}, err
	}
	n, err := p.postfix()
	if err != nil || !p.take("**") {
		return n, err
	}
	right, err := p.unary()
	f := binary("**")
	return node{eval: func(c *scope) scalar { return f(n.eval(c), right.eval(c)) }}, err
}

// postfix reads a value and the operators ++ and --.
func (p *exprParser) postfix() (node, error) {
	if op, ok := p.takeAny("++", "--"); ok {
		n, err := p.primary()
		if err != nil || n.assign == nil {
			return node{}, errNotSimple
		}
		return node{eval: func(c *scope) scalar {
			v := step(op, n.eval(c))
			n.assign(c, v)
			return v
		}}, nil
	}
	n, err := p.primary()
	if err != nil {
		return n, err
	}
	op, ok := p.takeAny("++", "--")
	if !ok {
		return n, nil
	}
	if n.assign == nil {
		return node{}, errNotSimple
	}
	return node{eval: func(c *scope) scalar {
		v := n.eval(c)
		n.assign(c, step(op, v))
		return v
	}}, nil
}

// step returns v plus or minus 1. The operator ++ counts letters too, as in
// "az" and "ba".
func step(op string, v scalar) scalar {
	if op == "--" {
		return number(v.Float() - 1)
	}
	if v.num || v.s == "" || !letter(v.s[0]) || strings.Trim(v.s, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789") != "" {
		return number(v.Float() + 1)
	}
	if strings.ContainsAny(strings.TrimRight(v.s, "0123456789"), "0123456789") {
		return number(v.Float() + 1)
	}
	b := []byte(v.s)
	for i := len(b) - 1; i >= 0; i-- {
		switch b[i] {
		case 'z', 'Z', '9':
			first := map[byte]byte{'z': 'a', 'Z': 'A', '9': '0'}[b[i]]
			b[i] = first
			if i == 0 {
				if first == '0' {
					first = '1'
				}
				return str(string(first) + string(b))
			}
		default:
			b[i]++
			return str(string(b))
		}
	}
	return str(string(b))
}

// current is the node of $_.
func current() node {
	return node{
		eval:   func(c *scope) scalar { return c.cur },
		assign: func(c *scope, v scalar) { c.cur = v },
	}
}

// primary reads a value.
func (p *exprParser) primary() (node, error) {
	t := p.peek()
	if t.kind == tokEnd {
		return node{}, errNotSimple
	}
	p.toks = p.toks[1:]
	switch t.kind {
	case tokNumber:
		return node{eval: func(*scope) scalar { return number(t.num) }}, nil
	case tokString:
		if t.raw {
			return node{eval: func(*scope) scalar { return str(t.text) }}, nil
		}
		f, err := interpolate(t.text)
		return node{eval: func(c *scope) scalar { return str(f(c)) }}, err
	case tokMatch, tokSubst, tokTrans:
		return pattern(t, current())
	case tokVar:
		return p.variable(t.text)
	case tokWord:
		return p.call(t.text)
	case tokOp:
		if t.text == "(" {
			n, err := p.low()
			if err == nil && !p.take(")") {
				err = errNotSimple
			}
			return n, err
		}
	}
	return node{}, errNotSimple
}

// variable returns the node of the variable name.
func (p *exprParser) variable(name string) (node, error) {
	switch {
	case p.is("["):
		p.take("[")
		at, err := p.low()
		if err != nil || !p.take("]") || name != "arg" {
			return node{}, errNotSimple
		}
		return node{eval: func(c *scope) scalar { return str(c.argument(int(at.eval(c).Float()))) }}, nil
	case p.is("->"):
		p.take("->")
		t := p.peek()
		if name != "job" || t.kind != tokWord {
			return node{}, errNotSimple
		}
		p.toks = p.toks[1:]
		if t.text != "seq" && t.text != "slot" && t.text != "total_jobs" {
			return node{}, errNotSimple
		}
		return p.call(t.text)
	case name == "_":
		return current(), nil
	case digit(name[0]) || name == "&":
		i, _ := strconv.Atoi(name)
		return node{eval: func(c *scope) scalar { return str(c.group(i)) }}, nil
	}
	return node{
		eval: func(c *scope) scalar { return c.vars[name] },
		assign: func(c *scope, v scalar) {
			if c.vars == nil {
				c.vars = map[string]scalar{}
			}
			c.vars[name] = v
		},
	}, nil
}

// argument returns the argument i of the job, from 1, or from the end for a
// number below 0.
func (c *scope) argument(i int) string {
	if i < 0 {
		i += len(c.arg) + 1
	}
	if i < 1 || i > len(c.arg) {
		return ""
	}
	return c.arg[i-1]
}

// group returns the group i of the last match.
func (c *scope) group(i int) string {
	if i < 0 || i >= len(c.groups) {
		return ""
	}
	return c.groups[i]
}

// interpolate returns the function that puts the variables into the text s
// of a string in double quotes.
func interpolate(s string) (func(c *scope) string, error) {
	var parts []func(c *scope) string
	var lit strings.Builder
	flush := func() {
		if t := lit.String(); t != "" {
			parts = append(parts, func(*scope) string { return t })
			lit.Reset()
		}
	}
	for s != "" {
		switch {
		case s[0] == '\\' && len(s) > 1:
			i := strings.IndexByte(`ntr0a"\$@/'|:;,.-_ #`, s[1])
			if i < 0 {
				return nil, errNotSimple
			}
			lit.WriteByte("\n\t\r\x00\a\"\\$@/'|:;,.-_ #"[i])
			s = s[2:]
		case s[0] == '@' && len(s) > 1 && letter(s[1]):
			return nil, errNotSimple
		case s[0] == '$' && len(s) > 1:
			l := &lexer{s: strings.Replace(s, "${_}", "$_", 1)}
			if err := l.variable(); err != nil {
				return nil, err
			}
			rest := l.s
			toks := l.toks
			if strings.HasPrefix(rest, "[") {
				at := strings.IndexByte(rest, ']')
				if at < 0 {
					return nil, errNotSimple
				}
				more, err := lex(rest[:at+1], false)
				if err != nil {
					return nil, err
				}
				toks, rest = append(toks, more...), rest[at+1:]
			} else {
				if strings.HasPrefix(rest, "->") {
					return nil, errNotSimple
				}
				toks = append(toks, token{})
			}
			p := &exprParser{toks: toks}
			n, err := p.primary()
			if err != nil || p.peek().kind != tokEnd {
				return nil, errNotSimple
			}
			flush()
			parts = append(parts, func(c *scope) string { return n.eval(c).String() })
			s = rest
		default:
			lit.WriteByte(s[0])
			s = s[1:]
		}
	}
	flush()
	return func(c *scope) string {
		var b strings.Builder
		for _, p := range parts {
			b.WriteString(p(c))
		}
		return b.String()
	}, nil
}

// arguments reads the arguments of a function: a list in parentheses, or
// nothing. ok is false without parentheses.
func (p *exprParser) arguments() (args []node, ok bool, err error) {
	if !p.take("(") {
		return nil, false, nil
	}
	for !p.take(")") {
		n, err := p.assignment()
		if err != nil {
			return nil, true, err
		}
		args = append(args, n)
		if !p.take(",") && !p.is(")") {
			return nil, true, errNotSimple
		}
	}
	return args, true, nil
}

// unaryFunctions holds the functions that take one argument without
// parentheses, such as "lc $_ . $x". The argument ends before a comparison.
const unaryFunctions = "uc lc ucfirst lcfirst length int abs sqrt log exp sin cos"

// call returns the node of the function name.
func (p *exprParser) call(name string) (node, error) {
	args, ok, err := p.arguments()
	if err != nil {
		return node{}, err
	}
	if t := p.peek(); !ok && t.kind != tokEnd && t.kind != tokOp && slices.Contains(strings.Fields(unaryFunctions), name) {
		n, err := p.level(additive)
		if err != nil {
			return node{}, err
		}
		args = []node{n}
	}
	one := func(f func(s string) string) (node, error) {
		n := current()
		if len(args) > 1 {
			return node{}, errNotSimple
		}
		if len(args) == 1 {
			n = args[0]
		} else if t := p.peek(); t.kind != tokEnd && (t.kind != tokOp || t.text == "(") {
			return node{}, errNotSimple // an argument without parentheses
		}
		return node{eval: func(c *scope) scalar { return str(f(n.eval(c).String())) }}, nil
	}
	oneNumber := func(f func(x float64) float64) (node, error) {
		n, err := one(func(s string) string { return number(f(str(s).Float())).String() })
		return node{eval: func(c *scope) scalar { return number(n.eval(c).Float()) }}, err
	}
	none := func(f func(c *scope) scalar) (node, error) {
		if len(args) > 0 {
			return node{}, errNotSimple
		}
		return node{eval: f}, nil
	}
	switch name {
	case "seq":
		return none(func(c *scope) scalar { return number(float64(c.seq)) })
	case "slot":
		return none(func(c *scope) scalar { return number(float64(c.slot)) })
	case "total_jobs":
		p.usesTotal = true
		return none(func(c *scope) scalar { return number(float64(c.total())) })
	case "skip":
		return none(func(c *scope) scalar { c.skip = true; return number(1) })
	case "uq":
		return none(func(c *scope) scalar { c.plain = true; return number(1) })
	case "Q":
		if len(args) != 1 {
			return node{}, errNotSimple
		}
		return node{eval: func(c *scope) scalar { return str(c.quoter.quote(args[0].eval(c).String())) }}, nil
	case "uc":
		return one(upper)
	case "lc":
		return one(lower)
	case "ucfirst":
		return one(func(s string) string { return upper(s[:min(1, len(s))]) + s[min(1, len(s)):] })
	case "lcfirst":
		return one(func(s string) string { return lower(s[:min(1, len(s))]) + s[min(1, len(s)):] })
	case "length":
		return one(func(s string) string { return strconv.Itoa(len(s)) })
	case "int":
		return oneNumber(math.Trunc)
	case "abs":
		return oneNumber(math.Abs)
	case "sqrt":
		return oneNumber(math.Sqrt)
	case "log":
		return oneNumber(math.Log)
	case "exp":
		return oneNumber(math.Exp)
	case "sin":
		return oneNumber(math.Sin)
	case "cos":
		return oneNumber(math.Cos)
	case "dirname":
		return one(dirname)
	case "basename":
		return one(basename)
	case "substr":
		return substr(args)
	case "sprintf":
		if len(args) == 0 {
			return node{}, errNotSimple
		}
		return node{eval: func(c *scope) scalar {
			vals := make([]scalar, len(args))
			for i, a := range args {
				vals[i] = a.eval(c)
			}
			return str(sprintf(vals[0].String(), vals[1:]))
		}}, nil
	}
	if layout := timeLayout(name); layout != "" && len(args) < 2 {
		return node{eval: func(c *scope) scalar {
			t := c.now()
			if len(args) == 1 {
				t = time.Unix(int64(args[0].eval(c).Float()), 0)
			}
			return str(t.In(c.zone).Format(layout))
		}}, nil
	}
	return node{}, errNotSimple
}

// timeLayout returns the layout of the time that the function name writes,
// or "".
func timeLayout(name string) string {
	switch name {
	case "yyyy_mm_dd_hh_mm_ss":
		return "2006-01-02T15:04:05"
	case "yyyy_mm_dd_hh_mm":
		return "2006-01-02T15:04"
	case "yyyy_mm_dd":
		return "2006-01-02"
	case "hh_mm_ss":
		return "15:04:05"
	case "hh_mm":
		return "15:04"
	case "yyyymmddhhmmss":
		return "20060102150405"
	case "yyyymmddhhmm":
		return "200601021504"
	case "yyyymmdd":
		return "20060102"
	case "hhmmss":
		return "150405"
	case "hhmm":
		return "1504"
	}
	return ""
}

// upper and lower change the letters of ASCII, because Perl sees the bytes of
// an argument.
func upper(s string) string {
	return shift(s, 'a', 'A')
}

func lower(s string) string {
	return shift(s, 'A', 'a')
}

// shift moves each letter of the 26 from from to the 26 from to.
func shift(s string, from, to byte) string {
	b := []byte(s)
	for i, c := range b {
		if c >= from && c < from+26 {
			b[i] = c - from + to
		}
	}
	return string(b)
}

// substr returns the node of the function substr. An assignment to it, or
// its fourth argument, changes the text.
func substr(args []node) (node, error) {
	if len(args) < 2 || len(args) > 4 {
		return node{}, errNotSimple
	}
	span := func(c *scope) (string, int, int) {
		s := args[0].eval(c).String()
		from := clamp(args[1].eval(c).Float())
		if from < 0 {
			from += len(s)
		}
		end := len(s)
		if len(args) > 2 {
			n := clamp(args[2].eval(c).Float())
			if end = from + n; n < 0 {
				end = len(s) + n
			}
		}
		from = min(max(from, 0), len(s))
		return s, from, min(max(end, from), len(s))
	}
	n := node{eval: func(c *scope) scalar {
		s, from, end := span(c)
		return str(s[from:end])
	}}
	if args[0].assign != nil {
		n.assign = func(c *scope, v scalar) {
			s, from, end := span(c)
			args[0].assign(c, str(s[:from]+v.String()+s[end:]))
		}
	}
	if len(args) == 4 {
		if n.assign == nil {
			return node{}, errNotSimple
		}
		set := n.assign
		return node{eval: func(c *scope) scalar { set(c, args[3].eval(c)); return str("") }}, nil
	}
	return n, nil
}

// clamp returns the whole part of f in the range of a length.
func clamp(f float64) int {
	return int(min(max(f, -maxInt), maxInt))
}

// pattern returns the node of the match, the substitution or the
// transliteration t of the value of n.
func pattern(t token, n node) (node, error) {
	if t.kind == tokTrans {
		return transliterate(t, n)
	}
	flags := ""
	global, eval, keep := false, false, false
	for _, f := range t.flags {
		switch f {
		case 'i', 's', 'm':
			flags += string(f)
		case 'g':
			global = true
		case 'e':
			eval = true
		case 'r':
			keep = true
		case 'o':
		default:
			return node{}, errNotSimple
		}
	}
	re, err := compile(t.text, flags)
	if err != nil {
		return node{}, err
	}
	if t.kind == tokMatch {
		if global {
			return node{}, errNotSimple
		}
		return node{eval: func(c *scope) scalar {
			m := re.FindStringSubmatch(n.eval(c).String())
			if m != nil {
				c.groups = m
			}
			return truth(m != nil)
		}}, nil
	}
	var with func(c *scope) string
	switch {
	case eval:
		x, err := parseExpr(t.with)
		if err != nil || x.usesTotal {
			return node{}, errNotSimple
		}
		with = func(c *scope) string { return x.run(c).String() }
	case t.raw:
		with = func(*scope) string { return t.with }
	default:
		if with, err = interpolate(backrefs(t.with)); err != nil {
			return node{}, err
		}
	}
	return node{eval: func(c *scope) scalar {
		s := n.eval(c).String()
		out, count := replace(c, re, s, with, global)
		if keep {
			return str(out)
		}
		if count > 0 {
			n.assign(c, str(out))
		}
		if count == 0 {
			return str("")
		}
		return number(float64(count))
	}}, nil
}

// replace replaces the first match of re in s, or every match, and counts
// them.
func replace(c *scope, re *regexp.Regexp, s string, with func(c *scope) string, global bool) (string, int) {
	limit := 1
	if global {
		limit = -1
	}
	var b strings.Builder
	at := 0
	all := re.FindAllStringSubmatchIndex(s, limit)
	for _, m := range all {
		b.WriteString(s[at:m[0]])
		c.groups = c.groups[:0:0]
		for i := 0; i < len(m); i += 2 {
			g := ""
			if m[i] >= 0 {
				g = s[m[i]:m[i+1]]
			}
			c.groups = append(c.groups, g)
		}
		b.WriteString(with(c))
		at = m[1]
	}
	b.WriteString(s[at:])
	return b.String(), len(all)
}

// backrefs writes \1 as $1 in the second part of a substitution.
func backrefs(s string) string {
	if !strings.Contains(s, `\`) {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+1 < len(s) {
			if i++; s[i] >= '1' && s[i] <= '9' {
				b.WriteByte('$')
			} else {
				b.WriteByte('\\')
			}
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

// compile returns the regular expression s of Perl. The package regexp
// chooses the match that Perl chooses. It has no references back and no
// assertions around a match, and an expression with one of these needs perl.
func compile(s, flags string) (*regexp.Regexp, error) {
	if i := strings.IndexByte(s, '$'); i >= 0 {
		// A variable in the expression needs perl.
		for ; i < len(s)-1; i++ {
			if s[i] == '\\' {
				i++
			} else if s[i] == '$' && (letter(s[i+1]) || digit(s[i+1]) || s[i+1] == '{') {
				return nil, errNotSimple
			}
		}
	}
	if flags != "" {
		s = "(?" + flags + ")" + s
	}
	re, err := regexp.Compile(s)
	if err != nil {
		return nil, fmt.Errorf("the regular expression %q: %w", s, errNotSimple)
	}
	return re, nil
}

// transliterate returns the node of tr///.
func transliterate(t token, n node) (node, error) {
	from, err := letterSet(t.text)
	if err != nil {
		return node{}, err
	}
	to, err := letterSet(t.with)
	if err != nil {
		return node{}, err
	}
	del := t.flags == "d"
	if t.flags != "" && !del {
		return node{}, errNotSimple
	}
	if to == "" && !del {
		to = from
	}
	var table [256]int
	for i := range table {
		table[i] = -1
	}
	for i := len(from) - 1; i >= 0; i-- {
		switch {
		case i < len(to):
			table[from[i]] = int(to[i])
		case del:
			table[from[i]] = -2
		default:
			table[from[i]] = int(to[len(to)-1])
		}
	}
	return node{eval: func(c *scope) scalar {
		s := n.eval(c).String()
		out := make([]byte, 0, len(s))
		count := 0
		for i := range len(s) {
			switch v := table[s[i]]; v {
			case -1:
				out = append(out, s[i])
			case -2:
				count++
			default:
				out = append(out, byte(v))
				count++
			}
		}
		if string(out) != s {
			n.assign(c, str(string(out)))
		}
		return number(float64(count))
	}}, nil
}

// letterSet writes out the ranges of one part of tr///.
func letterSet(s string) (string, error) {
	var out []byte
	next := func() (byte, bool) {
		c := s[0]
		if s = s[1:]; c != '\\' || s == "" {
			return c, true
		}
		c = s[0]
		s = s[1:]
		if i := strings.IndexByte("ntr", c); i >= 0 {
			return "\n\t\r"[i], true
		}
		return c, !letter(c) && !digit(c)
	}
	for s != "" {
		c, ok := next()
		if !ok {
			return "", errNotSimple
		}
		if len(s) < 2 || s[0] != '-' {
			out = append(out, c)
			continue
		}
		s = s[1:]
		end, ok := next()
		if !ok || end < c {
			return "", errNotSimple
		}
		for x := int(c); x <= int(end); x++ {
			out = append(out, byte(x))
		}
	}
	return string(out), nil
}

// sprintf formats vals as the format says, as sprintf of Perl does. A
// conversion that it does not know stays as it is.
func sprintf(format string, vals []scalar) string {
	var b strings.Builder
	next := func() scalar {
		if len(vals) == 0 {
			return str("")
		}
		v := vals[0]
		vals = vals[1:]
		return v
	}
	for format != "" {
		at := strings.IndexByte(format, '%')
		if at < 0 {
			b.WriteString(format)
			break
		}
		b.WriteString(format[:at])
		format = format[at:]
		n := 1
		for n < len(format) && strings.IndexByte("-+ 0#", format[n]) >= 0 {
			n++
		}
		for n < len(format) && (digit(format[n]) || format[n] == '.') {
			n++
		}
		if n == len(format) {
			b.WriteString(format)
			break
		}
		spec, verb := format[:n], format[n]
		if !shortSpec(spec) {
			b.WriteString(format[:n+1])
			format = format[n+1:]
			continue
		}
		switch verb {
		case '%':
			b.WriteByte('%')
		case 's':
			// The width of Perl counts bytes here.
			b.WriteString(pad(spec, next().String()))
		case 'd', 'i', 'u':
			fmt.Fprintf(&b, spec+"d", int64(min(max(next().Float(), -1<<63), 1<<63-1024)))
		case 'x', 'X', 'o', 'b':
			fmt.Fprintf(&b, spec+string(verb), int64(min(max(next().Float(), -1<<63), 1<<63-1024)))
		case 'c':
			fmt.Fprintf(&b, spec+"c", rune(clamp(next().Float())))
		case 'e', 'E', 'f', 'F':
			fmt.Fprintf(&b, spec+string(verb), next().Float())
		case 'g', 'G':
			s := general(next().Float(), precision(spec, 6))
			if verb == 'G' {
				s = upper(s)
			}
			b.WriteString(pad(strings.SplitN(spec, ".", 2)[0], s))
		default:
			b.WriteString(format[:n+1])
		}
		format = format[n+1:]
	}
	return b.String()
}

// shortSpec reports whether the width and the precision of spec are small.
func shortSpec(spec string) bool {
	for f := range strings.FieldsFuncSeq(spec, func(r rune) bool { return r < '0' || r > '9' }) {
		if len(strings.TrimLeft(f, "0")) > 4 {
			return false
		}
	}
	return strings.Count(spec, ".") < 2
}

// precision returns the precision of spec, or def.
func precision(spec string, def int) int {
	_, p, ok := strings.Cut(spec, ".")
	if !ok {
		return def
	}
	n, _ := strconv.Atoi(p)
	return max(n, 1)
}

// pad cuts s to the precision of spec and fills it with blanks, or with
// zeros, to the width.
func pad(spec, s string) string {
	flags := spec[1:]
	width, prec, cut := strings.Cut(strings.TrimLeft(flags, "-+ 0#"), ".")
	if n, _ := strconv.Atoi(prec); cut && n < len(s) {
		s = s[:n]
	}
	w, _ := strconv.Atoi(width)
	if w <= len(s) {
		return s
	}
	flags = flags[:len(flags)-len(strings.TrimLeft(flags, "-+ 0#"))]
	switch {
	case strings.Contains(flags, "-"):
		return s + strings.Repeat(" ", w-len(s))
	case strings.Contains(flags, "0"):
		return strings.Repeat("0", w-len(s)) + s
	}
	return strings.Repeat(" ", w-len(s)) + s
}
