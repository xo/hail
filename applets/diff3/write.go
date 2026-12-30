package diff3

import (
	"bufio"
	"bytes"
	"io"
	"io/fs"
	"slices"
	"strconv"

	"github.com/xo/hail/applets/internal/quotestyle"
)

// writeChanges writes the changes in the format of diff3.
func (d *differ) writeChanges(changes []change) {
	indent := "  "
	if d.o.tab {
		indent = "\t"
	}
	for i := range changes {
		c := &changes[i]
		// The file that differs comes last, except MYFILE, which is first.
		order := [3]int{mine, old, yours}
		d.out.WriteString("====")
		if c.odd != all {
			d.out.WriteString(strconv.Itoa(c.odd + 1))
			if c.odd == old {
				order = [3]int{mine, yours, old}
			}
		}
		d.out.WriteByte('\n')
		// Of two files that are the same, only the second shows its lines.
		silent := -1
		switch c.odd {
		case mine:
			silent = old
		case old, yours:
			silent = mine
		}
		for _, f := range order {
			d.out.WriteString(strconv.Itoa(f + 1))
			d.out.WriteByte(':')
			d.command(c.spans[f], 'c')
			if f == silent {
				continue
			}
			for _, l := range c.text[f] {
				d.out.WriteString(indent)
				d.out.Write(l)
				if !ended(l) {
					d.out.WriteString("\n\\ No newline at end of file\n")
				}
			}
		}
	}
}

// ended reports whether the line l ends with a newline.
func ended(l []byte) bool {
	return len(l) > 0 && l[len(l)-1] == '\n'
}

// command writes a line with the span s and the letter of a command. Without
// lines in s, the letter is a and the number is that of the line before.
func (d *differ) command(s span, letter byte) {
	if s.len() == 0 {
		d.out.WriteString(strconv.Itoa(s.hi))
		d.out.WriteString("a\n")
		return
	}
	d.out.WriteString(strconv.Itoa(s.lo))
	if s.len() > 1 {
		d.out.WriteByte(',')
		d.out.WriteString(strconv.Itoa(s.hi))
	}
	d.out.WriteByte(letter)
	d.out.WriteByte('\n')
}

// mark writes a line that marks a part of a conflict, such as "<<<<<<< a".
func (d *differ) mark(m string, f int) {
	d.out.WriteString(m)
	d.out.WriteByte(' ')
	name := d.files[f]
	if f < len(d.o.labels) {
		name = d.o.labels[f]
	}
	d.out.WriteString(quotestyle.Terminal(d.inv, 1, name))
	d.out.WriteByte('\n')
}

// The lines that mark a conflict.
const (
	markMine  = "<<<<<<<"
	markOld   = "|||||||"
	markSplit = "=======\n"
	markYours = ">>>>>>>"
)

// writeScript writes the changes as a script for ed, from the end of MYFILE
// to its start, so that the numbers of the lines stay right. It reports
// whether it marked a conflict.
func (d *differ) writeScript(changes []change) bool {
	conflicts := false
	for i := range slices.Backward(changes) {
		c := &changes[i]
		switch at := c.spans[mine]; {
		case d.o.takes(c):
			if len(c.text[yours]) == 0 {
				if at.len() > 0 {
					d.command(at, 'd')
				}
				continue
			}
			d.command(at, 'c')
			dots := d.input(c.text[yours])
			d.endInput(dots, at.lo, at.lo+len(c.text[yours])-1)
		case d.o.brackets(c):
			conflicts = true
			d.bracket(c)
		}
	}
	if d.o.finish {
		d.out.WriteString("w\nq\n")
	}
	return conflicts
}

