package gosed

// This file has the output of --debug of GNU sed: the program in the form
// that GNU sed prints it, and the trace of each cycle. The parser puts an
// instruction that prints a command before the instructions of the
// command, and the commands that change the pattern space or the hold
// space print them after they run.

import (
	"fmt"
	"io"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Program returns the program as sed --debug prints it before the input,
// or "" when the engine has no Options.Debug.
func (e *Engine) Program() string {
	if !e.debug {
		return ""
	}
	var b strings.Builder
	b.WriteString("SED PROGRAM:\n")
	for _, line := range e.listing {
		b.WriteString(line)
		b.WriteByte('\n')
	}
	return b.String()
}

// debugWrite writes the text s of the trace: to Options.DebugOutput, or to
// the output of the stream. The text does not end a line that the output
// left without its end, as in GNU sed.
func debugWrite(svm *vm, s string) {
	if svm.e.dbgOut != nil {
		_, _ = io.WriteString(svm.e.dbgOut, s)
		return
	}
	// a full buffer keeps the rest for the next Read, in order
	_ = writeRaw(svm, s)
}

// debugPattern writes the pattern space to the trace.
func debugPattern(svm *vm) {
	debugWrite(svm, "PATTERN: "+debugText(svm.pat, false)+"\n")
}

// debugHold writes the hold space to the trace.
func debugHold(svm *vm) {
	debugWrite(svm, "HOLD:    "+debugText(svm.e.hold, false)+"\n")
}

// endCycle writes the end of the cycle to the trace, once.
func endCycle(svm *vm) {
	if svm.cycle {
		svm.cycle = false
		debugWrite(svm, "END-OF-CYCLE:\n")
	}
}

// debugText returns s as GNU sed prints the pattern space and the
// expressions for --debug. A backslash and the control characters that
// have a name are escapes such as \\ and \t. Every other byte that does
// not print is an octal escape such as \o001. A byte of 128 or more is
// the octal of the signed char of C, such as \o37777777703 for 0xc3, as
// GNU sed 4.10 prints it. slash also escapes a slash, for an expression.
func debugText(s string, slash bool) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c == '\\':
			b.WriteString(`\\`)
		case c == '/' && slash:
			b.WriteString(`\/`)
		case c == '\a':
			b.WriteString(`\a`)
		case c == '\f':
			b.WriteString(`\f`)
		case c == '\n':
			b.WriteString(`\n`)
		case c == '\r':
			b.WriteString(`\r`)
		case c == '\t':
			b.WriteString(`\t`)
		case c == '\v':
			b.WriteString(`\v`)
		case c >= 0x80:
			fmt.Fprintf(&b, `\o%o`, uint32(int32(int8(c))))
		case c < ' ' || c == 0x7f:
			fmt.Fprintf(&b, `\o%03o`, c)
		default:
			b.WriteByte(c)
		}
	}
	return b.String()
}

// cmd_debugCommand returns the instruction that writes the command text to
// the trace, before the command and its address run. GNU sed indents the
// command by a depth that each { it writes raises and each } lowers, even
// when a command such as d leaves the block before its }.
func cmd_debugCommand(text string) instruction {
	return func(svm *vm) error {
		svm.ip++
		if text == "}" || strings.HasSuffix(text, " }") {
			svm.e.depth--
		}
		indent := strings.Repeat("  ", max(svm.e.depth, 0))
		if text == "{" || strings.HasSuffix(text, " {") {
			svm.e.depth++
		}
		debugWrite(svm, "COMMAND: "+indent+text+"\n")
		return nil
	}
}

// cmd_debugEnd ends the cycle in the trace, before the pattern space prints
// at the end of the program.
func cmd_debugEnd(svm *vm) error {
	svm.ip++
	endCycle(svm)
	return nil
}

// cmd_noop does nothing, in place of a command that runs nothing, as v.
func cmd_noop(svm *vm) error {
	svm.ip++
	return nil
}

// cmd_debugFillNext starts a cycle as cmd_fillNext does, and writes the
// end of the cycle before and the line that it reads after to the trace.
func cmd_debugFillNext(svm *vm) error {
	endCycle(svm)
	line := svm.lineno
	err := cmd_fillNext(svm)
	if err == nil && svm.lineno != line {
		svm.cycle = true
		name := "-"
		if svm.namer != nil {
			name = svm.namer.FileName(svm.curOff)
		}
		if name == "-" {
			name = "STDIN"
		}
		debugWrite(svm, fmt.Sprintf("INPUT:   '%s' line %d\n", name, svm.lineno))
		debugPattern(svm)
	}
	return err
}

