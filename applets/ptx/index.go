package ptx

import (
	"bufio"
	"context"
	"io"
	"strings"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/internal/ptrsort"
	"github.com/xo/hail/regex"
)

// indexer finds the words of the input and writes the index.
type indexer struct {
	inv *applet.Invocation
	o   *options
	out io.Writer
	w   *bufio.Writer

	// contextRe ends each line or sentence, or is nil for none.
	contextRe *regex.Regexp
	// contextExpr is the expression of contextRe, as the user gave it.
	contextExpr string
	// wordRe finds each word, and wordAt matches a word at a place. Both
	// are nil without -W, and then wordByte says which bytes make words.
	wordRe, wordAt *regex.Regexp
	wordByte       [256]bool
	// badExpr is the expression that did not compile.
	badExpr string
	// err is the error of the first search that did not end.
	err error
	// ignore and only are the words of -i and -o, folded with -f. A nil
	// map means no list.
	ignore, only map[string]bool

	// texts holds the text of each input file, and inputs the same text
	// prepared for the expressions.
	texts  []string
	inputs []*regex.Input
	// names holds the name of each input file, "" for the standard input.
	names []string
	// occurs holds each word that goes in the index.
	occurs []occur
	// maxWord is the length of the longest word of the input.
	maxWord int
	// lines counts the newlines before the last word that -A looked at,
	// over all the files. lineCounts holds its value at the end of each
	// file.
	lines      int
	lineCounts []int
	// refWidth is the width of the widest reference.
	refWidth int

	// The widths of the parts of the line.
	halfWidth, beforeMax, keyafterMax int
	// trunc marks a cut, or is "" for no mark.
	trunc string
	// edited tells which bytes print in a special way.
	edited [256]bool
}

// occur is one word of the index, with its context. The offsets are in the
// text of the file.
type occur struct {
	file     int
	key, end int
	// left and right are the start and the end of the context.
	left, right int
	// ref is the number of the line before the word, counted over all the
	// files, with -A, and the start of the line of the word with -r.
	ref int
}

// field is a part of the text, from start to end. It is empty when end is
// not after start.
type field struct {
	start, end int
}

// setup compiles the expressions and reads the files of the flags.
func (x *indexer) setup() error {
	o := x.o
	switch {
	case o.sentenceSet && o.sentence == "":
	case o.sentenceSet:
		x.contextExpr = o.sentence
		re, err := compile(o.sentence, o.fold, false)
		if err != nil {
			x.badExpr = o.sentence
			return err
		}
		x.contextRe = re
	case !o.traditional && !o.inputRef:
		x.contextExpr = sentenceEnd
		x.contextRe = mustCompile(sentenceBRE, o.fold)
	default:
		x.contextExpr = lineEnd
		x.contextRe = mustCompile(lineEnd, o.fold)
	}
	if o.wordSet && o.word != "" {
		re, err := compile(o.word, o.fold, false)
		if err == nil {
			x.wordAt, err = compile(o.word, o.fold, true)
		}
		if err != nil {
			x.badExpr = o.word
			return err
		}
		x.wordRe = re
	} else if o.breakFile == "" {
		for c := range x.wordByte {
			if o.traditional {
				x.wordByte[c] = c != ' ' && c != '\t' && c != '\n'
			} else {
				x.wordByte[c] = isAlpha(byte(c))
			}
		}
	}
	if o.breakFile != "" {
		text, err := x.read(stdinName(o.breakFile))
		if err != nil {
			return err
		}
		for c := range x.wordByte {
			x.wordByte[c] = true
		}
		for i := 0; i < len(text); i++ {
			x.wordByte[text[i]] = false
		}
		if o.traditional {
			x.wordByte[' '], x.wordByte['\t'], x.wordByte['\n'] = false, false, false
		}
	}
	var err error
	if o.ignoreFile != "" {
		if x.ignore, err = x.words(o.ignoreFile); err != nil {
			return err
		}
	}
	if o.onlyFile != "" {
		if x.only, err = x.words(o.onlyFile); err != nil {
			return err
		}
	}
	if o.format == formatUnknown {
		o.format = formatDumb
		if o.traditional {
			o.format = formatRoff
		}
	}
	return nil
}

