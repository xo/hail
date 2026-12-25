package arith

// This file ports the evaluation of src/arithmetic.rs of brush-core. Each
// function reads one level of the order of the operators of bash, from the
// comma, the lowest, to an operand, the highest.

import (
	"errors"
	"math"
	"strconv"
	"strings"
)

// comma reads expr , expr.
func (e *evaluator) comma() (int64, error) {
	v, err := e.assign()
	for err == nil && e.tok == tokComma {
		if err = e.next(); err != nil {
			break
		}
		v, err = e.assign()
		e.lval = nil
	}
	return v, err
}

// assign reads an assignment, such as x = expr or x += expr, or a
// conditional expression.
func (e *evaluator) assign() (int64, error) {
	e.lval = nil
	v, err := e.cond()
	if err != nil {
		return 0, err
	}
	if e.tok != tokAssign && e.tok != tokOpAssign {
		return v, nil
	}
	if e.lval == nil {
		return 0, e.fail("attempted assignment to non-variable")
	}
	lv, kind, op := *e.lval, e.tok, e.op
	if err := e.next(); err != nil {
		return 0, err
	}
	rhs, err := e.assign()
	if err != nil {
		return 0, err
	}
	if kind == tokOpAssign {
		old, err := e.value(&lv)
		if err != nil {
			return 0, err
		}
		if rhs, err = e.binary(op, old, rhs); err != nil {
			return 0, err
		}
	}
	if err := e.set(&lv, rhs); err != nil {
		return 0, err
	}
	e.lval = nil
	return rhs, nil
}

// cond reads cond ? expr : cond.
func (e *evaluator) cond() (int64, error) {
	c, err := e.logical(0)
	if err != nil || e.tok != tokQuestion {
		return c, err
	}
	if err := e.next(); err != nil {
		return 0, err
	}
	if e.tok == tokEOF || e.tok == tokColon {
		return 0, e.fail("expression expected")
	}
	if c == 0 {
		e.noeval++
	}
	then, err := e.comma()
	if c == 0 {
		e.noeval--
	}
	if err != nil {
		return 0, err
	}
	if e.tok != tokColon {
		return 0, e.fail("`:' expected for conditional expression")
	}
	if err := e.next(); err != nil {
		return 0, err
	}
	if e.tok == tokEOF {
		return 0, e.fail("expression expected")
	}
	if c != 0 {
		e.noeval++
	}
	els, err := e.cond()
	if c != 0 {
		e.noeval--
	}
	if err != nil {
		return 0, err
	}
	e.lval = nil
	if c != 0 {
		return then, nil
	}
	return els, nil
}

// levels holds the operators with two operands of each level of
// precedence, from the lowest. logical reads them, except ** which binds
// to the right.
var levels = [][]token{
	{tokOr},
	{tokAnd},
	{tokBitOr},
	{tokBitXor},
	{tokBitAnd},
	{tokEq, tokNe},
	{tokLt, tokGt, tokLe, tokGe},
	{tokShl, tokShr},
	{tokPlus, tokMinus},
	{tokMul, tokDiv, tokMod},
}

// logical reads the operators of the level of precedence at level, and
// those above it. The right side of && and || is read without evaluation
// when the left side decides the result.
func (e *evaluator) logical(level int) (int64, error) {
	if level == len(levels) {
		return e.power()
	}
	v, err := e.logical(level + 1)
	for err == nil && hasToken(levels[level], e.tok) {
		op := e.tok
		if err = e.next(); err != nil {
			break
		}
		skip := op == tokAnd && v == 0 || op == tokOr && v != 0
		if skip {
			e.noeval++
		}
		var rhs int64
		rhs, err = e.logical(level + 1)
		if skip {
			e.noeval--
		}
		if err != nil {
			break
		}
		v, err = e.binary(op, v, rhs)
		e.lval = nil
	}
	return v, err
}

// hasToken reports whether toks holds t.
func hasToken(toks []token, t token) bool {
	for _, x := range toks {
		if x == t {
			return true
		}
	}
	return false
}

// power reads x ** y, which binds to the right.
func (e *evaluator) power() (int64, error) {
	v, err := e.unary()
	if err != nil || e.tok != tokPow {
		return v, err
	}
	if err := e.next(); err != nil {
		return 0, err
	}
	rhs, err := e.power()
	if err != nil {
		return 0, err
	}
	e.lval = nil
	return e.binary(tokPow, v, rhs)
}