// debugAfter returns ins with the trace that GNU sed writes after the
// command letter: the pattern space or the hold space that it changed.
// It returns ins for a command that writes nothing after.
func debugAfter(letter rune, ins instruction) instruction {
	ok := func(err error) bool { return err == nil || err == fullBuffer }
	switch letter {
	case 's', 'y', 'z', 'G':
		return func(svm *vm) error {
			err := ins(svm)
			if ok(err) {
				debugPattern(svm)
			}
			return err
		}
	case 'g', 'h', 'H':
		// GNU sed prints the hold space after g too
		return func(svm *vm) error {
			err := ins(svm)
			if ok(err) {
				debugHold(svm)
			}
			return err
		}
	case 'x':
		return func(svm *vm) error {
			err := ins(svm)
			if ok(err) {
				debugPattern(svm)
				debugHold(svm)
			}
			return err
		}
	case 'D':
		return func(svm *vm) error {
			err := ins(svm)
			switch {
			case svm.ip == 1:
				// the rest of the pattern space starts the cycle again
				debugPattern(svm)
			case svm.ip == 0:
				// GNU sed writes no end of the cycle for D
				svm.cycle = false
			}
			return err
		}
	case 'n', 'N':
		return func(svm *vm) error {
			line := svm.lineno
			err := ins(svm)
			switch {
			case err == nil && svm.lineno != line:
				debugPattern(svm)
			case err == io.EOF:
				endCycle(svm)
			}
			return err
		}
	}
	return ins
}

// debugRegisters writes the groups of the match idx in pat to the trace,
// up to the first group that did not match, as GNU sed does.
func debugRegisters(svm *vm, pat string, idx []int) {
	var b strings.Builder
	b.WriteString("MATCHED REGEX REGISTERS\n")
	for i := 0; 2*i+1 < len(idx) && idx[2*i] >= 0; i++ {
		start, end := idx[2*i], idx[2*i+1]
		fmt.Fprintf(&b, "  regex[%d] = %d-%d '%s'\n", i, start, end, pat[start:end])
	}
	debugWrite(svm, b.String())
}

// condText returns the address c of a line, as GNU sed prints it.
func condText(c condition) string {
	switch c := c.(type) {
	case numbercond:
		return strconv.Itoa(int(c))
	case stepcond:
		if c.step <= 0 {
			return strconv.Itoa(c.first)
		}
		return fmt.Sprintf("%d~%d", c.first, c.step)
	case pluscond:
		return fmt.Sprintf("+%d", int(c))
	case modcond:
		return fmt.Sprintf("~%d", int(c))
	case eofcond:
		return "$"
	}
	return ""
}

// rxText returns the address /RE/ of the token tok as GNU sed prints it,
// with its flags I and M.
func rxText(tok *token) string {
	s := "/" + debugText(normalizeRE(tok.args[0], tok.letter), true) + "/"
	if strings.ContainsAny(tok.args[1], "Ii") {
		s += "I"
	}
	if strings.ContainsAny(tok.args[1], "Mm") {
		s += "M"
	}
	return s
}

// normalizeRE returns the expression s, which the delimiter delim ended, as
// GNU sed keeps it: a backslash before the delimiter is gone, and the
// escapes of characters such as \n, \t, \o101, \d065, \x41 and \cA are
// those characters. Every other escape stays.
func normalizeRE(s string, delim rune) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] != '\\' || i+1 == len(s) {
			b.WriteByte(s[i])
			continue
		}
		r, size := utf8.DecodeRuneInString(s[i+1:])
		if r == delim {
			b.WriteString(s[i+1 : i+1+size])
			i += size
			continue
		}
		c := s[i+1]
		if v, n := escapeValue(s[i+1:]); n > 0 {
			b.WriteByte(v)
			i += n
			continue
		}
		b.WriteByte('\\')
		b.WriteByte(c)
		i++
	}
	return b.String()
}

// escapeValue reads the escape of a character at the start of s, after its
// backslash: \a, \f, \n, \r, \t, \v, \cX, \dNNN, \oNNN or \xHH. It returns
// the byte and the length of the escape, or a length of 0 for another
// escape.
func escapeValue(s string) (byte, int) {
	switch s[0] {
	case 'a':
		return '\a', 1
	case 'f':
		return '\f', 1
	case 'n':
		return '\n', 1
	case 'r':
		return '\r', 1
	case 't':
		return '\t', 1
	case 'v':
		return '\v', 1
	case 'c':
		if len(s) > 1 {
			c := s[1]
			if c >= 'a' && c <= 'z' {
				c -= 'a' - 'A'
			}
			return c ^ 0x40, 2
		}
	case 'd', 'o', 'x':
		base, max := 10, 3
		switch s[0] {
		case 'o':
			base = 8
		case 'x':
			base, max = 16, 2
		}
		n := 1
		for n <= max && n < len(s) && digitValue(s[n]) < base {
			n++
		}
		if n == 1 {
			return 0, 0
		}
		v, _ := strconv.ParseUint(s[1:n], base, 32)
		return byte(v), n
	}
	return 0, 0
}

// digitValue returns the value of the digit c in any base up to 16, or 16
// when c is not a digit.
func digitValue(c byte) int {
	switch {
	case c >= '0' && c <= '9':
		return int(c - '0')
	case c >= 'a' && c <= 'f':
		return int(c-'a') + 10
	case c >= 'A' && c <= 'F':
		return int(c-'A') + 10
	}
	return 16
}