// mustCompile compiles a BRE of ptx itself.
func mustCompile(bre string, fold bool) *regex.Regexp {
	flags := regex.Flags(0)
	if fold {
		flags |= regex.ICase
	}
	re, err := regex.Compile(bre, flags)
	if err != nil {
		panic(err)
	}
	return re
}

// stdinName returns "" for the names that mean the standard input.
func stdinName(name string) string {
	if name == "-" {
		return ""
	}
	return name
}

// words reads the list of words in the file name, one on each line. It
// returns nil for a list with no words, which then keeps every word.
func (x *indexer) words(name string) (map[string]bool, error) {
	text, err := x.read(stdinName(name))
	if err != nil {
		return nil, err
	}
	var m map[string]bool
	for line := range strings.SplitSeq(text, "\n") {
		if line == "" {
			continue
		}
		if m == nil {
			m = make(map[string]bool)
		}
		m[x.foldWord(line)] = true
	}
	return m, nil
}

// foldWord returns w in upper case with -f, and as it is without.
func (x *indexer) foldWord(w string) string {
	if !x.o.fold {
		return w
	}
	b := []byte(w)
	for i, c := range b {
		b[i] = toUpper(c)
	}
	return string(b)
}

// skipWhite returns i after the white space from i up to limit.
func skipWhite(t string, i, limit int) int {
	for i < limit && isSpace(t[i]) {
		i++
	}
	return i
}

// skipWhiteBack returns i before the white space that ends at i, down to
// start.
func skipWhiteBack(t string, i, start int) int {
	for i > start && isSpace(t[i-1]) {
		i--
	}
	return i
}

// skipNonWhite returns i after the bytes that are not white space from i
// up to limit.
func skipNonWhite(t string, i, limit int) int {
	for i < limit && !isSpace(t[i]) {
		i++
	}
	return i
}

// skipSomething returns i after a word at i, or after one byte when no
// word is at i.
func (x *indexer) skipSomething(file, i, limit int) int {
	t := x.texts[file]
	if x.wordAt != nil {
		if i >= limit {
			return i + 1
		}
		m := x.search(x.wordAt, x.inputs[file], i, limit)
		if m == nil || m[1] == m[0] {
			// GNU ptx loops for ever on a match of no length. One byte
			// keeps the loop going.
			return i + 1
		}
		return m[1]
	}
	if i < limit && x.wordByte[t[i]] {
		for i < limit && x.wordByte[t[i]] {
			i++
		}
		return i
	}
	// The callers never reach the limit, but one byte keeps a loop going
	// if one did.
	return i + 1
}

// search returns the match of re in the part from start to end of in. It
// keeps the error of a search that did not end in x.err.
func (x *indexer) search(re *regex.Regexp, in *regex.Input, start, end int) []int {
	if x.err != nil {
		return nil
	}
	m, err := re.FindIn(in, start, end)
	x.err = err
	return m
}

