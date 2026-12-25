package patch

import (
	"bytes"
	"errors"
	"fmt"
	"math"
	"strconv"
)

// line is a line of one side of a hunk. kind is ' ' for a line of context,
// '-' for a line that goes and '+' for a line that comes. It is '!' for a
// line of a change, which has lines on both sides. A context diff that is
// damaged can have '+' on the old side and '-' on the new one. text holds the
// line with its newline, which it lacks at the end of a file without one.
type line struct {
	kind byte
	text []byte
}

// hunk is a hunk of a diff. A context diff can give a line of context in
// another form on each side, so a hunk holds both sides.
type hunk struct {
	// oldStart and oldCount are the range of the old file, as the header
	// gives them, and newStart and newCount the range of the new file.
	oldStart, oldCount, newStart, newCount int
	// rest is what follows the ranges of a unified diff or the stars of a
	// context diff, such as the name of a function, with the newline.
	rest     []byte
	old, new []line
	// oldLine and newLine are the line numbers of the headers of the two
	// sides of a context diff. newLine counts the lines of the old side
	// also when the diff leaves them out, as GNU patch does.
	oldLine, newLine int
	// ends is true when the headers of the two sides end with "****" and
	// "----" in a file of rejects. Old programs write a context diff
	// without them.
	ends bool
	// notes holds the messages that reading the hunk gave, and fatal the
	// error that ends the run, or "".
	notes []string
	fatal string
}

// malformed sets the fatal error of a hunk whose line number no is l.
func (h *hunk) malformed(no int, l []byte) *hunk {
	h.fatal = fmt.Sprintf("malformed patch at line %d: %s", no, l)
	return h
}

// first returns the number of the first line of the old file that the
// hunk covers. An empty range names the line after which it adds lines.
func (h *hunk) first() int {
	if h.oldCount == 0 {
		return h.oldStart + 1
	}
	return h.oldStart
}

// lead returns the number of lines of context at the start of side, and
// trail at its end.
func lead(side []line) int {
	n := 0
	for n < len(side) && side[n].kind == ' ' {
		n++
	}
	return n
}

func trail(side []line) int {
	n := 0
	for n < len(side) && side[len(side)-1-n].kind == ' ' {
		n++
	}
	return n
}

// changes reports whether a line goes or comes.
func (h *hunk) changes() bool {
	return lead(h.old) < len(h.old) || lead(h.new) < len(h.new)
}

// context returns the number of lines of context before the first change
// and after the last one.
func (h *hunk) context() (prefix, suffix int) {
	return min(lead(h.old), lead(h.new)), min(trail(h.old), trail(h.new))
}

// reverse returns the hunk that undoes h.
func (h *hunk) reverse() *hunk {
	r := *h
	r.oldStart, r.oldCount, r.newStart, r.newCount = h.newStart, h.newCount, h.oldStart, h.oldCount
	r.old, r.new = swap(h.new), swap(h.old)
	r.newLine = r.oldLine + len(r.old) + 1
	return &r
}

// swap returns side with '-' for '+' and '+' for '-'.
func swap(side []line) []line {
	out := make([]line, len(side))
	for i, l := range side {
		switch l.kind {
		case '-':
			l.kind = '+'
		case '+':
			l.kind = '-'
		}
		out[i] = l
	}
	return out
}

// markChanges marks the lines of each change of a unified diff, where some
// lines go and others come at one place, with '!'.
func (h *hunk) markChanges() {
	i, j := 0, 0
	for i < len(h.old) || j < len(h.new) {
		n := i
		for n < len(h.old) && h.old[n].kind != ' ' {
			n++
		}
		m := j
		for m < len(h.new) && h.new[m].kind != ' ' {
			m++
		}
		if n > i && m > j {
			for ; i < n; i++ {
				h.old[i].kind = '!'
			}
			for ; j < m; j++ {
				h.new[j].kind = '!'
			}
		}
		i, j = n+1, m+1
	}
}

// cut removes the newline of the last line of side, after the line "\ No
// newline at end of file".
func cut(side []line) {
	l := &side[len(side)-1]
	l.text = bytes.TrimSuffix(l.text, []byte("\n"))
}

// nextHunk reads the next hunk of a file in the format f. It returns nil when
// the next line does not start a hunk.
func (in *input) nextHunk(f format) *hunk {
	if in.pos >= len(in.lines) {
		return nil
	}
	l := in.line(in.pos)
	switch {
	case f == unified && bytes.HasPrefix(l, []byte("@@ -")):
		return in.unifiedHunk()
	case f == contextual && isStars(l):
		return in.contextHunk()
	case f == normal && l[0] >= '0' && l[0] <= '9':
		return in.normalHunk()
	}
	return nil
}

