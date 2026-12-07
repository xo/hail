package diff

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

// write writes the whole of both texts, with the hunks hs.
func (s *side) write(hs []hunk) {
	p := s.p
	i, j := 0, 0
	for _, h := range hs {
		for ; i < h.a0; i, j = i+1, j+1 {
			s.common(i, j)
		}
		if h.ignore {
			for ; i < h.a1 || j < h.b1; i, j = i+1, j+1 {
				s.ignored(h, i, j)
			}
			i, j = h.a1, h.b1
			continue
		}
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
		for ; i < h.a1; i++ {
			s.line(p.a.lines[i], '<', nil, !p.lastA(i))
		}
		for ; j < h.b1; j++ {
			s.line(nil, '>', p.b.lines[j], !p.lastB(j))
		}
	}
	for ; i < len(p.a.lines); i, j = i+1, j+1 {
		s.common(i, j)
	}
}

// ignored writes the line i of the first text and the line j of the
// second, of the ignored hunk h, as lines that do not change.
func (s *side) ignored(h hunk, i, j int) {
	switch {
	case i < h.a1 && j < h.b1:
		s.line(s.p.a.lines[i], ' ', s.p.b.lines[j], true)
	case i < h.a1:
		s.line(s.p.a.lines[i], ' ', nil, true)
	default:
		s.line(nil, ' ', s.p.b.lines[j], true)
	}
}

// common writes a line that does not change.
func (s *side) common(i, j int) {
	o := s.p.o
	switch {
	case o.suppressCommon:
	case o.leftColumn:
		s.line(s.p.a.lines[i], '(', nil, !s.p.lastA(i))
	default:
		s.line(s.p.a.lines[i], ' ', s.p.b.lines[j], !s.p.lastB(j))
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
