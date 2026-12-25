package patch

import (
	"bytes"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"
)

// input holds the lines of a patch, each with its newline, and reads them
// in order.
type input struct {
	lines [][]byte
	// pos is the index of the next line to read.
	pos int
	// stripCR is true after the applet starts to remove the CR before each
	// LF of the patch.
	stripCR bool
	// uncounted is the number of lines "\ No newline at end of file" that
	// follow a line of a hunk. GNU patch does not count them in the numbers
	// of its messages.
	uncounted int
	// short is true after a line without a newline at the end of the patch
	// was read into a hunk.
	short bool
}

// newInput splits data into lines.
func newInput(data []byte) *input {
	in := &input{}
	for len(data) > 0 {
		i := bytes.IndexByte(data, '\n')
		if i < 0 {
			in.lines = append(in.lines, data)
			break
		}
		in.lines = append(in.lines, data[:i+1])
		data = data[i+1:]
	}
	return in
}

// strip removes the CR before the LF of each line from the line from on.
func (in *input) strip(from int) {
	in.stripCR = true
	for i := from; i < len(in.lines); i++ {
		if l := in.lines[i]; bytes.HasSuffix(l, []byte("\r\n")) {
			in.lines[i] = append(l[:len(l)-2:len(l)-2], '\n')
		}
	}
}

// line is a line of a hunk: kind is ' ' for a line of context, '-' for a
// line that goes and '+' for a line that comes. text holds the line with
// its newline, which it lacks at the end of a file without one.
type line struct {
	kind byte
	text []byte
}

// hunk is a hunk of a unified diff.
type hunk struct {
	// oldStart and oldCount are the range of the old file, as the header
	// gives them, and newStart and newCount the range of the new file.
	oldStart, oldCount, newStart, newCount int
	// rest is the header after its second "@@", with the newline.
	rest  []byte
	lines []line
	// notes holds the messages that reading the hunk gave, and fatal the
	// error that ends the run, or "".
	notes []string
	fatal string
}

// first returns the number of the first line of the old file that the
// hunk covers. An empty range names the line after which it adds lines.
func (h *hunk) first() int {
	if h.oldCount == 0 {
		return h.oldStart + 1
	}
	return h.oldStart
}

// old returns the lines of the old file, and new the lines of the new one.
func (h *hunk) old() [][]byte { return h.side('-') }
func (h *hunk) new() [][]byte { return h.side('+') }

// side returns the lines of the context and of the kind kind.
func (h *hunk) side(kind byte) [][]byte {
	var out [][]byte
	for _, l := range h.lines {
		if l.kind == ' ' || l.kind == kind {
			out = append(out, l.text)
		}
	}
	return out
}

// changes returns the number of lines that go or come.
func (h *hunk) changes() int {
	n := 0
	for _, l := range h.lines {
		if l.kind != ' ' {
			n++
		}
	}
	return n
}

// context returns the number of lines of context before the first change
// and after the last one.
func (h *hunk) context() (prefix, suffix int) {
	for _, l := range h.lines {
		if l.kind != ' ' {
			break
		}
		prefix++
	}
	if prefix == len(h.lines) {
		return prefix, 0
	}
	for i := len(h.lines) - 1; i >= 0 && h.lines[i].kind == ' '; i-- {
		suffix++
	}
	return prefix, suffix
}

// reverse returns the hunk that undoes h. In each run of changes, the lines
// that go come first, as in a hunk of diff.
func (h *hunk) reverse() *hunk {
	r := *h
	r.oldStart, r.oldCount, r.newStart, r.newCount = h.newStart, h.newCount, h.oldStart, h.oldCount
	r.lines = make([]line, 0, len(h.lines))
	for i := 0; i < len(h.lines); {
		if h.lines[i].kind == ' ' {
			r.lines = append(r.lines, h.lines[i])
			i++
			continue
		}
		j := i
		for j < len(h.lines) && h.lines[j].kind != ' ' {
			j++
		}
		for _, k := range []byte{'+', '-'} {
			for _, l := range h.lines[i:j] {
				if l.kind == k {
					r.lines = append(r.lines, line{kind: '-' + '+' - k, text: l.text})
				}
			}
		}
		i = j
	}
	return &r
}

// header is the two lines of names before the hunks of a file.
type header struct {
	// oldName and newName are the names as the patch gives them, and
	// oldRest and newRest what follows each name on its line, with the
	// newline.
	oldName, newName string
	oldRest, newRest string
	// oldNull and newNull are true for /dev/null, or a time of the epoch,
	// which diff -N writes for a file that is missing.
	oldNull, newNull bool
	// lead holds the lines before the hunks, from the end of the last file
	// on, and hunkLine is the number of the line of the first hunk.
	lead     [][]byte
	hunkLine int
	// mode is the mode of "new file mode" of git, or 0.
	mode uint32
}

// unsupported is a fatal error of a patch in a format that the applet does
// not read.
func unsupported(what string) string {
	return "this patch reads only unified diffs, and the input holds " + what
}

