package tree

import (
	"fmt"
	"io/fs"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/xo/hail/applets/internal/date"
	"github.com/xo/hail/vfs"
)

// lines holds the pieces of the indentation lines.
type lines struct {
	vert, blank, tee, last string
}

// chooseLines returns the indentation lines of the options and the locale.
func (t *tree) chooseLines() lines {
	ascii := lines{"|   ", "    ", "|-- ", "`-- "}
	utf8Lines := lines{"\u2502\u00a0\u00a0 ", "    ", "\u251c\u2500\u2500 ", "\u2514\u2500\u2500 "}
	cp437 := lines{"\xb3   ", "    ", "\xc3\xc4\xc4 ", "\xc0\xc4\xc4 "}
	switch {
	case t.o.ansi:
		return lines{"\x1b(0x  \x1b(B ", "    ", "\x1b(0tqq\x1b(B ", "\x1b(0mqq\x1b(B "}
	case t.o.cp437:
		return cp437
	case t.o.charsetSet:
		switch strings.ToLower(t.o.charset) {
		case "utf-8", "utf8":
			return utf8Lines
		case "ibm437", "cp437", "437", "cspc8codepage437":
			return cp437
		}
		return ascii
	case t.utf8:
		return utf8Lines
	}
	return ascii
}

// counts holds the counts of the report.
type counts struct {
	dirs, files int
	du          int64
}

// list lists the folders dirs.
func (t *tree) list(dirs []string) {
	var tops []*node
	var c counts
	for _, d := range dirs {
		if t.ctx.Err() != nil {
			return
		}
		tops = append(tops, t.top(d, &c))
	}
	switch {
	case t.o.json:
		t.writeJSON(tops, c)
	case t.o.xml:
		t.writeXML(tops, c)
	case t.o.html:
		t.writeHTML(tops, c)
	default:
		for _, n := range tops {
			t.writeText(n, "", true, true)
		}
		t.writeReport(c)
	}
}

// top reads the folder d of the command line into a node, and adds it to
// the counts c.
func (t *tree) top(d string, c *counts) *node {
	name := d
	if len(name) > 1 {
		name = strings.TrimRight(name, "/")
		if name == "" {
			name = "/"
		}
	}
	if t.o.fromFile || t.o.fromTabFile {
		// tree takes the type of the top from the file. It counts a file
		// that it cannot open or read as a file, and only a file that does
		// not exist as an error.
		fi, err := t.inv.Lstat(name)
		if err != nil {
			t.status = 2
			return &node{name: name, path: name, top: true, virtual: true, counted: true, err: "error opening dir"}
		}
		n, err := t.fromFile(d, t.o.fromTabFile)
		if err != nil {
			c.files++
			return &node{name: name, path: name, top: true, virtual: true, file: fi, err: "error opening dir"}
		}
		n.file = fi
		t.count(n, c, true)
		return n
	}
	n, err := t.stat(name, name)
	if err != nil {
		t.status = 2
		return &node{name: name, path: name, top: true, counted: true, err: "error opening dir"}
	}
	n.top = true
	if !n.dir {
		n.err = "error opening dir"
		c.files++
		return n
	}
	v := &visit{seen: make(map[[2]uint64]bool)}
	fi := n.fi
	if n.tfi != nil {
		fi = n.tfi
	}
	if k, ok := id(fi); ok {
		v.dev = k[0]
	}
	var git []gitRule
	for _, g := range t.o.gitfiles {
		git = t.readRules(g, git)
	}
	t.read(n, 1, v, false, git)
	if n.err == "error opening dir" {
		// tree counts a top folder that it cannot open as a file.
		c.files++
	}
	if t.o.du {
		duOf(n)
	}
	t.count(n, c, true)
	return n
}

