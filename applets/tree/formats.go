package tree

import (
	"fmt"
	"html"
	"io/fs"
	"strconv"
	"strings"
)

// kind returns the type of n as -J and -X name it.
func kind(n *node) string {
	fi := n.fi
	switch {
	case n.virtual && n.top:
		fi = n.file
	case n.virtual && n.dir:
		return "directory"
	case n.virtual:
		return "file"
	}
	if fi == nil {
		return "unknown"
	}
	m := fi.Mode()
	switch {
	case m&fs.ModeSymlink != 0:
		return "link"
	case m.IsDir():
		return "directory"
	case m&fs.ModeNamedPipe != 0:
		return "fifo"
	case m&fs.ModeSocket != 0:
		return "socket"
	case m&fs.ModeCharDevice != 0:
		return "char"
	case m&fs.ModeDevice != 0:
		return "block"
	}
	return "file"
}

// attr is one field of the metadata of -J and -X.
type attr struct {
	key, value string
	number     bool
	// human is the size with a unit of -h and --si, which -J writes as
	// a string in place of the number. -X writes the number.
	human string
}

// attrs returns the metadata of n for -J and -X.
func (t *tree) attrs(n *node) []attr {
	fi := info(n)
	if fi == nil {
		return nil
	}
	var a []attr
	o := &t.o
	if o.perms {
		a = append(a, attr{key: "mode", value: fmt.Sprintf("%04o", uint32(fi.Mode().Perm())|specialBits(fi.Mode()))},
			attr{key: "prot", value: modeString(fi.Mode())})
	}
	if o.user || o.group {
		st, ok := statOf(n)
		if o.user {
			a = append(a, attr{key: "user", value: t.userName(st[0], ok)})
		}
		if o.group {
			a = append(a, attr{key: "group", value: t.groupName(st[1], ok)})
		}
	}
	if o.size {
		s := size(n)
		if o.du && n.dir {
			s = n.du
		}
		var h string
		switch {
		case o.human:
			h = human(s, 1024, "KMGTPE")
		case o.si:
			h = human(s, 1000, "kMGTPE")
		}
		a = append(a, attr{key: "size", value: strconv.FormatInt(s, 10), number: true, human: h})
	}
	if o.date {
		a = append(a, attr{key: "time", value: t.dateText(n)})
	}
	return a
}

// specialBits returns the set-user-ID, set-group-ID and sticky bits of m
// as the bits of chmod.
func specialBits(m fs.FileMode) uint32 {
	var b uint32
	if m&fs.ModeSetuid != 0 {
		b |= 0o4000
	}
	if m&fs.ModeSetgid != 0 {
		b |= 0o2000
	}
	if m&fs.ModeSticky != 0 {
		b |= 0o1000
	}
	return b
}

// writeJSON writes the tops as JSON. As tree does, it puts no comma after
// a top folder that is empty.
func (t *tree) writeJSON(tops []*node, c counts) {
	t.w.WriteString("[\n")
	for i, n := range tops {
		comma := ""
		if i+1 < len(tops) {
			comma = ","
		}
		if n.counted {
			t.jsonErrors++
		}
		t.jsonHead(n, "    ")
		switch {
		case n.err != "":
			fmt.Fprintf(t.w, ",\"contents\":[{\"error\": \"%s\"}%s\n    ]}%s\n", jsonEscape(n.err), comma, comma)
		case len(n.children) == 0:
			t.w.WriteString("}\n")
		default:
			t.jsonContents(n, 1)
			fmt.Fprintf(t.w, "%s\n", comma)
		}
	}
	if t.o.noReport {
		t.w.WriteString("\n")
	} else {
		fmt.Fprintf(t.w, ",    {\"type\":\"report\"")
		if t.o.du {
			fmt.Fprintf(t.w, ",\"size\":%d", c.du)
		}
		fmt.Fprintf(t.w, ",\"directories\":%d", c.dirs)
		if !t.o.dirsOnly {
			fmt.Fprintf(t.w, ",\"files\":%d", c.files)
		}
		t.w.WriteString("}\n")
	}
	t.w.WriteString("]\n")
}