// nextHeader finds the next file of the patch. It returns nil at the end of
// the patch, and the text of a fatal error for a format that the applet
// does not read.
func (in *input) nextHeader(stripMessage func()) (*header, string) {
	start := in.pos
	var mode uint32
	for i := in.pos; i < len(in.lines); i++ {
		l := in.lines[i]
		switch {
		case bytes.HasPrefix(l, []byte("--- ")) && i+2 < len(in.lines) &&
			bytes.HasPrefix(in.lines[i+1], []byte("+++ ")) && bytes.HasPrefix(in.lines[i+2], []byte("@@ -")):
			if !in.stripCR && bytes.HasSuffix(in.lines[i+1], []byte("\r\n")) {
				stripMessage()
				in.strip(i)
			}
			h := &header{mode: mode, hunkLine: i + 3 - in.uncounted}
			h.oldName, h.oldRest = parseName(in.lines[i][4:])
			h.newName, h.newRest = parseName(in.lines[i+1][4:])
			h.oldNull = isNull(h.oldName, h.oldRest)
			h.newNull = isNull(h.newName, h.newRest)
			h.lead = in.lines[start : i+2]
			in.pos = i + 2
			return h, ""
		case bytes.HasPrefix(l, []byte("*** ")) && i+2 < len(in.lines) &&
			bytes.HasPrefix(in.lines[i+1], []byte("--- ")) && bytes.HasPrefix(in.lines[i+2], []byte("***************")):
			return nil, unsupported("a context diff")
		case isNormal(l) && i+1 < len(in.lines) &&
			(bytes.HasPrefix(in.lines[i+1], []byte("< ")) || bytes.HasPrefix(in.lines[i+1], []byte("> "))):
			return nil, unsupported("a normal diff")
		case bytes.HasPrefix(l, []byte("diff --git ")):
			mode = 0
		case bytes.HasPrefix(l, []byte("new file mode ")):
			if n, err := strconv.ParseUint(strings.TrimSpace(string(l[14:])), 8, 32); err == nil {
				if n&0o170000 != 0o100000 {
					return nil, unsupported("an extended header of git: " + strings.TrimRight(string(l), "\r\n"))
				}
				mode = uint32(n)
			}
		case gitHeader(l):
			return nil, unsupported("an extended header of git: " + strings.TrimRight(string(l), "\r\n"))
		}
	}
	in.pos = len(in.lines)
	return nil, ""
}

// gitHeader reports whether l is a line of an extended header of git that
// the applet does not read, such as a rename or a binary file.
func gitHeader(l []byte) bool {
	for _, p := range []string{
		"rename from ", "rename to ", "copy from ", "copy to ", "old mode ", "new mode ",
		"GIT binary patch", "Binary files ",
	} {
		if bytes.HasPrefix(l, []byte(p)) {
			return true
		}
	}
	return false
}

// isNormal reports whether l is a command of a normal diff, such as
// "3,4c5".
func isNormal(l []byte) bool {
	s := strings.TrimRight(string(l), "\r\n")
	i := 0
	digits := func() bool {
		j := i
		for i < len(s) && s[i] >= '0' && s[i] <= '9' {
			i++
		}
		return i > j
	}
	rng := func() bool {
		if !digits() {
			return false
		}
		if i < len(s) && s[i] == ',' {
			i++
			return digits()
		}
		return true
	}
	if !rng() || i >= len(s) || !strings.ContainsRune("acd", rune(s[i])) {
		return false
	}
	i++
	return rng() && i == len(s)
}

// parseName returns the name at the start of s, the rest of a line after
// "--- " or "+++ ", and what follows it. A name in double quotes holds the
// escapes of C. Otherwise the name ends at a tab when the line holds one,
// and at a space when it does not.
func parseName(s []byte) (string, string) {
	if len(s) > 0 && s[0] == '"' {
		if name, n, ok := unquote(s); ok {
			return name, string(s[n:])
		}
	}
	end := bytes.IndexByte(s, '\t')
	if end < 0 {
		end = bytes.IndexAny(s, " \r\n")
	}
	if end < 0 {
		end = len(s)
	}
	return string(s[:end]), string(s[end:])
}

// unquote reads the name in double quotes at the start of s. It returns
// the name, the length of the quoted text, and false when the quote does
// not end.
func unquote(s []byte) (string, int, bool) {
	var b []byte
	for i := 1; i < len(s); i++ {
		c := s[i]
		switch {
		case c == '"':
			return string(b), i + 1, true
		case c == '\n':
			return "", 0, false
		case c != '\\' || i+1 == len(s):
			b = append(b, c)
			continue
		}
		i++
		c = s[i]
		switch c {
		case 'a':
			b = append(b, '\a')
		case 'b':
			b = append(b, '\b')
		case 'f':
			b = append(b, '\f')
		case 'n':
			b = append(b, '\n')
		case 'r':
			b = append(b, '\r')
		case 't':
			b = append(b, '\t')
		case 'v':
			b = append(b, '\v')
		case '0', '1', '2', '3', '4', '5', '6', '7':
			n := 0
			for k := 0; k < 3 && i < len(s) && s[i] >= '0' && s[i] <= '7'; k++ {
				n = n*8 + int(s[i]-'0')
				i++
			}
			i--
			b = append(b, byte(n))
		default:
			b = append(b, c)
		}
	}
	return "", 0, false
}

