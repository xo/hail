// Package fmt is the applet fmt, which follows fmt of GNU coreutils (D47,
// D51). It fills and joins the lines of each paragraph up to a width.
//
// It finds the paragraphs, the sentences and the spaces as GNU fmt does.
// It chooses where to break the lines of a paragraph with a cost over the
// whole paragraph, as GNU fmt does. The weights of that cost were fitted
// to what GNU fmt answers, and were not taken from its source. The cost
// counts the square of the distance of each line but the last from the
// goal, the square of the difference in length between two lines, a cost
// for each line, bonuses for breaks after a sentence, after a punctuation
// mark and before an opening mark, and costs for breaks after '.', '?' or
// '!' that does not end a sentence, after the first word of a sentence
// and before the last word of a sentence. GNU fmt can still break a
// paragraph at other words.
//
// A long paragraph is filled a piece at a time: at most 998 words and
// 5000 bytes of words. The first line of each piece after the first also
// counts the square of the difference with the last line written. A word
// of more than 5000 bytes fills a piece alone. GNU fmt writes the first
// 5000 bytes of it as they are, and goes on with the rest of the word on
// the same line. Two differences remain. With -c and -t, GNU fmt indents
// the lines of a piece after the first by the column of the word that
// filled the piece, and fmt does not. In a paragraph of more than 998
// words with sentences in it, the lines of the two can differ.
package fmt

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"io"
	"math"
	"strings"
	"syscall"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/num"
	"github.com/xo/hail/applets/internal/oldopt"
	"github.com/xo/ox"
)

// Fmt is the applet fmt.
var Fmt = &applet.Command{Name: "fmt", Run: run}

// maxWidth is the largest width that fmt takes.
const maxWidth = 2500

// maxWords is the most words that fmt fills at once.
const maxWords = 998

// maxChars is the most bytes of words that fmt fills at once.
const maxChars = 5000

// options holds what the flags of fmt ask for.
type options struct {
	crown, tagged, split, uniform bool
	prefix                        string
	width, goal                   int
	widthSet, goalSet             bool
}

// run runs fmt.
func run(ctx context.Context, inv *applet.Invocation) applet.Result {
	o := options{width: 75}
	_, posix := inv.Env.Lookup("POSIXLY_CORRECT")
	args := inv.Args
	if len(args) > 1 && len(args[1]) > 1 && args[1][0] == '-' && args[1][1] >= '0' && args[1][1] <= '9' {
		args = append([]string{args[0], "-w", args[1][1:]}, args[2:]...)
	}
	f := oldopt.Flags{Short: "cpstuwg", ShortArg: "pwg", LongArg: []string{"prefix", "width", "goal"}, Posix: posix}
	if c, ok := oldopt.Digit(args[1:], f); ok {
		inv.Errorf("invalid option -- %c; -WIDTH is recognized only when it is the first\noption; use -w N instead", c)
		return inv.Usage(1, "")
	}
	width := func(what string, set *int, flag *bool) func(*ox.Context, string) error {
		return func(_ *ox.Context, s string) error {
			v, err := num.Parse(s, "")
			tooLarge := "Numerical result out of range"
			if what == "goal" {
				tooLarge = "Value too large for defined data type"
			}
			switch {
			case errors.Is(err, num.ErrOverflow) || err == nil && v > maxWidth:
				inv.Errorf("invalid %s: %s: %s", what, inv.Quote(s), tooLarge)
				return &applet.Stop{Status: 1}
			case err != nil:
				inv.Errorf("invalid %s: %s", what, inv.Quote(s))
				return &applet.Stop{Status: 1}
			}
			*set, *flag = int(v), true
			return nil
		}
	}
	sub := *inv
	sub.Args = args
	files, res, ok := sub.Parse(applet.Spec{
		Usage:       "fill the paragraphs of each FILE to a width",
		Operands:    "[FILE]...",
		LongOptions: []string{"crown-margin", "prefix", "split-only", "tagged-paragraph", "uniform-spacing", "width", "goal", "help", "version"},
		Flags: ox.Flags().
			Bool("crown-margin", "keep the indentation of the first two lines", ox.Short("c"), ox.Bind(&o.crown)).
			String("prefix", "fill only the lines that start with STRING, and put it back", ox.Short("p"),
				ox.Bind(&o.prefix), ox.Spec("STRING")).
			Bool("split-only", "split long lines, and join none", ox.Short("s"), ox.Bind(&o.split)).
			Bool("tagged-paragraph", "indent the first line other than the second", ox.Short("t"), ox.Bind(&o.tagged)).
			Bool("uniform-spacing", "one space between words, and two after a sentence", ox.Short("u"), ox.Bind(&o.uniform)).
			Var("width", "make lines of at most WIDTH columns, 75 by default", ox.HookT,
				ox.Default(width("width", &o.width, &o.widthSet)), ox.Short("w"), ox.Spec("WIDTH")).
			Var("goal", "aim at lines of WIDTH columns, 93% of the width by default", ox.HookT,
				ox.Default(width("goal", &o.goal, &o.goalSet)), ox.Short("g"), ox.Spec("WIDTH")),
	})
	if !ok {
		return res
	}
	if !o.goalSet {
		o.goal = o.width * 187 / 200
	}
	if o.goal > o.width {
		inv.Errorf("invalid goal: %s: Value too large for defined data type", inv.Quote(itoa(o.goal)))
		return applet.Exit(1)
	}
	if o.goalSet && !o.widthSet {
		o.width = o.goal + 10
	}
	if len(files) == 0 {
		files = []string{"-"}
	}
	out := bufio.NewWriterSize(inv.Stdout, 64*1024)
	fm := &formatter{o: &o, out: out}
	fm.prefix = strings.TrimLeft(o.prefix, " ")
	fm.prefixLead = len(o.prefix) - len(fm.prefix)
	status := 0
	for _, name := range files {
		if ctx.Err() != nil {
			break
		}
		err := fm.file(ctx, inv, name)
		var we *writeError
		switch {
		case errors.As(err, &we):
			return inv.WriteError(we.err)
		case err != nil:
			status = 1
		}
	}
	if err := out.Flush(); err != nil {
		return inv.WriteError(err)
	}
	if ctx.Err() != nil {
		return applet.Canceled(ctx)
	}
	return applet.Exit(status)
}

