package infocmp

import (
	"fmt"
	"strings"

	"github.com/xo/terminfo"
)

// The versions of terminfo whose capabilities -R selects.
type version int

const (
	allCaps version = iota
	svr1
	hpux
	aix
	// bsd has the capabilities of the termcap of 4.4BSD.
	bsd
)

// versionOf returns the version with the name name. A name that is not known
// selects every capability.
func versionOf(name string) version {
	switch name {
	case "SVr1", "SVR1", "Ultrix":
		return svr1
	case "HP":
		return hpux
	case "AIX":
		return aix
	case "BSD":
		return bsd
	}
	return allCaps
}

// keep reports whether the version v has the standard or extended capability i
// of the kind k.
func (v version) keep(k kind, i int) bool {
	if v == allCaps {
		return true
	}
	if v == bsd {
		return inTermcap(k, i)
	}
	switch k {
	case boolean:
		return i <= terminfo.XonXoff
	case number:
		return i <= terminfo.WidthStatusLine || v == hpux && i <= terminfo.LabelWidth
	}
	switch {
	case i <= terminfo.PrtrNon:
		return true
	case v == svr1:
		return false
	case i >= terminfo.KeyF0 && i <= terminfo.KeyF9, i >= terminfo.KeyF11 && i <= terminfo.KeyF63:
		return true
	}
	return v == hpux && (i == terminfo.PlabNorm || i == terminfo.LabelOn || i == terminfo.LabelOff)
}

// format is how infocmp shows an entry.
type format struct {
	// names selects the names of the capabilities. With those of termcap, the
	// whole listing has the form of termcap.
	names form
	sort  int
	// strict writes the form of termcap that only 4.4BSD knows.
	strict bool
	// noLimit keeps an entry of termcap that is too long for old programs, and
	// noComments leaves out a string that termcap cannot express.
	noLimit, noComments bool
	// literal shows each capability, also one that is only for termcap.
	literal bool
	// fewEscapes writes a string as with the names of the variables of C, which
	// needs fewer escapes than the source form.
	fewEscapes bool
	// extended is true when the extended capabilities count.
	extended bool
	version  version
	// width is the longest line. 0 gives each capability a line of its own.
	width int
	// single puts the whole entry on one line.
	single bool
	// wrap splits a string that is longer than a line, and pretty splits a
	// string at its conditions.
	wrap, pretty bool
	// numbers is 1 to write %'c' for a number, and -1 to write %{n} for a
	// character.
	numbers int
}

// hidden reports whether the capability name is only for termcap, so that a
// listing leaves it out.
func (f *format) hidden(name string) bool {
	return !f.extended && !f.literal && f.names != termcapNames && f.sort != sortLong && strings.HasPrefix(name, "OT")
}

// expand returns the string s in the source form.
func (f *format) expand(s string) string {
	return expand(s, f.names == terminfoNames && !f.fewEscapes, f.numbers)
}

// indent is the column where the lines of capabilities start.
const indent = 8

// minWrap is the shortest line of a string that wrap splits.
const minWrap = 32

// builder collects the text of an entry.
type builder struct {
	*format
	b []byte
	// column is the current column, and old is the column before the last end
	// of a line.
	column, old int
	// split is true when the last capability had to be split.
	split bool
	// inString is true while addSplit splits a string.
	inString bool
}

// separator returns the text between two capabilities.
func (b *builder) separator() string {
	if b.names == termcapNames {
		return ":"
	}
	if b.width > 0 && !b.single {
		return ", "
	}
	return ","
}

// trailer returns the end of a line, with the start of the next one.
func (b *builder) trailer() string {
	switch {
	case b.names != termcapNames:
		return "\n\t"
	case b.inString:
		return "\\\n\t "
	}
	return "\\\n\t:"
}

// newline ends the line.
func (b *builder) newline() {
	b.old = b.column
	b.trim()
	b.b = append(b.b, b.trailer()...)
	b.column = indent
}

// trim removes the spaces at the end of the text.
func (b *builder) trim() {
	for len(b.b) > 0 && b.b[len(b.b)-1] == ' ' {
		b.b = b.b[:len(b.b)-1]
	}
}

// part says which part of a capability a text is.
type part int

const (
	firstPart part = 1 << iota
	lastPart
	// commentPart is a part of a capability that termcap cannot express.
	commentPart
)

// add adds the capability src.
func (b *builder) add(src string) { b.addPart(src, len(src), firstPart|lastPart) }

