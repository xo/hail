package icdiff

import "slices"

// The marks in the text of a side. A change starts with markStart and one
// of the keys, and ends with markEnd. A byte 0x01 of the input also ends a
// change, as it does in icdiff (W133). A byte 0x00 of the input never
// reaches the text, because the input turns it into a space.
const (
	markStart = '\x00'
	markEnd   = '\x01'
	keyAdd    = '+'
	keySub    = '-'
	keyChange = '^'
)

// dline is one line of the delta of two files, as the line-oriented
// comparison writes it: a line of both files (' '), of the first file
// ('-'), of the second file ('+'), or the marks of the change in the line
// above ('?').
type dline struct {
	kind byte
	// text is the line, or the marks of a '?' line: '^' for a change, '-'
	// for a deletion and '+' for an addition, and a space elsewhere.
	text []rune
}

// differ writes the delta of two lists of lines.
type differ struct {
	a, b [][]rune
	out  []dline
}

// charJunk reports whether r is a junk character: a space or a tab.
func charJunk(r rune) bool {
	return r == ' ' || r == '\t'
}

// keyed returns the lines lines as strings, for the matcher of lines.
func keyed(lines [][]rune) []string {
	keys := make([]string, len(lines))
	for i, l := range lines {
		keys[i] = string(l)
	}
	return keys
}

// delta returns the delta of a and b.
func delta(a, b [][]rune) []dline {
	d := &differ{a: a, b: b}
	m := newMatcher(keyed(a), keyed(b), nil)
	for _, o := range m.ops() {
		switch o.tag {
		case opReplace:
			d.replace(o.i1, o.i2, o.j1, o.j2)
		case opDelete:
			d.dump('-', a, o.i1, o.i2)
		case opInsert:
			d.dump('+', b, o.j1, o.j2)
		case opEqual:
			d.dump(' ', a, o.i1, o.i2)
		}
	}
	return d.out
}

// dump writes the lines lines[lo:hi] with the kind kind.
func (d *differ) dump(kind byte, lines [][]rune, lo, hi int) {
	for _, l := range lines[lo:hi] {
		d.out = append(d.out, dline{kind: kind, text: l})
	}
}

// plain writes a[alo:ahi] as deleted and b[blo:bhi] as added. The shorter
// block comes first.
func (d *differ) plain(alo, ahi, blo, bhi int) {
	if bhi-blo < ahi-alo {
		d.dump('+', d.b, blo, bhi)
		d.dump('-', d.a, alo, ahi)
		return
	}
	d.dump('-', d.a, alo, ahi)
	d.dump('+', d.b, blo, bhi)
}

// rest writes a[alo:ahi] and b[blo:bhi], which have no pair of alike lines
// that replace finds.
func (d *differ) rest(alo, ahi, blo, bhi int) {
	switch {
	case alo < ahi && blo < bhi:
		d.plain(alo, ahi, blo, bhi)
	case alo < ahi:
		d.dump('-', d.a, alo, ahi)
	case blo < bhi:
		d.dump('+', d.b, blo, bhi)
	}
}

// window is how far from its own place in b a line of a can be, to pair
// with a line of b (W133).
const window = 10

// cutoff is the least ratio of two lines that pair.
const cutoff = 0.75

// replace writes a block of a that a block of b replaces. It takes each
// line of b in order, and pairs it with the line of a that is most like it,
// when they are alike enough. The line of a must be near the place of the
// line of b, and after the line of the last pair. The other lines are
// deleted and added.
func (d *differ) replace(alo, ahi, blo, bhi int) {
	chars := newMatcher[rune](nil, nil, charJunk)
	doneI, doneJ := alo, blo
	for j := blo; j < bhi; j++ {
		near := alo + (j - blo)
		lo, hi := max(near-window, doneI), min(near+window+1, ahi)
		if lo >= hi {
			break
		}
		chars.setB(d.b[j])
		best, bestRatio := -1, 0.0
		for i := lo; i < hi; i++ {
			chars.setA(d.a[i])
			if chars.realQuickRatio() < cutoff || chars.quickRatio() < cutoff {
				continue
			}
			if r := chars.ratio(); r >= cutoff && r > bestRatio {
				best, bestRatio = i, r
			}
		}
		if best < 0 {
			continue
		}
		d.rest(doneI, best, doneJ, j)
		d.pair(d.a[best], d.b[j])
		doneI, doneJ = best+1, j+1
	}
	d.rest(doneI, ahi, doneJ, bhi)
}

