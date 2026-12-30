// Package ul is the applet ul, which follows ul of util-linux (D47, D51). It
// reads text that underlines and repeats characters with backspaces, as nroff
// writes it, and writes it with the strings of the terminal that turn on an
// underline or a bold face. applets/internal/tinfo finds the terminal.
//
// The reference keeps a line in memory until its end. The applet writes the
// first part of a line that is longer than its memory, so that an input
// without an end needs a bounded memory.
package ul

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"slices"
	"syscall"
	"unicode/utf8"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/tinfo"
	"github.com/xo/hail/applets/internal/ulopt"
	"github.com/xo/hail/applets/internal/width"
	"github.com/xo/ox"
	"github.com/xo/terminfo"
)

// Ul is the applet ul.
var Ul = &applet.Command{Name: "ul", Run: run}

// maxLine is the number of columns of a line that ul keeps.
const maxLine = 1 << 20

// errLong is the error of a line that ul cannot write in parts.
var errLong = fmt.Errorf("a line has more than %d columns", maxLine)

// errStop is the error of a run that wrote its message.
var errStop = errors.New("stop")

// run runs ul.
func run(ctx context.Context, inv *applet.Invocation) applet.Result {
	term := ""
	indicated, given := false, false
	bind := ox.Default(func(_ *ox.Context, s string) error {
		term, given = s, true
		return nil
	})
	operands, res, ok := ulopt.Parse(inv, applet.Spec{
		Usage:    "write underlined text with the strings of the terminal",
		Operands: "[FILE]...",
		Flags: ox.Flags().
			Var("terminal", "write for the terminal TERM, and not for the variable TERM", ox.HookT, ox.Short("t"), ox.Aliases("T"), ox.Spec("TERM"), bind).
			Bool("indicated", "show an underline with a line of dashes below the text", ox.Short("i"), ox.Bind(&indicated)),
	})
	if !ok {
		return res
	}
	if !given {
		term = tinfo.Term(inv)
	}
	u := &filter{
		inv:       inv,
		utf8:      inv.UTF8(),
		out:       bufio.NewWriterSize(inv.Stdout, 64*1024),
		indicated: indicated,
	}
	u.terminal(term, given)
	err := u.files(ctx, operands)
	if ctx.Err() != nil {
		_ = u.out.Flush()
		return applet.Canceled(ctx)
	}
	if ferr := u.out.Flush(); ferr != nil {
		return inv.WriteError(ferr)
	}
	if err != nil {
		return applet.Exit(1)
	}
	return applet.Exit(0)
}

// The attributes of a character.
const (
	alternate   = 1 << iota // the alternate set, after SO
	superscript             // above the line, after ESC 8
	subscript               // below the line, after ESC 9
	underlined
	bold
)

// covered is the width of a column that a wide character to its left takes.
const covered = -1

// cell is a column of a line. Its character is 0 for a column with none.
type cell struct {
	r     rune
	width int8
	mode  uint8
}

// filter turns a text into the text for a terminal.
type filter struct {
	inv       *applet.Invocation
	utf8      bool
	out       *bufio.Writer
	indicated bool
	caps      caps

	// line holds the columns of the line from base on. end is the number
	// of columns that the line has, and col the position of the next
	// character.
	line           []cell
	base, end, col int64
	// marks holds the characters that take no column, such as an accent, by
	// the column of the character that they join.
	marks map[int64][]rune
	// mode holds the attributes of the next character, and half the
	// position from the line in half lines: -1 above it and 1 below it.
	mode uint8
	half int
	// shown is the mode of the terminal. up counts the lines that the text
	// went back.
	shown uint8
	up    int
	// styled is true for a line with a mode, and long after the message
	// about a line that is too long.
	styled, long bool
	// err is the first error of a line.
	err error
}

