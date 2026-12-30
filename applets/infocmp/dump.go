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
	}
	return allCaps
}

// keep reports whether the version v has the standard or extended capability i
// of the kind k.
func (v version) keep(k kind, i int) bool {
	if v == allCaps {
		return true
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
	// long selects the names of the variables of C.
	long bool
	sort int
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
	return !f.extended && f.sort != sortLong && strings.HasPrefix(name, "OT")
}

// expand returns the string s in the source form.
func (f *format) expand(s string) string { return expand(s, !f.long, f.numbers) }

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
}

// separator returns the text between two capabilities.
func (b *builder) separator() string {
	if b.width > 0 && !b.single {
		return ", "
	}
	return ","
}

// newline ends the line.
func (b *builder) newline() {
	b.old = b.column
	b.trim()
	b.b = append(b.b, "\n\t"...)
	b.column = indent
}

// trim removes the spaces at the end of the text.
func (b *builder) trim() {
	for len(b.b) > 0 && b.b[len(b.b)-1] == ' ' {
		b.b = b.b[:len(b.b)-1]
	}
}

// add adds the capability src.
func (b *builder) add(src string) {
	want := len(b.separator()) + len(src)
	b.split = b.width <= 0
	if b.column > indent && b.column+want > b.width {
		b.newline()
	}
	if b.wrap && b.column+want > b.width {
		b.addSplit(src)
		return
	}
	b.b = append(b.b, src...)
	b.b = append(b.b, b.separator()...)
	b.column += len(src)
}

// addSplit adds the capability src, which is longer than a line, on more than
// one line.
func (b *builder) addSplit(src string) {
	used := max(b.width, minWrap)
	// A space at the end of a line has no clear meaning.
	fill := strings.ReplaceAll(src, " ", `\s`)
	gaps := len(b.separator())
	base := 0
	if i := strings.IndexByte(fill, '='); i >= 0 {
		base = min(i+1, 8)
	} else if b.column > 8 {
		base = min(b.column-8, 8)
	}
	align := strings.Repeat(" ", base)
	step, need := 0, len(fill)
	// A string that is split at its conditions stays as it is.
	if !b.pretty || !strings.Contains(fill, "\n") {
		for b.column+need+gaps > used {
			size := used
			if step > 0 {
				b.b = append(b.b, align...)
				size -= base
			}
			size = min(size, len(fill)-step)
			size = splitAt(fill[step:], size, step > 0 && fill[step-1] == '\\')
			if size <= 0 {
				break
			}
			b.b = append(b.b, fill[step:step+size]...)
			step += size
			need -= size
			if need > 0 {
				b.newline()
				b.split = true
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
	b.newline()
}

// splitAt returns the best place at or before size to split s, so that it cuts
// no sequence of a backslash and no operator of a "%". escaped is true when a
// backslash comes before s.
func splitAt(s string, size int, escaped bool) int {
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
			if n+operator(s, n, escaped) > size {
				return n
			}
			break
		}
	}
	return size
}

// operator returns the length of the operator at the "%" at s[i].
func operator(s string, i int, escaped bool) int {
	if i > 0 && s[i-1] == '\\' || i == 0 && escaped {
		return 0
	}
	rest := s[i+1:]
	switch {
	case rest == "":
		return 2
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

// hex reports whether a listing shows the number n in the base 16. It does so
// for a large number that is close to a power of two.
func hex(n int) bool {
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

// source returns the entry e in the source form, without the end of its last
// line. uses holds the names of the entries that it uses.
func (f *format) source(e *entry, pred predicate, uses []string) string {
	b := &builder{format: f}
	b.b = append(append(b.b, e.names...), b.separator()...)
	b.column = len(b.b)
	if !b.single {
		b.newline()
	}
	any := false
	for _, k := range []kind{boolean, number, text} {
		if k != boolean && b.column != indent && !b.single {
			b.newline()
		}
		for _, i := range e.order(k, f.sort) {
			name := e.name(k, i, f.long)
			if !f.version.keep(k, i) || f.hidden(name) {
				continue
			}
			show, on := pred(k, i)
			if !show {
				continue
			}
			any = true
			b.add(f.capability(e, k, i, name, on))
		}
	}
	for _, s := range f.extra(e) {
		any = true
		b.add(s)
	}
	if any && !(b.wrap && b.split) && strings.HasSuffix(string(b.b), "\n\t") {
		b.b = append(b.b[:len(b.b)-2], ' ')
		b.column = b.old
	}
	for _, name := range uses {
		b.add("use=" + name[:min(len(name), maxAlias)])
	}
	return trimEnd(b.b)
}

// maxAlias is the longest name that "use=" shows.
const maxAlias = 32

// capability returns the capability i of the kind k in the source form.
func (f *format) capability(e *entry, k kind, i int, name string, on bool) string {
	switch {
	case k == boolean && on:
		return name
	case k == number && e.nums[i] >= 0 && hex(e.nums[i]):
		return fmt.Sprintf("%s#%#x", name, e.nums[i])
	case k == number && e.nums[i] >= 0:
		return fmt.Sprintf("%s#%d", name, e.nums[i])
	case k == text && e.strs[i].ok():
		s := f.expand(e.strs[i].s)
		if f.pretty {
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

// trimEnd returns the text b without the spaces after the last comma.
func trimEnd(b []byte) string {
	n := len(b)
loop:
	for i := len(b) - 1; i > 0; i-- {
		switch c := b[i]; {
		case c == '\n':
		case c == ' ' || c >= '\t' && c <= '\r':
			n = i
		case c == ',' && b[i-1] != '\\':
			n = i + 1
		default:
			break loop
		}
	}
	return string(b[:n])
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

// dump returns the listing of the entry e. A version without the map of the
// characters for lines can lose the strings that select them.
func (f *format) dump(e *entry, pred predicate, uses []string) string {
	note := ""
	if acs := e.strs[terminfo.AcsChars]; !f.version.keep(text, terminfo.AcsChars) && acs.ok() && !oneToOne(acs.s) {
		e.strs[terminfo.EnterAltCharsetMode] = str{state: absent}
		e.strs[terminfo.ExitAltCharsetMode] = str{state: absent}
		note = "# (rmacs/smacs removed for consistency)\n"
	}
	return note + f.source(e, pred, uses) + "\n"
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