// itoa returns n in decimal.
func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b []byte
	for ; n > 0; n /= 10 {
		b = append([]byte{byte('0' + n%10)}, b...)
	}
	return string(b)
}

// errReported is an error that fmt already wrote.
var errReported = errors.New("reported")

// writeError is an error of a write to the standard output.
type writeError struct {
	err error
}

func (e *writeError) Error() string {
	return e.err.Error()
}

// formatter fills paragraphs.
type formatter struct {
	o   *options
	out *bufio.Writer
	// lines counts the lines of the paragraph that is open.
	lines int
	// words holds the words of the open paragraph that are not written
	// yet, and chars the number of bytes in them.
	words []word
	chars int
	// lead is the column of the prefix in the open paragraph, and first
	// and second the indentation of its first two lines. next is the
	// indentation of the next line to write.
	lead, first, second, next int
	// lastLen is the length of the last line written of the open
	// paragraph, or 0.
	lastLen int
	// widened is true when the first line fills a piece, and then wide
	// is the column where the rest of the line starts.
	widened bool
	wide    int
	// buf holds the line that is being written.
	buf []byte
	// tabs is true once the file has a tab in the blanks at the start of
	// a line, or anywhere in a line of a paragraph. From then on, fmt
	// writes blanks with tabs where a tab saves more than one space.
	tabs bool
	// prefixLead is the number of spaces at the start of the prefix, and
	// prefix is the rest of it.
	prefixLead int
	prefix     string
	// other is the indentation of the lines after the first of the last
	// paragraph, in columns.
	other int
}

