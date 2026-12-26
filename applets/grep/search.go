package grep

import (
	"bufio"
	"bytes"
	"context"
	"io"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/regex"
)

// chunkSize is the size of one read. A NUL byte in a read makes the rest of
// the file binary, and the lines that the read holds too.
const chunkSize = 96 * 1024

// searcher searches the files of one run of grep.
type searcher struct {
	ctx  context.Context
	inv  *applet.Invocation
	o    *options
	re   *regex.Regexp
	out  *bufio.Writer
	utf8 bool
	eol  byte
	// withName is true when the lines carry the name of their file.
	withName bool
	colors   *colors

	// matched is true after a selected line, and trouble after an error.
	matched, trouble bool
	// quit ends the run, for -q.
	quit bool
	// printed is true after any line, for the separator of groups.
	printed  bool
	writeErr error
}

// colors holds the SGR sequences of --color, from GREP_COLORS.
type colors struct {
	selMatch, cxMatch  string
	selLine, cxLine    string
	file, line, offset string
	sep                string
	noErase            bool
}

// setColors reads GREP_COLORS when the output is colored.
func (s *searcher) setColors() {
	on := s.o.color == "always"
	if s.o.color == "auto" {
		// An empty TERM colors, and only an unset TERM or dumb does not.
		term, set := s.inv.Env.Lookup("TERM")
		on = s.inv.IsTerminal(1) && set && term != "dumb"
	}
	if !on {
		return
	}
	c := &colors{selMatch: "01;31", cxMatch: "01;31", file: "35", line: "32", offset: "32", sep: "36"}
	reverse, msSet, mcSet := false, false, false
	// An item that sets a value needs a '='. A value holds only digits and
	// ';'. A bad value, or a '=' after an empty name, ends the reading of
	// GREP_COLORS, and keeps the items before it.
	for _, item := range strings.Split(s.inv.Env.Get("GREP_COLORS"), ":") {
		key, val, hasVal := strings.Cut(item, "=")
		if hasVal && (key == "" || strings.Trim(val, "0123456789;") != "") {
			break
		}
		if !hasVal && key != "rv" && key != "ne" {
			continue
		}
		switch key {
		case "mt":
			c.selMatch, c.cxMatch = val, val
			msSet, mcSet = true, true
		case "ms":
			c.selMatch, msSet = val, true
		case "mc":
			c.cxMatch, mcSet = val, true
		case "sl":
			c.selLine = val
		case "cx":
			c.cxLine = val
		case "fn":
			c.file = val
		case "ln":
			c.line = val
		case "bn":
			c.offset = val
		case "se":
			c.sep = val
		case "rv":
			reverse = true
		case "ne":
			c.noErase = true
		}
	}
	// GREP_COLOR gives the colors of matches that GREP_COLORS does not
	// give, with a warning. A value with a byte other than a digit or ';'
	// is ignored without a warning.
	if v := s.inv.Env.Get("GREP_COLOR"); v != "" && strings.Trim(v, "0123456789;") == "" && (!msSet || !mcSet) {
		s.inv.Errorf("warning: GREP_COLOR='%s' is deprecated; use GREP_COLORS='mt=%s'", v, v)
		if !msSet {
			c.selMatch = v
		}
		if !mcSet {
			c.cxMatch = v
		}
	}
	if reverse && s.o.invert {
		c.selLine, c.cxLine = c.cxLine, c.selLine
	}
	s.colors = c
}

// paint writes text in the color sgr, or as it is without colors.
func (s *searcher) paint(sgr, text string) {
	if s.colors == nil || sgr == "" {
		s.out.WriteString(text)
		return
	}
	s.start(sgr)
	s.out.WriteString(text)
	s.end()
}

// start writes the start of the color sgr.
func (s *searcher) start(sgr string) {
	s.out.WriteString("\033[" + sgr + "m")
	if !s.colors.noErase {
		s.out.WriteString("\033[K")
	}
}