// addPart adds the part src of a capability. need is the length of the rest of
// the capability, with src.
func (b *builder) addPart(src string, need int, p part) {
	want := len(b.separator()) + need
	b.split = b.width <= 0
	if p&firstPart != 0 && b.column > indent && b.column+want > b.width {
		b.newline()
	}
	if p&(lastPart|commentPart) == lastPart && b.wrap && b.column+want > b.width {
		b.addSplit(src, p&firstPart != 0)
		return
	}
	b.b = append(b.b, src...)
	if p&lastPart != 0 {
		b.b = append(b.b, b.separator()...)
	}
	b.column += len(src)
}

// addSplit adds src, which is longer than a line, on more than one line. whole
// is true for a whole capability, and false for a value whose name is there.
func (b *builder) addSplit(src string, whole bool) {
	used := max(b.width, minWrap)
	// A space at the end of a line has no clear meaning.
	fill := strings.ReplaceAll(src, " ", `\s`)
	gaps := len(b.separator())
	base, taken := 0, 0
	b.inString = true
	if i := strings.IndexByte(fill, '='); i >= 0 && b.names != termcapNames {
		base = min(i+1, 8)
	} else if b.column > 8 {
		base = min(b.column-8, 8)
	}
	align := strings.Repeat(" ", base)
	if b.names == termcapNames && !whole {
		taken = 3
	}
	step, need := 0, len(fill)
	// A string that is split at its conditions stays as it is.
	if !b.pretty || !strings.Contains(fill, "\n") {
		for b.column+need+gaps > used {
			size := used - taken
			if step > 0 {
				b.b = append(b.b, align...)
				size -= base
			}
			size = min(size, len(fill)-step)
			size = b.splitAt(fill[step:], size, step > 0 && fill[step-1] == '\\')
			if size <= 0 {
				break
			}
			b.b = append(b.b, fill[step:step+size]...)
			step += size
			need -= size
			if need > 0 {
				b.newline()
				b.split, taken = true, 0
			}
		}
	}
	if need > 0 {
		if step > 0 {
			b.b = append(b.b, align...)
		}
		b.b = append(b.b, fill[step:]...)
	}
	b.b = append(b.b, b.separator()...)
	b.inString = false
	b.newline()
}

// splitAt returns the best place at or before size to split s, so that it cuts
// no sequence of a backslash and no operator of a "%". escaped is true when a
// backslash comes before s.
func (b *builder) splitAt(s string, size int, escaped bool) int {
	mark := size
	for n := size - 1; n > 0; n-- {
		c := s[n]
		if c == '\\' {
			if s[n-1] == c {
				n--
			}
			mark = n
			break
		}
		if !alnum(c) {
			break
		}
	}
	if mark < size {
		return mark
	}
	for n := size - 1; n > 0; n-- {
		if s[n] == '%' {
			if n+b.operator(s, n, escaped) > size {
				return n
			}
			break
		}
	}
	return size
}

// operator returns the length of the operator at the "%" at s[i].
func (b *builder) operator(s string, i int, escaped bool) int {
	if i > 0 && s[i-1] == '\\' || i == 0 && escaped {
		return 0
	}
	rest := s[i+1:]
	switch {
	case rest == "":
		return 2
	case b.names == termcapNames:
		// "%>" has two characters after it, and "%+" has one.
		return 2 + 2*strings.Count(rest[:1], ">") + strings.Count(rest[:1], "+")
	case rest[0] == '\'':
		return 4
	case rest[0] == '{':
		if end := strings.IndexByte(rest, '}'); end >= 0 {
			return end + 2
		}
		return 1
	case strings.IndexByte("pPg", rest[0]) >= 0:
		return 3
	}
	return 2
}

// alnum reports whether c is a letter or a digit of ASCII.
func alnum(c byte) bool {
	return c >= '0' && c <= '9' || c|0x20 >= 'a' && c|0x20 <= 'z'
}

// nearPower reports whether a listing shows the number n in the base 16. It does so
// for a large number that is close to a power of two.
func nearPower(n int) bool {
	if n <= 255 {
		return false
	}
	for bit := 8; bit < 63; bit++ {
		if p := 1 << bit; p-16 <= n && n < p+16 {
			return true
		}
	}
	return false
}

// predicate reports whether an entry shows the capability i of the kind k. on
// is false for a flag that it shows as cancelled.
type predicate func(k kind, i int) (show, on bool)

