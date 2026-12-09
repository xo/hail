package pr

import (
	"bufio"
	"bytes"
	"io"
	"io/fs"
	"strconv"
	"strings"
)

// byteWriter is where a lineWriter writes.
type byteWriter interface {
	WriteByte(c byte) error
	WriteString(s string) (int, error)
}

// lineWriter writes one line of output. It holds back runs of white space
// and writes them as tabs where a tab stop falls in them, then spaces, as
// the reference does.
type lineWriter struct {
	out      byteWriter
	tabChar  byte
	tabWidth int
	// pos is the column after the last character, with the white space
	// held back, and done the column after what was written.
	pos, done int
	// origin is the column that the stops of tabChar count from.
	origin int
	// mark is the column where held white space splits in two, or 0.
	mark int
}

// space holds back n columns of white space.
func (w *lineWriter) space(n int) {
	w.pos += n
}

// spaceTo holds back white space up to the column col.
func (w *lineWriter) spaceTo(col int) {
	if col > w.pos {
		w.pos = col
	}
}

// flush writes the white space held back. White space up to the mark is
// written apart from the white space after it.
func (w *lineWriter) flush() {
	if w.mark > w.done && w.mark < w.pos {
		w.flushTo(w.mark)
	}
	w.mark = 0
	w.flushTo(w.pos)
}

// flushTo writes the white space held back up to the column to.
func (w *lineWriter) flushTo(to int) {
	// A single column of white space stays a space.
	for to-w.done > 1 {
		next := w.origin + ((w.done-w.origin)/w.tabWidth+1)*w.tabWidth
		if next > to {
			break
		}
		w.out.WriteByte(w.tabChar)
		w.done = next
	}
	for ; w.done < to; w.done++ {
		w.out.WriteByte(' ')
	}
}

// text writes s, which takes width columns, after the white space held
// back.
func (w *lineWriter) text(s string, width int) {
	w.flush()
	w.out.WriteString(s)
	w.pos += width
	w.done = w.pos
}

// tab writes a tab of the input, which moves to the next stop of 8.
func (w *lineWriter) tab() {
	w.flush()
	w.out.WriteByte('\t')
	w.pos = (w.pos/8 + 1) * 8
	w.done = w.pos
}

// end ends the line. White space held back at its end is dropped.
func (w *lineWriter) end() {
	w.out.WriteByte('\n')
}

// newLine returns a writer for a new line.
func (p *pr) newLine() *lineWriter {
	w := &lineWriter{out: p.out, tabChar: '\t', tabWidth: 8}
	if p.o.outTabs.set {
		w.tabChar, w.tabWidth = p.o.outTabs.char, p.o.outTabs.width
	}
	return w
}

