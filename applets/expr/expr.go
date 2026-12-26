// Package expr is the applet expr, which follows expr of GNU coreutils
// (D47, D51).
//
// expr reads its arguments as one expression and writes its value. It
// takes --help and --version only as its sole argument, and skips a first
// argument "--". Integers have any size, as in GNU expr built with GMP. The
// operator ":" matches a basic regular expression of POSIX at the start of
// the string, with the engine of W93.
//
// The status is 0 when the value is neither empty nor 0, 1 when it is, and
// 2 for an expression that is not valid or cannot be computed.
package expr

import (
	"bufio"
	"context"
	"fmt"
	"math/big"
	"strings"
	"unicode/utf8"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/regex"
)

// Expr is the applet expr.
var Expr = &applet.Command{Name: "expr", Run: run}

// run runs expr.
func run(_ context.Context, inv *applet.Invocation) applet.Result {
	args := inv.Args[1:]
	if len(args) == 1 && isStandardOption(args[0]) {
		_, res, _ := inv.Parse(applet.Spec{
			Usage:    "write the value of an expression",
			Operands: "EXPRESSION",
			Status:   2,
		})
		return res
	}
	if len(args) > 0 && args[0] == "--" {
		args = args[1:]
	}
	if len(args) == 0 {
		return inv.Usage(2, "missing operand")
	}
	e := &evaluator{inv: inv, args: args, utf8: inv.UTF8()}
	v, err := e.run()
	if err != nil {
		inv.Errorf("%s", err.msg)
		return applet.Exit(err.status)
	}
	out := bufio.NewWriter(inv.Stdout)
	out.WriteString(v.String())
	out.WriteByte('\n')
	if err := out.Flush(); err != nil {
		return inv.WriteError(err)
	}
	if v.null() {
		return applet.Exit(1)
	}
	return applet.Exit(0)
}

// isStandardOption reports whether a is --help or --version, or an
// abbreviation of one, as getopt_long takes them.
func isStandardOption(a string) bool {
	return len(a) >= 3 && (strings.HasPrefix("--help", a) || strings.HasPrefix("--version", a))
}

// value is a value of an expression: an integer when n is not nil, and the
// string s otherwise.
type value struct {
	s string
	n *big.Int
}

// String returns the text of v.
func (v value) String() string {
	if v.n != nil {
		return v.n.String()
	}
	return v.s
}

// null reports whether v is empty or 0. A string of zeros, with a "-"
// before them or not, counts as 0.
func (v value) null() bool {
	if v.n != nil {
		return v.n.Sign() == 0
	}
	s := strings.TrimPrefix(v.s, "-")
	return v.s == "" || s != "" && strings.Trim(s, "0") == ""
}

// integer returns v as an integer. ok is false when v is a string that is
// not an integer: an optional "-" and then decimal digits.
func (v value) integer() (*big.Int, bool) {
	if v.n != nil {
		return v.n, true
	}
	digits := strings.TrimPrefix(v.s, "-")
	if digits == "" || strings.Trim(digits, "0123456789") != "" {
		return nil, false
	}
	n, ok := new(big.Int).SetString(v.s, 10)
	return n, ok
}

// intValue returns the integer n as a value.
func intValue(n int64) value {
	return value{n: big.NewInt(n)}
}

// exprError is an error that ends the evaluation, with its message and the
// status of expr.
type exprError struct {
	msg    string
	status int
}

// evaluator reads and evaluates the expression in args.
type evaluator struct {
	inv  *applet.Invocation
	args []string
	i    int
	utf8 bool
}

// run evaluates the whole expression.
func (e *evaluator) run() (v value, err *exprError) {
	defer func() {
		if r := recover(); r != nil {
			x, ok := r.(*exprError)
			if !ok {
				panic(r)
			}
			err = x
		}
	}()
	v = e.or(true)
	if e.i < len(e.args) {
		e.syntax("unexpected argument %s", e.inv.Quote(e.args[e.i]))
	}
	return v, nil
}

// syntax ends the evaluation with a syntax error.
func (e *evaluator) syntax(format string, args ...any) {
	panic(&exprError{msg: "syntax error: " + fmt.Sprintf(format, args...), status: 2})
}