// jsonHead writes the start of the node n with the indent ind: its type,
// its name and its attributes. A top node has no target.
func (t *tree) jsonHead(n *node, ind string) {
	fmt.Fprintf(t.w, "%s{\"type\":\"%s\",\"name\":\"%s\"", ind, kind(n), jsonEscape(t.display(n)))
	if n.isLink() && !n.top {
		fmt.Fprintf(t.w, ",\"target\":\"%s\"", jsonEscape(n.link))
	}
	for _, a := range t.attrs(n) {
		switch {
		case a.human != "":
			fmt.Fprintf(t.w, ",\"%s\":\"%s\"", a.key, a.human)
		case a.number:
			fmt.Fprintf(t.w, ",\"%s\":%s", a.key, a.value)
		default:
			fmt.Fprintf(t.w, ",\"%s\":\"%s\"", a.key, jsonEscape(a.value))
		}
	}
}

// jsonContents writes the children of n at the depth depth, and the end of
// n.
func (t *tree) jsonContents(n *node, depth int) {
	t.w.WriteString(",\"contents\":[\n")
	for i, c := range n.children {
		if i > 0 {
			t.w.WriteString(",\n")
		}
		t.jsonNode(c, depth+1)
	}
	fmt.Fprintf(t.w, "\n%s]}", strings.Repeat("    ", depth))
}

// jsonNode writes the node n below a top node at the depth depth as JSON,
// without a newline at its end. As tree does, it gives a node that it does
// not enter an empty list of contents when tree has counted an error
// before it, and puts the note of an error in that list. A link that -l
// does not follow again takes a list only without such an error, and the
// end of the list then takes the indent of the depth. When tree reads the
// whole tree first, a folder with a note always takes a list.
func (t *tree) jsonNode(n *node, depth int) {
	if n.counted {
		t.jsonErrors++
	}
	ind := strings.Repeat("    ", depth)
	t.jsonHead(n, ind)
	if len(n.children) > 0 {
		t.jsonContents(n, depth)
		return
	}
	enter := 0
	if n.err == errRecursive && !t.fullTree() {
		enter = -1
	}
	if t.jsonErrors > 0 {
		enter++
	}
	note := ""
	if n.err != "" {
		note = fmt.Sprintf("{\"error\": \"%s\"}", jsonEscape(n.err))
	}
	switch {
	case enter == 0 && (n.err == "" || !t.fullTree()):
		t.w.WriteString("}" + note)
	case enter < 0:
		t.w.WriteString(",\"contents\":[" + note + ind + "]}")
	default:
		t.w.WriteString(",\"contents\":[" + note + "    ]}")
	}
}

// jsonEscape escapes s for a string of JSON.
func jsonEscape(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c == '"' || c == '\\':
			b.WriteByte('\\')
			b.WriteByte(c)
		case c < 0x20:
			fmt.Fprintf(&b, "\\u%04x", c)
		default:
			b.WriteByte(c)
		}
	}
	return b.String()
}

// writeXML writes the tops as XML.
func (t *tree) writeXML(tops []*node, c counts) {
	t.w.WriteString("<?xml version=\"1.0\"?>\n<tree>\n")
	for _, n := range tops {
		t.xmlNode(n, 1)
	}
	if !t.o.noReport {
		t.w.WriteString("    <report>\n")
		if t.o.du {
			fmt.Fprintf(t.w, "        <size>%d</size>\n", c.du)
		}
		fmt.Fprintf(t.w, "        <directories>%d</directories>\n", c.dirs)
		if !t.o.dirsOnly {
			fmt.Fprintf(t.w, "        <files>%d</files>\n", c.files)
		}
		t.w.WriteString("    </report>\n")
	}
	t.w.WriteString("</tree>\n")
}

