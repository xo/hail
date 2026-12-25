package ls

import (
	"io/fs"
	"strconv"
	"strings"
	"time"

	"github.com/xo/hail/applets/internal/mode"
	"github.com/xo/hail/vfs"
)

// itoa returns n in decimal.
func itoa[T int | int64 | uint64](n T) string {
	if n < 0 {
		return "-" + strconv.FormatUint(uint64(-n), 10)
	}
	return strconv.FormatUint(uint64(n), 10)
}

// cell is what ls shows of one entry.
type cell struct {
	e *entry
	// name is the quoted name, and width its columns, with the column
	// that aligns it with quoted names.
	name  string
	width int
	pad   bool
	// ind is the character after the name, or 0.
	ind byte
	// inode, blocks and context are the fields before the name.
	inode, blocks, context string
}

// show writes the entries es. dir is true for the entries of a directory,
// which get a total with -l and -s. The entries extra count in the widths
// of the fields, but ls does not write them: GNU ls aligns the files of
// the command line with its directories.
func (l *lister) show(es []*entry, dir bool, extra []*entry) {
	o := l.o
	n := len(es)
	es = append(es[:n:n], extra...)
	cells := make([]cell, len(es))
	anyQuoted := false
	var total uint64
	for i, e := range es {
		c := &cells[i]
		c.e = e
		c.name, c.width = l.q.Quote(e.name)
		if quoted(e.name, c.name) && i < n {
			anyQuoted = true
		}
		if o.format != formatLong {
			c.ind = l.indicator(e.mode(), e.info != nil || (!e.failed || e.typ&fs.ModeSymlink != 0) && e.typ != 0 || e.isDir())
		}
		if o.inode {
			c.inode = "?"
			if e.st != nil {
				c.inode = itoa(e.st.Ino)
			}
		}
		if o.size {
			c.blocks = "?"
			if e.st != nil {
				c.blocks = l.blocks.Format(uint64(e.st.Blocks) * 512)
				if i < n {
					total += uint64(e.st.Blocks) * 512
				}
			}
		}
		if o.context {
			c.context = "?"
		}
	}
	if l.align && anyQuoted {
		for i := range cells {
			if !quoted(cells[i].e.name, cells[i].name) {
				cells[i].pad = true
				cells[i].width++
			}
		}
	}
	if dir && (o.format == formatLong || o.size) {
		if o.format == formatLong && !o.size {
			for _, e := range es {
				if e.st != nil {
					total += uint64(e.st.Blocks) * 512
				}
			}
		}
		if o.dired {
			l.write("  ")
		}
		l.write("total " + l.blocks.Format(total) + l.eol())
	}
	inode, blk, ctx := l.prefixWidths(cells)
	switch o.format {
	case formatLong:
		l.long(cells, n, inode, blk, ctx)
	case formatColumns, formatAcross:
		l.columns(cells[:n], o.format == formatColumns, inode, blk, ctx)
	case formatCommas:
		l.commas(cells[:n])
	default:
		l.single(cells[:n], inode, blk, ctx)
	}
}

// indicator returns the character that -F, -p or --file-type adds after a
// file of the mode m, or 0. known is false when the kind is not known.
func (l *lister) indicator(m fs.FileMode, known bool) byte {
	ind := l.o.indicator
	if ind == indNone || !known {
		return 0
	}
	switch {
	case m.IsDir():
		return '/'
	case ind == indSlash:
		return 0
	case m&fs.ModeSymlink != 0:
		return '@'
	case m&fs.ModeNamedPipe != 0:
		return '|'
	case m&fs.ModeSocket != 0:
		return '='
	case m.IsRegular() && ind == indClassify && m&0o111 != 0:
		return '*'
	}
	return 0
}

// prefixWidths returns the widths of the fields before the names, aligned
// in each format but -m.
func (l *lister) prefixWidths(cells []cell) (inode, blk, ctx int) {
	if l.o.format == formatCommas {
		return 0, 0, 0
	}
	for _, c := range cells {
		inode = max(inode, len(c.inode))
		blk = max(blk, len(c.blocks))
		ctx = max(ctx, len(c.context))
	}
	return inode, blk, ctx
}

// cellWidth returns the columns that the cell c takes, with its prefix.
func (l *lister) cellWidth(c *cell, inode, blk, ctx int) int {
	w := c.width
	if l.o.inode {
		w += max(inode, len(c.inode)) + 1
	}
	if l.o.size {
		w += max(blk, len(c.blocks)) + 1
	}
	if l.o.context {
		w += max(ctx, len(c.context)) + 1
	}
	if c.ind != 0 {
		w++
	}
	return w
}