// caps holds the strings of the terminal.
type caps struct {
	ti *terminfo.Terminfo

	up, right, left                    string
	enterUnderline, exitUnderline      string
	enterStandout, exitStandout        string
	enterBold, enterDim, enterReverse  string
	exitAttributes, underlineCharacter string
	// strike is true for a terminal that has no such string and shows a
	// character over another one, as a printer does. mark is true for one
	// that underlines a character after it.
	strike, mark bool
}

// terminal reads the strings of the terminal name. A terminal that has no
// entry gets those of the terminal dumb.
func (u *filter) terminal(name string, given bool) {
	ti, err := tinfo.Setup(u.inv, name, tinfo.Size{})
	_, set := u.inv.Env.Lookup("TERM")
	if err != nil && ti == nil {
		switch {
		case given:
			u.inv.Errorf("terminal `%s' is not known, defaulting to `dumb'", tinfo.Printable(name))
		case !set:
			// An empty name is an unknown terminal, without a message.
			u.inv.Errorf("trouble reading terminfo")
		}
		if ti, err = tinfo.Load(u.inv, "dumb"); err != nil {
			ti = new(terminfo.Terminfo)
		}
	}
	str := func(i int) string { return tinfo.String(ti, i) }
	first := func(ss ...string) string {
		for _, s := range ss {
			if s != "" {
				return s
			}
		}
		return ""
	}
	c := caps{
		ti:                 ti,
		up:                 str(terminfo.CursorUp),
		right:              str(terminfo.CursorRight),
		left:               first(str(terminfo.CursorLeft), "\b"),
		enterUnderline:     str(terminfo.EnterUnderlineMode),
		exitUnderline:      str(terminfo.ExitUnderlineMode),
		enterStandout:      str(terminfo.EnterStandoutMode),
		exitStandout:       str(terminfo.ExitStandoutMode),
		enterReverse:       str(terminfo.EnterReverseMode),
		underlineCharacter: str(terminfo.UnderlineChar),
	}
	c.enterBold = first(str(terminfo.EnterBoldMode), c.enterReverse, c.enterStandout)
	if c.enterUnderline == "" && c.enterStandout != "" {
		c.enterUnderline, c.exitUnderline = c.enterStandout, c.exitStandout
	}
	c.enterDim = first(str(terminfo.EnterDimMode), c.enterStandout)
	c.enterReverse = first(c.enterReverse, c.enterStandout)
	c.exitAttributes = first(str(terminfo.ExitAttributeMode), c.exitStandout)
	c.mark = c.underlineCharacter != "" && c.enterUnderline == ""
	c.strike = (ti.Bools[terminfo.OverStrike] || ti.Bools[terminfo.TransparentUnderline]) &&
		c.enterUnderline == "" && c.underlineCharacter == ""
	if u.indicated {
		// The line below shows the attributes, so the text has none.
		c = caps{
			ti: ti, up: c.up, right: c.right, left: c.left,
			underlineCharacter: c.underlineCharacter, mark: c.mark, strike: c.strike,
		}
	}
	u.caps = c
}

// files filters each file of names, or the standard input when there is none.
// A file that cannot open ends the run.
func (u *filter) files(ctx context.Context, names []string) error {
	if len(names) == 0 {
		return u.copy(ctx, u.inv.Stdin)
	}
	for _, name := range names {
		f, err := u.inv.Open(name)
		if err != nil {
			_ = u.out.Flush()
			u.inv.Errorf("cannot open %s: %s", tinfo.Printable(name), applet.ErrorText(err))
			return errStop
		}
		err = u.copy(ctx, f)
		_ = f.Close()
		if err != nil {
			return err
		}
	}
	return nil
}

