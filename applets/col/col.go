// Package col is the applet col, which follows col of util-linux (D47,
// D51). It reads text for a printer that can move its paper back, such as the
// output of nroff, and writes the same page with moves forward only. A line
// holds the characters that landed on it, each with its column, and col writes
// a line when the text can no longer come back to it.
//
// The reference keeps a line in memory until its end. The applet writes the
// first part of a line that is longer than its memory, so that an input
// without an end needs a bounded memory.
package col

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"slices"
	"unicode"
	"unicode/utf8"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/ulopt"
	"github.com/xo/hail/applets/internal/width"
	"github.com/xo/ox"
)

// Col is the applet col.
var Col = &applet.Command{Name: "col", Run: run}

const (
	// defaultLines is the number of lines that col keeps, without -l. It is
	// the number of the manual. The reference keeps only 32.
	defaultLines = 128
	// margin is the number of half lines more that col keeps before it
	// writes the oldest ones, so that it writes them many at a time.
	margin = 32
	// maxWeight is the most characters and half lines that col keeps. A
	// text that needs more loses the way back to its oldest part.
	maxWeight = 1 << 20
)

// The characters that move the position or the paper. Each of the last three
// follows ESC.
const (
	backspace   = '\b'
	verticalTab = '\v'
	shiftOut    = 0x0e
	shiftIn     = 0x0f
	escape      = 0x1b

	reverseLine     = 0x07
	reverseHalfLine = 0x08
	forwardHalfLine = 0x09
)

// options holds what the flags ask for.
type options struct {
	noBackspaces bool
	fine         bool
	pass         bool
	// spaces writes each space as a space, and never as a tab.
	spaces bool
	// lines is the number of half lines to keep.
	lines int64
}

// run runs col.
func run(ctx context.Context, inv *applet.Invocation) applet.Result {
	o := options{lines: 2 * defaultLines}
	seen := ""
	space := func(name string) func(*ox.Context, string) error {
		return func(*ox.Context, string) error {
			if seen != "" && seen != name {
				inv.Errorf("options --%s and --%s cannot be combined", seen, name)
				return &applet.Stop{Status: 1}
			}
			seen = name
			o.spaces = name == "spaces"
			return nil
		}
	}
	operands, res, ok := ulopt.Parse(inv, applet.Spec{
		Usage:     "filter the reverse line feeds out of the standard input",
		HelpShort: "H",
		Flags: ox.Flags().
			Bool("no-backspaces", "write only the last character of each column", ox.Short("b"), ox.Bind(&o.noBackspaces)).
			Bool("fine", "write forward half line feeds", ox.Short("f"), ox.Bind(&o.fine)).
			Bool("pass", "pass the control characters that col does not know", ox.Short("p"), ox.Bind(&o.pass)).
			Var("tabs", "write tabs in place of spaces, which is the default", ox.HookT, ox.Short("h"), ox.NoArg(true, "true"), ox.Default(space("tabs"))).
			Var("spaces", "write spaces and no tabs", ox.HookT, ox.Short("x"), ox.NoArg(true, "true"), ox.Default(space("spaces"))).
			Var("lines", "keep at least NUM lines", ox.HookT, ox.Short("l"), ox.Spec("NUM"), ox.Default(func(_ *ox.Context, s string) error {
				n, err := ulopt.Uint(s, math.MaxInt32)
				if err != nil {
					ulopt.NumberError(inv, "bad -l argument", s, err)
					return &applet.Stop{Status: 1}
				}
				o.lines = 2 * int64(n)
				return nil
			})),
	})
	if !ok {
		return res
	}
	if len(operands) > 0 {
		return ulopt.Usage(inv, "bad usage")
	}
	f := &filter{
		o:     o,
		width: 1,
		in:    bufio.NewReaderSize(inv.Stdin, 64*1024),
		out:   bufio.NewWriterSize(inv.Stdout, 64*1024),
		utf8:  inv.UTF8(),
		warn:  func(format string, args ...any) { inv.Errorf("warning: "+format, args...) },
	}
	err := f.copy(ctx)
	if ctx.Err() != nil {
		return applet.Canceled(ctx)
	}
	// The text before an error of the input is good.
	f.finish()
	if ferr := f.out.Flush(); ferr != nil {
		return inv.WriteError(ferr)
	}
	if err != nil {
		inv.Errorf("read error: %s", applet.ErrorText(err))
		return applet.Exit(1)
	}
	return applet.Exit(0)
}