// ranges reads the numbers of a header of the hunk h.
type ranges struct {
	h *hunk
	// s is what is left to read of the header l, whose line number is no.
	s, l []byte
	no   int
}

// number reads a number. It returns false after it sets the fatal error of
// the hunk.
func (r *ranges) number() (int, bool) {
	i := 0
	for i < len(r.s) && r.s[i] >= '0' && r.s[i] <= '9' {
		i++
	}
	if i == 0 {
		r.h.fatal = fmt.Sprintf("missing line number at line %d: %s", r.no, r.l)
		return 0, false
	}
	n, err := strconv.Atoi(string(r.s[:i]))
	if errors.Is(err, strconv.ErrRange) {
		r.h.fatal = fmt.Sprintf("line number %s is too large at line %d: %s", r.s[:i], r.no, r.l)
		return 0, false
	}
	r.s = r.s[i:]
	return n, true
}

// comma reads a comma when it is next, and reports it.
func (r *ranges) comma() bool {
	if len(r.s) == 0 || r.s[0] != ',' {
		return false
	}
	r.s = r.s[1:]
	return true
}

// span reads a range of the form "4" or "4,6". It returns its first line
// and its number of lines, and whether it has a comma.
func (r *ranges) span() (start, count int, comma, ok bool) {
	if start, ok = r.number(); !ok {
		return 0, 0, false, false
	}
	last := start
	if comma = r.comma(); comma {
		if last, ok = r.number(); !ok {
			return 0, 0, false, false
		}
	}
	if last < start-1 || last == math.MaxInt {
		r.h.malformed(r.no, r.l)
		return 0, 0, false, false
	}
	return start, last - start + 1, comma, true
}

// unifiedHunk reads a hunk of a unified diff. The next line is its header.
func (in *input) unifiedHunk() *hunk {
	h := &hunk{ends: true}
	hl := in.line(in.pos)
	in.pos++
	no := in.lineNo()
	r := &ranges{h: h, s: hl[4:], no: no, l: hl}
	side := func() (start, count int, ok bool) {
		if start, ok = r.number(); !ok {
			return 0, 0, false
		}
		count = 1
		if r.comma() {
			count, ok = r.number()
		}
		return start, count, ok
	}
	var ok bool
	if h.oldStart, h.oldCount, ok = side(); !ok {
		return h
	}
	if !bytes.HasPrefix(r.s, []byte(" +")) {
		return h.malformed(no, hl)
	}
	r.s = r.s[2:]
	if h.newStart, h.newCount, ok = side(); !ok {
		return h
	}
	if !bytes.HasPrefix(r.s, []byte(" @@")) {
		return h.malformed(no, hl)
	}
	h.rest = function(r.s[3:])
	if h.oldCount > math.MaxInt-2-h.newCount {
		return h.malformed(no, hl)
	}
	if h.oldCount == 0 && h.newCount == 0 {
		// GNU patch names the header that it makes for the new file.
		return h.malformed(no, fmt.Appendf(nil, "--- %d,%d ----\n", uint(h.newStart)+1, h.newStart))
	}
	for len(h.old) < h.oldCount || len(h.new) < h.newCount {
		l, ok := in.next(h)
		if !ok {
			// The counts can be of any size, so the applet must not
			// add a line for each one.
			if h.newCount-len(h.new) > 3 {
				h.fatal = "unexpected end of file in patch"
				return h
			}
			// A mailer can drop the empty lines at the end of a
			// message, so the hunk ends in empty lines of context.
			l = []byte(" \n")
		}
		kind, text := l[0], l[1:]
		if kind == '\n' {
			kind, text = ' ', l
		}
		old, new := len(h.old) < h.oldCount, len(h.new) < h.newCount
		switch {
		case kind == ' ' && old && new:
		case kind == '-' && old:
			new = false
		case kind == '+' && new:
			old = false
		default:
			return h.malformed(in.lineNo(), l)
		}
		if old {
			h.old = append(h.old, line{kind, text})
		}
		if new {
			h.new = append(h.new, line{kind, text})
		}
		last := in.lineNo()
		old, new = old && len(h.old) == h.oldCount, new && len(h.new) == h.newCount
		if (old || new) && in.noNewline() {
			if old {
				cut(h.old)
			}
			if new {
				cut(h.new)
			}
		}
		if len(h.old) == h.oldCount && len(h.new) == h.newCount && !h.changes() {
			return h.malformed(last, l)
		}
	}
	h.markChanges()
	return h
}