// isNull reports whether the name name with the rest rest of its line
// stands for a missing file: /dev/null, or any name with a time of the
// epoch, as diff -N writes it.
func isNull(name, rest string) bool {
	if name == "/dev/null" {
		return true
	}
	if !strings.HasPrefix(rest, "\t") {
		return false
	}
	s := strings.TrimRight(rest[1:], " \r\n")
	for _, layout := range []string{"2006-01-02 15:04:05.999999999 -0700", "2006-01-02 15:04:05 -0700"} {
		if t, err := time.Parse(layout, s); err == nil {
			return t.Unix() == 0
		}
	}
	return false
}

// parseHunk reads the hunk whose header is the next line. It returns nil
// when the next line is not the header of a hunk.
func (in *input) parseHunk() *hunk {
	if in.pos >= len(in.lines) || !bytes.HasPrefix(in.lines[in.pos], []byte("@@ -")) {
		return nil
	}
	h := &hunk{}
	hl := in.lines[in.pos]
	in.pos++
	lineNo := in.pos - in.uncounted
	malformed := func(n int, l []byte) {
		h.fatal = fmt.Sprintf("malformed patch at line %d: %s", n, l)
	}
	s := hl[4:]
	num := func() (int, bool) {
		i := 0
		for i < len(s) && s[i] >= '0' && s[i] <= '9' {
			i++
		}
		if i == 0 {
			return 0, false
		}
		n, err := strconv.Atoi(string(s[:i]))
		s = s[i:]
		return n, err == nil
	}
	rng := func() (int, int, bool) {
		start, ok := num()
		if !ok {
			h.fatal = fmt.Sprintf("missing line number at line %d: %s", lineNo, hl)
			return 0, 0, false
		}
		count := 1
		if len(s) > 0 && s[0] == ',' {
			s = s[1:]
			if count, ok = num(); !ok {
				malformed(lineNo, hl)
				return 0, 0, false
			}
		}
		return start, count, true
	}
	var ok bool
	if h.oldStart, h.oldCount, ok = rng(); !ok {
		return h
	}
	if !bytes.HasPrefix(s, []byte(" +")) {
		malformed(lineNo, hl)
		return h
	}
	s = s[2:]
	if h.newStart, h.newCount, ok = rng(); !ok {
		return h
	}
	if !bytes.HasPrefix(s, []byte(" @@")) {
		malformed(lineNo, hl)
		return h
	}
	h.rest = s[3:]
	if h.oldCount > math.MaxInt-2-h.newCount {
		malformed(lineNo, hl)
		return h
	}
	if h.oldCount == 0 && h.newCount == 0 {
		// GNU patch names the header that it makes for the new file.
		malformed(lineNo, fmt.Appendf(nil, "--- %d,%d ----\n", uint(h.newStart)+1, h.newStart))
		return h
	}
	oldN, newN := 0, 0
	last := lineNo
	for oldN < h.oldCount || newN < h.newCount {
		var l []byte
		if in.pos < len(in.lines) {
			l = in.lines[in.pos]
			in.pos++
			last = in.pos - in.uncounted
			if l[len(l)-1] != '\n' && !in.short {
				in.short = true
				h.notes = append(h.notes, "patch unexpectedly ends in middle of line\n")
			}
		} else if h.newCount-newN > 3 {
			// The counts can be of any size, so the applet must not
			// add a line for each one.
			h.fatal = "unexpected end of file in patch"
			return h
		} else {
			// A mailer can drop the empty lines at the end of a
			// message, so the hunk ends in empty lines of context.
			l = []byte(" \n")
		}
		kind, text := l[0], l[1:]
		if kind == '\n' {
			kind, text = ' ', l
		}
		switch {
		case kind == ' ' && oldN < h.oldCount && newN < h.newCount:
			oldN++
			newN++
		case kind == '-' && oldN < h.oldCount:
			oldN++
		case kind == '+' && newN < h.newCount:
			newN++
		default:
			malformed(last, l)
			return h
		}
		h.lines = append(h.lines, line{kind: kind, text: text})
		if in.pos < len(in.lines) && in.lines[in.pos][0] == '\\' {
			h.noNewline()
			in.pos++
			in.uncounted++
		}
		if oldN == h.oldCount && newN == h.newCount && h.changes() == 0 {
			malformed(last, l)
			return h
		}
	}
	return h
}

// noNewline removes the newline of the last line of the hunk, after the
// line "\ No newline at end of file".
func (h *hunk) noNewline() {
	l := &h.lines[len(h.lines)-1]
	l.text = bytes.TrimSuffix(l.text, []byte("\n"))
}