// pair writes the pair of alike lines x and y, with the marks of their
// changes.
func (d *differ) pair(x, y []rune) {
	if slices.Equal(x, y) {
		d.out = append(d.out, dline{kind: ' ', text: x})
		return
	}
	m := newMatcher(x, y, charJunk)
	xm := make([]rune, len(x))
	ym := make([]rune, len(y))
	for _, o := range m.ops() {
		xc, yc := ' ', ' '
		switch o.tag {
		case opReplace:
			xc, yc = keyChange, keyChange
		case opDelete:
			xc = keySub
		case opInsert:
			yc = keyAdd
		}
		for k := o.i1; k < o.i2; k++ {
			xm[k] = xc
		}
		for k := o.j1; k < o.j2; k++ {
			ym[k] = yc
		}
	}
	d.out = append(d.out, dline{kind: '-', text: x})
	if marked(xm) {
		d.out = append(d.out, dline{kind: '?', text: xm})
	}
	d.out = append(d.out, dline{kind: '+', text: y})
	if marked(ym) {
		d.out = append(d.out, dline{kind: '?', text: ym})
	}
}

// marked reports whether the marks m hold a mark that is not a space.
func marked(m []rune) bool {
	for _, r := range m {
		if r != ' ' {
			return true
		}
	}
	return false
}

// side is one line of a file on a row, with its marks. num is the number
// of the line, or 0 for a blank side.
type side struct {
	num  int
	text []rune
}

// row is one row of the output: a side of each file, or the separator of
// two hunks.
type row struct {
	from, to side
	sep      bool
	// changed is true when the row is part of a change.
	changed bool
}

// withMarks returns the line text with marks around each run of the
// marks m.
func withMarks(text, m []rune) []rune {
	var out []rune
	for k := 0; k < len(text); {
		c := ' '
		if k < len(m) {
			c = m[k]
		}
		if c != keyAdd && c != keySub && c != keyChange {
			out = append(out, text[k])
			k++
			continue
		}
		out = append(out, markStart, c)
		for k < len(text) && k < len(m) && m[k] == c {
			out = append(out, text[k])
			k++
		}
		out = append(out, markEnd)
	}
	return out
}

// whole returns the line text marked as a whole with the key key. An empty
// line gets a space, so that the change shows.
func whole(text []rune, key rune) []rune {
	if len(text) == 0 {
		text = []rune{' '}
	}
	out := make([]rune, 0, len(text)+3)
	out = append(out, markStart, key)
	out = append(out, text...)
	return append(out, markEnd)
}

// pairer turns a delta into the rows of two sides. It reads the delta
// four lines at a time, puts the lines of each file in a queue, and adds
// blank sides so that the lines of a change and the lines after them line
// up (W133).
type pairer struct {
	lines []dline
	at    int
	// nums holds the number of the last line of each file.
	nums [2]int
	// from and to are the queues of the two sides, and fromChanged and
	// toChanged hold whether each side came from a change.
	from, to               []side
	fromChanged, toChanged []bool
	// pending counts the lines added less the lines deleted since the
	// last blanks.
	pending int
	rows    []row
}

// kinds returns the kinds of the next four lines, with 'X' past the end.
func (p *pairer) kinds() string {
	var k [4]byte
	for n := range k {
		k[n] = 'X'
		if p.at+n < len(p.lines) {
			k[n] = p.lines[p.at+n].kind
		}
	}
	return string(k[:])
}