// file fills the file name, or the standard input for "-".
func (fm *formatter) file(ctx context.Context, inv *applet.Invocation, name string) error {
	fm.tabs = false
	var r io.Reader
	if name == "-" {
		r = inv.Stdin
	} else {
		f, err := inv.Open(name)
		if err != nil {
			inv.Errorf("cannot open %s for reading: %s", inv.QuoteAlways(name), applet.ErrorText(err))
			return errReported
		}
		defer f.Close()
		if fi, err := f.Stat(); err == nil && fi.IsDir() {
			inv.Errorf("error reading %s: %s", inv.QuoteAlways(name), applet.ErrorText(syscall.EISDIR))
			return errReported
		}
		r = f
	}
	// The whole lines of each block become one string, which the lines
	// and their words share. pend holds the start of a line that the
	// block does not end.
	block := make([]byte, 64*1024)
	var pend []byte
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		n, err := r.Read(block)
		data := block[:n]
		if last := bytes.LastIndexByte(data, '\n'); last >= 0 {
			first := bytes.IndexByte(data, '\n')
			pend = append(pend, data[:first]...)
			if werr := fm.line(string(pend), true); werr != nil {
				return werr
			}
			pend = pend[:0]
			lines := string(data[first+1 : last+1])
			for lines != "" {
				i := strings.IndexByte(lines, '\n')
				if werr := fm.line(lines[:i], true); werr != nil {
					return werr
				}
				lines = lines[i+1:]
			}
			data = data[last+1:]
		}
		pend = append(pend, data...)
		if err == nil {
			continue
		}
		if len(pend) > 0 {
			if werr := fm.line(string(pend), false); werr != nil {
				return werr
			}
		}
		if err != io.EOF {
			_ = fm.flush()
			inv.Errorf("error reading %s: %s", inv.QuoteAlways(name), applet.ErrorText(err))
			return errReported
		}
		return fm.flush()
	}
}

// indentOf returns the blanks at the start of s.
func indentOf(s string) string {
	return s[:len(s)-len(strings.TrimLeft(s, " \t"))]
}

// columns returns the column after s, written from the column c, with
// tabs every 8 columns.
func columns(c int, s string) int {
	for i := 0; i < len(s); i++ {
		if s[i] == '\t' {
			c = c/8*8 + 8
		} else {
			c++
		}
	}
	return c
}

// strip returns the line s after its blanks and the prefix, the column
// where fmt writes the prefix, and the column where rest starts. It
// returns false when s does not start with the prefix.
//
// The spaces at the start of the prefix ask for at least as many columns
// of blanks at the start of the line. The rest of the prefix follows the
// blanks of the line. A prefix of spaces alone is written after its own
// spaces, and the other blanks of the line are indentation.
func (fm *formatter) strip(s string) (rest string, lead, start int, ok bool) {
	blanks := indentOf(s)
	col := columns(0, blanks)
	if col < fm.prefixLead || !strings.HasPrefix(s[len(blanks):], fm.prefix) {
		return "", 0, 0, false
	}
	if fm.prefix == "" {
		return s[len(blanks):], fm.prefixLead, col, true
	}
	rest = s[len(blanks)+len(fm.prefix):]
	return rest, col, columns(col, fm.prefix), true
}

// writePrefix appends the blanks before the prefix, and the prefix
// without the spaces at its end, to b at the column 0. It returns b and
// the column after them.
func (fm *formatter) writePrefix(b []byte, lead int) ([]byte, int) {
	b, col := fm.space(b, 0, lead)
	p := strings.TrimRight(fm.prefix, " ")
	return append(b, p...), columns(col, p)
}

// line takes the line s of the input, which ended with a newline when nl
// is true.
func (fm *formatter) line(s string, nl bool) error {
	// fmt reads the blanks at the start of a line, and the blanks after
	// the prefix, before it writes the paragraph that the line ends.
	if strings.Contains(indentOf(s), "\t") {
		fm.tabs = true
	}
	rest, lead, start, ok := fm.strip(s)
	if !ok {
		if err := fm.flush(); err != nil {
			return err
		}
		// fmt copies a line without the prefix as it is.
		if nl {
			s += "\n"
		}
		return fm.write(s)
	}
	blanks := indentOf(rest)
	if strings.Contains(blanks, "\t") {
		fm.tabs = true
	}
	if len(blanks) == len(rest) {
		if err := fm.flush(); err != nil {
			return err
		}
		b := fm.buf[:0]
		if fm.o.prefix != "" {
			b, _ = fm.writePrefix(b, lead)
		}
		fm.buf = append(b, '\n')
		if _, err := fm.out.Write(fm.buf); err != nil {
			return &writeError{err}
		}
		return nil
	}
	in := columns(start, blanks)
	if fm.lines > 0 && !fm.continues(lead, in) {
		if err := fm.flush(); err != nil {
			return err
		}
	}
	if strings.Contains(rest, "\t") {
		fm.tabs = true
	}
	return fm.add(rest, lead, start, in)
}