// copy filters the input r.
func (u *filter) copy(ctx context.Context, r io.Reader) error {
	in := bufio.NewReaderSize(r, 64*1024)
	for n := 0; ; n++ {
		if n&0xfff == 0 && ctx.Err() != nil {
			return ctx.Err() //nolint:wrapcheck // the caller tests ctx
		}
		c, err := u.next(in)
		if errors.Is(err, io.EOF) {
			break
		}
		if err == nil {
			err = u.put(in, c)
		}
		if u.err != nil {
			_ = u.out.Flush()
			u.inv.Errorf("%s", u.err)
			return errStop
		}
		if err != nil {
			if !errors.Is(err, errStop) {
				_ = u.out.Flush()
				u.inv.Errorf("fgetwc() failed: %s", applet.ErrorText(err))
			}
			return errStop
		}
	}
	if u.end > 0 {
		u.newline()
	}
	return nil
}

// next reads the next character of in.
func (u *filter) next(in *bufio.Reader) (rune, error) {
	b, err := in.ReadByte()
	if err != nil {
		return 0, err //nolint:wrapcheck // the error of the input
	}
	if b < utf8.RuneSelf {
		return rune(b), nil
	}
	if !u.utf8 {
		return 0, syscall.EILSEQ
	}
	_ = in.UnreadByte()
	c, n, err := in.ReadRune()
	if err != nil {
		return 0, err //nolint:wrapcheck // as above
	}
	if c == utf8.RuneError && n == 1 {
		return 0, syscall.EILSEQ
	}
	return c, nil
}

// put acts on the character c of the input in.
func (u *filter) put(in *bufio.Reader, c rune) error {
	switch c {
	case '\b':
		u.move(u.col - 1)
	case '\t':
		u.move(u.col&^7 + 8)
	case '\r':
		u.move(0)
	case 0x0e:
		u.mode |= alternate
	case 0x0f:
		u.mode &^= alternate
	case 0x1b:
		return u.escape(in)
	case '_':
		u.underscore()
	case ' ':
		u.move(u.col + 1)
	case '\n':
		u.newline()
	case '\f':
		u.newline()
		u.out.WriteByte('\f')
	default:
		if w := width.Rune(c); w > 0 {
			u.character(c, w)
		} else if w == 0 {
			u.mark(c)
		}
	}
	return nil
}

// escape acts on the character after ESC, which moves the paper.
func (u *filter) escape(in *bufio.Reader) error {
	c, err := u.next(in)
	if err != nil && !errors.Is(err, io.EOF) {
		return err
	}
	switch {
	case err != nil:
		_ = u.out.Flush()
		u.inv.Errorf("unknown escape sequence in input: %o, %o", 0x1b, uint32(math.MaxUint32))
		return errStop
	case c == '8':
		if u.half < 0 {
			u.half = 0
			u.mode &^= superscript
			u.reverse()
			return nil
		}
		if u.half == 0 {
			u.mode |= superscript
		} else {
			u.mode &^= subscript
		}
		u.half--
	case c == '9':
		if u.half > 0 {
			u.half = 0
			u.mode &^= subscript
			u.forward()
			return nil
		}
		if u.half == 0 {
			u.mode |= subscript
		} else {
			u.mode &^= superscript
		}
		u.half++
	case c == '7':
		u.reverse()
	default:
		_ = u.out.Flush()
		u.inv.Errorf("unknown escape sequence in input: %o, %o", 0x1b, c)
		return errStop
	}
	return nil
}

// at returns the cell of the column col, or nil when the terminal already has
// that part of the line.
func (u *filter) at(col int64) *cell {
	if col < u.base {
		if !u.long {
			u.long = true
			u.inv.Errorf("warning: a line is too long to go back in it")
		}
		return nil
	}
	if col-u.base >= maxLine {
		u.flush(col)
	}
	for int64(len(u.line)) <= col-u.base {
		u.line = append(u.line, cell{})
	}
	return &u.line[col-u.base]
}

// flush writes the line up to the column col, and keeps none of it.
func (u *filter) flush(col int64) {
	if u.whole() && u.err == nil {
		u.err = errLong
	}
	u.write(col)
	u.line, u.base = u.line[:0], col
	u.dropMarks()
}

// whole reports whether ul writes a second line below the text, which needs all
// of the first one.
func (u *filter) whole() bool { return u.indicated || u.caps.strike }