// readRules adds the rules of the gitignore file p of --gitfile.
func (t *tree) readRules(p string, rules []gitRule) []gitRule {
	f, err := t.inv.Open(p)
	if err != nil {
		return rules
	}
	defer f.Close()
	buf := make([]byte, 0, 4096)
	tmp := make([]byte, 4096)
	for {
		k, err := f.Read(tmp)
		buf = append(buf, tmp[:k]...)
		if err != nil || len(buf) > 1<<20 {
			break
		}
	}
	for _, line := range strings.Split(string(buf), "\n") {
		rules = appendRule(rules, ".", line)
	}
	return rules
}

// duOf sets the size of each folder under n to the size of its contents,
// and returns the size of n.
func duOf(n *node) int64 {
	s := size(n)
	for _, c := range n.children {
		s += duOf(c)
	}
	if n.dir {
		n.du = s
	}
	return s
}

// count adds the node n and the nodes under it to c. A top folder counts
// when it holds a file.
func (t *tree) count(n *node, c *counts, top bool) {
	if top {
		if len(n.children) > 0 || n.limited {
			c.dirs++
		}
		if t.o.du {
			c.du += n.du
		}
	} else if n.dir {
		c.dirs++
	} else {
		c.files++
	}
	for _, k := range n.children {
		t.count(k, c, false)
	}
}

// writeText writes the node n and its children as text. prefix holds the
// lines of the folders above.
func (t *tree) writeText(n *node, prefix string, last, top bool) {
	if t.ctx.Err() != nil {
		return
	}
	var b strings.Builder
	if !top && !t.o.noIndent {
		b.WriteString(prefix)
		if last {
			b.WriteString(t.lines.last)
		} else {
			b.WriteString(t.lines.tee)
		}
	}
	if m := t.meta(n); m != "" {
		b.WriteString("[" + m + "]  ")
	}
	t.writeName(&b, n)
	if n.err != "" {
		b.WriteString("  [" + n.err + "]")
	}
	b.WriteByte('\n')
	_, _ = t.w.WriteString(b.String())
	if !top {
		if last {
			prefix += t.lines.blank
		} else {
			prefix += t.lines.vert
		}
	}
	for i, c := range n.children {
		t.writeText(c, prefix, i == len(n.children)-1, false)
	}
}

// display returns the name of n as tree shows it, with its path for -f.
func (t *tree) display(n *node) string {
	if t.o.fullPath {
		return n.path
	}
	return n.name
}

// writeName writes the name of n, its link and the mark of -F to b.
func (t *tree) writeName(b *strings.Builder, n *node) {
	b.WriteString(t.colors.wrap(t.colors.of(n, false), t.escape(t.display(n))))
	if n.isLink() && !n.top {
		b.WriteString(" -> ")
		b.WriteString(t.colors.wrap(t.colors.of(n, true), t.escape(n.link)))
		if t.o.classify && n.tfi != nil {
			b.WriteString(classMark(n.tfi))
		}
		return
	}
	if t.o.classify {
		switch {
		case n.isLink():
			b.WriteString("@")
		case n.fi != nil:
			b.WriteString(classMark(n.fi))
		case n.file != nil && n.file.Mode()&fs.ModeSymlink != 0:
			b.WriteString("@")
		case n.file != nil:
			b.WriteString(classMark(n.file))
		case n.virtual && n.dir:
			b.WriteString("/")
		}
	}
}

// classMark returns the mark of -F for the file that fi describes.
func classMark(fi fs.FileInfo) string {
	m := fi.Mode()
	switch {
	case m.IsDir():
		return "/"
	case m&fs.ModeSocket != 0:
		return "="
	case m&fs.ModeNamedPipe != 0:
		return "|"
	case m.IsRegular() && m&0o111 != 0:
		return "*"
	}
	return ""
}