// continues reports whether a line whose prefix is at the column lead,
// and whose indentation is in, goes on the open paragraph.
func (fm *formatter) continues(lead, in int) bool {
	if fm.o.split {
		return false
	}
	// The blanks before the prefix are the same on each line of a
	// paragraph.
	if lead != fm.lead {
		return false
	}
	switch {
	case !fm.o.crown && !fm.o.tagged:
		return in == fm.first
	case fm.lines > 1:
		return in == fm.second
	case fm.o.crown:
		// With -c and -t, the second line can have any indentation.
		return true
	}
	return in != fm.first
}

// write writes s to the output.
func (fm *formatter) write(s string) error {
	if _, err := fm.out.WriteString(s); err != nil {
		return &writeError{err}
	}
	return nil
}

// space appends n columns of blanks to b at the column col, and returns
// b and the column after them. Once the file has a tab, it writes tabs up
// to the last tab stop before the end, when that saves more than one
// space.
func (fm *formatter) space(b []byte, col, n int) ([]byte, int) {
	end := col + n
	if stop := end / 8 * 8; fm.tabs && col+1 < stop {
		for col < stop {
			b = append(b, '\t')
			col = col/8*8 + 8
		}
	}
	for ; col < end; col++ {
		b = append(b, ' ')
	}
	return b, col
}

// word is a word of a paragraph.
type word struct {
	text string
	// space is the number of columns after the word on its line.
	space int
	// final is true when the word ends a sentence. period is true when
	// it ends with '.', '?' or '!' and closing marks, as at the end of
	// a sentence.
	final, period bool
}

// isFinal reports whether the word w ends with the end of a sentence:
// '.', '?' or '!', and then closing marks.
func isFinal(w string) bool {
	i := len(w) - 1
	for i >= 0 && (w[i] == ')' || w[i] == ']' || w[i] == '\'' || w[i] == '"') {
		i--
	}
	return i >= 0 && (w[i] == '.' || w[i] == '?' || w[i] == '!')
}

// isSpace reports whether c ends a word: a space, a tab, a vertical tab,
// a form feed or a carriage return.
func isSpace(c byte) bool {
	return c == ' ' || c == '\t' || c == '\v' || c == '\f' || c == '\r'
}

// add adds a line to the open paragraph: rest is the line after the
// prefix, which is at the column lead, and rest starts at the column col
// with an indentation of in columns. Once the paragraph has two lines,
// add writes each piece that is full.
func (fm *formatter) add(rest string, lead, col, in int) error {
	n := fm.lines
	fm.lines++
	switch n {
	case 0:
		fm.lead = lead
		fm.first = in
		fm.next = fm.first
		fm.lastLen = 0
		fm.widened = false
		fm.words = fm.words[:0]
		fm.chars = 0
	case 1:
		fm.second = in
	}
	words := fm.words
	// end is the column after the last word of the line so far.
	start, end := len(words), 0
	for i := 0; i < len(rest); {
		if c := rest[i]; c == ' ' || c == '\t' {
			col = columns(col, rest[i:i+1])
			i++
			continue
		}
		// A word ends before any white space. It can start with white
		// space other than a space or a tab.
		j := i + 1
		for j < len(rest) && !isSpace(rest[j]) {
			j++
		}
		if len(words) > start {
			w := &words[len(words)-1]
			w.space = col - end
			w.final = w.space >= 2 && w.period
		}
		if n == 0 && len(words) == maxWords+1 && (fm.o.crown || fm.o.tagged) {
			// When the first line fills a piece, GNU fmt takes the
			// rest of that line for the second line, and indents the
			// next lines as far as where it starts.
			fm.widened, fm.wide = true, col
		}
		text := rest[i:j]
		words = append(words, word{text: text, period: isFinal(text)})
		fm.chars += len(text)
		col += j - i
		end = col
		i = j
	}
	// The end of a line ends a sentence after '.', '?' or '!'.
	if len(words) > start {
		w := &words[len(words)-1]
		w.final = w.period
		w.space = -1
	}
	for i := start; i < len(words); i++ {
		if w := &words[i]; fm.o.uniform || w.space < 0 {
			w.space = 1
			if w.final {
				w.space = 2
			}
		}
	}
	fm.words = words
	if n == 1 {
		fm.setOther()
	}
	if n == 0 {
		return nil
	}
	return fm.fill(false)
}