// room makes room for a character of w columns at the position, so that no part
// of a line ends inside a character. A line with many accents has shorter parts.
func (u *filter) room(w int) {
	full := u.col+int64(w)-u.base > maxLine
	many := len(u.marks) >= maxMarked && !u.whole() && u.col-u.base >= int64(len(u.line))
	if u.col >= u.base && (full || many) {
		u.flush(u.col)
	}
}

// dropMarks forgets the characters that take no column.
func (u *filter) dropMarks() {
	if len(u.marks) > 1024 {
		// To clear a large map takes long, also when it is empty again.
		u.marks = nil
	}
	clear(u.marks)
}

// move moves the position to the column col.
func (u *filter) move(col int64) {
	u.col = max(col, 0)
	u.end = max(u.end, u.col)
}

// underscore puts "_" at the position. On another character, it underlines
// it.
func (u *filter) underscore() {
	c := u.at(u.col)
	if c == nil {
		u.move(u.col + 1)
		return
	}
	if c.r == 0 && c.width != covered {
		*c = cell{r: '_', width: 1}
		// As in the reference, the next lines then act as for a space.
		u.move(u.col + 1)
		return
	}
	for u.col > u.base && u.at(u.col).width == covered {
		u.col--
	}
	for range max(u.at(u.col).width, 0) {
		u.at(u.col).mode |= underlined | u.mode
		u.col++
	}
	u.move(u.col)
}

const (
	// maxMarks is the number of marks that one character keeps.
	maxMarks = 16
	// maxMarked is the number of characters with marks that ul keeps.
	maxMarked = 1 << 16
)

// mark joins the character c, which takes no column, to the character before
// the position. The reference loses the text that follows it.
func (u *filter) mark(c rune) {
	col := max(u.col-1, 0)
	p := u.at(col)
	if p == nil {
		return
	}
	for col > u.base && p.width == covered {
		col--
		p = u.at(col)
	}
	if p.r == 0 {
		// There is no character to join.
		*p = cell{r: ' ', width: 1}
		u.move(max(u.col, 1))
	}
	// A bold or an underlined character comes twice, with its marks.
	if m := u.marks[col]; len(m) < maxMarks && !slices.Contains(m, c) {
		if u.marks == nil {
			u.marks = make(map[int64][]rune)
		}
		u.marks[col] = append(m, c)
	}
}

// character puts the character c of w columns at the position.
func (u *filter) character(c rune, w int) {
	u.room(w)
	p := u.at(u.col)
	if p == nil {
		u.move(u.col + int64(w))
		return
	}
	switch p.r {
	case 0, '_':
		mode := u.mode
		if p.r == '_' {
			mode |= p.mode | underlined
		}
		*p = cell{r: c, width: int8(w), mode: mode}
		for i := 1; i < w; i++ {
			q := u.at(u.col + int64(i))
			q.width, q.mode = covered, mode
		}
	case c:
		for i := range w {
			u.at(u.col + int64(i)).mode |= bold | u.mode
		}
	default:
		// The first character stays.
		w = max(w, int(p.width))
		for i := range w {
			u.at(u.col + int64(i)).mode = u.mode
		}
	}
	// The reference drops the rest of the line here.
	u.move(u.col + int64(w))
}

// newline writes the line and its end.
func (u *filter) newline() {
	u.write(u.end)
	u.setMode(0)
	if u.caps.strike && u.styled {
		u.overstrike()
	}
	u.out.WriteByte('\n')
	if u.indicated && u.styled {
		u.indicate()
	}
	if u.up > 0 {
		u.up--
	}
	u.line = u.line[:0]
	u.base, u.end, u.col, u.styled = 0, 0, 0, false
	u.mode &= alternate
	u.dropMarks()
}

