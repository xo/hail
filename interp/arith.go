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
		if text, err = expand.ArithText(s.expandConfig(), syntax.ArithQuotes(expr)); err != nil {
			return 0, false, s.expandFailed(err)
		}
		if s.opts.on("xtrace") {
			s.traceLine("(( " + text + " ))")
		}
	}
	saved := s.arithCmd
	s.arithCmd = cmd
	v, err := arith.Eval(s, text)
	s.arithCmd = saved
	if err == nil {
		return v, true, nil
	}
	var ae *arith.Error
	var ie *arith.IndexError
	var ro *errReadonly
	var inv *errInvalidRef
	switch {
	case errors.As(err, &inv):
		// bash names the command, as in "((: `0': not a valid identifier".
		s.errorf("%s: %s", cmd, err.Error())
		return 0, false, nil
	case errors.As(err, &ie):
		// bash reports an error in an index as an error of expansion.
		return 0, false, s.expandFailed(err)
	case errors.As(err, &ae):
		s.errorf("%s: %s", cmd, err.Error())
		return 0, false, nil
	case errors.As(err, &ro):
		s.errorf("%s", err.Error())
		if s.opts.on("errexit") {
			// As report_error of bash, set -e ends the shell.
			s.status = 1
			return 0, false, &exitError{status: 1}
		}
		return 0, false, nil
	}
	return 0, false, s.expandFailed(err)
}

// runArith runs ((expr)). Its status is 0 when the value is not 0.
func (s *Shell) runArith(c *syntax.ArithmeticCommand) error {
	if c.Loc.End.Line > 0 {
		// bash reads the whole command before it runs it, and names the
		// line of its "))".
		s.line = s.lineBase + c.Loc.End.Line
	}
	s.adjustLine()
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
	texts := s.arithForTexts(c)
	eval := func(e *syntax.UnexpandedArithmeticExpr, missing int64) (int64, bool, error) {
		if e == nil || strings.TrimSpace(e.Value) == "" {
			if s.opts.on("xtrace") {
				s.traceLine("(( " + strconv.FormatInt(missing, 10) + " ))")
			}
			return missing, true, nil
		}
		return s.evalArith("((", texts[e], true)
	}
	// Each expression runs the trap DEBUG first, on the line of for, with
	// its text as written, as eval_arith_for_expr of bash does. With shopt
	// extdebug, a trap that fails skips the expression, which is then 0.
	parts := s.arithForParts(c)
	line := s.line
	step := func(e *syntax.UnexpandedArithmeticExpr, part int) (int64, bool, error) {
		s.line = line
		if part == 0 {
			// Only the first expression counts the line from the start
			// of the function, as in bash, which sets the line of for
			// again before the others.
			s.adjustLine()
		}
		text := parts[part]
		if text == "" {
			text = "1"
		}
		if err := s.runDebugTrap("((" + text + "))"); err != nil {
			if err == errSkip {
				return 0, true, nil
			}
			return 0, false, err
		}
		return eval(e, 1)
	}
	s.loopDepth++
	defer func() { s.loopDepth-- }()
	if _, ok, err := step(c.Initializer, 0); err != nil || !ok {
		s.status = 1
		return err
	}
	status := 0
	for {
		v, ok, err := step(c.Condition, 1)
		if err != nil {
			return err
		}
		if !ok {
			s.status = 1
			return nil
		}
		s.reapLoop()
		if v == 0 {
			break
		}
		end, err := s.loopControl(s.runList(&c.Body.List))
		status = s.status
		if end {
			return err
		}
		if _, ok, err := step(c.Updater, 2); err != nil || !ok {
			s.status = 1
			return err
		}
	}
	s.status = status
	return nil
}

// arithForParts returns the texts of the three expressions of for ((init;
// cond; update)) as written, as make_arith_for_command of bash splits
// them: at the semicolons, with the blanks at the start of each one
// dropped. An empty expression gives "". Without the source, it gives the
// texts of the parser.
func (s *Shell) arithForParts(c *syntax.ArithmeticForClauseCommand) [3]string {
	var parts [3]string
	start, end := c.Loc.Start.Offset, c.Loc.End.Offset
	if start < 0 || start > end || end > len(s.src) {
		for i, e := range []*syntax.UnexpandedArithmeticExpr{c.Initializer, c.Condition, c.Updater} {
			if e != nil {
				parts[i] = e.Value
			}
		}
		return parts
	}
	src := s.src[start:end]
	i := strings.Index(src, "((")
	if i < 0 {
		return parts
	}
	i += 2
	depth, n, from := 0, 0, i
	for ; i < len(src) && n < 3; i++ {
		switch ch := src[i]; {
		case ch == '(':
			depth++
		case ch == ')' && depth > 0:
			depth--
		case ch == ')' || ch == ';':
			parts[n] = strings.TrimLeft(src[from:i], " \t")
			n++
			from = i + 1
			if ch == ')' {
				return parts
			}
		}
	}
	return parts
}

// arithForTexts returns the text of each expression of for ((init; cond;
// update)) as it was written, with the blanks after it, which bash keeps in
// its messages and in the trace of set -x. The parser drops them. An
// expression that is not found in the source keeps the text of the parser.
func (s *Shell) arithForTexts(c *syntax.ArithmeticForClauseCommand) map[*syntax.UnexpandedArithmeticExpr]string {
	texts := map[*syntax.UnexpandedArithmeticExpr]string{}
	src, cur := "", -1
	if start, end := c.Loc.Start.Offset, c.Loc.End.Offset; start >= 0 && start <= end && end <= len(s.src) {
		src = s.src[:end]
		if i := strings.Index(s.src[start:end], "(("); i >= 0 {
			cur = start + i + 2
		}
	}
	for _, e := range []*syntax.UnexpandedArithmeticExpr{c.Initializer, c.Condition, c.Updater} {
		if e == nil {
			continue
		}
		texts[e] = e.Value
		if cur < 0 || e.Value == "" {
			continue
		}
		i := strings.Index(src[cur:], e.Value)
		if i < 0 {
			continue
		}
		end := cur + i + len(e.Value)
		for end < len(src) && strings.IndexByte(" \t\n", src[end]) >= 0 {
			end++
		}
		texts[e] = src[cur+i : end]
		cur = end
	}
	return texts
}

// builtinLet is let. Each argument is an expression. The status is 0 when
// the value of the last one is not 0.
func builtinLet(s *Shell, args []string) (int, error) {
	// As in bash, a first "--" ends the options, and let has none.
	if len(args) > 1 && args[1] == "--" {
		args = args[1:]
	}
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