// find finds the words of the text of the file number file. It returns
// false when the expression of the end of a line or sentence matches no
// text at the start of one, as GNU ptx refuses it.
func (x *indexer) find(ctx context.Context, file int, t string) bool {
	x.texts = append(x.texts, t)
	in := (*regex.Input)(nil)
	if x.contextRe != nil {
		in = x.contextRe.Prepare(t)
	} else if x.wordRe != nil {
		in = x.wordRe.Prepare(t)
	}
	x.inputs = append(x.inputs, in)
	o := x.o
	lineStart := 0
	lineScan := 0
	refLen := 0
	if o.inputRef {
		lineScan = skipNonWhite(t, lineScan, len(t))
		refLen = lineScan
		lineScan = skipWhite(t, lineScan, len(t))
	}
	next := 0
	for cursor := 0; cursor < len(t); cursor = next {
		if ctx.Err() != nil {
			return true
		}
		contextStart := cursor
		next = len(t)
		if x.contextRe != nil {
			if m := x.search(x.contextRe, in, cursor, len(t)); m != nil {
				if m[1] == cursor {
					return false
				}
				next = m[1]
			}
		}
		contextEnd := skipWhiteBack(t, next, contextStart)
		for {
			var start, end int
			if x.wordRe != nil {
				m := x.search(x.wordRe, in, cursor, contextEnd)
				if m == nil {
					break
				}
				start, end = m[0], m[1]
			} else {
				i := cursor
				for i < contextEnd && !x.wordByte[t[i]] {
					i++
				}
				if i == contextEnd {
					break
				}
				start = i
				for i < contextEnd && x.wordByte[t[i]] {
					i++
				}
				end = i
			}
			cursor = start
			if end == start {
				cursor++
				continue
			}
			cursor = end
			x.maxWord = max(x.maxWord, end-start)
			if o.inputRef {
				for lineScan < start {
					if t[lineScan] == '\n' {
						x.lines++
						lineScan++
						lineStart = lineScan
						lineScan = skipNonWhite(t, lineScan, len(t))
						refLen = lineScan - lineStart
					} else {
						lineScan++
					}
				}
				if lineScan > start {
					continue
				}
			}
			word := t[start:end]
			if x.ignore != nil && x.ignore[x.foldWord(word)] {
				continue
			}
			if x.only != nil && !x.only[x.foldWord(word)] {
				continue
			}
			oc := occur{file: file, key: start, end: end}
			switch {
			case o.autoRef:
				for lineScan < start {
					if t[lineScan] == '\n' {
						x.lines++
						lineScan++
						lineStart = lineScan
						lineScan = skipNonWhite(t, lineScan, len(t))
					} else {
						lineScan++
					}
				}
				oc.ref = x.lines
			case o.inputRef:
				oc.ref = lineStart
				x.refWidth = max(x.refWidth, refLen)
			}
			if o.inputRef && lineStart == contextStart {
				contextStart = skipNonWhite(t, contextStart, contextEnd)
				contextStart = skipWhite(t, contextStart, contextEnd)
			}
			oc.left, oc.right = contextStart, contextEnd
			x.occurs = append(x.occurs, oc)
		}
	}
	return true
}

// compare compares the words a and b as GNU ptx sorts them: byte by byte,
// folded with -f, and then by place.
func (x *indexer) compare(a, b *occur) int {
	ta, tb := x.texts[a.file][a.key:a.end], x.texts[b.file][b.key:b.end]
	n := min(len(ta), len(tb))
	for i := range n {
		ca, cb := ta[i], tb[i]
		if x.o.fold {
			ca, cb = toUpper(ca), toUpper(cb)
		}
		if ca != cb {
			return int(ca) - int(cb)
		}
	}
	if len(ta) != len(tb) {
		return len(ta) - len(tb)
	}
	if a.file != b.file {
		return a.file - b.file
	}
	return a.key - b.key
}

// widths sets the widths of the parts of each line.
func (x *indexer) widths() {
	o := x.o
	if o.autoRef {
		x.refWidth = 0
		for i, n := range x.lineCounts {
			// GNU ptx makes room for one line more than the number
			// of the last line with a word.
			ordinal := n + 2
			if i > 0 {
				ordinal -= x.lineCounts[i-1]
			}
			x.refWidth = max(x.refWidth, len(itoa(ordinal))+len(x.names[i]))
		}
		x.refWidth++
	}
	width := o.width
	if (o.autoRef || o.inputRef) && !o.rightRef {
		width -= x.refWidth + o.gap
		width = max(width, 0)
	}
	x.halfWidth = width / 2
	x.beforeMax = x.halfWidth - o.gap
	x.keyafterMax = x.halfWidth
	x.trunc = o.trunc
	if o.traditional {
		x.keyafterMax -= 2*len(x.trunc) + 1
	} else {
		x.beforeMax -= 2 * len(x.trunc)
		x.keyafterMax -= 2 * len(x.trunc)
	}
	x.beforeMax = max(x.beforeMax, 0)
	for c := range x.edited {
		x.edited[c] = isSpace(byte(c))
	}
	switch o.format {
	case formatRoff:
		x.edited['"'] = true
	case formatTex:
		for _, c := range []byte("$%&#_{}\\") {
			x.edited[c] = true
		}
	}
}

// line holds the fields of one line of the index.
type line struct {
	file                                     int
	tail, before, keyafter, head, ref        field
	refText                                  string
	tailCut, beforeCut, keyafterCut, headCut bool
}