// itself is the predicate of the whole entry e.
func (e *entry) itself(k kind, i int) (show, on bool) {
	switch k {
	case boolean:
		return e.bools[i] != 0 && e.bools[i] != absent, e.bools[i] > 0
	case number:
		return e.nums[i] != absent, true
	default:
		return e.strs[i].state != absent, true
	}
}

// build returns the text of the entry e. noComments leaves out a string that
// termcap cannot express.
func (f *format) build(e *entry, pred predicate, noComments bool) *builder {
	b := &builder{format: f}
	names := e.names
	if f.names == termcapNames {
		// A colon ends the names in termcap.
		names = strings.ReplaceAll(names, ":", "=")
		e.dropResets()
	}
	b.b = append(append(b.b, names...), b.separator()...)
	b.column = len(b.b)
	if !b.single {
		b.newline()
	}
	added := false
	for _, k := range []kind{boolean, number, text} {
		if k != boolean && b.column != indent && !b.single {
			b.newline()
		}
		for _, i := range e.order(k, f.sort) {
			name := e.name(k, i, f.names)
			if !f.version.keep(k, i) || f.hidden(name) {
				continue
			}
			if k == text && f.names == termcapNames {
				if b.addTermcap(e, i, name, pred, noComments) {
					added = true
				}
				continue
			}
			if show, on := pred(k, i); show {
				added = true
				b.add(f.capability(e, k, i, name, on))
			}
		}
	}
	for _, s := range f.extra(e) {
		added = true
		b.add(s)
	}
	if end := b.trailer(); added && !(b.wrap && b.split) && strings.HasSuffix(string(b.b), end) {
		b.b = append(b.b[:len(b.b)-len(end)], ' ')
		b.column = b.old
	}
	return b
}

// maxAlias is the longest name that "use=" shows.
const maxAlias = 32

// capability returns the capability i of the kind k in the source form.
func (f *format) capability(e *entry, k kind, i int, name string, on bool) string {
	switch {
	case k == boolean && on:
		return name
	case k == number && e.nums[i] >= 0 && f.names != termcapNames && nearPower(e.nums[i]):
		return fmt.Sprintf("%s#%#x", name, e.nums[i])
	case k == number && e.nums[i] >= 0:
		return fmt.Sprintf("%s#%d", name, e.nums[i])
	case k == text && e.strs[i].ok():
		s := f.expand(e.strs[i].s)
		if f.pretty && f.names != termcapNames {
			c := &conditions{b: []byte(name + "=")}
			c.format(s, 1)
			return string(c.b)
		}
		return name + "=" + s
	}
	return name + "@"
}

// extra returns the capabilities that only the versions of HP and AIX have.
func (f *format) extra(e *entry) []string {
	var list []string
	switch f.version {
	case hpux:
		for i := range e.strs[:terminfo.CapCountString] {
			name := terminfo.StringCapNameShort(i)
			if (name == "meml" || name == "memu") && e.strs[i].ok() {
				list = append(list, name+"="+f.expand(e.strs[i].s))
			}
		}
	case aix:
		acs := e.strs[terminfo.AcsChars]
		if !acs.ok() {
			break
		}
		var box []byte
		for _, c := range []byte("lqkxjmwuvtn") {
			i := strings.IndexByte(acs.s, c)
			if i < 0 || i+1 == len(acs.s) {
				return list
			}
			box = append(box, acs.s[i+1])
		}
		list = append(list, "box1="+f.expand(string(box)))
	}
	return list
}

// result returns the text without the spaces after the last capability.
func (b *builder) result() string {
	text := b.b
	n := len(text)
	termcap := b.names == termcapNames
	delim := b.separator()[0]
loop:
	for i := len(text) - 1; i > 0; i-- {
		switch c := text[i]; {
		case c == '\n':
		case c == ' ' || c >= '\t' && c <= '\r', termcap && c == '\\':
			n = i
		case c == delim && text[i-1] != '\\':
			n = i + 1
		default:
			break loop
		}
	}
	return string(text[:n])
}

// oneToOne reports whether the map acs of the characters for lines gives each
// one itself, as the VT100 does.
func oneToOne(acs string) bool {
	for i := 0; i+1 < len(acs); i += 2 {
		if strings.IndexByte("lmkjtuvwqxn", acs[i]) >= 0 && acs[i] != acs[i+1] {
			return false
		}
	}
	return true
}