// bracket writes the commands that put marks around the conflict c. The lines
// of MYFILE stay between them, unless MYFILE and YOURFILE are the same and
// the lines of OLDFILE go before them.
func (d *differ) bracket(c *change) {
	at := c.spans[mine]
	d.out.WriteString(strconv.Itoa(at.hi) + "a\n")
	if c.odd == all {
		dots := false
		first := at.hi + 1
		line := first
		if d.o.style == 'A' {
			d.mark(markOld, old)
			dots = d.input(c.text[old])
			line += 1 + len(c.text[old])
		}
		d.out.WriteString(markSplit)
		if d.input(c.text[yours]) {
			dots = true
		}
		d.mark(markYours, yours)
		d.endInput(dots, first+1, line+len(c.text[yours]))
		d.out.WriteString(strconv.Itoa(at.lo-1) + "a\n")
		d.mark(markMine, mine)
		d.endInput(false, 0, 0)
		return
	}
	d.mark(markYours, yours)
	d.endInput(false, 0, 0)
	d.out.WriteString(strconv.Itoa(at.lo-1) + "a\n")
	d.mark(markMine, old)
	dots := d.input(c.text[old])
	d.out.WriteString(markSplit)
	d.endInput(dots, at.lo+1, at.lo+len(c.text[old]))
}

// input writes lines as input of a command of ed. A line that starts with
// a dot gets another one, so that it does not end the input. input
// reports whether there was such a line.
func (d *differ) input(lines [][]byte) bool {
	dots := false
	for _, l := range lines {
		if len(l) > 0 && l[0] == '.' {
			d.out.WriteByte('.')
			dots = true
		}
		d.out.Write(l)
	}
	return dots
}

// endInput ends the input of a command of ed. With dots, it takes the dot
// away that input put before some of the lines from lo to hi.
func (d *differ) endInput(dots bool, lo, hi int) {
	d.out.WriteString(".\n")
	if !dots {
		return
	}
	d.out.WriteString(strconv.Itoa(lo))
	if hi > lo {
		d.out.WriteString("," + strconv.Itoa(hi))
	}
	d.out.WriteString("s/^\\.//\n")
}

// writeMerged writes MYFILE with the changes in it. It reports whether it
// marked a conflict.
func (d *differ) writeMerged(changes []change) (bool, error) {
	var in io.Reader
	if d.files[mine] == "-" {
		in = bytes.NewReader(d.stdin)
	} else {
		f, err := d.inv.Open(d.files[mine])
		if err != nil {
			return false, err
		}
		defer f.Close()
		in = f
	}
	m := &merger{d: d, in: bufio.NewReader(in)}
	conflicts := false
	for i := range changes {
		c := &changes[i]
		if !d.o.takes(c) && !d.o.brackets(c) {
			continue
		}
		if err := m.lines(c.spans[mine].lo-1-m.at, true); err != nil {
			return false, err
		}
		if d.o.brackets(c) {
			conflicts = true
			d.writeConflict(c)
		} else {
			d.writeText(c.text[yours])
		}
		if err := m.lines(c.spans[mine].len(), false); err != nil {
			return false, err
		}
	}
	return conflicts, m.lines(-1, true)
}

// writeConflict writes the change c with its marks.
func (d *differ) writeConflict(c *change) {
	if c.odd == old {
		d.mark(markMine, old)
		d.writeText(c.text[old])
	} else {
		d.mark(markMine, mine)
		d.writeText(c.text[mine])
		if d.o.style == 'A' {
			d.mark(markOld, old)
			d.writeText(c.text[old])
		}
	}
	d.out.WriteString(markSplit)
	d.writeText(c.text[yours])
	d.mark(markYours, yours)
}

// writeText writes lines as they are.
func (d *differ) writeText(lines [][]byte) {
	for _, l := range lines {
		d.out.Write(l)
	}
}

// merger reads MYFILE a second time, for the lines that did not change.
type merger struct {
	d  *differ
	in *bufio.Reader
	// at is the number of lines that are read.
	at int
}

// lines reads n lines, or all that are left when n is negative, and writes
// them when copy is true.
func (m *merger) lines(n int, copy bool) error {
	for i := 0; n < 0 || i < n; {
		part, err := m.in.ReadSlice('\n')
		if copy {
			if _, werr := m.d.out.Write(part); werr != nil {
				return &writeError{werr}
			}
		}
		switch err {
		case nil:
			i++
			m.at++
			if m.at%1024 == 0 && m.d.ctx.Err() != nil {
				return m.d.ctx.Err()
			}
		case bufio.ErrBufferFull:
		case io.EOF:
			if n < 0 {
				return nil
			}
			if len(part) > 0 && i == n-1 {
				m.at++
				return nil
			}
			return &fault{"input file shrank"}
		default:
			return &fs.PathError{Op: "read", Path: m.d.files[mine], Err: err}
		}
	}
	return nil
}
