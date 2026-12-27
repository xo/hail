package rar

import (
	"bytes"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/xo/hail/vfs"
	"github.com/xo/magic/compress/rar"
)

// pattern is what the command i searches for.
type pattern struct {
	// text is the text, in lower case unless exact is true. For hex it holds
	// bytes.
	text       string
	exact, hex bool
	// never is true for hexadecimal text that names no bytes, which matches
	// nothing.
	never bool
	// all takes each file, without a line of what is in it.
	all bool
}

// parsePattern reads the text after the command i: letters, "=" and the text to
// find, or only the text.
func parsePattern(s string) (pattern, bool) {
	var n pattern
	letters, text, ok := strings.Cut(s, "=")
	if !ok {
		letters, text = "", s
	}
	for _, c := range strings.ToLower(letters) {
		// As in RAR, the last letter holds.
		switch c {
		case 'i':
			n.exact, n.hex = false, false
		case 'c':
			n.exact, n.hex = true, false
		case 'h':
			n.exact, n.hex = true, true
		case 't':
			// Unix has only one table of characters.
		default:
			return n, false
		}
	}
	n.all = text == ""
	switch {
	case n.hex:
		text = strings.ReplaceAll(text, " ", "")
		n.never = strings.Trim(strings.ToLower(text), "0123456789abcdef") != ""
		if !n.never {
			b, _ := hex.DecodeString(text[:len(text)/2*2])
			text = string(b)
		}
	case !n.exact:
		text = strings.Map(unicode.ToLower, text)
	}
	n.text = text
	return n, true
}

// longest returns the most bytes that a match takes.
func (n *pattern) longest() int {
	if n.exact {
		return len(n.text)
	}
	return utf8.RuneCountInString(n.text) * utf8.UTFMax
}

// index returns the place of the first match in b, or -1.
func (n *pattern) index(b []byte) int {
	if n.exact {
		return bytes.Index(b, []byte(n.text))
	}
	first, _ := utf8.DecodeRuneInString(n.text)
	for i, c := range b {
		if c < utf8.RuneSelf {
			if 'A' <= c && c <= 'Z' {
				c += 'a' - 'A'
			}
			if first != rune(c) {
				continue
			}
		}
		if n.matches(b[i:]) {
			return i
		}
	}
	return -1
}

// matches reports whether b starts with the text in any case.
func (n *pattern) matches(b []byte) bool {
	for _, want := range n.text {
		r, size := utf8.DecodeRune(b)
		if size == 0 || r == utf8.RuneError && size == 1 || unicode.ToLower(r) != want {
			return false
		}
		b = b[size:]
	}
	return true
}

const (
	// textBefore and textWidth are the characters before the match and in all
	// of the line of a match, and hexAround the bytes on each side of it.
	textBefore = 50
	textWidth  = 69
	hexAround  = 5
)

// line returns the line of the match at the place at of b, which ends where the
// file or the line ends.
func (n *pattern) line(b []byte, at int) string {
	if n.hex {
		return n.hexLine(b, at)
	}
	start := at
	for range textBefore {
		r, size := utf8.DecodeLastRune(b[:start])
		if size == 0 || r == '\n' || r == '\r' || r == 0 {
			break
		}
		start -= size
	}
	b = bytes.TrimLeftFunc(b[start:], func(r rune) bool { return r <= ' ' })
	// RAR writes a space for each byte that is not a character, and one for the
	// end of the file.
	var s strings.Builder
	width := 0
	for left := len(b) + 1; width < textWidth && width < left; width++ {
		r, size := utf8.DecodeRune(b)
		switch {
		case size == 0 || r < ' ':
			r = ' '
		case r == utf8.RuneError && size == 1:
			r = '?'
		}
		s.WriteRune(r)
		b = b[size:]
	}
	return shown(s.String())
}

// hexLine returns the line of the bytes of a match: as characters of Latin-1,
// and as hexadecimal numbers with "-" between those of the match.
func (n *pattern) hexLine(b []byte, at int) string {
	from, end := max(at-hexAround, 0), at+len(n.text)
	var text, numbers strings.Builder
	for i := from; i < min(end+hexAround, len(b)); i++ {
		c := rune(b[i])
		switch {
		case c == '\t' || c == '\n' || c == '\r':
			c = ' '
		case c < ' ':
			c = '?'
		}
		text.WriteRune(c)
		switch {
		case i == from:
		case i > at && i < end:
			numbers.WriteByte('-')
		default:
			numbers.WriteByte(' ')
		}
		fmt.Fprintf(&numbers, "%02x", b[i])
	}
	return shown(text.String()) + " ( " + numbers.String() + " )"
}

// finder finds the first match in a stream.
type finder struct {
	n *pattern
	// report takes the line of the match.
	report func(line string)
	// buf holds the data that a match or its line can still need.
	buf  []byte
	at   int
	done bool
}

// newFinder returns the finder of the pattern n.
func newFinder(n *pattern, report func(line string)) *finder {
	return &finder{n: n, report: report, at: -1, done: n.never}
}

// Write implements io.Writer.
func (f *finder) Write(b []byte) (int, error) {
	if !f.done {
		f.buf = append(f.buf, b...)
		f.look(false)
	}
	return len(b), nil
}

// look searches the data that is there. last is true at the end of the stream.
func (f *finder) look(last bool) {
	if f.done {
		return
	}
	if f.at < 0 {
		f.at = f.n.index(f.buf)
	}
	const around = textWidth * utf8.UTFMax
	switch {
	case f.at >= 0 && (last || len(f.buf) >= f.at+f.n.longest()+around):
		f.done = true
		f.report(f.n.line(f.buf, f.at))
		f.buf = nil
	case f.at < 0:
		// The next match can start in the last bytes, and its line before them.
		if keep := f.n.longest() + around; len(f.buf) > keep {
			f.buf = append(f.buf[:0], f.buf[len(f.buf)-keep:]...)
		}
	}
}