// fail ends the evaluation with the message msg.
func (e *evaluator) fail(msg string) {
	panic(&exprError{msg: msg, status: 2})
}

// more reports whether an argument is left.
func (e *evaluator) more() bool {
	return e.i < len(e.args)
}

// accept takes the next argument when it is one of ops, and returns it.
func (e *evaluator) accept(ops ...string) (string, bool) {
	if !e.more() {
		return "", false
	}
	for _, o := range ops {
		if e.args[e.i] == o {
			e.i++
			return o, true
		}
	}
	return "", false
}

// need ends the evaluation when no argument is left.
func (e *evaluator) need() {
	if !e.more() {
		e.syntax("missing argument after %s", e.inv.Quote(e.args[e.i-1]))
	}
}

// or evaluates ARG1 | ARG2, the operator of the lowest precedence. When
// evaluate is false, the operands are read but not computed, so that a
// division by zero on a side that does not count gives no error.
func (e *evaluator) or(evaluate bool) value {
	l := e.and(evaluate)
	for {
		if _, ok := e.accept("|"); !ok {
			return l
		}
		r := e.and(evaluate && l.null())
		if evaluate && l.null() {
			l = r
			if l.null() {
				l = intValue(0)
			}
		}
	}
}

// and evaluates ARG1 & ARG2.
func (e *evaluator) and(evaluate bool) value {
	l := e.compare(evaluate)
	for {
		if _, ok := e.accept("&"); !ok {
			return l
		}
		r := e.compare(evaluate && !l.null())
		if evaluate && (l.null() || r.null()) {
			l = intValue(0)
		}
	}
}

// compare evaluates the comparisons. Two integers compare as numbers, and
// other values as strings, byte by byte, as in the C locale.
func (e *evaluator) compare(evaluate bool) value {
	l := e.sum(evaluate)
	for {
		op, ok := e.accept("<", "<=", "=", "==", "!=", ">=", ">")
		if !ok {
			return l
		}
		r := e.sum(evaluate)
		if !evaluate {
			continue
		}
		var c int
		ln, lok := l.integer()
		rn, rok := r.integer()
		if lok && rok {
			c = ln.Cmp(rn)
		} else {
			c = strings.Compare(l.String(), r.String())
		}
		var t bool
		switch op {
		case "<":
			t = c < 0
		case "<=":
			t = c <= 0
		case "=", "==":
			t = c == 0
		case "!=":
			t = c != 0
		case ">=":
			t = c >= 0
		case ">":
			t = c > 0
		}
		if t {
			l = intValue(1)
		} else {
			l = intValue(0)
		}
	}
}

// sum evaluates + and -.
func (e *evaluator) sum(evaluate bool) value {
	l := e.product(evaluate)
	for {
		op, ok := e.accept("+", "-")
		if !ok {
			return l
		}
		r := e.product(evaluate)
		if !evaluate {
			continue
		}
		a, b := e.operands(l, r)
		if op == "+" {
			l = value{n: new(big.Int).Add(a, b)}
		} else {
			l = value{n: new(big.Int).Sub(a, b)}
		}
	}
}

// product evaluates *, / and %. A quotient is cut toward zero, and a
// remainder has the sign of the dividend, as in C.
func (e *evaluator) product(evaluate bool) value {
	l := e.match(evaluate)
	for {
		op, ok := e.accept("*", "/", "%")
		if !ok {
			return l
		}
		r := e.match(evaluate)
		if !evaluate {
			continue
		}
		a, b := e.operands(l, r)
		switch {
		case op == "*":
			l = value{n: new(big.Int).Mul(a, b)}
		case b.Sign() == 0:
			e.fail("division by zero")
		case op == "/":
			l = value{n: new(big.Int).Quo(a, b)}
		default:
			l = value{n: new(big.Int).Rem(a, b)}
		}
	}
}

// operands returns l and r as integers, or ends the evaluation.
func (e *evaluator) operands(l, r value) (*big.Int, *big.Int) {
	a, ok := l.integer()
	b, ok2 := r.integer()
	if !ok || !ok2 {
		e.fail("non-integer argument")
	}
	return a, b
}

