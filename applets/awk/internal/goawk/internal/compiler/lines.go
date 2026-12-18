package compiler

// hail: this file is not part of GoAWK. It keeps the line of the program of
// each statement, so that an error at run time can name its line, as GNU
// awk names it.

// lineMark is the line of the statement whose code starts at ip.
type lineMark struct {
	ip   int
	line int
}

// markLine records that the code of a statement on the line line starts at
// the end of the code so far. A statement that starts at the same place as
// another, such as the first statement of a block, replaces its line.
func (c *compiler) markLine(line int) {
	if n := len(c.marks); n > 0 && c.marks[n-1].ip == len(c.code) {
		c.marks[n-1].line = line
		return
	}
	c.marks = append(c.marks, lineMark{ip: len(c.code), line: line})
}

// shiftMarks returns the marks of c for code that starts at the place off of
// a longer slice of code.
func (c *compiler) shiftMarks(off int) []lineMark {
	marks := make([]lineMark, len(c.marks))
	for i, m := range c.marks {
		marks[i] = lineMark{ip: m.ip + off, line: m.line}
	}
	return marks
}

// addLines records the marks of the code code, which no later step of the
// compiler moves.
func (p *Program) addLines(code []Opcode, marks []lineMark) {
	for _, m := range marks {
		if m.ip >= len(code) {
			continue
		}
		if p.lines == nil {
			p.lines = make(map[*Opcode]int)
		}
		p.lines[&code[m.ip]] = m.line
	}
}

// Line returns the line of the program of the statement that holds the
// opcode at ip in code, or 0 when it is not known. code is a body of p, or
// a part of one.
func (p *Program) Line(code []Opcode, ip int) int {
	for i := min(ip, len(code)-1); i >= 0; i-- {
		if line, ok := p.lines[&code[i]]; ok {
			return line
		}
	}
	return 0
}