// row writes one row of cells.
func (p *pr) row(cells []cell) error {
	w := p.newLine()
	if !p.tabular {
		// In a single column, the margin is spaces. With -i, it is
		// white space that can become tabs, and an empty line drops it
		// unless -S is given, or -s with a character that is not a tab
		// in a merge.
		if p.o.outTabs.set {
			w.space(p.o.indent)
			if p.o.sepStringSet || p.o.merge && p.o.sepCharValue != "" && p.o.sepCharValue != "\t" {
				w.flush()
			}
		} else {
			w.text(strings.Repeat(" ", p.o.indent), p.o.indent)
		}
		c := cells[0]
		if p.o.number {
			p.number(w, c.number, -1)
		}
		// A tab of the input that stays a tab moves to a stop counted
		// from the margin, or from the end of the tab after a number.
		// A tab that -e expands moves to a stop counted from the start
		// of the text, or with -W from the start of the number. One
		// that starts the text moves a whole stop.
		origin := w.pos
		if p.o.number && p.align && p.o.pageWidthSet {
			origin = w.pos - p.numWidth
		}
		ct := cellText{origin: origin, limit: -1, tabify: p.o.outTabs.set, rawOrigin: p.o.indent, firstFull: true}
		if p.o.number && (p.o.numSep == '\t' || p.align && p.o.merge) {
			// In a merge of one file, a tab after the number moves to a
			// stop counted from the start of the text.
			ct.rawOrigin = w.pos
		}
		ct.wholeTab = p.o.outTabs.set
		if p.align {
			ct.limit = p.o.indent + p.lineWidth
			ct.firstFits = true
		}
		p.content(w, c.text, ct)
		w.end()
		return nil
	}
	// The margin is written even on an empty row. Before a first cell
	// of -a or of a merge that writes nothing, it joins the white space
	// after that cell.
	w.space(p.o.indent)
	if !p.o.across && !p.o.merge || !cells[0].vanish {
		w.flush()
	}
	prevEnd := 0
	// A merge starts another line of the first file after a last line
	// with no newline. held then holds what the row writes, until a
	// later cell of a file whose end the merge did not find in an
	// earlier row. What such a cell with no line writes is held in turn.
	var held *bytes.Buffer
	// before marks white space held back before held starts.
	extra, seen, before := false, false, false
	// tailEOF marks a row whose last line ended the file with no newline,
	// and started a row that starts another line of the first file.
	tailEOF, started := false, false
	// dropSpace drops the next space between columns, and dropAll every
	// space up to the next cell. holdSep holds back the spaces between
	// the columns for the rest of the row.
	dropSpace, dropAll, holdSep := false, false, false
	out := w.out
	for i, c := range cells {
		if p.o.merge && !p.align && i == 1 && cells[0].empty && !c.empty {
			// The white space after the number of a first file with
			// no line is dropped before a second file with a line.
			w.pos = w.done
		}
		if extra && !c.gone {
			if held != nil {
				if before {
					// The white space held back before the
					// held line is then written.
					w.flush()
					before = false
				}
				out.WriteString(held.String())
				w.out, held = out, nil
			}
			if c.empty {
				held = new(bytes.Buffer)
				w.out = held
			} else if !c.noEOL {
				// After a cell with a line that ended with a
				// newline, the row is written as any other.
				extra = false
			}
		}
		start := p.o.indent + i*(p.colWidth+len(p.sep))
		end := start + p.colWidth
		if p.o.merge {
			if i > 0 {
				start += p.numWidth
			}
			end += p.numWidth
		}
		if i > 0 && p.o.across && c.vanish {
			// A cell of -a whose first character does not fit in its
			// column writes nothing, not even the text between the
			// columns.
			prevEnd = end
			continue
		}
		if i > 0 && p.o.merge && c.vanish {
			// In a merge, such a cell splits the white space held
			// back where it starts, when the line holds no text yet.
			if w.done <= p.o.indent {
				w.spaceTo(start)
				w.mark = start
			}
			prevEnd = end
			continue
		}
		if i > 0 {
			if dropAll {
				w.pos = w.done
			}
			// over is set when the text of the cell before went past
			// the end of its column.
			over := p.align && max(w.done, w.mark) > prevEnd
			wasOver := over
			switch {
			case over && strings.HasPrefix(p.sep, " ") && w.done <= prevEnd:
				// The white space held back is dropped. A first space
				// that took its place past the column stands for the
				// space between the columns.
				w.pos = max(w.done, w.mark)
			case over:
				// The white space held back is dropped, even a first
				// space that took its place past the column.
				w.pos, w.mark = w.done, 0
			case p.align && w.pos > prevEnd:
				// White space held back past the end of the column
				// is cut at its end.
				w.pos = prevEnd
			case p.align:
				w.spaceTo(prevEnd)
			}
			for j := 0; j < len(p.sep); j++ {
				if j > 0 && p.sep[j-1] != ' ' && p.sep[j-1] != '\t' {
					// Only the white space that starts the text
					// between the columns takes no place.
					over = false
				}
				switch s := p.sep[j]; {
				case s == ' ' && dropAll:
				case s == ' ' && dropSpace:
					dropSpace = false
				case (s == ' ' || s == '\t') && over:
					// A space or a tab between columns after a cell
					// that went past its column takes no place.
				case s == ' ' && w.pos == w.done && !wasOver && !holdSep:
					// With no white space held back, the reference
					// writes a space between columns at once, unless
					// the cell before went past its column.
					w.text(" ", 1)
				case s == ' ':
					w.space(1)
				case s == '\t':
					if p.align {
						w.tab()
					} else {
						// The reference counts a tab between columns
						// that it does not pad as one column wide.
						w.text("\t", 1)
					}
				default:
					w.text(p.sep[j:j+1], 1)
				}
			}
			// The white space up to the cell is written at once, apart
			// from the white space in it, unless the cell before went
			// past the start of this one.
			if !p.align || w.pos <= start {
				if p.o.merge && c.empty {
					// A merge splits the white space where a cell
					// that writes nothing starts only before text.
					w.mark = 0
				}
				w.flush()
			}
			dropAll = false
		}
		cellStart := w.pos
		if p.o.number && (!p.o.merge || i == 0) && !c.vanish {
			// The number of a cell that is not padded counts from
			// where the cell starts.
			if !p.align {
				start = cellStart
			}
			p.number(w, c.number, start)
			if p.o.merge && len(cells) == 1 && p.o.numSep == '\t' {
				// A merge where only one file opened writes the tab
				// after the number as it is.
				w.pos = w.done
				w.out.WriteByte('\t')
				w.pos = start + p.numWidth
				w.done = w.pos
			}
		}
		// A tab of the input moves to a stop counted from the start of
		// the cell, with its number, in aligned columns. A tab that
		// starts the text moves a whole stop from the number. In a
		// merge, it moves to a stop counted from where the text of the
		// column starts. In the other columns, it moves to a stop
		// counted from the start of the text, and it stays a tab when a
		// tab separates the columns.
		ct := cellText{origin: w.pos, limit: -1, tabify: true, rawOrigin: -1}
		switch {
		case p.align && p.o.merge:
			ct.limit = end
			if i > 0 {
				// A number of another line of the first file can
				// push the text on. The reference counts the text
				// from the start of the column all the same.
				ct.origin = start
				ct.skew = max(0, w.pos-start)
				ct.pushed = true
			}
		case p.align:
			// The first character fits when it fits in the column
			// without the number: the reference writes the number
			// with it.
			ct.origin, ct.limit, ct.firstFull = cellStart, end, true
			ct.firstFits = !p.o.merge && !c.vanish
			// The text of a cell that the cell before pushed on keeps
			// its full width.
			textAt := start
			if p.o.number && !c.vanish {
				textAt += p.numWidth
			}
			ct.limit += max(0, w.pos-textAt)
		case p.sep == "\t":
			ct.raw, ct.wholeTab, ct.rawOrigin = true, true, w.pos
		}
		textStart := w.pos
		skew := 0
		if !c.empty && !c.vanish {
			skew = p.content(w, c.text, ct)
		}
		if !p.align && !p.o.merge && !p.o.across && w.pos == w.done {
			// In columns that it does not pad, the reference forgets
			// where the line is after a cell that ends with no white
			// space held back. It counts on from the width of the text
			// of the cell, without its number, and from the margin for
			// the first cell. Its tabs of the output follow that count.
			base := 0
			if i == 0 {
				base = p.o.indent
			}
			w.pos = base + w.pos - textStart - skew
			w.done = w.pos
		}
		if p.o.merge && !seen && !c.empty && c.noEOL {
			// The first line of the row ended with no newline. At
			// the end of the file, it is the last line, and the first
			// file starts another.
			extra, started = true, true
			held = new(bytes.Buffer)
			w.out = held
			// With a margin, the reference holds that white space
			// back as it does the rest.
			before = w.pos > w.done && p.o.indent == 0 && c.eof
			switch {
			case p.o.indent > 0 && c.eof && !p.align && p.o.number && i == 0:
				// In columns that it does not pad, it drops that
				// white space, writes the number of the other line
				// with no white space around it, and drops the
				// spaces between the columns after it.
				w.pos = w.done
				n := strconv.Itoa(c.next)
				if len(n) > p.o.numDigits {
					n = n[len(n)-p.o.numDigits:]
				}
				w.text(n, len(n))
				if p.o.numSep != '\t' {
					w.text(string(p.o.numSep), 1)
				}
				dropAll, holdSep = true, true
			case p.o.indent > 0 && c.eof && !p.align && !p.o.number:
				// In columns that it does not pad, it drops that
				// white space, and the first space between the
				// columns after it.
				w.pos, dropSpace, holdSep = w.done, true, true
			case p.o.number && i == 0 && c.eof:
				w.flush()
				p.number(w, c.next, w.pos)
				before = false
			}
		}
		seen = seen || !c.empty || c.vanish
		if !c.empty {
			tailEOF = c.eof
		}
		prevEnd = end
	}
	w.out = out
	if p.o.merge && !p.align && tailEOF && !started {
		// A merge that does not pad its columns writes the white space
		// at the end of a last line with no newline.
		w.flush()
	}
	w.end()
	return nil
}