// replacementText returns the replacement parts as GNU sed prints them: a
// text as it is, & and \N for the groups, and the changes of case. GNU
// sed leaves out a change of case at the end.
func replacementText(parts []part) string {
	if n := len(parts); n > 0 && parts[n-1].kind == partCase {
		parts = parts[:n-1]
	}
	var b strings.Builder
	for _, p := range parts {
		switch p.kind {
		case partText:
			b.WriteString(p.text)
		case partGroup:
			if p.n == 0 {
				b.WriteByte('&')
			} else {
				fmt.Fprintf(&b, `\%d`, p.n)
			}
		case partCase:
			b.WriteString(`\` + p.text)
		}
	}
	return b.String()
}

// substText returns the command s of the token tok as GNU sed prints it,
// with its flags in the order i, m, g, e, p, the number and w.
func substText(tok *token, delim rune) string {
	parts, _ := parseReplacement(tok.args[1], delim, -1)
	var b strings.Builder
	b.WriteString("s/" + debugText(normalizeRE(tok.args[0], delim), true) + "/")
	b.WriteString(replacementText(parts) + "/")
	flags := tok.args[2]
	for _, f := range []string{"Ii", "Mm", "g", "e", "p"} {
		if strings.ContainsAny(flags, f) {
			b.WriteString(strings.ToLower(f[:1]))
		}
	}
	if i := strings.IndexAny(flags, "0123456789"); i >= 0 {
		end := i
		for end < len(flags) && flags[end] >= '0' && flags[end] <= '9' {
			end++
		}
		n, _ := strconv.Atoi(flags[i:end])
		b.WriteString(strconv.Itoa(n))
	}
	if tok.args[4] != "" {
		b.WriteString("w" + tok.args[4])
	}
	return b.String()
}

// cmdText returns the command of the token tok as GNU sed prints it for
// --debug, without its address, or "" for a command that GNU sed does not
// print, as v.
func cmdText(tok *token) string {
	letter := string(tok.letter)
	arg := ""
	if len(tok.args) > 0 {
		arg = tok.args[0]
	}
	switch tok.letter {
	case '{':
		return "{"
	case 'v':
		return ""
	case 'a', 'i', 'c':
		return letter + `\` + arg
	case 'b', 't', 'T':
		if arg != "" {
			return letter + " " + arg
		}
	case 'q', 'Q':
		if arg != "" {
			return letter + " " + strconv.Itoa(Atoi(arg))
		}
	case 'l':
		if arg != "" {
			return letter + " " + strconv.Itoa(Atoi(arg))
		}
	case 'r', 'R':
		return letter + " " + arg
	case 'w', 'W':
		return letter + arg
	case 'e':
		if arg != "" {
			arg += "\n"
		}
		return "e " + arg
	case 's':
		delim := '/'
		if d, _ := utf8.DecodeRuneInString(tok.args[3]); d != utf8.RuneError {
			delim = d
		}
		return substText(tok, delim)
	case 'y':
		return "y/" + tok.args[0] + "/" + tok.args[1] + "/"
	}
	return letter
}

// beginStmt starts a statement of the program for --debug: an address and
// a command, or a command alone. It holds a place for the instruction that
// prints the statement, which endStmt fills.
func (ps *parseState) beginStmt() {
	if !ps.e.debug {
		return
	}
	ps.stmt = len(ps.ins)
	ps.addr = ""
	ps.ins = append(ps.ins, cmd_noop)
}

// endStmt ends the statement of the command tok for --debug: the
// instruction that prints it, and its line of the program.
func (ps *parseState) endStmt(tok *token) {
	if !ps.e.debug {
		return
	}
	text := cmdText(tok)
	if text == "" {
		return
	}
	if ps.addr != "" {
		text = ps.addr + " " + text
	}
	ps.debugLine(text)
	ps.ins[ps.stmt] = cmd_debugCommand(text)
}

// debugLine adds the line text of the program at the depth of the block.
func (ps *parseState) debugLine(text string) {
	ps.e.listing = append(ps.e.listing, "  "+strings.Repeat("  ", ps.blockLevel)+text)
}

// debugMark adds the line text of the program, and an instruction that
// prints it, for a closing brace or a label.
func (ps *parseState) debugMark(text string) {
	if !ps.e.debug {
		return
	}
	ps.debugLine(text)
	ps.ins = append(ps.ins, cmd_debugCommand(text))
}

// blockEnd returns where a condition jumps past the block or the command
// tok that ends at the end of the instructions. Under --debug, a block
// ends with the instruction that prints its closing brace, and GNU sed
// prints that brace for a block that it skips.
func (ps *parseState) blockEnd(tok *token) int {
	if ps.e.debug && tok.typ == tok_LBRACE {
		return len(ps.ins) - 1
	}
	return len(ps.ins)
}