// function returns the text s after the header of a hunk, or a newline when
// s does not start with a space.
func function(s []byte) []byte {
	if len(s) == 0 || s[0] != ' ' {
		return []byte("\n")
	}
	if s[len(s)-1] != '\n' {
		return append(s[:len(s):len(s)], '\n')
	}
	return s
}

// contextHunk reads a hunk of a context diff. The next line is its line of
// stars. Each side starts with a header, and diff leaves out the lines of a
// side that has no change. The applet then takes the context of the other
// side.
func (in *input) contextHunk() *hunk {
	const eof = "unexpected end of file in patch"
	h := &hunk{rest: function(bytes.TrimLeft(in.line(in.pos), "*"))}
	in.pos++
	l, ok := in.next(h)
	if !ok {
		h.fatal = eof
		return h
	}
	h.oldLine = in.lineNo()
	if !bytes.HasPrefix(l, []byte("*** ")) {
		return h.malformed(h.oldLine, l)
	}
	h.ends = bytes.HasSuffix(l, []byte("*\n"))
	if h.oldStart, h.oldCount, ok = h.contextRange(l, h.oldLine); !ok {
		return h
	}
	h.newLine = h.oldLine + h.oldCount + 1
	// gone is true when a line goes, and changed when a line changes.
	gone, changed := false, false
	for {
		if l, ok = in.next(h); !ok {
			h.fatal = eof
			return h
		}
		if bytes.HasPrefix(l, []byte("--")) {
			break
		}
		k, ok := h.contextLine(l, in.lineNo())
		if !ok {
			return h
		}
		gone, changed = gone || k.kind == '-', changed || k.kind == '!'
		h.old = append(h.old, k)
		if len(h.old) == h.oldCount && in.noNewline() {
			cut(h.old)
		}
	}
	// diff leaves out the lines of the new side when lines only go.
	onlyGone := gone && !changed
	newLine := in.lineNo()
	switch n := len(h.old); {
	case n == 0:
	case n < h.oldCount:
		h.fatal = fmt.Sprintf("Premature '---' at line %d; check line numbers at line %d", newLine, h.oldLine)
		return h
	case n > h.oldCount:
		h.fatal = fmt.Sprintf("Overdue '---' at line %d; check line numbers at line %d", newLine, h.oldLine)
		return h
	}
	if h.newStart, h.newCount, ok = h.contextRange(l, newLine); !ok {
		return h
	}
	pos, uncounted := in.pos, in.uncounted
	for len(h.new) < h.newCount && h.fatal == "" {
		l, ok := in.next(h)
		switch {
		case !ok && len(h.new) == 0:
			return h.fill()
		case !ok && h.newCount-len(h.new) > 3:
			h.fatal = eof
			continue
		case !ok:
			// A mailer can drop the empty lines at the end of a message.
			h.new = append(h.new, line{' ', []byte("\n")})
			continue
		case bytes.HasPrefix(l, []byte("--")):
			h.fatal = fmt.Sprintf("duplicate '---' at line %d; check line numbers at line %d", in.lineNo(), h.newLine)
			continue
		}
		k, ok := h.contextLine(l, in.lineNo())
		if !ok {
			continue
		}
		if onlyGone && k.kind == '-' {
			h.malformed(in.lineNo(), l)
			continue
		}
		onlyGone = onlyGone && k.kind != '+' && k.kind != '!'
		h.new = append(h.new, k)
		if len(h.new) == h.newCount && in.noNewline() {
			cut(h.new)
		}
	}
	if h.fatal != "" && onlyGone {
		// What follows is not the new side, so the diff leaves it out.
		in.pos, in.uncounted, h.fatal, h.new = pos, uncounted, "", nil
	}
	if h.fatal != "" {
		return h
	}
	return h.fill()
}

// contextRange reads the range in the header l of a side of a context diff.
// The range "0" and the range of a side without lines have the count 0.
func (h *hunk) contextRange(l []byte, no int) (start, count int, ok bool) {
	s := l
	for len(s) > 0 && (s[0] < '0' || s[0] > '9') {
		s = s[1:]
	}
	r := &ranges{h: h, s: s, no: no, l: l}
	start, count, comma, ok := r.span()
	if ok && count == 0 {
		h.malformed(no, l)
		return 0, 0, false
	}
	if start == 0 && !comma {
		count = 0
	}
	return start, count, ok
}