// match evaluates STRING : REGEXP.
func (e *evaluator) match(evaluate bool) value {
	l := e.unary(evaluate)
	for {
		if _, ok := e.accept(":"); !ok {
			return l
		}
		r := e.unary(evaluate)
		if evaluate {
			l = e.colon(l, r)
		}
	}
}

// unary evaluates the keywords and + TOKEN.
func (e *evaluator) unary(evaluate bool) value {
	e.need()
	switch e.args[e.i] {
	case "+":
		e.i++
		e.need()
		e.i++
		return value{s: e.args[e.i-1]}
	case "length":
		e.i++
		s := e.unary(evaluate)
		return intValue(int64(e.length(s.String())))
	case "match":
		e.i++
		s := e.unary(evaluate)
		re := e.unary(evaluate)
		if !evaluate {
			return value{}
		}
		return e.colon(s, re)
	case "index":
		e.i++
		s := e.unary(evaluate)
		chars := e.unary(evaluate)
		return intValue(int64(e.index(s.String(), chars.String())))
	case "substr":
		e.i++
		s := e.unary(evaluate)
		pos := e.unary(evaluate)
		n := e.unary(evaluate)
		return value{s: e.substr(s.String(), pos, n)}
	}
	return e.primary(evaluate)
}

// primary evaluates ( EXPRESSION ) or a string.
func (e *evaluator) primary(evaluate bool) value {
	e.need()
	switch e.args[e.i] {
	case "(":
		e.i++
		e.need()
		v := e.or(evaluate)
		if !e.more() {
			e.syntax("expecting ')' after %s", e.inv.Quote(e.args[e.i-1]))
		}
		if e.args[e.i] != ")" {
			e.syntax("expecting ')' instead of %s", e.inv.Quote(e.args[e.i]))
		}
		e.i++
		return v
	case ")":
		e.syntax("unexpected ')'")
	}
	e.i++
	return value{s: e.args[e.i-1]}
}

// colon matches the pattern re at the start of s. With a group, the value
// is the text of the first group. Without one, it is the number of
// characters that match.
func (e *evaluator) colon(s, re value) value {
	flags := regex.Anchored | regex.ExprSyntax
	if e.utf8 {
		flags |= regex.UTF8
	}
	r, err := regex.Compile(re.String(), flags)
	if err != nil {
		e.fail(err.Error())
	}
	text := s.String()
	m, err := r.Find(text)
	if err != nil {
		e.fail(err.Error())
	}
	if r.NumSubexp() > 0 {
		if m == nil || m[2] < 0 {
			return value{}
		}
		return value{s: text[m[2]:m[3]]}
	}
	if m == nil {
		return intValue(0)
	}
	return intValue(int64(e.length(text[m[0]:m[1]])))
}

// chars splits s into its characters: bytes outside UTF-8, and characters
// of UTF-8 inside it, where a byte that is not UTF-8 is one character.
func (e *evaluator) chars(s string) []string {
	var out []string
	for i := 0; i < len(s); {
		n := 1
		if e.utf8 {
			_, n = utf8.DecodeRuneInString(s[i:])
		}
		out = append(out, s[i:i+n])
		i += n
	}
	return out
}

// length returns the number of characters of s.
func (e *evaluator) length(s string) int {
	if e.utf8 {
		return utf8.RuneCountInString(s)
	}
	return len(s)
}

// index returns the place, from 1, of the first character of s that is in
// chars, or 0.
func (e *evaluator) index(s, chars string) int {
	set := e.chars(chars)
	for i, c := range e.chars(s) {
		for _, d := range set {
			if c == d {
				return i + 1
			}
		}
	}
	return 0
}

// substr returns the n characters of s from the place pos, counted from 1.
// It returns "" when pos or n is not a positive integer.
func (e *evaluator) substr(s string, pos, n value) string {
	p, ok := pos.integer()
	l, ok2 := n.integer()
	if !ok || !ok2 || p.Sign() <= 0 || l.Sign() <= 0 {
		return ""
	}
	cs := e.chars(s)
	if !p.IsInt64() || p.Int64() > int64(len(cs)) {
		return ""
	}
	start := int(p.Int64()) - 1
	end := len(cs)
	if l.IsInt64() && l.Int64() < int64(end-start) {
		end = start + int(l.Int64())
	}
	return strings.Join(cs[start:end], "")
}
