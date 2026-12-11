package gosed

import (
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
)

// these functions parse the lex'ed tokens (lex.go) and
// build a program for the engine (engine.go) to run.

var zeroBranch = cmd_newBranch(0)

type waitingBranch struct {
	ip     int    // address of the branch to fix up
	label  string // the target label
	letter rune   // 'b', 't' or 'T' branch
}

const (
	end_of_program_label = "the end" // has a space... no conflicts with user labels
)

type parseState struct {
	e          *Engine         // the engine
	toks       []*token        // our input
	ins        []instruction   // the compiled instructions
	branches   []waitingBranch // references to fix up
	labels     map[string]int  // where each label is in ins
	blockLevel int             // how deeply nested are our blocks?
	quiet      bool            // are we building a quiet engine (-n sed)?
	err        error           // record any errors we encounter
	lexErr     error           // the error of the lexer after the tokens, or nil
	warns      []string        // the warnings of the lexer before lexErr
	stmt       int             // where the statement prints, for --debug
	addr       string          // the address of the statement, for --debug
}

// parse compiles the tokens input of the lexer. lexErr is the error of the
// lexer after the tokens, and warns the warnings that the lexer gave
// before it. The parser gives the errors of the tokens before lexErr, as
// GNU sed gives them in the order of the program.
func parse(e *Engine, input []*token, lexErr error, warns []string, quiet bool) ([]instruction, error) {
	ps := &parseState{e: e, toks: input, labels: make(map[string]int), quiet: quiet, lexErr: lexErr, warns: warns}

	if e.debug {
		ps.ins = append(ps.ins, cmd_debugFillNext)
	} else {
		ps.ins = append(ps.ins, cmd_fillNext)
	}
	parse_toplevel(ps)
	if ps.err == nil && lexErr != nil {
		ps.err = ps.lexFailure()
	}
	if ps.err == nil && ps.blockLevel > 0 {
		ps.err = fmt.Errorf("unmatched '{'")
	}

	// if the parsing failed in some way, just give up now
	if ps.err != nil {
		return nil, ps.err
	}

	ps.labels[end_of_program_label] = len(ps.ins)
	if e.debug {
		ps.ins = append(ps.ins, cmd_debugEnd)
	}
	if !ps.quiet {
		ps.ins = append(ps.ins, cmd_print)
	}
	ps.ins = append(ps.ins, zeroBranch)
	parse_resolveBranches(ps)

	return ps.ins, ps.err
}

func parse_resolveBranches(ps *parseState) {
	waiting := ps.branches
	// GNU sed names the last branch to a label that the program does not
	// hold
	for idx := len(waiting) - 1; idx >= 0; idx-- {
		if _, ok := ps.labels[waiting[idx].label]; !ok {
			ps.err = &LabelError{Label: waiting[idx].label}
			return
		}
	}
	for idx := range waiting {
		target := ps.labels[waiting[idx].label]
		var ins instruction
		switch waiting[idx].letter {
		case 'b':
			ins = cmd_newBranch(target)
		case 't':
			ins = cmd_newChangedBranch(target)
		case 'T':
			ins = cmd_newUnchangedBranch(target)
		}
		ps.ins[waiting[idx].ip] = ins
	}
}

// next returns the next token, and false at the end.
func (ps *parseState) next() (*token, bool) {
	if len(ps.toks) == 0 {
		return nil, false
	}
	t := ps.toks[0]
	ps.toks = ps.toks[1:]
	return t, true
}

func parse_toplevel(ps *parseState) {
	for tok, ok := ps.next(); ok; tok, ok = ps.next() {
		switch tok.typ {
		case tok_CMD, tok_CHANGE:
			ps.beginStmt()
			ps.endStmt(tok)
			compile_cmd(ps, tok)
		case tok_LBRACE:
			// a block without an address
			ps.beginStmt()
			ps.endStmt(tok)
			ps.blockLevel++
			parse_toplevel(ps)
		case tok_LABEL:
			compile_label(ps, tok)
		case tok_ALWAYS:
			ps.beginStmt()
			c := alwayscond{text: strings.Join(tok.args, "")}
			ps.addr = c.text
			compile_cond(ps, c)
		case tok_NUM:
			ps.beginStmt()
			var c condition
			c, ps.err = lineCondition(tok)
			if ps.err != nil {
				break
			}
			ps.addr = condText(c)
			compile_cond(ps, c)
		case tok_DOLLAR:
			ps.beginStmt()
			ps.addr = "$"
			compile_cond(ps, eofcond{})
		case tok_RX:
			ps.beginStmt()
			ps.addr = rxText(tok)
			var rx condition
			rx, ps.err = newRECondition(ps.e, tok)
			if ps.err != nil {
				break
			}
			compile_cond(ps, rx)
		case tok_RBRACE:
			if ps.blockLevel == 0 {
				ps.err = fmt.Errorf("unexpected '}'")
			}
			ps.blockLevel--
			ps.debugMark("}")
			return
		default:
			ps.err = fmt.Errorf("unexpected token '%c'", tok.letter)
		}
		if ps.err != nil {
			break
		}
	}
}