// unary reads !x, ~x, -x and +x.
func (e *evaluator) unary() (int64, error) {
	switch op := e.tok; op {
	case tokNot, tokBitNot, tokMinus, tokPlus:
		if err := e.next(); err != nil {
			return 0, err
		}
		v, err := e.unary()
		if err != nil {
			return 0, err
		}
		e.lval = nil
		switch op {
		case tokNot:
			return boolInt(v == 0), nil
		case tokBitNot:
			return ^v, nil
		case tokMinus:
			return -v, nil
		}
		return v, nil
	}
	return e.operand()
}

// operand reads a number, a variable, ++x, --x, x++, x--, or an expression
// in parentheses.
func (e *evaluator) operand() (int64, error) {
	switch e.tok {
	case tokPreInc, tokPreDec:
		delta := int64(1)
		if e.tok == tokPreDec {
			delta = -1
		}
		if err := e.next(); err != nil {
			return 0, err
		}
		if e.tok != tokName {
			return 0, e.fail("arithmetic syntax error: operand expected")
		}
		lv := e.name
		v, err := e.value(&lv)
		if err != nil {
			return 0, err
		}
		v += delta
		if err := e.set(&lv, v); err != nil {
			return 0, err
		}
		e.lval = nil
		if err := e.next(); err != nil {
			return 0, err
		}
		if e.tok == tokPostInc || e.tok == tokPostDec {
			// As in bash, ++x++ is an error at the second operator.
			op := "++"
			if e.tok == tokPostDec {
				op = "--"
			}
			return 0, e.fail(op + ": assignment requires lvalue")
		}
		return v, nil
	case tokLParen:
		if err := e.next(); err != nil {
			return 0, err
		}
		v, err := e.comma()
		if err != nil {
			return 0, err
		}
		if e.tok != tokRParen {
			return 0, e.fail("missing `)'")
		}
		e.lval = nil
		return v, e.next()
	case tokNum:
		v := e.num
		e.lval = nil
		return v, e.next()
	case tokName:
		lv := e.name
		if err := e.next(); err != nil {
			return 0, err
		}
		switch e.tok {
		case tokPostInc, tokPostDec:
			v, err := e.value(&lv)
			if err != nil {
				return 0, err
			}
			nv := v + 1
			if e.tok == tokPostDec {
				nv = v - 1
			}
			if err := e.set(&lv, nv); err != nil {
				return 0, err
			}
			e.lval = nil
			return v, e.next()
		case tokAssign, tokOpAssign:
			// The variable is the target of an assignment, and assign
			// reads its value when it needs it.
			e.lval = &lv
			return 0, nil
		}
		v, err := e.value(&lv)
		if err != nil {
			return 0, err
		}
		e.lval = &lv
		return v, nil
	}
	return 0, e.fail("arithmetic syntax error: operand expected")
}

// binary applies the operator op with two operands.
func (e *evaluator) binary(op token, a, b int64) (int64, error) {
	switch op {
	case tokOr:
		return boolInt(a != 0 || b != 0), nil
	case tokAnd:
		return boolInt(a != 0 && b != 0), nil
	case tokBitOr:
		return a | b, nil
	case tokBitXor:
		return a ^ b, nil
	case tokBitAnd:
		return a & b, nil
	case tokEq:
		return boolInt(a == b), nil
	case tokNe:
		return boolInt(a != b), nil
	case tokLt:
		return boolInt(a < b), nil
	case tokGt:
		return boolInt(a > b), nil
	case tokLe:
		return boolInt(a <= b), nil
	case tokGe:
		return boolInt(a >= b), nil
	case tokShl:
		return a << (uint64(b) & 63), nil
	case tokShr:
		return a >> (uint64(b) & 63), nil
	case tokPlus:
		return a + b, nil
	case tokMinus:
		return a - b, nil
	case tokMul:
		return a * b, nil
	case tokDiv, tokMod:
		if e.noeval > 0 {
			return 0, nil
		}
		if b == 0 {
			return 0, e.fail("division by 0")
		}
		if a == math.MinInt64 && b == -1 {
			// The quotient overflows. bash gives the smallest number, and
			// a remainder of 0.
			if op == tokDiv {
				return a, nil
			}
			return 0, nil
		}
		if op == tokDiv {
			return a / b, nil
		}
		return a % b, nil
	case tokPow:
		if e.noeval > 0 {
			return 0, nil
		}
		if b < 0 {
			return 0, e.fail("exponent less than 0")
		}
		return pow(a, b), nil
	}
	return 0, e.fail("arithmetic syntax error in expression")
}

// pow returns a to the power b, with wrapping, for b >= 0.
func pow(a, b int64) int64 {
	r := int64(1)
	for b > 0 {
		if b&1 == 1 {
			r *= a
		}
		a *= a
		b >>= 1
	}
	return r
}