// end writes the end of a color.
func (s *searcher) end() {
	s.out.WriteString("\033[m")
	if !s.colors.noErase {
		s.out.WriteString("\033[K")
	}
}

// color returns the color named by f, or "" without colors.
func (s *searcher) color(f func(*colors) string) string {
	if s.colors == nil {
		return ""
	}
	return f(s.colors)
}

// heldLine is a line kept for the context before a selected line.
type heldLine struct {
	text   []byte
	number int64
	offset int64
}

// fileSearch is the search of one file.
type fileSearch struct {
	*searcher
	name string
	// width is the width of the numbers for -T.
	width int
	// count is the number of selected lines.
	count int64
	// last is the number of the last line of a group, or -1. It starts at
	// -1 in each file, so that a group at the start of a file gets a
	// separator after the groups of the files before it. A line that grep
	// leaves out, because it is not valid text, does not count.
	last int64
	// afterLeft counts the lines of context still to write.
	afterLeft int
	held      []heldLine
	// binary is true after a NUL byte. suppressed is true when grep left
	// out a line, which it then reports.
	binary, suppressed bool
	// stop ends the search of the file.
	stop bool
}

// search searches the reader r of the file name. size is the size of a
// regular file, or -1.
func (s *searcher) search(name string, r io.Reader, size int64) {
	fsrch := &fileSearch{searcher: s, name: name, width: 19, last: -1}
	if size >= 0 {
		if s.o.lineNumber {
			size++
		}
		fsrch.width = len(strconv.FormatInt(size, 10))
	}
	err := fsrch.read(r)
	if err != nil && s.writeErr == nil {
		s.fileError(name, err)
	}
	if s.writeErr != nil || s.quit {
		return
	}
	o := s.o
	switch {
	case o.quiet:
	case o.list == listMatching && fsrch.count > 0, o.list == listNonMatching && fsrch.count == 0:
		s.paint(s.color(func(c *colors) string { return c.file }), name)
		if o.null {
			s.out.WriteByte(0)
		} else {
			s.out.WriteByte('\n')
		}
	case o.list != listNone:
	case o.count:
		if s.withName {
			s.paint(s.color(func(c *colors) string { return c.file }), name)
			if o.null {
				s.out.WriteByte(0)
			} else {
				s.paint(s.color(func(c *colors) string { return c.sep }), ":")
			}
		}
		s.out.WriteString(strconv.FormatInt(fsrch.count, 10))
		s.out.WriteByte('\n')
	}
	if fsrch.suppressed && o.binaryFiles != binaryWithoutMatch {
		if err := s.out.Flush(); err != nil {
			s.writeErr = err
			return
		}
		s.inv.Errorf("%s: binary file matches", name)
	}
}

// read reads the lines of r and handles each.
func (f *fileSearch) read(r io.Reader) error {
	o := f.o
	detect := o.binaryFiles != binaryText && !o.nullData
	buf := make([]byte, 0, chunkSize)
	// pos is the start of the next line in buf.
	pos := 0
	var number, offset int64
	eof := false
	for !f.stop && !f.quit && f.writeErr == nil {
		if err := f.ctx.Err(); err != nil {
			return nil
		}
		// Find the end of the next line in buf, or read more.
		end := f.lineEnd(buf[pos:])
		if end < 0 && !eof {
			buf = buf[:copy(buf, buf[pos:])]
			pos = 0
			if len(buf) == cap(buf) {
				grown := make([]byte, len(buf), 2*cap(buf))
				copy(grown, buf)
				buf = grown
			}
			n, err := r.Read(buf[len(buf):cap(buf)])
			if detect && !f.binary && bytes.IndexByte(buf[len(buf):len(buf)+n], 0) >= 0 {
				f.binary = true
				if o.binaryFiles == binaryWithoutMatch {
					return nil
				}
			}
			buf = buf[:len(buf)+n]
			if err == io.EOF {
				eof = true
			} else if err != nil {
				return err
			}
			continue
		}
		if end < 0 {
			if pos == len(buf) {
				break
			}
			end = len(buf) - pos
		}
		number++
		f.handle(buf[pos:pos+end], number, offset)
		next := min(pos+end+1, len(buf))
		offset += int64(next - pos)
		pos = next
	}
	return nil
}