// lineCondition returns the condition of the address tok of a line: a
// number, FIRST~STEP, or +N at the end of a range.
func lineCondition(tok *token) (condition, error) {
	var n [2]int
	for i, arg := range tok.args {
		if arg == "" && (tok.letter == '+' || tok.letter == '~') {
			// GNU sed reads ADDR,+ as ADDR,+0, and ADDR,~ as ADDR,~0
			continue
		}
		v, err := strconv.Atoi(arg)
		if err != nil {
			// a number too large for a line matches no line
			v = math.MaxInt
		}
		n[i] = v
	}
	switch {
	case tok.letter == '+':
		return pluscond(n[0]), nil
	case tok.letter == '~':
		return modcond(n[0]), nil
	case len(tok.args) == 2:
		return stepcond{n[0], n[1]}, nil
	}
	return numbercond(n[0]), nil
}

// endText returns the text of i or c, which ends with a newline, with the
// end of line of e in place of that newline. GNU sed ends these two texts
// so, but not the text of a.
func (e *Engine) endText(text string) string {
	if e.delim != '\n' && strings.HasSuffix(text, "\n") {
		return text[:len(text)-1] + e.nl
	}
	return text
}

// Atoi reads s as atoi of C does, as GNU sed reads a length of the lines
// of l and of sed -l: after blanks, an optional sign and the digits up to
// the first other character. It returns 0 when s has no digits or does not
// fit.
func Atoi(s string) int {
	s = strings.TrimLeft(s, " \t\n\v\f\r")
	neg := false
	if s != "" && (s[0] == '-' || s[0] == '+') {
		neg = s[0] == '-'
		s = s[1:]
	}
	end := 0
	for end < len(s) && s[end] >= '0' && s[end] <= '9' {
		end++
	}
	n, err := strconv.Atoi(s[:end])
	if err != nil {
		return 0
	}
	if neg {
		return -n
	}
	return n
}

// compareVersions compares the versions a and b as strverscmp of glibc
// does, as GNU sed compares them for v. It returns -1, 0 or 1. A run of
// digits compares as a number, and every other byte compares as a byte.
func compareVersions(a, b string) int {
	digit := func(c byte) bool { return c >= '0' && c <= '9' }
	for a != "" && b != "" {
		if digit(a[0]) && digit(b[0]) {
			i, j := 0, 0
			for i < len(a) && digit(a[i]) {
				i++
			}
			for j < len(b) && digit(b[j]) {
				j++
			}
			x, y := strings.TrimLeft(a[:i], "0"), strings.TrimLeft(b[:j], "0")
			if c := len(x) - len(y); c != 0 {
				return sign(c)
			}
			if c := strings.Compare(x, y); c != 0 {
				return c
			}
			a, b = a[i:], b[j:]
			continue
		}
		if a[0] != b[0] {
			return sign(int(a[0]) - int(b[0]))
		}
		a, b = a[1:], b[1:]
	}
	return sign(len(a) - len(b))
}

// sign returns -1, 0 or 1 for the sign of n.
func sign(n int) int {
	switch {
	case n < 0:
		return -1
	case n > 0:
		return 1
	}
	return 0
}

// exitStatus returns the exit status s of q or Q, as GNU sed gives it to
// the system: modulo 256. An empty s is 0.
func exitStatus(s string) int {
	status := 0
	for _, c := range s {
		status = (status*10 + int(c-'0')) % 256
	}
	return status
}

// lexFailure gives the warnings that came before the error of the lexer,
// and returns the error.
func (ps *parseState) lexFailure() error {
	for _, w := range ps.warns {
		ps.e.warn(w)
	}
	ps.warns = nil
	return ps.lexErr
}

// mustGetToken returns the next token. At the end of the tokens it gives
// the error of the lexer, which ended them.
func mustGetToken(ps *parseState) (t *token, ok bool) {
	t, ok = ps.next()
	if !ok {
		ps.err = ps.lexFailure()
		if ps.err == nil {
			ps.err = fmt.Errorf("missing command")
		}
	}
	return
}

