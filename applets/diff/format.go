package diff

import (
	"bufio"
	"strconv"
	"strings"

	"github.com/xo/hail/regex"
)

// noNewlineText is the line that follows a last line without a newline.
const noNewlineText = "\\ No newline at end of file\n"

// printer writes the changes between two texts in one format.
type printer struct {
	o    *options
	w    *bufio.Writer
	a, b *text
	// fn finds the lines that -p and -F show beside each group.
	fn *regex.Regexp
	// err is the error of a search for such a line that did not end.
	err error
	// tabs holds the expansion of a line under -t.
	tabs []byte
}

// start returns the escape that starts the color c under --color, or "".
func (p *printer) start(c color) string {
	return p.o.start(c)
}

// end returns the escape that ends the color c under --color, or "".
func (p *printer) end(c color) string {
	return p.o.end(c)
}

// put writes a line of a text after the prefix prefix, in the color code.
// last is true for the last line of a text without a newline.
func (p *printer) put(prefix string, line []byte, last bool, code color) {
	if len(line) == 0 && p.o.suppressBlankEmpty {
		prefix = strings.TrimRight(prefix, " \t")
	}
	p.w.WriteString(p.start(code))
	p.w.WriteString(prefix)
	p.w.Write(p.expand(line))
	p.w.WriteString(p.end(code))
	p.w.WriteByte('\n')
	if last {
		p.w.WriteString(noNewlineText)
	}
}

// expand returns line with each tab turned into spaces under -t.
func (p *printer) expand(line []byte) []byte {
	if !p.o.expandTabs {
		return line
	}
	b := p.tabs[:0]
	col := 0
	for _, c := range line {
		switch c {
		case '\t':
			n := p.o.tabsize - col%p.o.tabsize
			for range n {
				b = append(b, ' ')
			}
			col += n
			continue
		case '\b':
			if col > 0 {
				col--
			}
		case '\r':
			col = 0
		default:
			col++
		}
		b = append(b, c)
	}
	p.tabs = b
	return b
}

// prefix returns the prefix of a line of the normal and the context
// formats, such as "< ", or "<\t" under -T.
func (p *printer) prefix(c byte) string {
	if p.o.initialTab {
		return string(c) + "\t"
	}
	return string(c) + " "
}

// uprefix returns the prefix of a line of the unified format: "-", "+" or
// " ", with a tab after it under -T.
func (p *printer) uprefix(c byte) string {
	if !p.o.initialTab {
		return string(c)
	}
	if c == ' ' {
		return "\t"
	}
	return string(c) + "\t"
}

// lastA reports whether i is the last line of the first text and it has no
// newline. lastB is the same for the second text.
func (p *printer) lastA(i int) bool { return p.a.noNewline && i == len(p.a.lines)-1 }
func (p *printer) lastB(i int) bool { return p.b.noNewline && i == len(p.b.lines)-1 }

// rangeText returns the range from lo to hi, half open from 0, as the
// normal format writes it: "4" or "4,7", or the line before for an empty
// range.
func rangeText(lo, hi int) string {
	switch hi - lo {
	case 0:
		return strconv.Itoa(lo)
	case 1:
		return strconv.Itoa(lo + 1)
	}
	return strconv.Itoa(lo+1) + "," + strconv.Itoa(hi)
}

// normal writes the normal format.
func (p *printer) normal(hs []hunk) {
	for _, h := range reported(hs) {
		op := byte('c')
		switch {
		case h.a0 == h.a1:
			op = 'a'
		case h.b0 == h.b1:
			op = 'd'
		}
		p.w.WriteString(p.start(colorHunk))
		p.w.WriteString(rangeText(h.a0, h.a1))
		p.w.WriteByte(op)
		p.w.WriteString(rangeText(h.b0, h.b1))
		p.w.WriteString(p.end(colorHunk))
		p.w.WriteByte('\n')
		for i := h.a0; i < h.a1; i++ {
			p.put(p.prefix('<'), p.a.lines[i], p.lastA(i), colorDelete)
		}
		if op == 'c' {
			p.w.WriteString("---\n")
		}
		for i := h.b0; i < h.b1; i++ {
			p.put(p.prefix('>'), p.b.lines[i], p.lastB(i), colorAdd)
		}
	}
}

// bounds returns the lines that the group g shows with its context lines,
// half open, in both texts.
func (p *printer) bounds(g []hunk) (a0, a1, b0, b1 int) {
	first, last := g[0], g[len(g)-1]
	c := p.o.context
	pre := min(c, first.a0, first.b0)
	post := min(c, len(p.a.lines)-last.a1, len(p.b.lines)-last.b1)
	return first.a0 - pre, last.a1 + post, first.b0 - pre, last.b1 + post
}