// cell is a character at a column of a line.
type cell struct {
	col int64
	r   rune
	// order is the place of the character among those of its line, in the
	// order of the text.
	order int32
	// width is the number of columns of the character.
	width uint8
	// alt is true for a character of the alternate set, after SO.
	alt bool
}

// line is a half line of the text. A nil line is empty.
type line struct {
	cells []cell
	// unsorted is true when a character came to the left of another one.
	unsorted bool
	// at is the column behind what is written of the line, when a part of
	// it is.
	at      int64
	partial bool
}

// filter holds the page that col reads. The number of a half line is even for
// a line and odd for the half line below it.
type filter struct {
	o    options
	in   *bufio.Reader
	out  *bufio.Writer
	utf8 bool
	warn func(format string, args ...any)

	// row, col and alt are the position and the set of the next character.
	row, col int64
	alt      bool
	// width is the number of columns of the last character, which a
	// backspace moves back.
	width int64
	// last is the lowest half line that the text reached.
	last int64

	// buf holds the half lines from first on. first is below 0 when the text
	// went above its first line. here is the half line of the last
	// character.
	buf         []*line
	first, here int64
	// up holds the half lines above the first line of the text until col
	// writes one of them: half line -1 first, then -2 and so on.
	up []*line
	// above is the number of half lines that the text added above its first
	// line. The reference keeps that many more in memory.
	above int64
	// weight counts the characters in buf, and its half lines.
	weight int

	// blanks counts the half lines feeds that wait for a character, and
	// written is the set of the last character that is written.
	blanks  int64
	written bool
	warned  bool
	long    bool
	// flushed is true after col wrote its first half line.
	flushed bool
}

// copy reads the input to its end.
func (f *filter) copy(ctx context.Context) error {
	for n := 0; ; n++ {
		if n&0xfff == 0 && ctx.Err() != nil {
			return ctx.Err() //nolint:wrapcheck // the caller tests ctx
		}
		c, bad, err := f.next()
		if err != nil {
			if errors.Is(err, io.EOF) {
				return nil
			}
			return err
		}
		if bad {
			f.putByte(c)
			continue
		}
		w := width.Rune(c)
		if w >= 0 && blank(c) {
			f.col += int64(w)
			continue
		}
		if w < 0 {
			known, err := f.control(c)
			if errors.Is(err, io.EOF) {
				return nil
			}
			if err != nil {
				return err
			}
			if known || !f.o.pass {
				continue
			}
		}
		f.put(c, max(w, 0))
	}
}

// putByte puts the byte b that is no character, as \xHH.
func (f *filter) putByte(b rune) {
	for _, r := range fmt.Sprintf("\\x%02x", b) {
		f.put(r, 1)
	}
}

// next reads the next character. bad is true for a byte that is not one.
func (f *filter) next() (c rune, bad bool, err error) {
	b, err := f.in.ReadByte()
	if err != nil {
		return 0, false, err //nolint:wrapcheck // the error of the input
	}
	if b < utf8.RuneSelf {
		return rune(b), false, nil
	}
	if !f.utf8 {
		return rune(b), true, nil
	}
	_ = f.in.UnreadByte()
	c, n, err := f.in.ReadRune()
	if err != nil {
		return 0, false, err //nolint:wrapcheck // as above
	}
	if c == utf8.RuneError && n == 1 {
		if f.cut(b) {
			// As in the reference, a character that the end of the
			// input cuts off is dropped.
			return 0, false, io.EOF
		}
		return rune(b), true, nil
	}
	return c, false, nil
}

// cut reports whether the byte b, which next read, starts a character that
// the end of the input cuts off.
func (f *filter) cut(b byte) bool {
	rest, err := f.in.Peek(utf8.UTFMax - 1)
	if err == nil {
		return false
	}
	return !utf8.FullRune(append([]byte{b}, rest...))
}

// blank reports whether c is white space that takes columns or ends a line,
// and that col turns into a move. The spaces that do not break a line are
// characters.
func blank(c rune) bool {
	switch c {
	case 0x2007, 0x202f, 0xa0:
		return false
	}
	return c == ' ' || c >= utf8.RuneSelf && unicode.IsSpace(c)
}

