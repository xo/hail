package diff3

import (
	"bytes"
	"math"
)

// span is a range of lines, from the number lo to the number hi, which are
// both in it. An empty span has the number of the line before it in hi.
type span struct{ lo, hi int }

// len returns the number of lines in s.
func (s span) len() int { return s.hi - s.lo + 1 }

// hunk is one hunk of the normal format of diff, which turns the lines of a
// file into the lines of the common file.
type hunk struct {
	file, common span
	// fileText and commonText hold the lines, each with its newline. The
	// last line of a file can lack it.
	fileText, commonText [][]byte
}

// parseDiff reads the normal format of diff. short is the number of files
// that end without a newline in a hunk. With complete, their last lines get
// one, because a script for ed cannot say that it is missing.
func parseDiff(out []byte, complete bool) (hunks []hunk, short int, err error) {
	p := &parser{rest: out, complete: complete}
	if len(out) > 0 && out[len(out)-1] != '\n' {
		return nil, 0, &fault{"invalid diff format; incomplete last line"}
	}
	for len(p.rest) > 0 {
		h, err := p.hunk()
		if err != nil {
			return nil, 0, err
		}
		hunks = append(hunks, h)
	}
	return hunks, p.short, nil
}

// parser reads the normal format of diff.
type parser struct {
	rest     []byte
	complete bool
	short    int
}

// line takes the next line, with its newline.
func (p *parser) line() []byte {
	i := bytes.IndexByte(p.rest, '\n') + 1
	l := p.rest[:i:i]
	p.rest = p.rest[i:]
	return l
}

// hunk reads one hunk.
func (p *parser) hunk() (hunk, error) {
	var h hunk
	head := p.line()
	r := bytes.TrimSuffix(head, []byte("\n"))
	file, r, ok1 := takeSpan(r)
	var letter byte
	if len(r) > 0 {
		letter, r = r[0], r[1:]
	}
	common, r, ok2 := takeSpan(r)
	if !ok1 || !ok2 || len(r) > 0 || letter != 'a' && letter != 'c' && letter != 'd' {
		return h, &fault{"diff failed: " + string(bytes.TrimSuffix(head, []byte("\n")))}
	}
	// A span without lines names the line before it.
	if letter == 'a' {
		file = span{file.hi + 1, file.hi}
	}
	if letter == 'd' {
		common = span{common.hi + 1, common.hi}
	}
	h.file, h.common = file, common
	var err error
	if h.fileText, err = p.text(file.len(), '<'); err != nil {
		return h, err
	}
	if letter == 'c' && string(p.line()) != "---\n" {
		return h, &fault{"invalid diff format; invalid change separator"}
	}
	h.commonText, err = p.text(common.len(), '>')
	return h, err
}

// text reads n lines after the mark, such as "< ".
func (p *parser) text(n int, mark byte) ([][]byte, error) {
	var lines [][]byte
	for len(lines) < n {
		l := p.line()
		if len(l) < 3 || l[0] != mark || l[1] != ' ' && l[1] != '\t' {
			return nil, &fault{"invalid diff format; incorrect leading line chars"}
		}
		lines = append(lines, l[2:])
	}
	if len(p.rest) > 0 && p.rest[0] == '\\' && len(lines) > 0 {
		// "\ No newline at end of file"
		p.line()
		p.short++
		if !p.complete {
			l := lines[len(lines)-1]
			lines[len(lines)-1] = l[:len(l)-1]
		}
	}
	return lines, nil
}

// takeSpan takes a span such as "3" or "3,7" from the start of s.
func takeSpan(s []byte) (span, []byte, bool) {
	lo, s, ok := takeNumber(s)
	if !ok {
		return span{}, s, false
	}
	if len(s) == 0 || s[0] != ',' {
		return span{lo, lo}, s, true
	}
	hi, s, ok := takeNumber(s[1:])
	return span{lo, hi}, s, ok && hi >= lo
}

// takeNumber takes a number from the start of s.
func takeNumber(s []byte) (int, []byte, bool) {
	n, i := 0, 0
	for ; i < len(s) && s[i] >= '0' && s[i] <= '9'; i++ {
		if n > (math.MaxInt32-9)/10 {
			return 0, s, false
		}
		n = n*10 + int(s[i]-'0')
	}
	return n, s[i:], i > 0
}

