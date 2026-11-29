package interp

// This file follows the arithmetic commands of src/interp.rs of
// brush-core, and let.rs of brush-builtins: ((expr)), the arithmetic for
// loop and let.

import (
	"errors"
	"strconv"
	"strings"

	"github.com/xo/hail/arith"
	"github.com/xo/hail/expand"
	"github.com/xo/hail/syntax"
)

// evalArith evaluates the expression expr for the command named cmd, such
// as "((" or "let". The expression of (( and of the arithmetic for loop is
// expanded first, and traced for set -x. The words of let are expanded
// already. An error of arithmetic prints the message of bash, with cmd
// before it, and gives ok false. An error of expansion is returned.
func (s *Shell) evalArith(cmd, expr string, expandText bool) (int64, bool, error) {
	text := expr
	if expandText {
		var err error
		if text, err = expand.ArithText(s.expandConfig(), expr); err != nil {
			return 0, false, s.expandFailed(err)
		}
		if s.opts.on("xtrace") {
			s.traceLine("(( " + text + " ))")
		}
	}
	v, err := arith.Eval(s, text)
	if err == nil {
		return v, true, nil
	}
	var ae *arith.Error
	var ro *errReadonly
	switch {
	case errors.As(err, &ae):
		s.errorf("%s: %s", cmd, err.Error())
		return 0, false, nil
	case errors.As(err, &ro):
		s.errorf("%s", err.Error())
		return 0, false, nil
	}
	return 0, false, s.expandFailed(err)
}

// runArith runs ((expr)). Its status is 0 when the value is not 0.
func (s *Shell) runArith(c *syntax.ArithmeticCommand) error {
	if err := s.runDebugTrap("(( " + strings.TrimSpace(s.arithText(c)) + " ))"); err != nil {
		if err == errSkip {
			return nil
		}
		return err
	}
	v, ok, err := s.evalArith("((", s.arithText(c), true)
	if err != nil {
		return err
	}
	s.status = boolStatus(ok && v != 0)
	return s.checkErrExit()
}

// arithText returns the text of the expression of ((expr)) as it was
// written. The parser joins the tokens of the expression, and drops the
// blanks at its ends, which bash keeps in its messages.
func (s *Shell) arithText(c *syntax.ArithmeticCommand) string {
	start, end := c.Loc.Start.Offset+2, c.Loc.End.Offset-2
	if start <= end && end <= len(s.src) && strings.HasPrefix(s.src[start-2:], "((") {
		return s.src[start:end]
	}
	return c.Expr.Value
}

// runArithFor runs for ((init; cond; update)). A missing condition is
// true.
func (s *Shell) runArithFor(c *syntax.ArithmeticForClauseCommand) error {
	eval := func(e *syntax.UnexpandedArithmeticExpr, missing int64) (int64, bool, error) {
		if e == nil || strings.TrimSpace(e.Value) == "" {
			if s.opts.on("xtrace") {
				s.traceLine("(( " + strconv.FormatInt(missing, 10) + " ))")
			}
			return missing, true, nil
		}
		return s.evalArith("((", strings.TrimSpace(e.Value), true)
	}
	s.loopDepth++
	defer func() { s.loopDepth-- }()
	if _, ok, err := eval(c.Initializer, 1); err != nil || !ok {
		s.status = 1
		return err
	}
	status := 0
	for {
		v, ok, err := eval(c.Condition, 1)
		if err != nil {
			return err
		}
		if !ok {
			s.status = 1
			return nil
		}
		if v == 0 {
			break
		}
		end, err := s.loopControl(s.runList(&c.Body.List))
		status = s.status
		if end {
			return err
		}
		if _, ok, err := eval(c.Updater, 1); err != nil || !ok {
			s.status = 1
			return err
		}
	}
	s.status = status
	return nil
}

// builtinLet is let. Each argument is an expression. The status is 0 when
// the value of the last one is not 0.
func builtinLet(s *Shell, args []string) (int, error) {
	if len(args) < 2 {
		s.errorf("let: expression expected")
		return 1, nil
	}
	var v int64
	for _, a := range args[1:] {
		var ok bool
		var err error
		v, ok, err = s.evalArith("let", a, false)
		if err != nil {
			return 1, err
		}
		if !ok {
			return 1, nil
		}
	}
	return boolStatus(v != 0), nil
}