// function returns the line that -p or -F shows for a group that starts
// at the line start of the first text: the last line before it that
// matches, without white space at its end, cut to 40 bytes.
func (p *printer) function(start int) string {
	if p.fn == nil || p.err != nil {
		return ""
	}
	for i := start - 1; i >= 0; i-- {
		line := string(p.a.lines[i])
		match, err := p.fn.Match(line)
		if err != nil {
			p.err = err
			return ""
		}
		if !match {
			continue
		}
		if len(line) > 40 {
			line = line[:40]
		}
		return " " + strings.TrimRight(line, " \t\n\v\f\r")
	}
	return ""
}

// unifiedRange returns a range of the unified format: "4", "4,3", or
// "3,0" for an empty range after the line 3.
func unifiedRange(lo, hi int) string {
	switch hi - lo {
	case 0:
		return strconv.Itoa(lo) + ",0"
	case 1:
		return strconv.Itoa(lo + 1)
	}
	return strconv.Itoa(lo+1) + "," + strconv.Itoa(hi-lo)
}

// unified writes the unified format, without the two lines of names.
func (p *printer) unified(hs []hunk) {
	for _, g := range groups(hs, p.o.context) {
		a0, a1, b0, b1 := p.bounds(g)
		p.w.WriteString(p.start(colorHunk) + "@@ -" + unifiedRange(a0, a1) + " +" + unifiedRange(b0, b1) + " @@" + p.end(colorHunk))
		p.w.WriteString(p.function(a0))
		p.w.WriteByte('\n')
		i, j := a0, b0
		for _, h := range g {
			for ; i < h.a0; i, j = i+1, j+1 {
				p.put(p.uprefix(' '), p.a.lines[i], p.lastA(i), colorNone)
			}
			for ; i < h.a1; i++ {
				p.put(p.uprefix('-'), p.a.lines[i], p.lastA(i), colorDelete)
			}
			for ; j < h.b1; j++ {
				p.put(p.uprefix('+'), p.b.lines[j], p.lastB(j), colorAdd)
			}
		}
		for ; i < a1; i, j = i+1, j+1 {
			p.put(p.uprefix(' '), p.a.lines[i], p.lastA(i), colorNone)
		}
	}
}

// contextRange returns a range of the context format: "4", "4,7", or the
// line before for an empty range.
func contextRange(lo, hi int) string {
	return rangeText(lo, hi)
}

// context writes the context format, without the two lines of names.
func (p *printer) context(hs []hunk) {
	for _, g := range groups(hs, p.o.context) {
		a0, a1, b0, b1 := p.bounds(g)
		p.w.WriteString("***************")
		p.w.WriteString(p.function(a0))
		p.w.WriteByte('\n')
		dels, ins := false, false
		for _, h := range g {
			dels = dels || h.a0 < h.a1
			ins = ins || h.b0 < h.b1
		}
		p.w.WriteString(p.start(colorHunk) + "*** " + contextRange(a0, a1) + " ****" + p.end(colorHunk) + "\n")
		if dels {
			i := a0
			for _, h := range g {
				for ; i < h.a0; i++ {
					p.put(p.prefix(' '), p.a.lines[i], p.lastA(i), colorDelete)
				}
				mark := byte('-')
				if h.b0 < h.b1 {
					mark = '!'
				}
				for ; i < h.a1; i++ {
					p.put(p.prefix(mark), p.a.lines[i], p.lastA(i), colorDelete)
				}
			}
			for ; i < a1; i++ {
				p.put(p.prefix(' '), p.a.lines[i], p.lastA(i), colorDelete)
			}
		}
		p.w.WriteString(p.start(colorHunk) + "--- " + contextRange(b0, b1) + " ----" + p.end(colorHunk) + "\n")
		if ins {
			j := b0
			for _, h := range g {
				for ; j < h.b0; j++ {
					p.put(p.prefix(' '), p.b.lines[j], p.lastB(j), colorAdd)
				}
				mark := byte('+')
				if h.a0 < h.a1 {
					mark = '!'
				}
				for ; j < h.b1; j++ {
					p.put(p.prefix(mark), p.b.lines[j], p.lastB(j), colorAdd)
				}
			}
			for ; j < b1; j++ {
				p.put(p.prefix(' '), p.b.lines[j], p.lastB(j), colorAdd)
			}
		}
	}
}