// findText runs the command i.
func (p *program) findText() error {
	done := map[string]bool{}
	files := p.archiveNames()
	if p.o.recurse || p.o.recurseWild && hasWildcard(p.o.archive) {
		files = p.archivesBelow()
	}
	first := true
	for _, name := range files {
		if err := p.ctx.Err(); err != nil {
			return err
		}
		if !first {
			p.say("\n")
		}
		first = false
		if done[name] {
			continue
		}
		x, err := p.findIn(name)
		if x != nil {
			for _, v := range x.a.vols {
				done[v.path] = true
			}
		}
		if err != nil {
			return err
		}
	}
	p.done("Done")
	return nil
}

// findIn runs the command i on the archive name.
func (p *program) findIn(name string) (*extractor, error) {
	a, err := p.open(name, true)
	if err != nil {
		return nil, p.openFailed(name, err, true)
	}
	defer a.close()
	x := &extractor{p: p, a: a, buf: make([]byte, 64<<10)}
	if a.damaged || a.cut {
		a.writeDamage()
	}
	if err := p.showComment(a.r); err != nil {
		return x, err
	}
	if err := x.logStart(name); err != nil {
		return x, err
	}
	for i, f := range a.r.Files {
		if err := p.ctx.Err(); err != nil {
			return x, err
		}
		if f.Dir || !p.wants(f, a.r.Format) {
			continue
		}
		if err := x.file(i, f); err != nil {
			return x, err
		}
	}
	return x, nil
}

// partStep is how much of a file in volumes the command i reads at once, so
// that the line of a match comes before those of the volumes after it.
const partStep = 4 << 10

// search searches the file i, for the command i. It reads all of the file, to
// check it.
func (x *extractor) search(i int, f *rar.File) error {
	p := x.p
	// As in RAR, the line names the volume where the file starts.
	from := x.a.vols[x.vol].path
	found := func(line string) {
		p.say("\nFound  %s / %s", shown(from), shown(f.Name))
		if line != "" {
			p.say("\n  %s", line)
		}
	}
	if p.o.find.all {
		found("")
	}
	_, last := x.volumesOf(i)
	advance := func(to int) error {
		for x.vol < to {
			if err := x.goTo(x.vol + 1); err != nil {
				return err
			}
			p.line("\n%-10s  %s", "...", pad(f.Name, 56))
		}
		return nil
	}
	err := x.searchData(f, last, newFinder(&p.o.find, found), advance)
	switch {
	case p.ctx.Err() != nil:
		return p.ctx.Err()
	case err == nil:
		return advance(last)
	case errors.Is(err, errAbort):
		return err
	case errors.Is(err, rar.ErrVolume):
		p.complain("\nCannot find volume %s", shown(x.a.missing))
		p.count(statusOpen)
		x.checksum(f, statusOpen)
	case errors.Is(err, rar.ErrUnsupported):
		p.complain("\nUnknown method in %s", shown(f.Name))
		p.count(statusFatal)
	default:
		x.checksum(f, statusChecksum)
	}
	return nil
}

// searchData gives the data of the file f to the finder w. advance goes on to
// a later volume, up to the volume last.
func (x *extractor) searchData(f *rar.File, last int, w *finder, advance func(to int) error) error {
	p := x.p
	if f.Link != rar.LinkNone && f.Link != rar.LinkCopy || p.o.find.all {
		w.done = true
	}
	if f.Link != rar.LinkNone && f.Linkname != "" && f.Link != rar.LinkCopy {
		return nil
	}
	if err := p.checkMemory(f); err != nil {
		return err
	}
	rc, err := x.source(f)
	if err != nil {
		return err
	}
	defer func() { _ = rc.Close() }()
	buf := x.buf
	if last > x.vol {
		buf = buf[:partStep]
	}
	for {
		if err := p.ctx.Err(); err != nil {
			return err
		}
		n, err := rc.Read(buf)
		if n > 0 {
			_, _ = w.Write(buf[:n]) // It gives no error.
		}
		if err == io.EOF {
			w.look(true)
			return nil
		}
		if err != nil {
			w.look(true)
			return err
		}
		v := x.vol
		for v < last && x.a.vols[v+1].position() > 0 {
			v++
		}
		if err := advance(v); err != nil {
			return err
		}
	}
}

// archivesBelow returns the archives that the first name takes in its folder
// and in the folders below it, for -r.
func (p *program) archivesBelow() []string {
	dir, mask := path.Split(p.o.archive)
	if !strings.Contains(mask, ".") {
		mask += ".rar"
	}
	var all []string
	var above []fs.FileInfo
	var walk func(dir string)
	walk = func(dir string) {
		names, err := p.readDir(dir)
		if err != nil {
			p.fail(statusOpen, "Cannot read contents of", path.Clean(p.inv.Abs(dir)), err)
			return
		}
		for _, n := range names {
			if p.ctx.Err() != nil {
				return
			}
			fi, err := p.inv.Stat(dir + n)
			switch {
			case err != nil:
			case !fi.IsDir():
				if matchText(mask, n) {
					all = append(all, dir+n)
				}
			case len(above) < maxDepth && !slices.ContainsFunc(above, func(a fs.FileInfo) bool { return vfs.SameFile(a, fi) }):
				above = append(above, fi)
				walk(dir + n + "/")
				above = above[:len(above)-1]
			}
		}
	}
	walk(dir)
	return all
}