// setOther sets the indentation of the lines after the first of the open
// paragraph.
func (fm *formatter) setOther() {
	other := fm.first
	switch {
	case fm.o.split:
	case (fm.o.crown || fm.o.tagged) && fm.lines > 1:
		other = fm.second
	case fm.o.crown:
	case fm.o.tagged && fm.first == fm.other:
		// A tagged paragraph of one line indents its next lines as the
		// last paragraph did. When that is the indentation of its first
		// line, it indents them by 3 columns, or by none when the first
		// line has an indentation.
		other = 0
		if fm.first == 0 {
			other = 3
		}
	case fm.o.tagged:
		other = fm.other
	}
	if fm.widened {
		other = fm.wide
	}
	fm.other = other
}

// flush fills and writes the rest of the open paragraph.
func (fm *formatter) flush() error {
	if fm.lines == 0 {
		return nil
	}
	if fm.lines == 1 {
		fm.setOther()
	}
	err := fm.fill(true)
	fm.lines = 0
	fm.words = fm.words[:0]
	fm.chars = 0
	return err
}

// pieceEnd returns the number of words of the open paragraph that the
// next piece holds.
func (fm *formatter) pieceEnd() int {
	chars := 0
	for i, w := range fm.words {
		if i == maxWords {
			return i
		}
		chars += len(w.text)
		if chars > maxChars {
			return max(i, 1)
		}
	}
	return len(fm.words)
}

// fill writes the pieces of the open paragraph. A long paragraph is
// filled a piece at a time, as GNU fmt does. The lines of a piece are
// written up to the break with the least cost, and the words after it
// start the next piece. Without last, fill writes only pieces that more
// words follow, and leaves the rest for later.
func (fm *formatter) fill(last bool) error {
	for {
		words := fm.words
		if !last && len(words) <= maxWords && fm.chars <= maxChars {
			return nil
		}
		end := fm.pieceEnd()
		if end == 1 && len(words[0].text) > maxChars {
			// A word that is longer than a piece fills the piece alone.
			// GNU fmt then writes the first bytes of the word as they
			// are, with no indentation, no prefix and no newline, and
			// keeps the rest of the word. The next line goes on after
			// those bytes, with the indentation of a first line.
			if err := fm.write(words[0].text[:maxChars]); err != nil {
				return err
			}
			words[0].text = words[0].text[maxChars:]
			fm.chars -= maxChars
			fm.next = fm.first
			continue
		}
		if end == len(words) {
			if !last {
				return nil
			}
			return fm.writeLines(fm.breaks(words, fm.next, fm.other, true))
		}
		piece := words[:end]
		// The last word of a piece is as the last word of a line. The
		// change is undone after, as the word starts the next piece
		// when no line ends with it.
		saved := piece[end-1]
		w := &piece[end-1]
		w.final = w.period
		w.space = 1
		if w.final {
			w.space = 2
		}
		ls := fm.breaks(piece, fm.next, fm.other, false)
		// keep is the number of lines to write, and best the cost of
		// the break after the last of them.
		keep, best, j := len(ls), int64(math.MaxInt64), 0
		for i, l := range ls[:len(ls)-1] {
			j += len(l.words)
			if c := breakCost(piece, j, false); c <= best {
				keep, best = i+1, c
			}
		}
		used := 0
		for _, l := range ls[:keep] {
			used += len(l.words)
		}
		if err := fm.writeLines(ls[:keep]); err != nil {
			return err
		}
		if used < end {
			piece[end-1] = saved
		}
		for _, w := range words[:used] {
			fm.chars -= len(w.text)
		}
		n := copy(fm.words, words[used:])
		fm.words = fm.words[:n]
	}
}

// writeLines writes the lines ls of the open paragraph.
func (fm *formatter) writeLines(ls []outLine) error {
	for _, line := range ls {
		ind := fm.next
		fm.next = fm.other
		fm.lastLen = line.length
		b, col := fm.writePrefix(fm.buf[:0], fm.lead)
		if ind > col {
			b, col = fm.space(b, col, ind-col)
		}
		for i, w := range line.words {
			if i > 0 {
				b, col = fm.space(b, col, line.words[i-1].space)
			}
			b = append(b, w.text...)
			col += len(w.text)
		}
		b = append(b, '\n')
		fm.buf = b
		if _, err := fm.out.Write(b); err != nil {
			return &writeError{err}
		}
	}
	return nil
}