// fields computes the fields of the line of the word oc.
func (x *indexer) fields(oc occur) line {
	t := x.texts[oc.file]
	o := x.o
	l := line{file: oc.file}
	trunc := x.trunc != ""
	gap := o.gap

	l.keyafter = field{oc.key, oc.end}
	leftStart, rightEnd := oc.left, oc.right
	cursor := l.keyafter.end
	for cursor < rightEnd && cursor <= l.keyafter.start+x.keyafterMax {
		l.keyafter.end = cursor
		cursor = x.skipSomething(oc.file, cursor, rightEnd)
	}
	if cursor <= l.keyafter.start+x.keyafterMax {
		l.keyafter.end = cursor
	}
	l.keyafterCut = trunc && l.keyafter.end < rightEnd
	l.keyafter.end = skipWhiteBack(t, l.keyafter.end, l.keyafter.start)

	var leftField int
	if oc.key-oc.left > x.halfWidth+x.maxWord {
		leftField = l.keyafter.start - (x.halfWidth + x.maxWord)
		leftField = x.skipSomething(oc.file, leftField, l.keyafter.start)
	} else {
		leftField = oc.left
	}

	l.before = field{leftField, l.keyafter.start}
	l.before.end = skipWhiteBack(t, l.before.end, l.before.start)
	for l.before.start+x.beforeMax < l.before.end {
		l.before.start = x.skipSomething(oc.file, l.before.start, l.before.end)
	}
	if trunc {
		c := skipWhiteBack(t, l.before.start, 0)
		l.beforeCut = c > leftStart
	}
	l.before.start = skipWhite(t, l.before.start, len(t))

	tailMax := x.beforeMax - (l.before.end - l.before.start) - gap
	if tailMax > 0 {
		l.tail.start = skipWhite(t, l.keyafter.end, rightEnd)
		l.tail.end = l.tail.start
		cursor = l.tail.end
		for cursor < rightEnd && cursor < l.tail.start+tailMax {
			l.tail.end = cursor
			cursor = x.skipSomething(oc.file, cursor, rightEnd)
		}
		if cursor < l.tail.start+tailMax {
			l.tail.end = cursor
		}
		if l.tail.end > l.tail.start {
			l.keyafterCut = false
			l.tailCut = trunc && l.tail.end < rightEnd
		}
		l.tail.end = skipWhiteBack(t, l.tail.end, l.tail.start)
	}

	headMax := x.keyafterMax - (l.keyafter.end - l.keyafter.start) - gap
	if headMax > 0 {
		l.head.end = skipWhiteBack(t, l.before.start, 0)
		l.head.start = leftField
		for l.head.start+headMax < l.head.end {
			l.head.start = x.skipSomething(oc.file, l.head.start, l.head.end)
		}
		if l.head.end > l.head.start {
			l.beforeCut = false
			l.headCut = trunc && l.head.start > leftStart
		}
		l.head.start = skipWhite(t, l.head.start, l.head.end)
	}

	switch {
	case o.autoRef:
		ordinal := oc.ref + 1
		if oc.file > 0 {
			ordinal -= x.lineCounts[oc.file-1]
		}
		l.refText = x.names[oc.file] + ":" + itoa(ordinal)
	case o.inputRef:
		l.ref = field{oc.ref, skipNonWhite(t, oc.ref, rightEnd)}
		l.refText = t[l.ref.start:l.ref.end]
	}
	return l
}

// output sorts the words and writes the index.
func (x *indexer) output(ctx context.Context) error {
	ptrsort.Func(x.occurs, x.compare)
	x.widths()
	for _, oc := range x.occurs {
		if err := ctx.Err(); err != nil {
			return err
		}
		l := x.fields(oc)
		switch x.o.format {
		case formatRoff:
			x.roff(&l)
		case formatTex:
			x.tex(&l)
		default:
			x.dumb(&l)
		}
	}
	return nil
}

// text returns the text of the field f of the file of l.
func (x *indexer) text(l *line, f field) string {
	if f.end <= f.start {
		return ""
	}
	return x.texts[l.file][f.start:f.end]
}