// edLines writes the lines from lo to hi of the second text as the text of
// an ed command, and ends it. A line that is a single dot cannot be in the
// text of ed: it goes in as two dots, and a substitution takes one away.
func (p *printer) edLines(lo, hi int) {
	for j := lo; j < hi; j++ {
		line := p.b.lines[j]
		if string(line) != "." {
			p.w.Write(line)
			p.w.WriteByte('\n')
			continue
		}
		p.w.WriteString("..\n.\ns/.//\n")
		if j+1 < hi {
			p.w.WriteString("a\n")
		}
		if j+1 == hi {
			return
		}
	}
	p.w.WriteString(".\n")
}

// ed writes the script of ed that turns the first text into the second,
// from the last change to the first, so that the line numbers hold.
func (p *printer) ed(hs []hunk) {
	hs = reported(hs)
	for k := len(hs) - 1; k >= 0; k-- {
		h := hs[k]
		switch {
		case h.a0 == h.a1:
			p.w.WriteString(strconv.Itoa(h.a0) + "a\n")
			p.edLines(h.b0, h.b1)
		case h.b0 == h.b1:
			p.w.WriteString(rangeText(h.a0, h.a1) + "d\n")
		default:
			p.w.WriteString(rangeText(h.a0, h.a1) + "c\n")
			p.edLines(h.b0, h.b1)
		}
	}
}

// forwardRange returns a range of the forward ed format: "4" or "4 7".
func forwardRange(lo, hi int) string {
	if hi-lo == 1 {
		return strconv.Itoa(lo + 1)
	}
	return strconv.Itoa(lo+1) + " " + strconv.Itoa(hi)
}

// forwardEd writes the changes in the order of the file, in the format of
// -f, which looks like ed but is not for ed.
func (p *printer) forwardEd(hs []hunk) {
	for _, h := range reported(hs) {
		switch {
		case h.a0 == h.a1:
			p.w.WriteString("a" + strconv.Itoa(h.a0) + "\n")
		case h.b0 == h.b1:
			p.w.WriteString("d" + forwardRange(h.a0, h.a1) + "\n")
			continue
		default:
			p.w.WriteString("c" + forwardRange(h.a0, h.a1) + "\n")
		}
		for j := h.b0; j < h.b1; j++ {
			p.w.Write(p.b.lines[j])
			p.w.WriteByte('\n')
		}
		p.w.WriteString(".\n")
	}
}

// rcs writes the format of RCS: "dN COUNT" deletes, and "aN COUNT" adds
// the lines that follow after the line N.
func (p *printer) rcs(hs []hunk) {
	for _, h := range reported(hs) {
		if h.a0 < h.a1 {
			p.w.WriteString("d" + strconv.Itoa(h.a0+1) + " " + strconv.Itoa(h.a1-h.a0) + "\n")
		}
		if h.b0 < h.b1 {
			p.w.WriteString("a" + strconv.Itoa(h.a1) + " " + strconv.Itoa(h.b1-h.b0) + "\n")
			for j := h.b0; j < h.b1; j++ {
				p.w.Write(p.b.lines[j])
				if !p.lastB(j) {
					p.w.WriteByte('\n')
				}
			}
		}
	}
}

// ifdef writes the format of -D: every line of both files, with the lines
// of the C preprocessor around the differences.
func (p *printer) ifdef(hs []hunk) {
	name := p.o.ifdef
	at := 0
	for _, h := range reported(hs) {
		p.merged(p.a, at, h.a0)
		at = h.a1
		switch {
		case h.b0 == h.b1:
			p.w.WriteString("#ifndef " + name + "\n")
			p.merged(p.a, h.a0, h.a1)
			p.w.WriteString("#endif /* ! " + name + " */\n")
		case h.a0 == h.a1:
			p.w.WriteString("#ifdef " + name + "\n")
			p.merged(p.b, h.b0, h.b1)
			p.w.WriteString("#endif /* " + name + " */\n")
		default:
			p.w.WriteString("#ifndef " + name + "\n")
			p.merged(p.a, h.a0, h.a1)
			p.w.WriteString("#else /* " + name + " */\n")
			p.merged(p.b, h.b0, h.b1)
			p.w.WriteString("#endif /* " + name + " */\n")
		}
	}
	p.merged(p.a, at, len(p.a.lines))
}

// merged writes the lines from lo to hi of the text t. A last line without a
// newline gets one.
func (p *printer) merged(t *text, lo, hi int) {
	for i := lo; i < hi; i++ {
		p.w.Write(p.expand(t.lines[i]))
		p.w.WriteByte('\n')
	}
}
