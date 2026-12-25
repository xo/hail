// Package pr is the applet pr, which follows pr of GNU coreutils (D47,
// D51). It splits files into pages with a header and a trailer, and can
// set the lines in columns, number them and merge files side by side.
//
// The layout follows what the reference writes, found by running it. No
// code of GNU is in it.
package pr

import (
	"bufio"
	"context"
	"errors"
	"io"
	"io/fs"
	"strconv"
	"strings"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/date"
)

// Pr is the applet pr.
var Pr = &applet.Command{Name: "pr", Run: run}

// tabSpec is the CHAR and the WIDTH of -e and -i.
type tabSpec struct {
	set   bool
	char  byte
	width int
}

// options holds what the flags of pr ask for.
type options struct {
	columns      int
	columnsSet   bool
	across       bool
	showCtl      bool
	showOctal    bool
	double       bool
	dateFormat   string
	expand       tabSpec
	outTabs      tabSpec
	formFeed     bool
	header       string
	headerSet    bool
	join         bool
	length       int
	merge        bool
	number       bool
	numSep       byte
	numDigits    int
	firstLine    int
	firstLineSet bool
	indent       int
	noWarn       bool
	sepChar      bool
	sepCharValue string
	sepString    string
	sepStringSet bool
	omitHeader   bool
	omitPaging   bool
	width        int
	widthSet     bool
	pageWidth    int
	pageWidthSet bool
	// cut is true when -W comes after -w, so that pr cuts the lines of one
	// column.
	cut       bool
	firstPage int
	lastPage  int
	pagesSet  bool
}

// pr is one run of pr.
type pr struct {
	ctx context.Context
	inv *applet.Invocation
	o   options
	out *bufio.Writer

	// The layout, from the options.
	header    bool   // write a header and a trailer on each page
	body      int    // lines of a page between the header and the trailer
	rows      int    // rows of text on a page
	lineWidth int    // the width of a line: -w or -W, 72 by default
	colWidth  int    // the width of a column
	numWidth  int    // the width of a line number and its separator
	align     bool   // pad each column to its width and cut what is longer
	sep       string // the text between two columns
	tabular   bool   // the lines are set in columns or merged
	status    int
	lineNo    int            // the number of the next line, for -n
	loc       *time.Location // the time zone of TZ, read at the first header
}

// line is a line of the input. ff is set when a form feed ended it.
// breakOnly marks a form feed at the start of a line, which ends the page
// of the line before it and is no line itself.
type line struct {
	text      []byte
	ff        bool
	breakOnly bool
	// noEOL marks a line that ended with no newline: at the end of the
	// file, or at a form feed after its text. eof marks the first.
	noEOL bool
	eof   bool
}

// errStop ends pr after a usage error that it reported.
var errStop = errors.New("stop")

// run runs pr.
func run(ctx context.Context, inv *applet.Invocation) applet.Result {
	o := options{columns: 1, length: 66, width: 72, pageWidth: 72, numSep: '\t', numDigits: 5,
		firstLine: 1, firstPage: 1, dateFormat: "%Y-%m-%d %H:%M",
		expand: tabSpec{char: '\t', width: 8}, outTabs: tabSpec{char: '\t', width: 8}}
	args, res, ok := preparse(inv, &o)
	if !ok {
		return res
	}
	sub := *inv
	sub.Args = append(inv.Args[:1:1], args...)
	files, res, ok := sub.Parse(applet.Spec{
		Usage:    "split files into pages, or set them in columns, for printing",
		Operands: "[FILE]...",
		LongOptions: []string{"pages", "columns", "across", "show-control-chars", "double-space",
			"date-format", "expand-tabs", "form-feed", "header", "output-tabs", "join-lines",
			"length", "merge", "number-lines", "first-line-number", "indent", "no-file-warnings",
			"separator", "sep-string", "omit-header", "omit-pagination", "show-nonprinting",
			"width", "page-width", "help", "version"},
		Flags: flags(inv, &o),
	})
	if !ok {
		return res
	}
	if o.columnsSet && o.merge && o.columns > 1 {
		inv.Errorf("cannot specify number of columns when printing in parallel")
		return applet.Exit(1)
	}
	if o.across && o.merge {
		inv.Errorf("cannot specify both printing across and printing in parallel")
		return applet.Exit(1)
	}
	p := &pr{ctx: ctx, inv: inv, o: o}
	p.layout()
	if len(files) == 0 {
		files = []string{"-"}
	}
	if k := p.o.columns; p.tabular {
		width := p.lineWidth
		if o.merge {
			k = len(files)
			width -= p.numWidth
		}
		if (width-(k-1)*len(p.sep))/k < 1 {
			inv.Errorf("page width too narrow")
			return applet.Exit(1)
		}
	}
	p.out = bufio.NewWriterSize(inv.Stdout, 64*1024)
	var err error
	if o.merge {
		err = p.mergeFiles(files)
	} else {
		for _, name := range files {
			if err = p.file(name); err != nil {
				break
			}
		}
	}
	if ferr := p.out.Flush(); ferr != nil && err == nil {
		err = ferr
	}
	switch {
	case ctx.Err() != nil:
		return applet.Canceled(ctx)
	case err != nil:
		return inv.WriteError(err)
	}
	return applet.Exit(p.status)
}