// control acts on the control character c, and reports false for
// one that col does not know.
func (f *filter) control(c rune) (bool, error) {
	switch c {
	case backspace:
		f.col = max(f.col-f.width, 0)
	case '\r':
		f.col = 0
	case '\n':
		f.row += 2
		f.col = 0
	case '\t':
		f.col = f.col&^7 + 8
	case verticalTab:
		f.row -= 2
	case shiftIn:
		f.alt = false
	case shiftOut:
		f.alt = true
	case escape:
		c, bad, err := f.next()
		if err != nil {
			return true, err
		}
		if bad {
			f.putByte(c)
			return true, nil
		}
		// Any other character after ESC is dropped.
		switch c {
		case reverseLine:
			f.row -= 2
		case reverseHalfLine:
			f.row--
		case forwardHalfLine:
			f.row++
		}
	case '\f':
		// col drops it, also with -p.
	default:
		return false, nil
	}
	f.last = max(f.last, f.row)
	return true, nil
}

// put puts the character c at the position, and moves behind it.
func (f *filter) put(c rune, w int) {
	// Without -f, a character of a half line goes to the line below.
	round := int64(0)
	if !f.o.fine {
		round = f.row & 1
	}
	target := f.row + round
	if len(f.buf) == 0 && !f.flushed {
		f.buf = append(f.buf, nil)
		f.weight++
	}
	if target < f.first {
		if f.flushed {
			if !f.warned {
				f.warned = true
				if target < 0 {
					f.warn("can't back up past first line.")
				} else {
					f.warn("can't back up -- line already flushed.")
				}
			}
			target = f.first
			f.row = target - round
		} else {
			f.weight += int(f.first - target)
			for ; f.first > target; f.first-- {
				f.up = append(f.up, nil)
			}
			f.above = -target
		}
	}
	for target >= f.end() {
		f.buf = append(f.buf, nil)
		f.weight++
		if f.weight > maxWeight {
			f.here = f.end() - 1
			f.bound()
		}
	}
	f.here = target
	// The number of the lines that wait is a part of the answer, because a
	// text can go back to them. So it is that of the reference.
	if n := f.here - f.first - f.above - f.o.lines; n >= margin {
		f.flushTo(f.first + n)
	}
	p := f.slot(f.here)
	if *p == nil {
		*p = new(line)
	}
	l := *p
	if n := len(l.cells); n > 0 && f.col < l.cells[n-1].col {
		l.unsorted = true
	}
	l.cells = append(l.cells, cell{col: f.col, r: c, order: int32(len(l.cells)), width: uint8(w), alt: f.alt})
	f.width = int64(w)
	f.col += f.width
	if f.weight++; f.weight > maxWeight {
		f.bound()
	}
}

// bound writes the oldest part of the page until the memory holds the rest.
func (f *filter) bound() {
	if f.here > f.first {
		f.flushTo(f.here)
	}
	if f.weight <= maxWeight/2 {
		return
	}
	if l := *f.slot(f.first); l != nil && len(l.cells) > f.weight/2 {
		// This one line fills the memory.
		f.flushBlanks()
		f.write(l)
		f.weight -= len(l.cells)
		l.cells = l.cells[:0]
		l.partial, l.unsorted = true, false
		return
	}
	// The lines below the position fill it.
	f.flushTo(f.end() - 1)
}

// end returns the half line below the last one of the memory.
func (f *filter) end() int64 {
	return f.first + int64(len(f.up)+len(f.buf))
}

// slot returns the place of the half line row in the memory.
func (f *filter) slot(row int64) **line {
	i := row - f.first - int64(len(f.up))
	if i < 0 {
		return &f.up[-i-1]
	}
	return &f.buf[i]
}

// flushTo writes the half lines before the half line row.
func (f *filter) flushTo(row int64) {
	if len(f.up) > 0 {
		slices.Reverse(f.up)
		f.buf = append(f.up, f.buf...)
		f.up = nil
	}
	n := int(min(row-f.first, int64(len(f.buf))))
	if n <= 0 {
		return
	}
	for i, l := range f.buf[:n] {
		f.flush(l)
		f.buf[i] = nil
	}
	f.buf = slices.Delete(f.buf, 0, n)
	f.first += int64(n)
	f.flushed = true
}

