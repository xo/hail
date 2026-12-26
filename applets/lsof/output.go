package lsof

import (
	"bufio"
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/xo/hail/applets/internal/openfiles"
)

// nativeWord returns the first four bytes of b as a number of the system.
func nativeWord(b []byte) uint32 {
	return binary.NativeEndian.Uint32(b)
}

// escapeRune returns the text for the first character of s, and its length in
// s. No control character stays in it (D82).
func escapeRune(s string, isUTF8, space bool) (string, int) {
	c := s[0]
	switch {
	case c == ' ' && space:
		return `\x20`, 1
	case c == '\\':
		return `\\`, 1
	case c >= ' ' && c < 0x7f:
		return s[:1], 1
	case c < ' ':
		if i := strings.IndexByte("\b\f\n\r\t", c); i >= 0 {
			return `\` + "bfnrt"[i:i+1], 1
		}
		return "^" + string(rune(c+'@')), 1
	}
	if isUTF8 {
		if r, n := utf8.DecodeRuneInString(s); n > 1 && unicode.IsPrint(r) {
			return s[:n], n
		} else if n > 1 {
			var b strings.Builder
			for i := range n {
				fmt.Fprintf(&b, `\x%02x`, s[i])
			}
			return b.String(), n
		}
	}
	return fmt.Sprintf(`\x%02x`, c), 1
}

// escape returns s with each byte that a terminal does not print written as
// an escape. With space, a space is an escape too, so that a column stays one
// word.
func escape(s string, isUTF8, space bool) string {
	return escapeTo(s, 0, isUTF8, space)
}

// escapeTo is escape with at most width characters, or with all when width is
// 0. It does not cut an escape.
func escapeTo(s string, width int, isUTF8, space bool) string {
	var b strings.Builder
	n := 0
	for s != "" {
		t, size := escapeRune(s, isUTF8, space)
		n += utf8.RuneCountInString(t)
		if width > 0 && n > width {
			break
		}
		b.WriteString(t)
		s = s[size:]
	}
	return b.String()
}

// printer writes the listing.
type printer struct {
	g    *gatherer
	o    *options
	out  *bufio.Writer
	utf8 bool
}

// info returns the parts of what -T adds to the name of f, and whether the
// file has such parts at all.
func (p *printer) info(f *file, state, queues bool) (parts []string, ok bool) {
	if f.state == "" && f.socket == nil || !state && !queues {
		return nil, false
	}
	if state && f.state != "" {
		parts = append(parts, f.state)
	}
	if queues && f.socket != nil {
		parts = append(parts, "QR="+strconv.FormatUint(uint64(f.socket.RecvQ), 10), "QS="+strconv.FormatUint(uint64(f.socket.SendQ), 10))
	}
	return parts, true
}

// flagNames are the names of the flags of an open file, with the numbers of
// Linux.
var flagNames = []struct {
	bit  uint64
	name string
}{
	{0o100, "CR"}, {0o200, "EXCL"}, {0o400, "NTTY"}, {0o1000, "TR"}, {0o2000, "AP"}, {0o4000, "ND"}, {0o10000, "SYN"},
	{0o20000, "ASYN"}, {0o40000, "DIR"}, {0o200000, "DTY"}, {0o400000, "NFLK"}, {0o1000000, "NATM"}, {0o100000, "LG"},
	{0o2000000, "CX"}, {openfiles.OpenPath, "PATH"}, {0o20000000, "TMPF"},
}

// flags returns the flags of the open file f, as names or as a number.
func (p *printer) flags(f *file, names bool) string {
	if !f.hasFlags {
		return ""
	}
	if !names {
		return fmt.Sprintf("0x%x;0x0", f.flags)
	}
	var list []string
	switch f.flags & 3 {
	case openfiles.WriteOnly:
		list = append(list, "W")
	case openfiles.ReadWrite:
		list = append(list, "RW")
	}
	for _, n := range flagNames {
		if f.flags&n.bit != 0 {
			list = append(list, n.name)
		}
	}
	return strings.Join(list, ",")
}

// offset returns the offset n in base 10, or in base 16 when it has many
// digits.
func (p *printer) offset(n uint64) string {
	if s := strconv.FormatUint(n, 10); p.o.digits == 0 || len(s) <= p.o.digits {
		return "0t" + s
	}
	return "0x" + strconv.FormatUint(n, 16)
}

// size returns the size n, for -H as a short number with a unit.
func (p *printer) size(n uint64) string {
	if !p.o.human {
		return strconv.FormatUint(n, 10)
	}
	if n < 1024 {
		return strconv.FormatUint(n, 10) + "B"
	}
	v, unit := float64(n), -1
	for v >= 1024 && unit < 5 {
		v /= 1024
		unit++
	}
	return strconv.FormatFloat(v, 'f', 1, 64) + "KMGTPE"[unit:unit+1]
}

// node returns the column NODE of f.
func node(f *file) string {
	switch {
	case f.proto != "":
		return f.proto
	case f.hasInode:
		return strconv.FormatUint(f.inode, 10)
	}
	return ""
}

// column is a column of the table.
type column struct {
	title string
	left  bool
}

// table writes the processes as a table with titles.
func (p *printer) table(ctx context.Context, list []*process) {
	tasks, fdWidth := false, 0
	for _, pr := range list {
		tasks = tasks || pr.tid != 0
		for _, f := range pr.files {
			fdWidth = max(fdWidth, len(fdText(f)))
		}
	}
	o := p.o
	columns := []column{{"COMMAND", true}, {"PID", false}}
	if tasks {
		columns = append(columns, column{"TID", false}, column{"TASKCMD", true})
	}
	if o.ppid {
		columns = append(columns, column{"PPID", false})
	}
	if o.pgid {
		columns = append(columns, column{"PGID", false})
	}
	columns = append(columns, column{"USER", false}, column{rightAlign("FD", fdWidth) + "  ", true}, column{"TYPE", false})
	flags := o.flagNames || o.flagBits
	if flags {
		columns = append(columns, column{"FILE-FLAG", false})
	}
	sizeTitle := "SIZE/OFF"
	switch {
	case o.size:
		sizeTitle = "SIZE"
	case o.offset:
		sizeTitle = "OFFSET"
	}
	columns = append(columns, column{"DEVICE", false}, column{sizeTitle, false})
	if o.links {
		columns = append(columns, column{"NLINK", false})
	}
	columns = append(columns, column{"NODE", false}, column{"NAME", true})
	widths := make([]int, len(columns))
	for i, c := range columns {
		widths[i] = len(c.title)
		if c.title == "USER" && o.noUsers {
			widths[i] = userWidth
		}
		if strings.HasSuffix(c.title, "FD  ") {
			// lsof leaves its title one character longer than the rows when
			// each descriptor has one digit.
			widths[i] = fdWidth + 2
		}
	}
	var rows [][]string
	for _, pr := range list {
		if ctx.Err() != nil {
			return
		}
		head := []string{p.command(pr.comm, &widths[0]), strconv.Itoa(pr.pid)}
		if tasks {
			tid, comm := "", ""
			if pr.tid != 0 {
				tid, comm = strconv.Itoa(pr.tid), p.command(pr.taskComm, &widths[3])
			}
			head = append(head, tid, comm)
		}
		if o.ppid {
			head = append(head, strconv.Itoa(pr.ppid))
		}
		if o.pgid {
			head = append(head, strconv.Itoa(pr.pgid))
		}
		head = append(head, escape(pr.login, p.utf8, true))
		for _, f := range pr.files {
			row := append(head[:len(head):len(head)], rightAlign(fdText(f), fdWidth)+spaced(f.access)+spaced(f.lock), f.kind)
			if flags {
				row = append(row, p.flags(f, !o.flagBits))
			}
			row = append(row, f.device, p.sizeOrOffset(f))
			if o.links {
				links := ""
				if f.hasNlink {
					links = strconv.FormatUint(f.nlink, 10)
				}
				row = append(row, links)
			}
			row = append(row, node(f), p.fullName(ctx, f))
			for i, s := range row {
				widths[i] = max(widths[i], utf8.RuneCountInString(s))
			}
			rows = append(rows, row)
		}
	}
	titles := make([]string, len(columns))
	for i, c := range columns {
		titles[i] = c.title
	}
	for _, row := range append([][]string{titles}, rows...) {
		for i, s := range row {
			if i > 0 {
				p.out.WriteByte(' ')
			}
			pad := strings.Repeat(" ", max(widths[i]-utf8.RuneCountInString(s), 0))
			switch {
			case i == len(row)-1:
				p.out.WriteString(s)
			case columns[i].left:
				p.out.WriteString(s + pad)
			default:
				p.out.WriteString(pad + s)
			}
		}
		p.out.WriteByte('\n')
	}
}

// command returns the name comm of a command for the table. A name that is cut
// makes the column as wide as +c allows.
func (p *printer) command(comm string, width *int) string {
	s := escapeTo(comm, p.o.width, p.utf8, true)
	if p.o.width > 0 {
		*width = max(*width, min(p.o.width, utf8.RuneCountInString(escape(comm, p.utf8, true))))
	}
	return s
}

// userWidth is the least width of the column USER when it holds numbers.
const userWidth = 8

// rightAlign returns s with spaces before it, so that it has width characters.
func rightAlign(s string, width int) string {
	return strings.Repeat(" ", max(width-utf8.RuneCountInString(s), 0)) + s
}

// fdText returns the descriptor of f for the column FD. A number of more than
// four digits keeps its last three.
func fdText(f *file) string {
	switch {
	case f.fdName != "":
		return f.fdName
	case f.fd > 9999:
		return fmt.Sprintf("*%03d", f.fd%1000)
	}
	return strconv.Itoa(f.fd)
}

// spaced returns the letter c, or a space when there is none.
func spaced(c byte) string {
	if c == 0 {
		return " "
	}
	return string(rune(c))
}

// sizeOrOffset returns the column SIZE/OFF of f.
func (p *printer) sizeOrOffset(f *file) string {
	switch {
	case !p.o.offset && f.hasSize:
		return p.size(f.size)
	case !p.o.size && f.hasOffset:
		return p.offset(f.offset)
	}
	return ""
}

// fullName returns the column NAME of f.
func (p *printer) fullName(ctx context.Context, f *file) string {
	name := escape(p.g.fileName(ctx, f), p.utf8, false)
	if f.note != "" {
		name += " " + escape(f.note, p.utf8, false)
	}
	if parts, ok := p.info(f, p.o.tcpState, p.o.queues); ok {
		name += " "
		if len(parts) > 0 {
			name += "(" + strings.Join(parts, " ") + ")"
		}
	}
	return name
}

// terse writes the numbers of the processes.
func (p *printer) terse(list []*process) {
	last := 0
	for _, pr := range list {
		if pr.pid != last {
			fmt.Fprintln(p.out, pr.pid)
		}
		last = pr.pid
	}
}

// allFields are the fields that -F lists without letters.
const allFields = "pgRcuLKMfaltGDdsoikPnT"

// fieldHelp describes each field, for -F?, in the words of hail.
const fieldHelp = `Fields of -F:
  p  the ID of the process        K  the ID of the thread
  M  the name of the thread       g  the ID of the group of processes
  R  the ID of the parent         c  the name of the command
  u  the ID of the user           L  the name of the user
  f  the descriptor               a  the access: r, w or u
  l  the lock: r, R, w, W or u    t  the type of the file
  G  the flags of the open file   D  the device, in base 16
  d  the address of a socket      r  the device that the file names
  s  the size                     o  the offset
  i  the inode                    k  the count of links
  P  the protocol                 n  the name
  T  the state and the queues     m  the end of a listing, for -r
  0  end each field with a NUL
`

// fieldList reads the letters of -F.
func (p *parser) fieldList(v string) {
	before := len(p.o.fields)
	for i := range len(v) {
		switch c := v[i]; {
		case c == '0':
			p.o.nul = true
		case c == '?':
			p.fieldHelp = true
		case strings.IndexByte(allFields+"rmCFNSzZ", c) >= 0:
			p.o.fields += string(rune(c))
		default:
			p.fail("unknown field: %c", c)
		}
	}
	added := p.o.fields[before:]
	if added == "" {
		added = allFields
	}
	// The options +fg and -T count only after -F.
	if strings.Contains(added, "G") {
		p.o.flagNames = false
	}
	if strings.Contains(added, "T") {
		p.o.tcpState, p.o.queues = true, true
	}
}

// setFields sets what the fields ask for.
func (p *parser) setFields() {
	o := p.o
	// A list of fields shows the flags as a number without +fg.
	o.plainFlags = !p.hasFields
	if o.fields == "" {
		o.fields = allFields
	}
}

// has reports whether the fields have the letter c.
func (p *printer) has(c byte) bool {
	return strings.IndexByte(p.o.fields, c) >= 0
}

// fields writes the processes as fields, for another program.
func (p *printer) fields(ctx context.Context, list []*process) {
	end := byte('\n')
	if p.o.nul {
		end = 0
	}
	wrote := false
	put := func(c byte, v string) {
		if c == 'p' || p.has(c) {
			p.out.WriteByte(c)
			p.out.WriteString(v)
			p.out.WriteByte(end)
			wrote = true
		}
	}
	set := func() {
		if p.o.nul && wrote {
			p.out.WriteByte('\n')
		}
		wrote = false
	}
	for _, pr := range list {
		if ctx.Err() != nil {
			return
		}
		put('p', strconv.Itoa(pr.pid))
		if pr.tid != 0 {
			put('K', strconv.Itoa(pr.tid))
			put('M', escape(pr.taskComm, p.utf8, false))
		}
		put('g', strconv.Itoa(pr.pgid))
		put('R', strconv.Itoa(pr.ppid))
		put('c', escape(pr.comm, p.utf8, false))
		put('u', strconv.Itoa(pr.uid))
		if pr.login != strconv.Itoa(pr.uid) {
			put('L', escape(pr.login, p.utf8, false))
		}
		set()
		for _, f := range pr.files {
			fd := f.fdName
			if fd == "" {
				fd = strconv.Itoa(f.fd)
			}
			put('f', fd)
			put('a', spaced(f.access))
			put('l', spaced(f.lock))
			put('t', f.kind)
			if f.hasFlags {
				put('G', p.flags(f, p.o.flagNames && !p.o.flagBits))
			}
			if f.hasFileDev {
				put('D', "0x"+strconv.FormatUint(f.fileDev, 16))
			} else if f.device != "" {
				put('d', f.device)
			}
			if f.hasRdev {
				put('r', "0x"+strconv.FormatUint(f.rdev, 16))
			}
			if f.hasSize {
				put('s', strconv.FormatUint(f.size, 10))
			}
			if f.hasOffset {
				put('o', p.offset(f.offset))
			}
			if f.proto == "" && f.hasInode {
				put('i', strconv.FormatUint(f.inode, 10))
			}
			if f.hasNlink {
				put('k', strconv.FormatUint(f.nlink, 10))
			}
			if f.proto != "" {
				put('P', f.proto)
			}
			name := escape(p.g.fileName(ctx, f), p.utf8, false)
			if f.note != "" {
				name += " " + escape(f.note, p.utf8, false)
			}
			put('n', name)
			parts, _ := p.info(f, p.o.tcpState, p.o.queues)
			for _, s := range parts {
				if !strings.Contains(s, "=") {
					s = "ST=" + s
				}
				put('T', s)
			}
			set()
		}
	}
}

// object is an object of JSON, with its members in an order.
type object struct {
	b     strings.Builder
	begun bool
}

// add adds the member name with the text value, which is JSON already.
func (o *object) add(name, value string) {
	if o.begun {
		o.b.WriteByte(',')
	}
	o.begun = true
	o.b.WriteString(quote(name) + ":" + value)
}

// quote returns s as a string of JSON.
func quote(s string) string {
	b := &strings.Builder{}
	e := json.NewEncoder(b)
	e.SetEscapeHTML(false)
	if err := e.Encode(s); err != nil {
		return `""`
	}
	// The encoder keeps the other control characters, which a terminal can
	// follow (D82).
	return controls.Replace(strings.TrimSuffix(b.String(), "\n"))
}

// controls writes the control characters after 0x7e as escapes of JSON.
var controls = func() *strings.Replacer {
	var pairs []string
	for r := rune(0x7f); r < 0xa0; r++ {
		pairs = append(pairs, string(r), fmt.Sprintf(`\u%04x`, r))
	}
	return strings.NewReplacer(pairs...)
}()

// processObject adds the members of the process pr to b.
func (p *printer) processObject(b *object, pr *process) {
	b.add("pid", strconv.Itoa(pr.pid))
	if pr.tid != 0 {
		if p.has('K') {
			b.add("tid", strconv.Itoa(pr.tid))
		}
		if p.has('M') {
			b.add("task_cmd", quote(pr.taskComm))
		}
	}
	for _, m := range []struct {
		field byte
		name  string
		value string
	}{
		{'g', "pgid", strconv.Itoa(pr.pgid)}, {'R', "ppid", strconv.Itoa(pr.ppid)}, {'c', "command", quote(pr.comm)},
		{'u', "uid", strconv.Itoa(pr.uid)}, {'L', "login", quote(pr.login)},
	} {
		if p.has(m.field) && (m.field != 'L' || !p.o.noUsers) {
			b.add(m.name, m.value)
		}
	}
}

// fileObject adds the members of the file f to b.
func (p *printer) fileObject(ctx context.Context, b *object, f *file) {
	fd := f.fdName
	if fd == "" {
		fd = strconv.Itoa(f.fd)
	}
	flags := p.flags(f, !p.o.flagBits && (p.o.flagNames || p.o.plainFlags))
	number := func(n uint64) string { return quote(strconv.FormatUint(n, 10)) }
	members := []struct {
		field byte
		ok    bool
		name  string
		value func() string
	}{
		{'f', true, "fd", func() string { return quote(fd) }},
		{'a', f.access != 0, "access", func() string { return quote(string(rune(f.access))) }},
		{'l', f.lock != 0, "lock", func() string { return quote(string(rune(f.lock))) }},
		{'t', true, "type", func() string { return quote(f.kind) }},
		{'d', !f.hasFileDev && f.device != "", "device", func() string { return quote(f.device) }},
		{'D', f.hasFileDev, "device_number", func() string { return quote("0x" + strconv.FormatUint(f.fileDev, 16)) }},
		{'r', f.hasRdev, "raw_device", func() string { return quote("0x" + strconv.FormatUint(f.rdev, 16)) }},
		{'s', f.hasSize, "size", func() string { return number(f.size) }},
		{'o', f.hasOffset, "offset", func() string { return number(f.offset) }},
		{'i', f.proto == "" && f.hasInode, "inode", func() string { return number(f.inode) }},
		{'k', f.hasNlink, "nlink", func() string { return strconv.FormatUint(f.nlink, 10) }},
		{'P', f.proto != "", "protocol", func() string { return quote(f.proto) }},
		{'G', flags != "", "flags", func() string { return quote(flags) }},
		{'n', true, "name", func() string { return quote(p.g.fileName(ctx, f)) }},
	}
	for _, m := range members {
		if m.ok && p.has(m.field) {
			b.add(m.name, m.value())
		}
	}
	if parts, _ := p.info(f, true, true); len(parts) > 0 && p.has('T') {
		in := &object{}
		for _, s := range parts {
			k, v, ok := strings.Cut(s, "=")
			switch {
			case !ok:
				in.add("state", quote(s))
			case k == "QR":
				in.add("recv_queue", v)
			default:
				in.add("send_queue", v)
			}
		}
		b.add("tcp_info", "{"+in.b.String()+"}")
	}
}

// json writes the processes as one object, or as one object for each file.
func (p *printer) json(ctx context.Context, list []*process) {
	if !p.o.jsonLines {
		fmt.Fprintf(p.out, `{"lsof_version":"%s","processes":[`, release)
	}
	for i, pr := range list {
		if ctx.Err() != nil {
			return
		}
		b := &object{}
		p.processObject(b, pr)
		if p.o.jsonLines {
			for _, f := range pr.files {
				line := &object{begun: true}
				p.fileObject(ctx, line, f)
				p.out.WriteString("{" + b.b.String() + line.b.String() + "}\n")
			}
			continue
		}
		if i > 0 {
			p.out.WriteByte(',')
		}
		p.out.WriteString("{" + b.b.String() + `,"files":[`)
		for j, f := range pr.files {
			if j > 0 {
				p.out.WriteByte(',')
			}
			one := &object{}
			p.fileObject(ctx, one, f)
			p.out.WriteString("{" + one.b.String() + "}")
		}
		p.out.WriteString("]}")
	}
	if !p.o.jsonLines {
		p.out.WriteString("]}\n")
	}
}

// release is the release of lsof that the applet follows.
const release = "4.99.7"

// print writes one listing.
func (p *printer) print(ctx context.Context, list []*process) {
	switch {
	case p.o.json || p.o.jsonLines:
		p.json(ctx, list)
	case p.o.terse:
		p.terse(list)
	case p.o.fields != "":
		p.fields(ctx, list)
	case len(list) > 0:
		p.table(ctx, list)
	}
}