// allVanish reports whether no cell of the row cells writes a character.
func allVanish(cells []cell) bool {
	for _, c := range cells {
		if !c.vanish {
			return false
		}
	}
	return true
}

// vanishCell reports whether the first character of the line text of a
// padded column does not fit in the column, colWidth wide. Such a line
// writes nothing and takes no number, but it keeps its place in columns.
func (p *pr) vanishCell(text []byte, colWidth int) bool {
	if !p.tabular || !p.align || len(text) == 0 {
		return false
	}
	return p.firstWidth(text[0]) > colWidth
}

// firstWidth returns the width of the byte c at the start of a line.
func (p *pr) firstWidth(c byte) int {
	switch {
	case p.o.expand.set && c == p.o.expand.char:
		return p.o.expand.width
	case c == '\t':
		return 8
	case c == ' ':
		return 1
	case c == '\b', !p.o.showCtl && !p.o.showOctal && (c < ' ' || c >= 0x7f):
		return 0
	}
	return len(p.show(c))
}

// vanishes reports whether the first character of the line text, in a
// single column cut by -W, is wider than the line. Such a line is not
// written at all, and takes no number and no place on the page.
func (p *pr) vanishes(text []byte) bool {
	return !p.tabular && p.align && len(text) > 0 && p.firstWidth(text[0]) > p.lineWidth
}

