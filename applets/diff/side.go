package diff

import "strconv"

// side writes the format of -y, two columns side by side.
//
// The second column starts at a tab stop near the middle of the width, so
// that a tab in it lines up. Each column holds at most half columns of a
// line, and the mark between them, such as "|" for a line that changes,
// stands halfway between the end of the first column and the start of the
// second.
type side struct {
	p *printer
	// half is the width of each column, offset the column where the second
	// starts, and mark the column of the mark between them.
	half, offset, mark int
	// i and j are the next lines of the first and the second text to
	// write.
	i, j int
}

// newSide returns the layout of -y for the options o.
func newSide(p *printer) *side {
	t := p.o.tabsize
	if p.o.expandTabs {
		t = 1
	}
	w := p.o.width
	off := (w + t + 3) / (2 * t) * t
	half := max(0, min(off-3, w-off))
	s := &side{p: p, half: half, offset: off}
	if half == 0 {
		s.offset = w
	}
	s.mark = (half + s.offset - 1) / 2
	return s
}

// write writes the whole of both texts, with the hunks hs, as GNU diff
// writes them. Each hunk that is not ignored shows its changes. The lines
// between the hunks show as lines that do not change, and so do the lines
// of the ignored hunks among them.
//
// Under --sdiff-merge-assist, a line "iN,M" comes before each run of N
// lines of the first text and M of the second that do not change, and a
// line "cN,M" before each hunk, for sdiff.
func (s *side) write(hs []hunk) {
	p := s.p
	for _, h := range hs {
		if h.ignore {
			continue
		}
		s.common(h.a0, h.b0)
		if p.o.mergeAssist {
			p.w.WriteString("c" + strconv.Itoa(h.a1-h.a0) + "," + strconv.Itoa(h.b1-h.b0) + "\n")
		}
		i, j := h.a0, h.b0
		for ; i < h.a1 && j < h.b1; i, j = i+1, j+1 {
			sep := byte('|')
			la, lb := p.lastA(i), p.lastB(j)
			switch {
			case la && !lb:
				sep = '\\'
			case lb && !la:
				sep = '/'
			}
			s.line(p.a.lines[i], sep, p.b.lines[j], !la || !lb)
		}
		for ; j < h.b1; j++ {
			s.line(nil, '>', p.b.lines[j], !p.lastB(j))
		}
		for ; i < h.a1; i++ {
			s.line(p.a.lines[i], '<', nil, !p.lastA(i))
		}
		s.i, s.j = h.a1, h.b1
	}
	s.common(len(p.a.lines), len(p.b.lines))
}

// common writes the lines that do not change, from the next line of each
// text to the line end0 of the first and end1 of the second. Ignored
// hunks make the two runs differ in length. Then the lines pair up from
// the start, and the lines left over show with the mark ) for the second
// text and ( for the first. Under --left-column every line shows from the
// first text alone.
func (s *side) common(end0, end1 int) {
	p, o := s.p, s.p.o
	i, j := s.i, s.j
	s.i, s.j = end0, end1
	if o.suppressCommon || (i == end0 && j == end1) {
		return
	}
	if o.mergeAssist {
		p.w.WriteString("i" + strconv.Itoa(end0-i) + "," + strconv.Itoa(end1-j) + "\n")
	}
	if !o.leftColumn {
		for ; i < end0 && j < end1; i, j = i+1, j+1 {
			s.line(p.a.lines[i], ' ', p.b.lines[j], !p.lastA(i) || !p.lastB(j))
		}
		for ; j < end1; j++ {
			s.line(nil, ')', p.b.lines[j], !p.lastB(j))
		}
	}
	for ; i < end0; i++ {
		s.line(p.a.lines[i], '(', nil, !p.lastA(i))
	}
}

// line writes one line of output: left in the first column, the mark sep,
// and right in the second column, and a newline when newline is true. The
// mark is \ when only the left line lacks its newline at the end of its
// file, and / when only the right line does.
func (s *side) line(left []byte, sep byte, right []byte, newline bool) {
	w := s.p.w
	code := colorNone
	switch sep {
	case '<':
		code = colorDelete
	case '>':
		code = colorAdd
	}
	w.WriteString(s.p.start(code))
	col := s.half1(left, 0, s.half)
	switch {
	case sep == ' ':
		if len(right) > 0 {
			s.pad(col, s.offset)
			s.half1(right, s.offset, s.offset+s.half)
		}
	default:
		s.pad(col, s.mark)
		w.WriteByte(sep)
		if len(right) > 0 {
			s.pad(s.mark+1, s.offset)
			s.half1(right, s.offset, s.offset+s.half)
		}
	}
	if newline {
		w.WriteByte('\n')
	}
	w.WriteString(s.p.end(code))
}

// pad moves from the column from to the column to, with tabs where it can
// unless -t, and spaces.
func (s *side) pad(from, to int) {
	w := s.p.w
	t := s.p.o.tabsize
	if !s.p.o.expandTabs {
		for next := from + t - from%t; next <= to; next += t {
			w.WriteByte('\t')
			from = next
		}
	}
	for ; from < to; from++ {
		w.WriteByte(' ')
	}
}

// half1 writes as much of line as fits from the column start to the column
// end, and returns the column where it stops. Tabs count from start. A
// byte that does not print takes no column.
func (s *side) half1(line []byte, start, end int) int {
	w := s.p.w
	t := s.p.o.tabsize
	col := start
	for _, c := range line {
		switch {
		case c == '\t':
			next := col + t - (col-start)%t
			if next >= end {
				return col
			}
			if s.p.o.expandTabs {
				for ; col < next; col++ {
					w.WriteByte(' ')
				}
			} else {
				w.WriteByte('\t')
				col = next
			}
		case c == '\b':
			if col > start {
				w.WriteByte(c)
				col--
			}
		case c == '\r':
			w.WriteByte(c)
			col = start
		case c < ' ' || c >= 0x7f:
			w.WriteByte(c)
		default:
			if col >= end {
				return col
			}
			w.WriteByte(c)
			col++
		}
	}
	return col
}