// outLine is one line of output.
type outLine struct {
	words []word
	// length is the column after the line.
	length int
}

// The weights of the cost of a paragraph. They were fitted to what GNU fmt
// answers, and they are not taken from its source.
const (
	// shortCost is the cost of each column squared between a line and
	// the goal.
	shortCost = 100
	// raggedCost is the cost of each column squared between the length
	// of a line and the length of the next line, when that line is not
	// the last.
	raggedCost = 50
	// lineCost is the cost of each line but the last.
	lineCost = 4900
	// sentenceBonus is taken off for a break after a sentence.
	sentenceBonus = 2500
	// periodCost is the cost of a break after '.', '?' or '!' that does
	// not end a sentence.
	periodCost = 360000
	// punctBonus is taken off for a break after another punctuation
	// mark.
	punctBonus = 1600
	// parenBonus is taken off for a break before an opening mark: '(',
	// '[', '`', a quote or a double quote.
	parenBonus = 1600
	// widowCost is the cost of a break after the first word of a
	// sentence, divided by the length of the word and 2. It does not
	// apply after a punctuation mark.
	widowCost = 40000
	// orphanCost is the cost of a break before the last word of a
	// sentence, divided by the length of the word and 2. It does not
	// apply before an opening mark.
	orphanCost = 22500
)

// breakCost returns the cost of a break before the word j. end is set
// when the last word of words ends the paragraph, and not a piece of it.
func breakCost(words []word, j int, end bool) int64 {
	var c int64
	w := words[j-1].text
	switch {
	case words[j-1].final:
		c -= sentenceBonus
	case words[j-1].period:
		c += periodCost
	case strings.IndexByte(punctuation, w[len(w)-1]) >= 0:
		c -= punctBonus
	case j >= 2 && words[j-2].final:
		// The first word of the paragraph is not a widow.
		c += widowCost / int64(len(w)+2)
	}
	switch {
	case strings.IndexByte("([`'\"", words[j].text[0]) >= 0:
		c -= parenBonus
	case words[j].final || end && j == len(words)-1:
		// The end of the paragraph counts as the end of a sentence
		// here. The end of a piece does not.
		c += orphanCost / int64(len(words[j].text)+2)
	}
	return c
}

// punctuation holds the punctuation marks of ASCII.
const punctuation = "!\"#$%&'()*+,-./:;<=>?@[\\]^_`{|}~"

// breaks chooses where to break the words, after an indentation of first
// columns on the first line and other on the next ones. It finds the
// cheapest lines from the end of the paragraph back. The cost of a line
// depends on the length of the line that the cheapest lines after it
// start with. end is set when the last word ends the paragraph.
func (fm *formatter) breaks(words []word, first, other int, end bool) []outLine {
	n := len(words)
	goal, max := fm.o.goal, fm.o.width
	cost := make([]int64, n+1)
	next := make([]int, n+1)
	// brk holds the cost of a break before each word.
	brk := make([]int64, n)
	for j := 1; j < n; j++ {
		brk[j] = breakCost(words, j, end)
	}
	// length holds the width of the cheapest line that starts at each
	// word.
	length := make([]int, n+1)
	next[n] = n
	for i := n - 1; i >= 0; i-- {
		cost[i] = math.MaxInt64
		// w is the width of the words i to j-1 on one line.
		w := other
		if i == 0 {
			w = first
		}
		for j := i + 1; j <= n; j++ {
			if j > i+1 {
				w += words[j-2].space
			}
			w += len(words[j-1].text)
			if w > max && j > i+1 {
				break
			}
			var c int64
			if j < n {
				d := int64(goal - w)
				c = shortCost*d*d + lineCost + brk[j]
				if next[j] < n {
					r := int64(w - length[j])
					c += raggedCost * r * r
				}
			}
			if i == 0 && fm.lastLen > 0 {
				r := int64(w - fm.lastLen)
				c += raggedCost * r * r
			}
			// The first of two lines of the same cost is the shorter.
			if t := c + cost[j]; t < cost[i] {
				cost[i], next[i], length[i] = t, j, w
			}
		}
	}
	var out []outLine
	for i := 0; i < n; i = next[i] {
		out = append(out, outLine{words: words[i:next[i]], length: length[i]})
	}
	return out
}