// pad returns s aligned in width columns, to the right or the left.
func pad(s string, width int, right bool) string {
	if len(s) >= width {
		return s
	}
	if right {
		return strings.Repeat(" ", width-len(s)) + s
	}
	return s + strings.Repeat(" ", width-len(s))
}

// writeCell writes the cell c at the column col, with its prefix, its name
// and its indicator.
func (l *lister) writeCell(c *cell, col, inode, blk, ctx int) {
	o := l.o
	var p strings.Builder
	if o.inode {
		p.WriteString(pad(c.inode, inode, true) + " ")
	}
	if o.size {
		p.WriteString(pad(c.blocks, blk, true) + " ")
	}
	if o.context {
		p.WriteString(pad(c.context, ctx, false) + " ")
	}
	if l.colors != nil {
		var b strings.Builder
		l.colors.normal(&b)
		l.write(b.String())
	}
	l.write(p.String())
	l.writeName(c, col+p.Len())
	if c.ind != 0 {
		l.write(string(c.ind))
	}
}

// btoi returns 1 for true and 0 for false.
func btoi(b bool) int {
	if b {
		return 1
	}
	return 0
}

// writeName writes the name of the cell c, which starts at the column col,
// with its colors and its link.
func (l *lister) writeName(c *cell, col int) {
	if c.pad {
		l.write(" ")
		col++
	}
	var b strings.Builder
	open, end := l.hyperlink(c.e.path)
	t := open + c.name + end
	if l.colors != nil {
		seq, ok := l.nameSeq(c.e)
		l.colors.name(&b, t, seq, ok, col, l.o.width)
	} else {
		b.WriteString(t)
	}
	s := b.String()
	if l.o.dired {
		// The offsets count the name alone.
		i := strings.Index(s, c.name)
		l.write(s[:i])
		l.dired = append(l.dired, l.pos)
		l.write(c.name)
		l.dired = append(l.dired, l.pos)
		l.write(s[i+len(c.name):])
		return
	}
	l.write(s)
}

// nameSeq returns the color of the name of e, and false for no color.
func (l *lister) nameSeq(e *entry) (string, bool) {
	c := l.colors
	if e.failed {
		return c.get(cOrphan)
	}
	m := e.mode()
	if m&fs.ModeSymlink != 0 && (e.info != nil) {
		missing := e.targetInfo == nil
		switch {
		case c.target && !missing:
			ts, _ := vfsStat(e.targetInfo)
			return c.seq(e.name, e.targetInfo.Mode(), ts)
		case missing && (c.target || c.colored(cOrphan)):
			return c.get(cOrphan)
		}
		return c.get(cLink)
	}
	return c.seq(e.name, m, e.nlink())
}

// targetKind reports whether -l shows the kind of the file that a link
// names, in its color and its indicator. GNU ls reads the kind only when
// -F, --file-type or a color needs it.
func (l *lister) targetKind() bool {
	ind := l.o.indicator
	if ind == indFileType || ind == indClassify {
		return true
	}
	c := l.colors
	return c != nil && (c.target || c.colored(cOrphan) || c.colored(cMissing))
}

// targetSeq returns the color of the text of the link of e, for -l, and
// false for no color. When ls does not read the kind of the file that the
// link names, the kind is unknown and takes the color of or.
func (l *lister) targetSeq(e *entry) (string, bool) {
	c := l.colors
	if e.targetInfo == nil {
		if c.colored(cMissing) {
			return c.get(cMissing)
		}
		return c.get(cOrphan)
	}
	if !l.targetKind() {
		return c.get(cOrphan)
	}
	n, _ := vfsStat(e.targetInfo)
	return c.seq(e.target, e.targetInfo.Mode(), n)
}

// single writes one entry on each line.
func (l *lister) single(cells []cell, inode, blk, ctx int) {
	for i := range cells {
		l.writeCell(&cells[i], 0, inode, blk, ctx)
		l.write(l.eol())
	}
}

// commas writes the entries across, separated by commas.
func (l *lister) commas(cells []cell) {
	line := l.o.width
	pos := 0
	for i := range cells {
		c := &cells[i]
		w := l.cellWidth(c, 0, 0, 0)
		if i > 0 {
			extra := 1
			if i == len(cells)-1 {
				extra = 0
			}
			if line > 0 && pos+2+w+extra > line {
				l.write("," + l.eol())
				pos = 0
			} else {
				l.write(", ")
				pos += 2
			}
		}
		l.writeCell(c, pos, 0, 0, 0)
		pos += w
	}
	if len(cells) > 0 {
		l.write(l.eol())
	}
}