// lineEnd returns the index of the end of the first line of buf, or -1.
func (f *fileSearch) lineEnd(buf []byte) int {
	i := bytes.IndexByte(buf, f.eol)
	if f.binary && f.eol != 0 {
		if j := bytes.IndexByte(buf, 0); j >= 0 && (i < 0 || j < i) {
			i = j
		}
	}
	return i
}

// handle handles one line.
func (f *fileSearch) handle(line []byte, number, offset int64) {
	o := f.o
	done := o.maxCount >= 0 && f.count >= o.maxCount
	if done {
		// After the last selected line, only the context after it is left.
		if f.afterLeft > 0 {
			f.afterLeft--
			f.write(line, number, offset, false)
			if f.afterLeft == 0 {
				f.stop = true
			}
			return
		}
		f.stop = true
		return
	}
	match, err := f.re.MatchBytes(line)
	if err != nil {
		f.searchError(err)
		return
	}
	selected := match != o.invert
	if !selected {
		if f.afterLeft > 0 {
			f.afterLeft--
			f.write(line, number, offset, false)
			return
		}
		f.hold(line, number, offset)
		return
	}
	f.count++
	f.matched = true
	switch {
	case o.quiet:
		f.quit = true
		return
	case o.list != listNone:
		if o.maxCount >= 0 && f.binary {
			// GNU grep says that a file is binary for -l and -L with -m.
			f.suppressed = true
		}
		f.stop = true
		return
	case o.count:
		if o.maxCount >= 0 && f.count >= o.maxCount {
			f.stop = true
		}
		return
	}
	first := number
	if len(f.held) > 0 {
		first = f.held[0].number
	}
	if o.grouped && f.printed && f.last != first-1 && !o.noGroupSep && !f.binary {
		f.paint(f.color(func(c *colors) string { return c.sep }), o.groupSep)
		f.out.WriteByte('\n')
	}
	f.printed = true
	for _, h := range f.held {
		f.write(h.text, h.number, h.offset, false)
	}
	f.held = f.held[:0]
	f.write(line, number, offset, true)
	if f.last == number {
		f.afterLeft = o.after
	} else {
		// The line is left out, and it has no context after it. It is
		// itself the context of a line that follows.
		f.afterLeft = 0
		f.hold(line, number, offset)
	}
	if o.maxCount >= 0 && f.count >= o.maxCount && f.afterLeft == 0 {
		f.stop = true
	}
}

// hold keeps a line for the context before a selected line.
func (f *fileSearch) hold(line []byte, number, offset int64) {
	if f.o.before <= 0 || !f.writesLines() {
		return
	}
	if len(f.held) == f.o.before {
		f.held = f.held[1:]
	}
	f.held = append(f.held, heldLine{text: bytes.Clone(line), number: number, offset: offset})
}

// writesLines reports whether grep writes lines, and not only counts or
// names.
func (f *fileSearch) writesLines() bool {
	return !f.o.quiet && f.o.list == listNone && !f.o.count
}