// all is the odd file of a change where all three files differ.
const all = 3

// change is a part of the files where not all three are the same.
type change struct {
	// odd is the file that differs from the other two, or all.
	odd int
	// spans and text hold the lines of each file.
	spans [3]span
	text  [3][][]byte
}

// side is one of the two files that diff compared with the common file.
type side struct {
	file  int
	hunks []hunk
	// shift is the number of a line of the file less the number of the same
	// line of the common file, after the hunks that are done.
	shift int
}

// join puts the hunks of the files a and b, which diff compared with the file
// common, into changes. The hunks of the two that overlap in the common file,
// or touch there, are one change.
func join(a, b, common int, ours, theirs []hunk) ([]change, error) {
	sides := [2]*side{{file: a, hunks: ours}, {file: b, hunks: theirs}}
	var changes []change
	for {
		first := -1
		for i, s := range sides {
			if len(s.hunks) > 0 && (first < 0 || s.hunks[0].common.lo < sides[first].hunks[0].common.lo) {
				first = i
			}
		}
		if first < 0 {
			return changes, nil
		}
		// Take hunks from both sides until none reaches the change.
		reach := sides[first].hunks[0].common
		var taken [2]int
		for grew := true; grew; {
			grew = false
			for i, s := range sides {
				for taken[i] < len(s.hunks) && s.hunks[taken[i]].common.lo <= reach.hi+1 {
					reach.hi = max(reach.hi, s.hunks[taken[i]].common.hi)
					taken[i]++
					grew = true
				}
			}
		}
		c := change{odd: all}
		c.spans[common] = reach
		base, err := commonText(reach, sides[0].hunks[:taken[0]], sides[1].hunks[:taken[1]])
		if err != nil {
			return nil, err
		}
		c.text[common] = base
		for i, s := range sides {
			if err := s.fill(&c, s.hunks[:taken[i]], reach, base); err != nil {
				return nil, err
			}
			s.hunks = s.hunks[taken[i]:]
		}
		switch {
		case taken[1] == 0:
			c.odd = a
		case taken[0] == 0:
			c.odd = b
		case sameText(c.text[a], c.text[b]):
			c.odd = common
		}
		changes = append(changes, c)
	}
}

// errMismatch is the fault of the output of a --diff-program whose hunks do
// not fit together.
var errMismatch = &fault{"invalid diff format; the hunks do not fit together"}

// commonText returns the lines reach of the common file. Each of them is in a
// hunk of one of the two files.
func commonText(reach span, lists ...[]hunk) ([][]byte, error) {
	total := 0
	for _, hunks := range lists {
		for _, h := range hunks {
			total += len(h.commonText)
		}
	}
	if reach.len() < 0 || reach.len() > total {
		return nil, errMismatch
	}
	lines := make([][]byte, reach.len())
	for _, hunks := range lists {
		for _, h := range hunks {
			at := h.common.lo - reach.lo
			if at < 0 || at+len(h.commonText) > len(lines) {
				return nil, errMismatch
			}
			copy(lines[at:], h.commonText)
		}
	}
	for _, l := range lines {
		if l == nil {
			return nil, errMismatch
		}
	}
	return lines, nil
}

// fill sets the lines of the file of s in the change c. They are the lines
// reach of the common file, which base holds, with hunks applied to them.
func (s *side) fill(c *change, hunks []hunk, reach span, base [][]byte) error {
	lo := reach.lo + s.shift
	if len(hunks) == 0 {
		c.spans[s.file], c.text[s.file] = span{lo, reach.hi + s.shift}, base
		return nil
	}
	var text [][]byte
	at := 0
	for _, h := range hunks {
		from := h.common.lo - reach.lo
		if from < at || from > len(base) || h.file.lo != lo+len(text)+from-at {
			return errMismatch
		}
		text = append(append(text, base[at:from]...), h.fileText...)
		at = from + len(h.commonText)
	}
	text = append(text, base[at:]...)
	c.spans[s.file], c.text[s.file] = span{lo, lo + len(text) - 1}, text
	s.shift = c.spans[s.file].hi - reach.hi
	return nil
}

// sameText reports whether a and b hold the same lines.
func sameText(a, b [][]byte) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if !bytes.Equal(a[i], b[i]) {
			return false
		}
	}
	return true
}