// number writes the line number n of a cell that starts at the column
// start, and its separator. A start of -1 marks a single column, where a
// TAB after the number is written as it is.
func (p *pr) number(w *lineWriter, n, start int) {
	s := strconv.Itoa(n)
	if len(s) > p.o.numDigits {
		s = s[len(s)-p.o.numDigits:]
	}
	// The spaces before the number become tabs in columns, and with -i
	// in a single column. In columns, the number ends where it would
	// end in its column, or later when the text before it is longer.
	switch {
	case start >= 0:
		w.spaceTo(start + p.o.numDigits - len(s))
	case p.o.outTabs.set:
		w.space(p.o.numDigits - len(s))
	default:
		s = strings.Repeat(" ", p.o.numDigits-len(s)) + s
	}
	w.text(s, len(s))
	switch {
	case p.o.numSep == '\t' && start < 0:
		// The reference counts this tab as the rest of the width of the
		// number, from the margin. The stops of -i count from its end.
		w.flush()
		w.out.WriteByte('\t')
		w.pos = p.o.indent + p.numWidth
		w.done, w.origin = w.pos, w.pos
	case p.o.numSep == '\t':
		w.spaceTo(start + p.numWidth)
	default:
		w.text(string(p.o.numSep), 1)
	}
}

// cellText says how content writes the text of a cell.
type cellText struct {
	// origin is the column that the stops of the tabs of the input count
	// from.
	origin int
	// skew is how far past where the reference counts it the text
	// starts. With pushed, white space before where the text is writes
	// nothing.
	skew   int
	pushed bool
	// limit is the column where the text is cut, or -1.
	limit int
	// tabify makes the spaces white space that can become tabs.
	tabify bool
	// firstFull moves a tab at the start of the text a whole stop.
	firstFull bool
	// firstFits writes the first character even past limit, unless it is
	// a tab.
	firstFits bool
	// wholeTab moves the count of the line by the width of a tab of the
	// output for a tab of the input that is written as it is, as the
	// reference does in columns that it does not pad and with -i.
	wholeTab bool
	// raw writes a tab of the input as it is, unless -e is given.
	raw bool
	// rawOrigin is the column that the stops of a tab of the input that
	// is written as it is count from, or -1 for the start of the line.
	rawOrigin int
}