// flush writes the half line l, and moves to the next one.
func (f *filter) flush(l *line) {
	f.weight--
	if l != nil && (len(l.cells) > 0 || l.partial) {
		if !l.partial {
			f.flushBlanks()
		}
		f.write(l)
		f.weight -= len(l.cells)
	}
	f.blanks++
}

// flushBlanks writes the line feeds that wait.
func (f *filter) flushBlanks() {
	half := f.blanks&1 == 1
	n := f.blanks / 2
	if half && !f.o.fine {
		half = false
		n++
	}
	for range n {
		f.out.WriteByte('\n')
	}
	if half {
		f.out.WriteString("\x1b9")
		if n == 0 {
			f.out.WriteByte('\r')
		}
	}
	f.blanks = 0
}

// write writes the characters of the line l, from the column l.at.
func (f *filter) write(l *line) {
	if l.unsorted {
		slices.SortStableFunc(l.cells, func(a, b cell) int {
			switch {
			case a.col < b.col:
				return -1
			case a.col > b.col:
				return 1
			}
			return 0
		})
	}
	cells := l.cells
	for len(cells) > 0 {
		// group holds the characters of one column, in the order of the
		// text.
		col := cells[0].col
		n := 1
		for n < len(cells) && cells[n].col == col {
			n++
		}
		group := cells[:n]
		cells = cells[n:]
		if f.o.noBackspaces {
			group = group[n-1:]
			covered := false
			if cells, covered = cover(group[0], cells); covered {
				continue
			}
		}
		if col < l.at && l.partial {
			// The part of the line that is written goes beyond the
			// column. Without a written part, only a wide character can
			// go beyond it, and the reference then moves nothing back.
			if f.o.noBackspaces {
				if !f.long {
					f.long = true
					f.warn("a line is too long to go back in it")
				}
				continue
			}
			for ; l.at > col; l.at-- {
				f.out.WriteByte(backspace)
			}
		}
		f.space(l.at, col)
		for i, c := range group {
			if i > 0 {
				for range group[i-1].width {
					f.out.WriteByte(backspace)
				}
			}
			if c.alt != f.written {
				f.written = c.alt
				f.out.WriteByte(set(c.alt))
			}
			f.out.WriteRune(c.r)
		}
		l.at = max(l.at, col) + int64(group[len(group)-1].width)
		l.partial = false
	}
}

// cover decides what shows of the wide character c and of the characters in
// cells, which start in its columns: the last one of the text. It returns the
// cells without those that c covers, or true when one of them covers c. The
// reference loses the rest of the line here.
func cover(c cell, cells []cell) ([]cell, bool) {
	n := 0
	for n < len(cells) && cells[n].col < c.col+int64(c.width) {
		if cells[n].order > c.order {
			return cells, true
		}
		n++
	}
	return cells[n:], false
}

// space moves the output from the column from to the column to.
func (f *filter) space(from, to int64) {
	if !f.o.spaces && to-from > 1 {
		for {
			tab := from&^7 + 8
			if tab > to {
				break
			}
			f.out.WriteByte('\t')
			from = tab
		}
	}
	for ; from < to; from++ {
		if f.out.WriteByte(' ') != nil {
			return
		}
	}
}

// set returns the character that selects the alternate set, or the normal one.
func set(alt bool) byte {
	if alt {
		return shiftOut
	}
	return shiftIn
}

// finish writes the rest of the page at the end of the input.
func (f *filter) finish() {
	if f.last == 0 && f.col == 0 && len(f.buf) == 0 && !f.flushed {
		// The input moved nothing and has no character. The reference
		// also ends here when the text ends at the first column of its
		// first line, as after "a\b", and loses it.
		return
	}
	end := max(f.end()-1, 0)
	f.flushTo(end + 1)
	if f.written {
		f.out.WriteByte(shiftIn)
	}
	f.blanks = f.last - end
	if f.last&1 == 1 {
		f.blanks++
	} else if f.blanks == 0 {
		// The last line has no line feed.
		f.blanks = 2
	}
	f.flushBlanks()
}