// layout returns the widths of the columns of the entries of the widths
// ws, for lines of line columns, or any length for 0: the most columns
// that fit. byCols fills the columns down and then across.
func layout(ws []int, line int, byCols bool) []int {
	n := len(ws)
	most := n
	if line > 0 {
		most = min(n, line/3+1)
	}
	for c := most; c > 1; c-- {
		rows := (n + c - 1) / c
		if byCols && (n+rows-1)/rows != c {
			continue
		}
		widths := make([]int, c)
		for i, w := range ws {
			col := i % c
			if byCols {
				col = i / rows
			}
			widths[col] = max(widths[col], w)
		}
		total := 2 * (c - 1)
		for _, w := range widths {
			total += w
		}
		if line == 0 || total <= line {
			return widths
		}
	}
	w := 0
	for _, x := range ws {
		w = max(w, x)
	}
	return []int{w}
}

// columns writes the entries in columns: down and then across when byCols
// is true, and across and then down otherwise.
func (l *lister) columns(cells []cell, byCols bool, inode, blk, ctx int) {
	if len(cells) == 0 {
		return
	}
	ws := make([]int, len(cells))
	for i := range cells {
		ws[i] = l.cellWidth(&cells[i], inode, blk, ctx)
	}
	widths := layout(ws, l.o.width, byCols)
	cols := len(widths)
	n := len(cells)
	rows := (n + cols - 1) / cols
	for r := 0; r < rows; r++ {
		pos := 0
		for c := 0; c < cols; c++ {
			i := r*cols + c
			if byCols {
				i = c*rows + r
			}
			if i >= n {
				break
			}
			l.writeCell(&cells[i], pos, inode, blk, ctx)
			next := r*cols + c + 1
			if byCols {
				next = (c+1)*rows + r
			}
			if c == cols-1 || next >= n {
				break
			}
			from := pos + ws[i]
			pos += widths[c] + 2
			l.indent(from, pos)
		}
		l.write(l.eol())
	}
}

// indent writes blanks from the column from to the column to, with tabs
// where a tab saves more than one space.
func (l *lister) indent(from, to int) {
	var b strings.Builder
	ts := l.o.tabsize
	for from < to {
		if ts > 0 && to/ts > (from+1)/ts {
			b.WriteByte('\t')
			from += ts - from%ts
			continue
		}
		b.WriteByte(' ')
		from++
	}
	l.write(b.String())
}

// row holds the fields of one line of -l.
type row struct {
	perm, nlink, owner, group, author, size, major, minor, time string
	device                                                      bool
}