// content writes the text of a line as ct says. It returns how many
// columns more than the text the tabs of the input that it wrote as they
// are moved the count of the line.
func (p *pr) content(w *lineWriter, text []byte, ct cellText) (skew int) {
	start, limit, tabify := ct.origin, ct.limit, ct.tabify
	skew = ct.skew
	expand := p.o.expand
	if !expand.set && p.tabular && !ct.raw {
		expand = tabSpec{set: true, char: '\t', width: 8}
	}
	for i, c := range text {
		// in is where the text is, as the reference counts it for its
		// limit.
		in := w.pos - skew
		fits := func(n int) bool { return limit < 0 || in+n <= limit || i == 0 && ct.firstFits }
		switch {
		case expand.set && (c == expand.char || c == '\t'):
			// A tab of the input expands to stops 8 apart, unless it
			// is the CHAR of -e.
			width := expand.width
			if c != expand.char {
				width = 8
			}
			to := start + ((in-start)/width+1)*width
			if i == 0 && ct.firstFull {
				to = in + width
			}
			// A tab that goes past the end of the column ends the text
			// of the column.
			if limit >= 0 && to > limit && !(i == 0 && ct.firstFits) {
				return
			}
			// A tab that stops before where the text was pushed to
			// writes nothing.
			skew = max(0, w.pos-to)
			to = max(to, w.pos)
			if tabify {
				w.spaceTo(to)
			} else {
				w.flush()
				for w.pos < to {
					w.out.WriteByte(' ')
					w.pos++
				}
				w.done = w.pos
			}
			continue
		case c == ' ' && tabify:
			switch {
			case ct.pushed && skew > 0 && (limit < 0 || in+1 <= limit):
				// A space before where the text was pushed to writes
				// nothing.
				skew--
			case limit < 0 || w.pos+1 <= limit:
				w.space(1)
			case i == 0 && ct.firstFits && w.pos == w.done:
				// A first space past the end of the column, right
				// after the number, takes its place in the column
				// after it, but is written only before more text.
				w.space(1)
				w.mark = w.pos
			case i == 0 && ct.firstFits:
				w.space(1)
			default:
				return
			}
			continue
		case c == '\t':
			// inTo is where the tab moves the text, as the reference
			// counts it for its limit.
			inTo := (in/8 + 1) * 8
			switch {
			case i == 0 && ct.firstFull:
				inTo = in + 8
			case ct.rawOrigin >= 0:
				inTo = ct.rawOrigin + ((in-ct.rawOrigin)/8+1)*8
			}
			if limit >= 0 && inTo > limit && !(i == 0 && ct.firstFits) {
				return
			}
			w.flush()
			w.out.WriteByte('\t')
			to := w.pos + inTo - in
			if ct.wholeTab {
				// The reference moves its count of the line by the
				// width of a tab of the output for this tab, but its
				// count of the text only to the next stop.
				skew += w.tabWidth - (inTo - in)
				to = w.pos + w.tabWidth
			}
			w.pos, w.done = to, to
			continue
		}
		s := p.show(c)
		width := len(s)
		if !p.o.showCtl && !p.o.showOctal && (c < ' ' || c >= 0x7f) {
			// A byte that does not print takes no column.
			width = 0
		}
		if !fits(width) {
			return
		}
		if c == '\b' && !p.o.showCtl && !p.o.showOctal {
			w.flush()
			w.out.WriteByte(c)
			if w.pos > 0 {
				w.pos--
			}
			w.done = w.pos
			continue
		}
		w.text(s, width)
	}
	return skew
}