// isLineZero reports whether c is the line 0, which GNU sed allows only
// in 0,/RE/.
func isLineZero(c condition) bool {
	switch c := c.(type) {
	case numbercond:
		return c == 0
	case stepcond:
		return c.first == 0 && c.step <= 0
	}
	return false
}

// compile_cond operates when we see a condition. It looks for
// a closing condition and an inverter '!'
func compile_cond(ps *parseState, c condition) {
	tok, ok := mustGetToken(ps)
	if !ok {
		return
	}

	switch tok.typ {
	case tok_COMMA:
		compile_twocond(ps, c)
	case tok_BANG:
		tok, ok = mustGetToken(ps)
		if !ok {
			return
		}
		ps.addr += "!"
		sc := &cmd_simplecond{c, 0, len(ps.ins) + 1}
		ps.ins = append(ps.ins, sc.run)
		compile_block(ps, tok)
		sc.metloc = ps.blockEnd(tok)
	default:
		sc := &cmd_simplecond{c, len(ps.ins) + 1, 0}
		ps.ins = append(ps.ins, sc.run)
		compile_block(ps, tok)
		sc.unmetloc = ps.blockEnd(tok)
	}
}

// compile_twocond operates when we have a comma-separated
// pair of conditions, and we are expecting to read the second
// condition next.
func compile_twocond(ps *parseState, c1 condition) {
	tok, ok := mustGetToken(ps)
	if !ok {
		return
	}

	var c2 condition

	switch tok.typ {
	case tok_NUM:
		c2, ps.err = lineCondition(tok)
		if ps.err == nil {
			ps.addr += "," + condText(c2)
		}
	case tok_DOLLAR:
		c2 = eofcond{}
		ps.addr += ",$"
	case tok_RX:
		c2, ps.err = newRECondition(ps.e, tok)
		if ps.err != nil {
			break
		}
		ps.addr += "," + rxText(tok)
	default:
		ps.err = fmt.Errorf("unexpected ','")
	}

	if ps.err != nil {
		return
	}

	// now, we need to get the next token to determine if we're inverting
	// the condition...
	tok, ok = mustGetToken(ps)
	if !ok {
		return
	}

	switch tok.typ {
	case tok_BANG:
		tok, ok = mustGetToken(ps)
		if !ok {
			return
		}
		ps.addr += "!"
		tc := newTwoCond(ps.e, c1, c2, 0, len(ps.ins)+1)
		ps.ins = append(ps.ins, tc.run)
		compile_block(ps, tok)
		tc.metloc = ps.blockEnd(tok)
	case tok_CHANGE:
		// special case for 2-condition change command...
		// it has to be able to talk to the condition
		// to know when it's the last line of the change
		ps.endStmt(tok)
		tc := newTwoCond(ps.e, c1, c2, len(ps.ins)+1, 0)
		ps.ins = append(ps.ins, tc.run, cmd_newChanger(ps.e.endText(tok.args[0]), tc))
		tc.unmetloc = len(ps.ins)
	default:
		tc := newTwoCond(ps.e, c1, c2, len(ps.ins)+1, 0)
		ps.ins = append(ps.ins, tc.run)
		compile_block(ps, tok)
		tc.unmetloc = ps.blockEnd(tok)
	}
}

// compile_block parses a top-level block if it gets a
// LBRACE, or parses a single CMD as a block otherwise.
// Anything other than LBRACE or CMD is not allowed here.
func compile_block(ps *parseState, cmd *token) {
	ps.endStmt(cmd)
	switch cmd.typ {
	case tok_LBRACE:
		ps.blockLevel++
		parse_toplevel(ps)
	case tok_CMD, tok_CHANGE:
		compile_cmd(ps, cmd)
	default:
		ps.err = fmt.Errorf("unexpected token '%c'", cmd.letter)
	}
}