// escape returns the name s as tree prints it: with the characters that
// cannot print escaped, or as ? with -q, or as they are with -N, and in
// double quotes with -Q.
func (t *tree) escape(s string) string {
	var b strings.Builder
	q := t.o.quote
	if q {
		b.WriteByte('"')
	}
	if t.o.asIs {
		b.WriteString(s)
	} else if t.utf8 {
		for i := 0; i < len(s); {
			r, n := utf8.DecodeRuneInString(s[i:])
			switch {
			case r == utf8.RuneError && n <= 1 || !unicode.IsPrint(r) && r != ' ':
				for k := 0; k < n; k++ {
					if t.o.question {
						b.WriteByte('?')
					} else {
						fmt.Fprintf(&b, "\\%03o", s[i+k])
					}
				}
			default:
				b.WriteString(s[i : i+n])
			}
			i += n
		}
	} else {
		for i := 0; i < len(s); i++ {
			c := s[i]
			switch {
			case c == ' ' && !q:
				b.WriteString("\\ ")
			case c == '\\':
				b.WriteString("\\\\")
			case c == '"' && q:
				b.WriteString("\\\"")
			case c == '\t':
				b.WriteString("\\t")
			case c == '\n':
				b.WriteString("\\n")
			case c == '\r':
				b.WriteString("\\r")
			case c == '\a':
				b.WriteString("\\a")
			case c == '\b':
				b.WriteString("\\b")
			case c == '\f':
				b.WriteString("\\f")
			case c == '\v':
				b.WriteString("\\v")
			case c < 0x20 || c >= 0x7f:
				if t.o.question {
					b.WriteByte('?')
				} else {
					fmt.Fprintf(&b, "\\%03o", c)
				}
			default:
				b.WriteByte(c)
			}
		}
	}
	if q {
		b.WriteByte('"')
	}
	return b.String()
}

// meta returns the fields of n inside the brackets, or "".
func (t *tree) meta(n *node) string {
	if n.fi == nil {
		return ""
	}
	o := &t.o
	var f []string
	st, hasStat := vfs.StatOf(n.fi)
	if o.inodes {
		var ino uint64
		if hasStat {
			ino = st.Ino
		}
		f = append(f, fmt.Sprintf("%7d", ino))
	}
	if o.device {
		var dev uint64
		if hasStat {
			dev = st.Dev
		}
		f = append(f, fmt.Sprintf("%4d", dev))
	}
	if o.perms {
		f = append(f, modeString(n.fi.Mode()))
	}
	if o.user {
		f = append(f, fmt.Sprintf("%-8s", t.userName(st.UID, hasStat)))
	}
	if o.group {
		f = append(f, fmt.Sprintf("%-8s", t.groupName(st.GID, hasStat)))
	}
	if o.size {
		f = append(f, t.sizeText(n))
	}
	if o.date {
		f = append(f, t.dateText(n))
	}
	return strings.Join(f, " ")
}

// size returns the size of the file of n.
func size(n *node) int64 {
	if n.fi == nil {
		return 0
	}
	return n.fi.Size()
}

// mtime returns the time of the last change of the file of n.
func mtime(n *node) time.Time {
	if n.fi == nil {
		return time.Time{}
	}
	return n.fi.ModTime()
}

// ctime returns the time of the last change of the status of n.
func ctime(n *node) time.Time {
	if n.fi == nil {
		return time.Time{}
	}
	if st, ok := vfs.StatOf(n.fi); ok {
		return st.Ctime
	}
	return n.fi.ModTime()
}

// sizeText returns the size of n for -s, -h and --si.
func (t *tree) sizeText(n *node) string {
	s := size(n)
	if t.o.du && n.dir {
		s = n.du
	}
	return t.formatSize(s, 11)
}

// formatSize returns the size s in the format of the options, in a field
// of the width width without a unit.
func (t *tree) formatSize(s int64, width int) string {
	switch {
	case t.o.human:
		return fmt.Sprintf("%4s", human(s, 1024, "KMGTPE"))
	case t.o.si:
		return fmt.Sprintf("%4s", human(s, 1000, "kMGTPE"))
	}
	return fmt.Sprintf("%*d", width, s)
}