// write writes the line from u.base up to the column end.
func (u *filter) write(end int64) {
	for i := u.base; i < end; {
		c := cell{}
		if i-u.base < int64(len(u.line)) {
			c = u.line[i-u.base]
		}
		if c.mode != u.shown {
			u.styled = true
			u.setMode(c.mode)
		}
		if c.r == 0 {
			if u.up > 0 {
				u.puts(u.caps.right)
			} else {
				u.char(' ', nil, 1)
			}
			i++
			continue
		}
		u.char(c.r, u.marks[i], int(c.width))
		i += int64(max(c.width, 1))
	}
}

// setMode turns the attributes mode on and the others off.
func (u *filter) setMode(mode uint8) {
	c := &u.caps
	if u.shown != 0 && (mode == 0 || mode != u.shown) {
		if u.shown == underlined {
			u.puts(c.exitUnderline)
		} else {
			// This turns the bold face off too.
			u.puts(c.exitAttributes)
		}
	}
	if mode == u.shown {
		return
	}
	switch mode {
	case 0:
	case alternate:
		u.puts(c.enterReverse)
	case superscript:
		// A terminal has no smaller letters, so an underline and a dim
		// face show them.
		u.puts(c.enterUnderline)
		u.puts(c.enterDim)
	case subscript:
		u.puts(c.enterDim)
	case underlined:
		u.puts(c.enterUnderline)
	case bold:
		u.puts(c.enterBold)
	default:
		u.puts(c.enterStandout)
	}
	u.shown = mode
}

// char writes the character r of w columns and its marks, with its underline
// on a terminal that underlines each character.
func (u *filter) char(r rune, marks []rune, w int) {
	u.out.WriteRune(r)
	for _, m := range marks {
		u.out.WriteRune(m)
	}
	if !u.caps.mark || u.shown&underlined == 0 {
		return
	}
	for range w {
		u.puts(u.caps.left)
	}
	for range w {
		u.puts(u.caps.underlineCharacter)
	}
}

// puts writes the string s of the terminal.
func (u *filter) puts(s string) {
	if s != "" {
		// The writer keeps its error until its end.
		_ = tinfo.Puts(u.out, u.caps.ti, s, 1, 0)
	}
}

// overstrike prints the line again on a terminal that shows a character over
// another one: "_" under an underlined character, and a bold character three
// times more.
func (u *filter) overstrike() {
	var line, again []rune
	hasBold := false
	for i := 0; i < len(u.line); i++ {
		c := u.line[i]
		switch c.mode {
		case underlined:
			line, again = append(line, '_'), append(again, ' ')
		case bold:
			hasBold = true
			text := append([]rune{c.r}, u.marks[int64(i)]...)
			line, again = append(line, text...), append(again, text...)
			// The character takes the columns to its right.
			i += max(int(c.width), 1) - 1
		default:
			line, again = append(line, ' '), append(again, ' ')
		}
	}
	for len(line) > 0 && line[len(line)-1] == ' ' {
		line = line[:len(line)-1]
	}
	u.out.WriteString("\r" + string(line))
	if hasBold {
		again = again[:len(line)]
		u.out.WriteString("\r" + string(again) + "\r" + string(again))
	}
}

// indicate writes a line that names the attributes of the line above it.
func (u *filter) indicate() {
	var marks []byte
	for _, c := range u.line {
		m := byte('X')
		switch c.mode {
		case 0:
			m = ' '
		case alternate:
			m = 'g'
		case superscript:
			m = '^'
		case subscript:
			m = 'v'
		case underlined:
			m = '_'
		case bold:
			m = '!'
		}
		marks = append(marks, m)
	}
	u.out.Write(bytes.TrimRight(marks, " "))
	u.out.WriteByte('\n')
}

// forward ends the line and goes on in the same column of the next one.
func (u *filter) forward() {
	col, end := u.col, u.end
	u.newline()
	u.col, u.end = col, end
}

// reverse goes on in the same column of the line above.
func (u *filter) reverse() {
	u.up++
	u.forward()
	u.puts(u.caps.up)
	u.puts(u.caps.up)
	u.up++
}