// layout works out the sizes of the page and the columns.
func (p *pr) layout() {
	o := &p.o
	if o.omitPaging && o.length <= 10 {
		// With a page too short for a header, -T is -t: it keeps the
		// form feeds of the input.
		o.omitPaging, o.omitHeader = false, true
	}
	p.header = !o.omitHeader && !o.omitPaging && o.length > 10
	p.body = o.length
	if p.header {
		p.body = o.length - 10
	}
	p.rows = p.body
	if o.double {
		p.rows = max(p.body/2, 1)
	}
	p.tabular = o.columns > 1 || o.merge
	p.lineWidth = 72
	switch {
	case o.pageWidthSet:
		p.lineWidth = o.pageWidth
	case o.widthSet:
		p.lineWidth = o.width
	}
	switch {
	case o.sepStringSet:
		p.sep = o.sepString
	case o.sepChar:
		// -s alone is a tab, or nothing with -w or -W.
		p.sep = o.sepCharValue
		if p.sep == "" && !o.widthSet && !o.pageWidthSet {
			p.sep = "\t"
		}
	case o.join:
		p.sep = "\t"
	default:
		p.sep = " "
	}
	if o.number {
		if o.numSep == '\t' {
			p.numWidth = (o.numDigits/8 + 1) * 8
		} else {
			p.numWidth = o.numDigits + 1
		}
	}
	// -s turns off the padding and the cut of the columns, unless -w, -W
	// or -S is given.
	p.align = !o.join && !(o.sepChar && !o.sepStringSet && !o.widthSet && !o.pageWidthSet)
	if !p.tabular {
		p.align = o.cut && !o.join
		p.colWidth = p.lineWidth
		return
	}
	k := o.columns
	if o.merge {
		k = 0 // set for each run of merge
	}
	if k > 0 {
		p.colWidth = (p.lineWidth - (k-1)*len(p.sep)) / k
	}
}

// open opens the file name, or the standard input for "-". It reports
// an error that it cannot open unless -r is given, and returns nil.
func (p *pr) open(name string) (io.ReadCloser, time.Time) {
	if name == "-" {
		return io.NopCloser(p.inv.Stdin), p.inv.Now()
	}
	f, err := p.inv.Open(name)
	if err == nil {
		fi, serr := f.Stat()
		switch {
		case serr != nil:
			err = serr
		case fi.IsDir():
			f.Close()
			err = &fs.PathError{Op: "read", Path: name, Err: errIsDir}
		default:
			return f, fi.ModTime()
		}
	}
	p.status = 1
	if !p.o.noWarn {
		var pe *fs.PathError
		if errors.As(err, &pe) {
			pe.Path = name
		}
		p.inv.Error(err)
	}
	return nil, time.Time{}
}

// errIsDir is the error of a directory as a file.
var errIsDir = errors.New("is a directory")

// reader reads the lines of a file, split at newlines and form feeds.
type reader struct {
	r    *bufio.Reader
	err  error
	done bool
	// afterFF is set after a form feed. A newline right after one ends
	// no line.
	afterFF bool
}

// next returns the next line, or false at the end.
func (r *reader) next() (line, bool) {
	if r.done {
		return line{}, false
	}
	var buf []byte
	for {
		c, err := r.r.ReadByte()
		if err != nil {
			r.done = true
			if !errors.Is(err, io.EOF) {
				r.err = err
			}
			if len(buf) == 0 {
				return line{}, false
			}
			return line{text: buf, noEOL: true, eof: true}, true
		}
		if r.afterFF {
			r.afterFF = false
			if c == '\n' {
				continue
			}
		}
		switch c {
		case '\n':
			return line{text: buf}, true
		case '\f':
			// A form feed with no text before it on its line ends the
			// page and is no line itself.
			r.afterFF = true
			return line{text: buf, ff: true, breakOnly: len(buf) == 0, noEOL: len(buf) > 0}, true
		}
		buf = append(buf, c)
	}
}