// print writes s as the format asks: white space as a space, and the
// bytes that roff or TeX take as special escaped.
func (x *indexer) print(s string) {
	w := x.w
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !x.edited[c] {
			w.WriteByte(c)
			continue
		}
		switch c {
		case '"':
			w.WriteString(`""`)
		case '$', '%', '&', '#', '_':
			w.WriteByte('\\')
			w.WriteByte(c)
		case '{', '}':
			w.WriteString(`$\`)
			w.WriteByte(c)
			w.WriteByte('$')
		case '\\':
			w.WriteString(`\backslash{}`)
		default:
			w.WriteByte(' ')
		}
	}
}

// spaces writes n spaces, or none when n is not above 0.
func (x *indexer) spaces(n int) {
	for ; n > 0; n-- {
		x.w.WriteByte(' ')
	}
}

// cut writes the mark of a cut when cut is true.
func (x *indexer) cut(cut bool) {
	if cut {
		x.w.WriteString(x.trunc)
	}
}

// cutLen returns the length of the mark of a cut when cut is true.
func (x *indexer) cutLen(cut bool) int {
	if cut {
		return len(x.trunc)
	}
	return 0
}

// dumb writes the line l for a terminal.
func (x *indexer) dumb(l *line) {
	o := x.o
	refs := o.autoRef || o.inputRef
	gap := o.gap
	if !o.rightRef {
		x.print(l.refText)
		if o.autoRef {
			x.w.WriteByte(':')
			x.spaces(x.refWidth + gap - len(l.refText) - 1)
		} else {
			x.spaces(x.refWidth + gap - len(l.refText))
		}
	}
	beforeLen := l.before.end - l.before.start
	if l.tail.start < l.tail.end {
		x.print(x.text(l, l.tail))
		x.cut(l.tailCut)
		x.spaces(x.halfWidth - gap - beforeLen - x.cutLen(l.beforeCut) -
			(l.tail.end - l.tail.start) - x.cutLen(l.tailCut))
	} else {
		x.spaces(x.halfWidth - gap - beforeLen - x.cutLen(l.beforeCut))
	}
	x.cut(l.beforeCut)
	x.print(x.text(l, l.before))
	x.spaces(gap)
	x.print(x.text(l, l.keyafter))
	x.cut(l.keyafterCut)
	keyafterLen := l.keyafter.end - l.keyafter.start
	if l.head.start < l.head.end {
		x.spaces(x.halfWidth - keyafterLen - x.cutLen(l.keyafterCut) -
			(l.head.end - l.head.start) - x.cutLen(l.headCut))
		x.cut(l.headCut)
		x.print(x.text(l, l.head))
	} else if refs && o.rightRef {
		x.spaces(x.halfWidth - keyafterLen - x.cutLen(l.keyafterCut))
	}
	if refs && o.rightRef {
		x.spaces(gap)
		x.print(l.refText)
	}
	x.w.WriteByte('\n')
}

// roff writes the line l as a directive of roff.
func (x *indexer) roff(l *line) {
	w := x.w
	w.WriteString(".")
	w.WriteString(x.o.macro)
	w.WriteString(` "`)
	x.print(x.text(l, l.tail))
	x.cut(l.tailCut)
	w.WriteString(`" "`)
	x.cut(l.beforeCut)
	x.print(x.text(l, l.before))
	w.WriteString(`" "`)
	x.print(x.text(l, l.keyafter))
	x.cut(l.keyafterCut)
	w.WriteString(`" "`)
	x.cut(l.headCut)
	x.print(x.text(l, l.head))
	w.WriteByte('"')
	if x.o.autoRef || x.o.inputRef {
		w.WriteString(` "`)
		x.print(l.refText)
		w.WriteByte('"')
	}
	w.WriteByte('\n')
}

// tex writes the line l as a command of TeX.
func (x *indexer) tex(l *line) {
	w := x.w
	w.WriteString(`\`)
	w.WriteString(x.o.macro)
	w.WriteString(" {")
	x.print(x.text(l, l.tail))
	w.WriteString("}{")
	x.print(x.text(l, l.before))
	w.WriteString("}{")
	keyEnd := x.skipSomething(l.file, l.keyafter.start, l.keyafter.end)
	key := field{l.keyafter.start, keyEnd}
	after := field{keyEnd, l.keyafter.end}
	x.print(x.text(l, key))
	w.WriteString("}{")
	x.print(x.text(l, after))
	w.WriteString("}{")
	x.print(x.text(l, l.head))
	w.WriteByte('}')
	if x.o.autoRef || x.o.inputRef {
		w.WriteByte('{')
		x.print(l.refText)
		w.WriteByte('}')
	}
	w.WriteByte('\n')
}