// compile_cmd compiles the individual sed commands
// into instructions.
func compile_cmd(ps *parseState, cmd *token) {
	n := len(ps.ins)
	defer func() {
		// the trace that GNU sed writes after the command
		if ps.e.debug && ps.err == nil && len(ps.ins) > n {
			ps.ins[len(ps.ins)-1] = debugAfter(cmd.letter, ps.ins[len(ps.ins)-1])
		}
	}()
	switch cmd.letter {
	case '=':
		ps.ins = append(ps.ins, cmd_lineno)
	case 'D':
		ps.ins = append(ps.ins, cmd_deleteFirstLine)
	case 'G':
		ps.ins = append(ps.ins, cmd_getapp)
	case 'H':
		ps.ins = append(ps.ins, cmd_holdapp)
	case 'N':
		// N on the last line prints nothing in the modes of POSIX
		ps.ins = append(ps.ins, cmd_newFillNextAppend(ps.quiet || ps.e.mode != modeExtended))
	case 'P':
		ps.ins = append(ps.ins, cmd_printFirstLine)
	case 'a':
		ps.ins = append(ps.ins, cmd_newAppender(cmd.args[0]))
	case 'b', 't', 'T':
		compile_branchTarget(ps, len(ps.ins), cmd)
		ps.ins = append(ps.ins, zeroBranch) // placeholder
	case 'c':
		ps.ins = append(ps.ins, cmd_newChanger(ps.e.endText(cmd.args[0]), nil))
	case 'd':
		ps.ins = append(ps.ins, zeroBranch)
	case 'g':
		ps.ins = append(ps.ins, cmd_get)
	case 'h':
		ps.ins = append(ps.ins, cmd_hold)
	case 'i':
		ps.ins = append(ps.ins, cmd_newInserter(ps.e.endText(cmd.args[0])))
	case 'n':
		if !ps.quiet {
			ps.ins = append(ps.ins, cmd_print)
		}
		ps.ins = append(ps.ins, cmd_fillNext)
	case 'p':
		ps.ins = append(ps.ins, cmd_print)
	case 'q':
		ps.ins = append(ps.ins, cmd_newQuit(ps.quiet, exitStatus(cmd.args[0])))
	case 'Q':
		ps.ins = append(ps.ins, cmd_newQuitSilent(exitStatus(cmd.args[0])))
	case 'e':
		if ps.e.sandbox {
			ps.err = &SandboxError{Off: cmd.off}
			break
		}
		ps.ins = append(ps.ins, cmd_newExec(cmd.args[0]))
	case 'F':
		ps.ins = append(ps.ins, cmd_fileName)
	case 'v':
		if cmd.args[0] != "" && compareVersions(cmd.args[0], ps.e.version) > 0 {
			ps.err = &ScriptError{Off: cmd.at, Text: "expected newer version of sed"}
		}
	case 'l':
		width := -1
		if cmd.args[0] != "" {
			width = Atoi(cmd.args[0])
		}
		ps.ins = append(ps.ins, cmd_newList(width))
	case 'r':
		if ps.e.sandbox {
			ps.err = &SandboxError{Off: cmd.off}
			break
		}
		ps.ins = append(ps.ins, cmd_newReader(cmd.args[0]))
	case 's':
		delim := '/'
		if d := []rune(cmd.args[3]); len(d) > 0 {
			delim = d[0]
		}
		for _, w := range cmd.warns {
			ps.e.warn(w)
		}
		if (cmd.args[4] != "" || strings.ContainsRune(cmd.args[2], 'e')) && ps.e.sandbox {
			ps.err = &SandboxError{Off: cmd.box}
			break
		}
		subst, err := newSubstitution(ps.e, cmd, delim)
		var fe *FileError
		if err != nil && !errors.As(err, &fe) {
			err = &ScriptError{Off: cmd.at, Text: err.Error()}
		}
		if err != nil {
			ps.err = err
			break
		}
		ps.ins = append(ps.ins, subst)
	case 'R':
		if ps.e.sandbox {
			ps.err = &SandboxError{Off: cmd.off}
			break
		}
		ps.ins = append(ps.ins, cmd_newLineReader(cmd.args[0]))
	case 'w', 'W':
		if ps.e.sandbox {
			ps.err = &SandboxError{Off: cmd.off}
			break
		}
		writer, err := cmd_newWriter(ps.e, cmd.args[0], cmd.letter == 'W')
		if err != nil {
			ps.err = err
			break
		}
		ps.ins = append(ps.ins, writer)
	case 'x':
		ps.ins = append(ps.ins, cmd_swap)
	case 'z':
		ps.ins = append(ps.ins, cmd_zap)
	case 'y':
		trans, err := newTranslation(cmd.args[0], cmd.args[1])
		if err != nil {
			ps.err = err
			break
		}
		ps.ins = append(ps.ins, trans)
	default:
		ps.err = fmt.Errorf("unknown command: '%c'", cmd.letter)
	}
}

func compile_branchTarget(ps *parseState, ip int, cmd *token) {
	label := cmd.args[0]
	if len(label) == 0 {
		label = end_of_program_label
	}

	ps.branches = append(ps.branches, waitingBranch{ip, label, cmd.letter})
}

func compile_label(ps *parseState, lbl *token) {
	name := lbl.args[0]
	if len(name) == 0 {
		ps.err = fmt.Errorf("\":\" lacks a label")
		return
	}

	// note the current location. The branches to it are inserted into
	// the instruction stream in the parse_resolveBranches function.
	ps.labels[name] = len(ps.ins)
	ps.debugMark(":" + name)
}