// skipFF reads a form feed that comes right after a full page. It ends
// that page and no other.
func (r *reader) skipFF() {
	if r.done {
		return
	}
	if b, err := r.r.Peek(1); err == nil && b[0] == '\f' {
		r.r.ReadByte()
		r.afterFF = true
	}
}

// headerDate returns the date of the header for the time t.
func (p *pr) headerDate(t time.Time) string {
	if p.loc == nil {
		p.loc = p.inv.Zone()
	}
	s, _ := date.String(t.In(p.loc), p.o.dateFormat)
	return s
}

// file writes the pages of one file.
func (p *pr) file(name string) error {
	rc, mtime := p.open(name)
	if rc == nil {
		return nil
	}
	defer rc.Close()
	title := name
	if name == "-" {
		title = ""
	}
	if p.o.headerSet {
		title = p.o.header
	}
	r := &reader{r: bufio.NewReaderSize(rc, 64*1024)}
	pg := &pager{p: p, title: title, date: p.headerDate(mtime)}
	p.lineNo = 1
	k := p.o.columns
	page := 1
	check, sawFF, prevFull := true, false, false
	for {
		if err := p.ctx.Err(); err != nil {
			return err
		}
		atEnd := r.done
		// Read the lines of one page. ff is set when a form feed ended
		// it.
		want := p.rows * k
		var lines []line
		ff := false
		for len(lines) < want {
			l, ok := r.next()
			if !ok {
				break
			}
			if l.breakOnly {
				if prevFull && len(lines) > 0 && (!p.o.across && len(lines)%p.rows == 0 || p.o.across && len(lines) < k) {
					// After a full page, the reference skips a form
					// feed that comes at the end of a column of down
					// columns, or in the first row of -a.
					continue
				}
				ff = true
				break
			}
			if (l.eof || l.ff) && p.vanishCell(l.text, p.colWidth) {
				// A line that ends with no newline, whose first
				// character does not fit in its column, is as the end
				// of the file, or as the form feed that ends it in
				// down columns.
				ff = l.ff && !p.o.across
				break
			}
			if p.vanishes(l.text) {
				if l.ff {
					ff = true
					break
				}
				continue
			}
			lines = append(lines, l)
			if l.ff {
				ff = true
				break
			}
		}
		if len(lines) == want && !ff {
			r.skipFF()
		}
		if r.err != nil {
			p.inv.Error(&fs.PathError{Op: "read", Path: name, Err: r.err})
			p.status = 1
			return nil
		}
		if len(lines) == 0 && !ff {
			if !atEnd {
				// The reference counts the page that it starts
				// before it finds the end of the file.
				page++
			}
			break
		}
		// After a form feed, with -a in columns, the reference checks
		// no count.
		sawFF = sawFF || ff
		check = check && !(sawFF && p.o.across && k > 1)
		show := p.selected(page)
		if show && p.o.firstLineSet && page == p.o.firstPage {
			p.lineNo = p.o.firstLine
		}
		rows := p.arrange(lines, k)
		pg.short = k > 1 && len(lines) < want && (!p.o.across || len(lines)%k != 0)
		prevFull = len(lines) == want && !ff
		if show {
			if err := pg.write(page, rows, ff); err != nil {
				return err
			}
		}
		page++
	}
	if check {
		p.checkPages(page - 1)
	}
	return nil
}

// checkPages reports a first page of +FIRST_PAGE after the last page, of
// the count pages. An empty file counts as one page.
func (p *pr) checkPages(pages int) {
	pages = max(pages, 1)
	if p.o.pagesSet && p.o.firstPage > pages {
		p.inv.Errorf("starting page number %d exceeds page count %d", p.o.firstPage, pages)
	}
}

// selected reports whether the page number page is in the range of
// +FIRST:LAST.
func (p *pr) selected(page int) bool {
	return page >= p.o.firstPage && (p.o.lastPage == 0 || page <= p.o.lastPage)
}

// cell is one line in a column of a row, with its line number.
type cell struct {
	text   []byte
	number int
	empty  bool // a column without a line, in a merge
	// gone marks an empty cell of a file whose end a merge found in an
	// earlier row.
	gone bool
	// noEOL marks a line that ended with no newline.
	noEOL bool
	// vanish marks a line whose first character does not fit in its
	// column. It writes nothing and takes no number.
	vanish bool
	// eof marks the last line of a file with no newline. next is the
	// number of the line that a merge starts after it in the first
	// file.
	eof  bool
	next int
}