// long writes the first n entries of cells in the long format. The others
// count in the widths.
func (l *lister) long(cells []cell, n, wInode, wBlk, wCtx int) {
	o := l.o
	rows := make([]row, len(cells))
	var wNlink, wOwner, wGroup, wAuthor, wSize, wMajor, wMinor int
	for i := range cells {
		e := cells[i].e
		r := &rows[i]
		r.perm, r.nlink, r.owner, r.group, r.author, r.size = "?", "?", "?", "?", "?", "?"
		if e.info != nil {
			m := e.info.Mode()
			r.perm = string(typeChar(m)) + mode.String(mode.FromFileMode(m))
		} else {
			r.perm = string(typeChar(e.typ)) + "?????????"
		}
		if e.st != nil {
			r.nlink = itoa(e.st.Nlink)
			r.owner = l.userName(e.st.UID)
			r.group = l.groupName(e.st.GID)
			r.author = r.owner
		} else if _, n, ok := vfs.FileID(e.info); ok {
			// Windows gives the number of links, and no owner.
			r.nlink = itoa(n)
		}
		if e.info != nil {
			m := e.info.Mode()
			if m&fs.ModeDevice != 0 && e.st != nil {
				r.device = true
				r.major, r.minor = itoa(major(e.st.Rdev)), itoa(minor(e.st.Rdev))
				wMajor = max(wMajor, len(r.major))
				wMinor = max(wMinor, len(r.minor))
			} else {
				r.size = l.sizes.Format(uint64(max(e.info.Size(), 0)))
			}
		}
		if t, ok := l.whenOK(e); ok && e.info != nil {
			r.time = l.times.format(t, l.now, l.loc)
		}
		wNlink = max(wNlink, len(r.nlink))
		wOwner = max(wOwner, len(r.owner))
		wGroup = max(wGroup, len(r.group))
		wAuthor = max(wAuthor, len(r.author))
		if !r.device {
			wSize = max(wSize, len(r.size))
		}
	}
	if wMajor > 0 {
		wSize = max(wSize, wMajor+2+wMinor)
	}
	// The width of a time that is not known is that of the time 0.
	wTime := len(l.times.format(timeZero, l.now, l.loc))
	for i := range cells[:n] {
		c := &cells[i]
		r := &rows[i]
		if o.dired {
			l.write("  ")
		}
		if l.colors != nil {
			var nb strings.Builder
			l.colors.normal(&nb)
			l.write(nb.String())
		}
		var b strings.Builder
		if o.inode {
			b.WriteString(pad(c.inode, wInode, true) + " ")
		}
		if o.size {
			b.WriteString(pad(c.blocks, wBlk, true) + " ")
		}
		b.WriteString(r.perm)
		b.WriteString(" " + pad(r.nlink, wNlink, true) + " ")
		if !o.noOwner {
			b.WriteString(pad(r.owner, wOwner, false) + " ")
		}
		if !o.noGroup {
			b.WriteString(pad(r.group, wGroup, false) + " ")
		}
		if o.author {
			b.WriteString(pad(r.author, wAuthor, false) + " ")
		}
		if o.context {
			b.WriteString(pad(c.context, wCtx, false) + " ")
		}
		if r.device {
			b.WriteString(pad(pad(r.major, wMajor, true)+", "+pad(r.minor, wMinor, true), wSize, true))
		} else {
			b.WriteString(pad(r.size, wSize, true))
		}
		if r.time == "" && (c.e.info == nil || c.e.failed || o.time == timeBirth) {
			b.WriteString(" " + pad("?", wTime, true) + " ")
		} else {
			b.WriteString(" " + r.time + " ")
		}
		col := len(b.String())
		l.write(b.String())
		l.writeName(c, col)
		if c.e.hasTarget {
			l.write(" -> ")
			t, _ := l.q.Quote(c.e.target)
			var tb strings.Builder
			if l.colors != nil {
				seq, ok := l.targetSeq(c.e)
				l.colors.name(&tb, t, seq, ok, 0, 0)
			} else {
				tb.WriteString(t)
			}
			l.write(tb.String())
			if c.e.targetInfo != nil && l.targetKind() {
				if ind := l.indicator(c.e.targetInfo.Mode(), true); ind != 0 {
					l.write(string(ind))
				}
			}
		} else if ind := l.indicator(c.e.mode(), c.e.info != nil); ind != 0 {
			l.write(string(ind))
		}
		l.write(l.eol())
	}
}

// timeZero is the time 0 of Unix.
var timeZero = time.Unix(0, 0)

// vfsStat returns the number of links of the file of info, or 1.
func vfsStat(info fs.FileInfo) (uint64, bool) {
	if st, ok := vfs.StatOf(info); ok {
		return st.Nlink, true
	}
	return 1, false
}

// typeChar returns the letter of the kind of a file of the mode m, as ls
// -l shows it.
func typeChar(m fs.FileMode) byte {
	switch {
	case m.IsDir():
		return 'd'
	case m&fs.ModeSymlink != 0:
		return 'l'
	case m&fs.ModeNamedPipe != 0:
		return 'p'
	case m&fs.ModeSocket != 0:
		return 's'
	case m&fs.ModeCharDevice != 0:
		return 'c'
	case m&fs.ModeDevice != 0:
		return 'b'
	case m&fs.ModeIrregular != 0:
		return '?'
	}
	return '-'
}

// major and minor return the parts of the device number dev, as Linux
// splits it.
func major(dev uint64) uint64 {
	return (dev>>8)&0xfff | (dev>>32)&^0xfff
}

func minor(dev uint64) uint64 {
	return dev&0xff | (dev>>12)&^0xff
}

// userName returns the name of the user uid, or its number.
func (l *lister) userName(uid int) string {
	if l.o.numeric {
		return itoa(uid)
	}
	if n, ok := l.users[uid]; ok {
		return n
	}
	n := itoa(uid)
	if u := l.inv.Host.Users; u != nil && uid >= 0 {
		if usr, err := u.LookupUser("", uid, true); err == nil {
			n = usr.Name
		}
	}
	l.users[uid] = n
	return n
}

// groupName returns the name of the group gid, or its number.
func (l *lister) groupName(gid int) string {
	if l.o.numeric {
		return itoa(gid)
	}
	if n, ok := l.groups[gid]; ok {
		return n
	}
	n := itoa(gid)
	if u := l.inv.Host.Users; u != nil && gid >= 0 {
		if g, err := u.LookupGroup("", gid, true); err == nil {
			n = g.Name
		}
	}
	l.groups[gid] = n
	return n
}