// take returns the side of the next line, of the file of the index f, and
// marks it with the key key. A key of 0 leaves the line as it is, and a
// key of '?' marks it with the '?' line after it.
func (p *pairer) take(f int, key rune) side {
	p.nums[f]++
	l := p.lines[p.at]
	p.at++
	switch key {
	case 0:
		return side{num: p.nums[f], text: l.text}
	case '?':
		m := p.lines[p.at]
		p.at++
		return side{num: p.nums[f], text: withMarks(l.text, m.text)}
	}
	return side{num: p.nums[f], text: whole(l.text, key)}
}

// push puts a side in each queue that the pointers give, and makes rows
// while both queues hold a side.
func (p *pairer) push(from, to *side, changed bool) {
	if from != nil {
		p.from = append(p.from, *from)
		p.fromChanged = append(p.fromChanged, changed)
	}
	if to != nil {
		p.to = append(p.to, *to)
		p.toChanged = append(p.toChanged, changed)
	}
	for len(p.from) > 0 && len(p.to) > 0 {
		p.rows = append(p.rows, row{from: p.from[0], to: p.to[0], changed: p.fromChanged[0] || p.toChanged[0]})
		p.from, p.to = p.from[1:], p.to[1:]
		p.fromChanged, p.toChanged = p.fromChanged[1:], p.toChanged[1:]
	}
}

// blanks puts n blank sides on the side of the first file, or -n on the
// side of the second file when n is less than 0.
func (p *pairer) blanks(n int) {
	for ; n < 0; n++ {
		p.push(nil, &side{}, true)
	}
	for ; n > 0; n-- {
		p.push(&side{}, nil, true)
	}
}

// pairRows returns the rows of the delta lines.
func pairRows(lines []dline) []row {
	p := &pairer{lines: lines}
	for {
		s := p.kinds()
		has := func(prefix string) bool { return s[:len(prefix)] == prefix }
		var from, to *side
		switch {
		case has("X"):
			p.blanks(p.pending)
			return p.rows
		case has("-?+?"):
			x := p.take(0, '?')
			y := p.take(1, '?')
			p.push(&x, &y, true)
			continue
		case has("--++"):
			x := p.take(0, keySub)
			p.pending--
			p.push(&x, nil, true)
			continue
		case has("--?+"), has("--+"), has("- "):
			x := p.take(0, keySub)
			from = &x
			n := p.pending - 1
			p.pending = 0
			p.blanks(n)
		case has("-+?"):
			x := p.take(0, 0)
			y := p.take(1, '?')
			p.push(&x, &y, true)
			continue
		case has("-?+"):
			x := p.take(0, '?')
			y := p.take(1, 0)
			p.push(&x, &y, true)
			continue
		case has("-"):
			x := p.take(0, keySub)
			p.pending--
			p.push(&x, nil, true)
			continue
		case has("+--"):
			y := p.take(1, keyAdd)
			p.pending++
			p.push(nil, &y, true)
			continue
		case has("+ "), has("+-"):
			y := p.take(1, keyAdd)
			to = &y
			n := p.pending + 1
			p.pending = 0
			p.blanks(n)
		case has("+"):
			y := p.take(1, keyAdd)
			p.pending++
			p.push(nil, &y, true)
			continue
		default:
			x := p.take(0, 0)
			p.at--
			y := p.take(1, 0)
			p.push(&x, &y, false)
			continue
		}
		p.push(from, to, true)
	}
}

// hunks keeps the rows near the changes: n rows before and after each
// change. A separator stands for rows that it leaves out, except before
// the first row that it keeps (W133).
func hunks(rows []row, n int) []row {
	var out []row
	keep := n + 1
	at := 0
	for at < len(rows) {
		// Find the next change, and keep at most n rows before it.
		start := at
		for at < len(rows) && !rows[at].changed {
			at++
		}
		if at == len(rows) {
			break
		}
		from := max(start, at-n)
		if at-start+1 > keep && len(out) > 0 {
			out = append(out, row{sep: true})
		}
		out = append(out, rows[from:at+1]...)
		at++
		// Keep the rows after it, until n rows in a row are not part of
		// a change.
		for left := n; left > 0 && at < len(rows); at++ {
			if rows[at].changed {
				left = n
			} else {
				left--
			}
			out = append(out, rows[at])
		}
	}
	return out
}