// human returns the size s with a unit, in steps of base.
func human(s int64, base float64, units string) string {
	if float64(s) < base {
		return strconv.FormatInt(s, 10)
	}
	v := float64(s)
	i := -1
	for v >= base && i+1 < len(units) {
		v /= base
		i++
	}
	if v < 9.95 {
		return fmt.Sprintf("%.1f%c", v, units[i])
	}
	return fmt.Sprintf("%.0f%c", v, units[i])
}

// userName returns the name of the user uid, or its number.
func (t *tree) userName(uid int, ok bool) string {
	if !ok {
		return "?"
	}
	if u := t.inv.Host.Users; u != nil {
		if usr, err := u.LookupUser("", uid, true); err == nil {
			return usr.Name
		}
	}
	return strconv.Itoa(uid)
}

// groupName returns the name of the group gid, or its number.
func (t *tree) groupName(gid int, ok bool) string {
	if !ok {
		return "?"
	}
	if u := t.inv.Host.Users; u != nil {
		if g, err := u.LookupGroup("", gid, true); err == nil {
			return g.Name
		}
	}
	return strconv.Itoa(gid)
}

// dateText returns the time of n for -D.
func (t *tree) dateText(n *node) string {
	tm := mtime(n)
	if t.o.ctime {
		tm = ctime(n)
	}
	tm = tm.In(t.inv.Zone())
	format := t.o.timefmt
	if format == "" {
		now := t.inv.Now()
		if tm.Before(now.AddDate(0, -6, 0)) || tm.After(now.Add(time.Hour)) {
			format = "%b %e  %Y"
		} else {
			format = "%b %e %R"
		}
	}
	s, _ := date.String(tm, format)
	return s
}

// modeString returns the permissions of m as ls -l shows them.
func modeString(m fs.FileMode) string {
	b := []byte("----------")
	switch {
	case m.IsDir():
		b[0] = 'd'
	case m&fs.ModeSymlink != 0:
		b[0] = 'l'
	case m&fs.ModeNamedPipe != 0:
		b[0] = 'p'
	case m&fs.ModeSocket != 0:
		b[0] = 's'
	case m&fs.ModeCharDevice != 0:
		b[0] = 'c'
	case m&fs.ModeDevice != 0:
		b[0] = 'b'
	}
	const rwx = "rwxrwxrwx"
	for i := 0; i < 9; i++ {
		if m&(1<<uint(8-i)) != 0 {
			b[i+1] = rwx[i]
		}
	}
	special := func(i int, set bool, on, off byte) {
		if !set {
			return
		}
		if b[i] == 'x' {
			b[i] = on
		} else {
			b[i] = off
		}
	}
	special(3, m&fs.ModeSetuid != 0, 's', 'S')
	special(6, m&fs.ModeSetgid != 0, 's', 'S')
	special(9, m&fs.ModeSticky != 0, 't', 'T')
	return string(b)
}

// writeReport writes the count at the end of the text.
func (t *tree) writeReport(c counts) {
	if t.o.noReport {
		return
	}
	var b strings.Builder
	b.WriteByte('\n')
	if t.o.du {
		b.WriteString(" " + t.formatSize(c.du, 11))
		if !t.o.human && !t.o.si {
			b.WriteString(" bytes")
		}
		b.WriteString(" used in ")
	}
	b.WriteString(plural(c.dirs, "directory", "directories"))
	if !t.o.dirsOnly {
		b.WriteString(", " + plural(c.files, "file", "files"))
	}
	b.WriteByte('\n')
	_, _ = t.w.WriteString(b.String())
}

// plural returns n and the word one or many.
func plural(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return strconv.Itoa(n) + " " + many
}

// statOf returns the owner and the group of the file of n.
func statOf(n *node) ([2]int, bool) {
	if n.fi == nil {
		return [2]int{}, false
	}
	st, ok := vfs.StatOf(n.fi)
	if !ok {
		return [2]int{}, false
	}
	return [2]int{st.UID, st.GID}, true
}