// contextLine reads the line l with the number no as a line of a side of a
// context diff.
func (h *hunk) contextLine(l []byte, no int) (line, bool) {
	k := line{kind: ' '}
	switch l[0] {
	case '\n', '\t':
		// A mailer can drop the two spaces.
		k.text = l
		return k, true
	case ' ':
	case '!', '-', '+':
		k.kind = l[0]
	case '*':
		if isStars(l) {
			h.fatal = fmt.Sprintf("unexpected end of hunk at line %d", no)
		} else {
			h.fatal = fmt.Sprintf("unexpected '***' at line %d: %s", no, l)
		}
		return k, false
	default:
		h.malformed(no, l)
		return k, false
	}
	k.text = l[1:]
	if len(k.text) > 0 && (k.text[0] == ' ' || k.text[0] == '\t') {
		k.text = k.text[1:]
	}
	return k, true
}

// fill gives a side of a context diff that the diff leaves out the context of
// the other side, and checks that both sides hold the same number of lines
// of context.
func (h *hunk) fill() *hunk {
	oldMissing := len(h.old) == 0 && h.oldCount > 0
	newMissing := len(h.new) == 0 && h.newCount > 0
	replacement := fmt.Sprintf("replacement text or line numbers mangled in hunk at line %d", h.oldLine)
	old, new := contextOf(h.old), contextOf(h.new)
	switch {
	case oldMissing && (newMissing || len(new) == len(h.new)):
		h.fatal = replacement
	case oldMissing && h.oldCount == 1 && len(new) == 0:
		// diff names one line for a side that is empty.
	case oldMissing && len(new) != h.oldCount:
		h.fatal = replacement
	case oldMissing:
		h.old = new
	case newMissing && h.newCount == 1 && len(old) == 0:
		h.fatal = replacement
	case newMissing && len(old) == h.newCount:
		h.new = old
	case newMissing, len(old) != len(new):
		h.fatal = fmt.Sprintf("context mangled in hunk at line %d", h.oldLine)
	}
	h.oldCount, h.newCount = len(h.old), len(h.new)
	return h
}

// contextOf returns the lines of context of side.
func contextOf(side []line) []line {
	var out []line
	for _, l := range side {
		if l.kind == ' ' {
			out = append(out, l)
		}
	}
	return out
}

// normalHunk reads a hunk of a normal diff. The next line is its command,
// such as "3,4c5".
func (in *input) normalHunk() *hunk {
	h := &hunk{rest: []byte("\n")}
	hl := in.line(in.pos)
	in.pos++
	no := in.lineNo()
	r := &ranges{h: h, s: hl, no: no, l: hl}
	var oldComma, newComma, ok bool
	if h.oldStart, h.oldCount, oldComma, ok = r.span(); !ok {
		return h
	}
	command := r.s[:min(1, len(r.s))]
	r.s = r.s[len(command):]
	if h.newStart, h.newCount, newComma, ok = r.span(); !ok {
		return h
	}
	// GNU patch reads the lines of a range with a comma for every command.
	if string(command) == "a" && !oldComma {
		h.oldCount = 0
	}
	if string(command) == "d" && !newComma {
		h.newCount = 0
	}
	// next returns the next line, which starts with mark.
	next := func() ([]byte, bool) {
		last := in.lineNo()
		l, ok := in.next(h)
		if !ok {
			h.fatal = fmt.Sprintf("unexpected end of file in patch at line %d", last)
			return nil, false
		}
		return l, true
	}
	side := func(count int, mark, kind byte) ([]line, bool) {
		var out []line
		for len(out) < count {
			l, ok := next()
			if !ok {
				return nil, false
			}
			if l[0] != mark || l[1] != ' ' && l[1] != '\t' {
				h.fatal = fmt.Sprintf("'%c' followed by space or tab expected at line %d of patch", mark, in.lineNo())
				return nil, false
			}
			out = append(out, line{kind, l[2:]})
			if len(out) == count && in.noNewline() {
				cut(out)
			}
		}
		return out, true
	}
	if h.old, ok = side(h.oldCount, '<', '-'); !ok {
		return h
	}
	if string(command) == "c" {
		l, ok := next()
		if !ok {
			return h
		}
		if l[0] != '-' {
			h.fatal = fmt.Sprintf("'---' expected at line %d of patch", in.lineNo())
			return h
		}
	}
	h.new, _ = side(h.newCount, '>', '+')
	return h
}