// show returns the byte c as -c and -v write it. -v wins over -c.
func (p *pr) show(c byte) string {
	switch {
	case !p.o.showCtl && !p.o.showOctal, c >= ' ' && c < 0x7f:
		return string([]byte{c})
	case p.o.showCtl && !p.o.showOctal && c < ' ':
		return "^" + string([]byte{c + '@'})
	case p.o.showCtl && !p.o.showOctal && c == 0x7f:
		return "^?"
	}
	o := strconv.FormatInt(int64(c), 8)
	for len(o) < 3 {
		o = "0" + o
	}
	return `\` + o
}

// mergeFiles writes the files side by side, a line of each in a row.
func (p *pr) mergeFiles(names []string) error {
	var readers []*reader
	var closers []io.Closer
	var opened []string
	for _, name := range names {
		rc, _ := p.open(name)
		if rc == nil {
			continue
		}
		closers = append(closers, rc)
		opened = append(opened, name)
		readers = append(readers, &reader{r: bufio.NewReaderSize(rc, 64*1024)})
	}
	defer func() {
		for _, c := range closers {
			c.Close()
		}
	}()
	if len(readers) == 0 {
		return nil
	}
	// The columns are as wide as for every file named, even those that
	// did not open.
	k := len(names)
	p.colWidth = (p.lineWidth - p.numWidth - (k-1)*len(p.sep)) / k
	k = len(readers)
	if len(names) == 1 {
		// A merge of one file writes its lines as one column does, and
		// cuts them only with -w or -W.
		p.tabular = false
		p.align = p.align && (p.o.widthSet || p.o.pageWidthSet)
		p.colWidth = p.lineWidth
	}
	title := ""
	if p.o.headerSet {
		title = p.o.header
	}
	pg := &pager{p: p, title: title, date: p.headerDate(p.inv.Now())}
	p.lineNo = 1
	page := 1
	// stopped marks the files that reached a form feed on this page, and
	// started those that gave a line on it.
	stopped := make([]bool, k)
	started := make([]bool, k)
	for {
		if err := p.ctx.Err(); err != nil {
			return err
		}
		clear(stopped)
		clear(started)
		brk := false
		atEnd := true
		for _, r := range readers {
			atEnd = atEnd && r.done
		}
		var rows [][]cell
		for len(rows) < p.rows {
			row := make([]cell, k)
			any, vanished := false, false
			for i, r := range readers {
				row[i] = cell{empty: true, gone: r.done}
				if stopped[i] {
					// A file stopped at a form feed is as one that
					// ended.
					row[i].gone = true
					continue
				}
				l, ok := r.next()
				for ok && !l.ff && p.vanishes(l.text) {
					l, ok = r.next()
				}
				if !ok {
					continue
				}
				if l.ff && p.vanishes(l.text) {
					l.text = nil
				}
				if l.ff {
					// A form feed ends the page of the file. The text
					// before it is a line only when there is some.
					stopped[i], brk = true, true
					if l.breakOnly || len(l.text) == 0 {
						continue
					}
				}
				started[i] = true
				if p.vanishCell(l.text, p.colWidth) {
					// A line whose first character does not fit in
					// the column, without the number, writes nothing
					// and makes no row. The last line of a file,
					// with no newline, is then as the end of the
					// file.
					row[i] = cell{empty: true, vanish: !l.eof}
					vanished = true
					continue
				}
				any = true
				row[i] = cell{text: l.text, noEOL: l.noEOL, eof: l.eof}
			}
			if !any && vanished {
				continue
			}
			if !any {
				break
			}
			rows = append(rows, row)
		}
		if len(rows) == p.rows {
			for i, r := range readers {
				if !stopped[i] {
					r.skipFF()
				}
			}
		}
		for i, r := range readers {
			if r.err != nil {
				p.inv.Error(&fs.PathError{Op: "read", Path: opened[i], Err: r.err})
				p.status = 1
				return nil
			}
		}
		if len(rows) == 0 && !brk {
			if !atEnd {
				// The reference counts the page that it starts
				// before it finds the end of the files.
				page++
			}
			break
		}
		show := p.selected(page)
		if show && p.o.firstLineSet && page == p.o.firstPage {
			p.lineNo = p.o.firstLine
		}
		for _, row := range rows {
			if row[0].vanish {
				continue
			}
			row[0].number = p.lineNo
			p.lineNo++
			if row[0].eof && !row[0].empty {
				// The reference starts another line of the first
				// file after its last line when that has no
				// newline, and that line takes a number.
				row[0].next = p.lineNo
				p.lineNo++
			}
		}
		if show {
			if err := pg.write(page, rows, brk); err != nil {
				return err
			}
		}
		page++
	}
	p.checkPages(page - 1)
	return nil
}