// arrange sets the lines of a page in rows of k columns: down the
// columns, balanced on a page that is not full, or across them with -a.
func (p *pr) arrange(lines []line, k int) [][]cell {
	cells := make([]cell, len(lines))
	for i, l := range lines {
		cells[i] = cell{text: l.text, number: p.lineNo, noEOL: l.noEOL}
		if p.vanishCell(l.text, p.colWidth) {
			cells[i].vanish = true
			continue
		}
		p.lineNo++
	}
	if k == 1 {
		rows := make([][]cell, len(cells))
		for i := range cells {
			rows[i] = cells[i : i+1]
		}
		return rows
	}
	n := len(cells)
	if p.o.across {
		var rows [][]cell
		for i := 0; i < n; i += k {
			rows = append(rows, cells[i:min(i+k, n)])
		}
		return rows
	}
	// The columns hold n/k lines each, and the first n%k one more.
	sizes := make([]int, k)
	if n >= p.rows*k {
		for c := range sizes {
			sizes[c] = p.rows
		}
	} else {
		for c := range sizes {
			sizes[c] = n / k
			if c < n%k {
				sizes[c]++
			}
		}
	}
	var cols [][]cell
	i := 0
	for _, s := range sizes {
		cols = append(cols, cells[i:i+s])
		i += s
	}
	var rows [][]cell
	for r := 0; r < sizes[0]; r++ {
		var row []cell
		for _, col := range cols {
			if r < len(col) {
				row = append(row, col[r])
			}
		}
		rows = append(rows, row)
	}
	return rows
}

// pager writes the pages of one file, or of one merge.
type pager struct {
	p     *pr
	title string
	date  string
	// short is set for a page of columns that the input did not fill,
	// unless -a fills its last row.
	short bool
}

// write writes one page with the rows rows. ff is set when a form feed of
// the input ended the page, which then ends with a form feed when there is
// no header, unless -T is given.
func (pg *pager) write(page int, rows [][]cell, ff bool) error {
	p := pg.p
	out := p.out
	margin := func() {
		if !p.tabular && !p.o.outTabs.set {
			// In a single column without -i, the margin is spaces.
			out.WriteString(strings.Repeat(" ", p.o.indent))
			return
		}
		w := p.newLine()
		w.space(p.o.indent)
		w.flush()
	}
	if p.header {
		margin()
		out.WriteString("\n\n")
		out.WriteString(strings.Repeat(" ", p.o.indent) + pg.headerLine(page) + "\n\n\n")
	}
	n := 0
	for i, row := range rows {
		if err := p.ctx.Err(); err != nil {
			return err
		}
		// A row of -a that writes no character writes no line and
		// takes no place on the page, but -d still writes its empty
		// line.
		if !p.o.across || !p.align || !allVanish(row) {
			if err := p.row(row); err != nil {
				return err
			}
			n++
		}
		// Without a header, the last row of a page has no blank line
		// after it when its last line ended with no newline, or when
		// the columns are short.
		last := !p.header && i == len(rows)-1 && (pg.short || row[len(row)-1].noEOL)
		if p.o.merge {
			// In a merge, the row must hold a line with a newline.
			last = !p.header && i == len(rows)-1 && !endsLine(row)
		}
		if p.o.double && !last {
			out.WriteByte('\n')
			n++
		}
	}
	if p.header {
		full := p.rows
		if p.o.double {
			full *= 2
		}
		if p.o.formFeed && len(rows) == 0 {
			// A page with no line has one empty line.
			out.WriteByte('\n')
			if p.o.double {
				out.WriteByte('\n')
			}
		}
		if p.o.formFeed {
			// A short page of double lines in one column, in a merge or
			// across columns with a full last row gets one more empty
			// line, when a line of its last row ended with a newline.
			if p.o.double && n < full && (!p.tabular || p.o.merge || p.o.across && !pg.short) && len(rows) > 0 && endsLine(rows[len(rows)-1]) {
				out.WriteByte('\n')
			}
			out.WriteByte('\f')
		} else {
			for ; n < full; n++ {
				out.WriteByte('\n')
			}
			out.WriteString("\n\n\n\n\n")
		}
	}
	if !p.header && ff && !p.o.omitPaging {
		out.WriteByte('\f')
	}
	return nil
}

// endsLine reports whether a cell of the row row holds a line that ended
// with a newline.
func endsLine(row []cell) bool {
	for _, c := range row {
		if !c.empty && !c.noEOL {
			return true
		}
	}
	return false
}

// headerLine returns the line of the header of the page page: the date,
// the title in the middle and the number of the page.
func (pg *pager) headerLine(page int) string {
	num := "Page " + strconv.Itoa(page)
	avail := pg.p.lineWidth - len(pg.date) - len(num) - len(pg.title)
	left := avail / 2
	right := avail - left
	if left < 1 {
		left = 1
	}
	if right < 1 {
		right = 1
	}
	return pg.date + strings.Repeat(" ", left) + pg.title + strings.Repeat(" ", right) + num
}