// xmlNode writes the node n at the depth depth as XML.
func (t *tree) xmlNode(n *node, depth int) {
	ind := strings.Repeat("    ", depth)
	k := kind(n)
	fmt.Fprintf(t.w, "%s<%s name=\"%s\"", ind, k, html.EscapeString(t.display(n)))
	if n.isLink() && !n.top {
		fmt.Fprintf(t.w, " target=\"%s\"", html.EscapeString(n.link))
	}
	for _, a := range t.attrs(n) {
		fmt.Fprintf(t.w, " %s=\"%s\"", a.key, html.EscapeString(a.value))
	}
	t.w.WriteString(">")
	// As tree does, the end tag of a top node goes on a line of its own,
	// and the end tag of a link that -l does not follow again takes the
	// indent of the depth.
	switch {
	case n.err != "":
		fmt.Fprintf(t.w, "<error>%s</error>", html.EscapeString(n.err))
		switch {
		case n.top:
			t.w.WriteString("\n" + ind)
		case n.err == errRecursive && !t.fullTree():
			t.w.WriteString(ind)
		}
	case n.top && len(n.children) == 0:
		t.w.WriteString("\n" + ind)
	case len(n.children) > 0:
		t.w.WriteString("\n")
		for _, c := range n.children {
			t.xmlNode(c, depth+1)
		}
		t.w.WriteString(ind)
	}
	fmt.Fprintf(t.w, "</%s>\n", k)
}

// writeHTML writes the tops as a page of HTML. The head and the foot of
// the page are those of hail, or the files of --hintro and --houtro. The
// lines of the tree and the count are those of tree.
func (t *tree) writeHTML(tops []*node, c counts) {
	if t.o.hintroSet {
		t.copyFile(t.o.hintro)
	} else {
		title := t.o.title
		if title == "" {
			title = "Directory Tree"
		}
		title = html.EscapeString(title)
		fmt.Fprintf(t.w, "<!DOCTYPE html>\n<html>\n<head>\n <meta charset=\"utf-8\">\n <title>%s</title>\n</head>\n<body>\n\t<h1>%s</h1><p>\n", title, title)
	}
	hl := htmlLines(t.lines)
	for _, n := range tops {
		if t.ctx.Err() != nil {
			return
		}
		t.htmlNode(n, nil, hl, "", true)
	}
	if !t.o.noReport {
		t.w.WriteString("<br><br><p>\n")
		t.writeReport(c)
		t.w.WriteString("\n</p>\n")
	}
	if t.o.houtroSet {
		t.copyFile(t.o.houtro)
	} else {
		t.w.WriteString("</body>\n</html>\n")
	}
}

// copyFile copies the file p of --hintro or --houtro to the output. tree
// writes nothing for a file that it cannot read.
func (t *tree) copyFile(p string) {
	f, err := t.inv.Open(p)
	if err != nil {
		return
	}
	defer f.Close()
	buf := make([]byte, 32*1024)
	for t.ctx.Err() == nil {
		k, err := f.Read(buf)
		t.w.Write(buf[:k])
		if err != nil {
			return
		}
	}
}

// htmlLines returns the indentation lines l for HTML. The last space of
// each piece becomes &nbsp;, and the blank piece is four of them, as
// tree writes them.
func htmlLines(l lines) lines {
	nbsp := func(s string) string {
		return strings.TrimSuffix(s, " ") + "&nbsp;"
	}
	return lines{
		vert:  nbsp(l.vert),
		blank: strings.Repeat("&nbsp;", 4),
		tee:   nbsp(l.tee),
		last:  nbsp(l.last),
	}
}

// htmlClass returns the class of tree for the file mode m: DIR, EXEC,
// FIFO, SOCK or NORM. A device is NORM.
func htmlClass(m fs.FileMode) string {
	switch {
	case m.IsDir():
		return "DIR"
	case m&0o111 != 0:
		return "EXEC"
	case m&fs.ModeNamedPipe != 0:
		return "FIFO"
	case m&fs.ModeSocket != 0:
		return "SOCK"
	}
	return "NORM"
}