// dump returns the listing of the entry e, which it can change. uses holds the
// names of the entries that it uses. comments come before the listing, and say
// what it leaves out. warning is a message about an entry that is too long for
// termcap, or "".
func (f *format) dump(e *entry, pred predicate, uses []string) (comments, listing, warning string) {
	var notes strings.Builder
	if f.names == termcapNames {
		e.setObsolete()
	}
	b := f.build(e, pred, f.noComments)
	if f.names == termcapNames && !f.noLimit && len(b.b) > maxTermcap {
		b, warning = f.shorten(e, pred, &notes)
	} else if !f.version.keep(text, terminfo.AcsChars) && e.dropLines(&notes) {
		b = f.build(e, pred, f.noComments)
	}
	word := "use="
	if f.names == termcapNames {
		word = "tc="
		if len(uses) > 0 {
			b.trim()
		}
	}
	for _, name := range uses {
		b.add(word + name[:min(len(name), maxAlias)])
	}
	return notes.String(), b.result() + "\n", warning
}

// dropLines drops the strings that select the characters for lines, when the
// map of these characters gives another character for one of them. A listing
// without the map needs that. It reports false for an entry without the map.
func (e *entry) dropLines(notes *strings.Builder) bool {
	acs := e.strs[terminfo.AcsChars]
	if acs.ok() && !oneToOne(acs.s) {
		e.strs[terminfo.EnterAltCharsetMode] = str{state: absent}
		e.strs[terminfo.ExitAltCharsetMode] = str{state: absent}
		notes.WriteString("# (rmacs/smacs removed for consistency)\n")
	}
	return acs.ok()
}

// conditions formats a string at its conditions, for -f.
type conditions struct{ b []byte }

// tabs adds level tabs.
func (c *conditions) tabs(level int) {
	for range level {
		c.b = append(c.b, '\t')
	}
}

// startsLine reports whether the current line holds only tabs and "%".
func (c *conditions) startsLine() bool {
	s, ok := strings.CutSuffix(string(c.b), "%")
	return ok && s != "" && strings.Trim(s[strings.LastIndexByte(s, '\n')+1:], "\t") == ""
}

// replaceLast puts the end of a line in the place of the last byte, a "%".
func (c *conditions) replaceLast() { c.b[len(c.b)-1] = '\n' }

// format adds the string src at the level level. It returns what follows the
// end of that level.
func (c *conditions) format(src string, level int) string {
	percent := false
	params := hasParams(src)
	for src != "" {
		ch := src[0]
		switch {
		case ch == '%':
			percent = true
		case strings.IndexByte("?te", ch) >= 0 && percent:
			percent = false
			c.replaceLast()
			// An "else" with a condition stays at the same level.
			if ch == 'e' {
				c.tabs(level)
				c.b = append(c.b, '%', ch)
				src = src[1:]
				if params = hasParams(src); !params && src != "" && src[0] != '%' {
					c.b = append(c.b, '\n')
					c.tabs(level + 1)
				}
				continue
			}
			c.tabs(level + 1)
			c.b = append(c.b, '%', ch)
			src = src[1:]
			if ch == '?' {
				src = c.format(src, level+1)
				if src != "" && src[0] != '%' {
					c.b = append(c.b, '\n')
					c.tabs(level + 1)
				}
			}
			continue
		case ch == ';' && percent:
			percent = false
			if level > 1 {
				c.replaceLast()
				c.tabs(level)
				c.b = append(c.b, "%;"...)
				src = src[1:]
				if len(src) > 1 && src[0] == '%' && strings.IndexByte("?e;", src[1]) < 0 {
					c.b = append(c.b, '\n')
					c.tabs(level)
				}
				return src
			}
		case ch == 'p':
			if percent && params && !c.startsLine() {
				c.replaceLast()
				c.tabs(level + 1)
				c.b = append(c.b, '%')
			}
			percent = false
		case ch == ' ':
			c.b = append(c.b, `\s`...)
			src = src[1:]
			continue
		case strings.IndexByte("?te;", ch) >= 0:
			// Outside an operator, these letters change nothing.
		default:
			percent = false
		}
		c.b = append(c.b, ch)
		src = src[1:]
	}
	return src
}

// hasParams reports whether the string s takes parameters and is long enough,
// or has conditions, to be split.
func hasParams(s string) bool {
	params := false
	for i := 0; i+1 < len(s); i++ {
		switch s[i : i+2] {
		case "%p":
			params = true
		case "%;":
			return params
		}
	}
	return params && len(s) > 50
}