// write writes a selected line or a line of context.
func (f *fileSearch) write(line []byte, number, offset int64, selected bool) {
	if f.writeErr != nil || f.stop {
		return
	}
	o := f.o
	if f.binary {
		// grep writes nothing after a NUL byte.
		f.suppressed = true
		f.stop = true
		return
	}
	if f.utf8 && o.binaryFiles != binaryText && !o.only && !utf8.Valid(line) {
		f.suppressed = true
		return
	}
	f.last = number
	if o.only && selected == o.invert {
		// -o writes the matches, and with -v they are in the context.
		return
	}
	sep := "-"
	if selected {
		sep = ":"
	}
	text := string(line)
	if o.only {
		matchColor := f.color(func(c *colors) string { return c.selMatch })
		if !selected {
			matchColor = f.color(func(c *colors) string { return c.cxMatch })
		}
		matches, err := f.re.FindAll(text, -1)
		if err != nil {
			f.searchError(err)
			return
		}
		for _, m := range matches {
			if m[1] == m[0] {
				continue
			}
			match := text[m[0]:m[1]]
			if f.utf8 && o.binaryFiles != binaryText && !utf8.ValidString(match) {
				f.suppressed = true
				continue
			}
			f.prefix(number, offset+int64(m[0]), sep)
			f.paint(matchColor, match)
			f.endLine()
		}
		return
	}
	matches, matchColor := [][]int(nil), f.matchColor(selected)
	if matchColor != "" {
		var err error
		if matches, err = f.re.FindAll(text, -1); err != nil {
			f.searchError(err)
			return
		}
	}
	f.prefix(number, offset, sep)
	f.body(text, selected, matches, matchColor)
	f.endLine()
}

// searchError writes the error of a search that did not end. It ends grep, so
// that no line that grep did not decide counts as one without a match.
func (f *fileSearch) searchError(err error) {
	if ferr := f.out.Flush(); ferr != nil {
		f.writeErr = ferr
	}
	f.trouble = true
	f.stop, f.quit = true, true
	f.inv.Errorf("%s: %s", f.name, err)
}

// endLine ends a line of output, and flushes it for --line-buffered. A
// failed write ends the search.
func (f *fileSearch) endLine() {
	err := f.out.WriteByte(f.eol)
	if err == nil && f.o.lineBuf {
		err = f.out.Flush()
	}
	if err != nil {
		f.writeErr = err
		f.stop = true
	}
}

// prefix writes the name, the number and the offset before a line.
func (f *fileSearch) prefix(number, offset int64, sep string) {
	o := f.o
	sepColor := f.color(func(c *colors) string { return c.sep })
	if f.withName {
		f.paint(f.color(func(c *colors) string { return c.file }), f.name)
		if o.null {
			f.out.WriteByte(0)
		} else {
			f.paint(sepColor, sep)
		}
	}
	if o.lineNumber {
		f.paint(f.color(func(c *colors) string { return c.line }), f.pad(number))
		f.paint(sepColor, sep)
	}
	if o.byteOffset {
		f.paint(f.color(func(c *colors) string { return c.offset }), f.pad(offset))
		f.paint(sepColor, sep)
	}
	if o.initialTab && (f.withName || o.lineNumber || o.byteOffset) {
		f.out.WriteByte('\t')
	}
}

// pad returns n, padded for -T.
func (f *fileSearch) pad(n int64) string {
	s := strconv.FormatInt(n, 10)
	if f.o.initialTab && len(s) < f.width {
		s = strings.Repeat(" ", f.width-len(s)) + s
	}
	return s
}

// matchColor returns the color of the matches in a line, or "" when they have
// none.
func (f *fileSearch) matchColor(selected bool) string {
	switch {
	case f.colors == nil:
	case selected && !f.o.invert:
		return f.colors.selMatch
	case !selected && f.o.invert:
		return f.colors.cxMatch
	}
	return ""
}

// body writes the text of a line, with its matches in the color matchColor.
func (f *fileSearch) body(text string, selected bool, matches [][]int, matchColor string) {
	if f.colors == nil {
		f.out.WriteString(text)
		return
	}
	lineColor := f.colors.cxLine
	if selected {
		lineColor = f.colors.selLine
	}
	active := lineColor != ""
	if active {
		f.start(lineColor)
	}
	pos := 0
	if matchColor != "" {
		for _, m := range matches {
			if m[1] == m[0] {
				continue
			}
			f.out.WriteString(text[pos:m[0]])
			f.start(matchColor)
			f.out.WriteString(text[m[0]:m[1]])
			f.end()
			pos = m[1]
			// The color of the line starts again only before more
			// text, as in GNU grep.
			active = lineColor != "" && pos < len(text)
			if active {
				f.start(lineColor)
			}
		}
	}
	f.out.WriteString(text[pos:])
	if active {
		f.end()
	}
}