// classOf returns the class attribute of -C for the node n, or "". A top
// folder takes the mode of the file itself, so that a link takes EXEC. A
// file under it takes the mode of the target of a link, and NORM for a
// broken link. A top folder that does not exist takes no class.
func (t *tree) classOf(n *node) string {
	if !t.o.colorOn {
		return ""
	}
	var class string
	switch {
	case n.virtual:
		class = "NORM"
		if n.dir {
			class = "DIR"
		}
	case n.fi == nil:
		return ""
	case n.top || !n.isLink():
		class = htmlClass(n.fi.Mode())
	case n.tfi == nil:
		class = "NORM"
	default:
		class = htmlClass(n.tfi.Mode())
	}
	return " class=\"" + class + "\""
}

// htmlNode writes the line of the node n and its children in HTML. parent
// is the folder of n, or nil for a top folder. prefix holds the lines of
// the folders above.
func (t *tree) htmlNode(n, parent *node, hl lines, prefix string, last bool) {
	if t.ctx.Err() != nil {
		return
	}
	var b strings.Builder
	if !t.o.noIndent {
		b.WriteString("\t")
		if parent != nil {
			b.WriteString(prefix)
			if last {
				b.WriteString(hl.last)
			} else {
				b.WriteString(hl.tee)
			}
		}
	}
	if m := t.meta(n); m != "" {
		b.WriteString("[" + strings.ReplaceAll(htmlEscape(m), " ", "&nbsp;") + "]&nbsp;&nbsp;&nbsp;&nbsp;")
	}
	name := htmlEscape(t.display(n))
	class := t.classOf(n)
	switch {
	case t.o.noLinks:
		fmt.Fprintf(&b, "<a%s>%s</a>", class, name)
	case parent == nil && n.fi == nil && !n.virtual:
		// A top folder that does not exist has no link.
		fmt.Fprintf(&b, "<a%s>%s</a>", class, name)
	default:
		var href string
		dir := n.dir
		if parent == nil {
			href = n.name
			if n.fi != nil {
				dir = n.fi.IsDir()
			}
		} else {
			// tree joins the path of the folder and the name that it
			// shows, so that -f repeats the folder.
			href = joinPath(parent.path, t.display(n))
		}
		href = t.o.htmlBase + urlEncode(href)
		if dir {
			href += "/"
		}
		fmt.Fprintf(&b, "<a%s href=\"%s\">%s</a>", class, href, name)
	}
	if n.err != "" {
		b.WriteString("  [" + htmlEscape(n.err) + "]")
	}
	b.WriteString("<br>\n")
	t.w.WriteString(b.String())
	if parent != nil {
		if last {
			prefix += hl.blank
		} else {
			prefix += hl.vert
		}
	}
	for i, c := range n.children {
		t.htmlNode(c, n, hl, prefix, i == len(n.children)-1)
	}
}

// htmlEscape returns s with &, <, > and " as entities of HTML, as tree
// writes them. tree writes every other byte as it is.
func htmlEscape(s string) string {
	if !strings.ContainsAny(s, "&<>\"") {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		switch c := s[i]; c {
		case '&':
			b.WriteString("&amp;")
		case '<':
			b.WriteString("&lt;")
		case '>':
			b.WriteString("&gt;")
		case '"':
			b.WriteString("&quot;")
		default:
			b.WriteByte(c)
		}
	}
	return b.String()
}

// urlEncode returns the path p for a link, as tree writes it: each byte
// that is not a letter, a digit or one of -_.~/ as %XX. tree widens a byte
// of 0x80 or more as a signed char, so that 0xc3 becomes %FFFFFFC3.
func urlEncode(p string) string {
	var b strings.Builder
	for i := 0; i < len(p); i++ {
		c := p[i]
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9', strings.IndexByte("-_.~/", c) >= 0:
			b.WriteByte(c)
		case c >= 0x80:
			fmt.Fprintf(&b, "%%FFFFFF%02X", c)
		default:
			fmt.Fprintf(&b, "%%%02X", c)
		}
	}
	return b.String()
}