// boolInt returns 1 for true and 0 for false.
func boolInt(b bool) int64 {
	if b {
		return 1
	}
	return 0
}

// value returns the value of the variable or the element lv, evaluated as
// an expression. It is 0 in a part that is not evaluated.
func (e *evaluator) value(lv *lvalue) (int64, error) {
	if e.noeval > 0 || e.emptyIndex(lv, false) {
		return 0, nil
	}
	var s string
	var err error
	if lv.hasSub {
		key, kerr := e.key(lv)
		if kerr != nil {
			return 0, kerr
		}
		s, err = e.env.Element(lv.name, key)
	} else {
		s, err = e.env.Var(lv.name)
	}
	if err != nil {
		return 0, err
	}
	return e.evalValue(s)
}

// evalValue evaluates the value s of a variable as an expression, one
// level deeper.
func (e *evaluator) evalValue(s string) (int64, error) {
	t := strings.TrimSpace(s)
	if t == "" {
		return 0, nil
	}
	if v, ok := decimal(t); ok {
		return v, nil
	}
	if e.depth+1 >= MaxDepth {
		return 0, e.fail("expression recursion level exceeded")
	}
	return eval(e.env, s, e.depth+1)
}

// decimal parses s as a decimal number with an optional "-" and no
// leading zero, the common value of a variable, without a new evaluation.
func decimal(s string) (int64, bool) {
	digits := strings.TrimPrefix(s, "-")
	if digits == "" || digits[0] == '0' && len(digits) > 1 {
		return 0, false
	}
	for i := 0; i < len(digits); i++ {
		if digits[i] < '0' || digits[i] > '9' {
			return 0, false
		}
	}
	v, err := strconv.ParseInt(s, 10, 64)
	return v, err == nil
}

// key returns the key of the element lv: the value of its index for an
// indexed array, or the text of its index for an associative array. It
// evaluates the index once, so that x[i++]++ and x[i++] += 1 add 1 to i
// once, as in bash.
func (e *evaluator) key(lv *lvalue) (string, error) {
	if lv.keyed {
		return lv.key, nil
	}
	if e.env.IsAssoc(lv.name) {
		key := lv.sub
		if x, ok := e.env.(KeyExpander); ok {
			var err error
			if key, err = x.ExpandKey(key); err != nil {
				return "", err
			}
		}
		lv.key, lv.keyed = key, true
		return key, nil
	}
	sub := lv.sub
	if x, ok := e.env.(IndexExpander); ok {
		var err error
		if sub, err = x.ExpandIndex(sub); err != nil {
			return "", err
		}
	}
	i, err := eval(e.env, sub, e.depth)
	if err != nil {
		var ae *Error
		var ie *IndexError
		if errors.As(err, &ae) && !errors.As(err, &ie) {
			err = &IndexError{Err: err}
		}
		return "", err
	}
	lv.key, lv.keyed = strconv.FormatInt(i, 10), true
	return lv.key, nil
}

// emptyIndex reports whether lv is an element with an index that names no
// element: an empty one, as in a[], or the @ or * of all elements where the
// array is not associative. bash reads such an element as 0, with a
// warning, and assigns nothing to it. With assigning, the element is the
// target of an assignment.
func (e *evaluator) emptyIndex(lv *lvalue, assigning bool) bool {
	if !lv.hasSub {
		return false
	}
	if (lv.sub == "@" || lv.sub == "*") && !e.env.IsAssoc(lv.name) {
		if w, ok := e.env.(Warner); ok {
			w.Warn(lv.name+"["+lv.sub+"]: bad array subscript", false)
		}
		return true
	}
	if lv.sub != "" {
		return false
	}
	if w, ok := e.env.(Warner); ok {
		if assigning {
			w.Warn("`"+lv.name+"[]': not a valid identifier", true)
		} else {
			// bash prints this message twice.
			w.Warn(lv.name+"[]: bad array subscript", false)
			w.Warn(lv.name+"[]: bad array subscript", false)
		}
	}
	return true
}

// set assigns v to the variable or the element lv. A part that is not
// evaluated assigns nothing.
func (e *evaluator) set(lv *lvalue, v int64) error {
	if e.noeval > 0 || e.emptyIndex(lv, true) {
		return nil
	}
	if !lv.hasSub {
		return e.env.SetVar(lv.name, v)
	}
	key, err := e.key(lv)
	if err != nil {
		return err
	}
	return e.env.SetElement(lv.name, key, v)
}
