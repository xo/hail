// Package wc is the applet wc, which follows wc of GNU coreutils (D47,
// D51). It counts the lines, words, characters and bytes of each file. It
// counts characters as UTF-8 in a locale of UTF-8, and as bytes in every
// other locale.
package wc

import (
	"bufio"
	"bytes"
	"context"
	"io"
	"io/fs"
	"strconv"
	"strings"
	"syscall"
	"unicode/utf8"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/argmatch"
	"github.com/xo/hail/applets/internal/quotestyle"
	"github.com/xo/hail/applets/internal/width"
	"github.com/xo/ox"
)

// Wc is the applet wc.
var Wc = &applet.Command{Name: "wc", Run: run}

// The values of --total.
const (
	totalAuto = iota
	totalAlways
	totalOnly
	totalNever
)

// counts holds the counts of one file, or the total.
type counts struct {
	lines, words, chars, bytes, maxLen uint64
}

// add adds c to t.
func (t *counts) add(c counts) {
	t.lines += c.lines
	t.words += c.words
	t.chars += c.chars
	t.bytes += c.bytes
	t.maxLen = max(t.maxLen, c.maxLen)
}

// options holds what the flags of wc ask for.
type options struct {
	lines, words, chars, bytes, maxLen bool
	total                              int
	files0                             string
	files0Set                          bool
	utf8                               bool
	// nbsp is true when a space that does not break separates words.
	nbsp bool
}

// run runs wc.
func run(ctx context.Context, inv *applet.Invocation) applet.Result {
	var o options
	words := []string{"auto", "always", "only", "never"}
	total := func(_ *ox.Context, s string) error {
		i := argmatch.Match(s, words, nil)
		if i < 0 {
			return argmatch.Fail(inv, 1, "--total", s, i, words, nil)
		}
		o.total = i
		return nil
	}
	operands, res, ok := inv.Parse(applet.Spec{
		Usage:    "count the lines, words and bytes of each file",
		Operands: "[FILE]...",
		LongOptions: []string{"bytes", "chars", "debug", "files0-from", "lines",
			"max-line-length", "words", "total", "help", "version"},
		Flags: ox.Flags().
			Bool("bytes", "count the bytes", ox.Short("c"), ox.Bind(&o.bytes)).
			Bool("chars", "count the characters", ox.Short("m"), ox.Bind(&o.chars)).
			Bool("lines", "count the newlines", ox.Short("l"), ox.Bind(&o.lines)).
			Hook("debug", "say how wc counts", func(*ox.Context) {}).
			String("files0-from", "read the names of the files from F, each ended by NUL; - reads them from the standard input",
				ox.Spec("F"), ox.BindSet(&o.files0, &o.files0Set)).
			Bool("max-line-length", "write the width of the widest line", ox.Short("L"), ox.Bind(&o.maxLen)).
			Bool("words", "count the words", ox.Short("w"), ox.Bind(&o.words)).
			Var("total", "when to write the total: auto, always, only or never", ox.HookT,
				ox.Default(total), ox.Spec("WHEN")),
	})
	if !ok {
		return res
	}
	if !o.lines && !o.words && !o.chars && !o.bytes && !o.maxLen {
		o.lines, o.words, o.bytes = true, true, true
	}
	o.utf8 = inv.UTF8()
	_, posix := inv.Env.Lookup("POSIXLY_CORRECT")
	o.nbsp = !posix
	w := &wc{inv: inv, o: &o, out: bufio.NewWriterSize(inv.Stdout, 64*1024), names: quotestyle.Output(inv, false)}
	if o.files0Set {
		if len(operands) > 0 {
			inv.Errorf("extra operand %s", inv.Quote(operands[0]))
			_, _ = io.WriteString(inv.Stderr, "file operands cannot be combined with --files0-from\n")
			return inv.Usage(1, "")
		}
		return w.result(ctx, w.files0(ctx))
	}
	implicit := len(operands) == 0
	if implicit {
		operands = []string{"-"}
	}
	w.setWidth(operands)
	status := 0
	for _, name := range operands {
		if ctx.Err() != nil {
			break
		}
		if name == "" {
			w.out.Flush()
			inv.Errorf("invalid zero-length file name")
			status = 1
			continue
		}
		if !w.file(ctx, name, implicit) {
			status = 1
		}
	}
	return w.result(ctx, w.finish(status, len(operands)))
}

// wc counts files.
type wc struct {
	inv   *applet.Invocation
	o     *options
	out   *bufio.Writer
	names *quotestyle.Quoter
	total counts
	// width is the width of each number.
	width int
	// werr is the first error of a write to the standard output.
	werr error
}

// result returns the result of wc with the status status.
func (w *wc) result(ctx context.Context, status int) applet.Result {
	if err := w.out.Flush(); err != nil && w.werr == nil {
		w.werr = err
	}
	if w.werr != nil {
		return w.inv.WriteError(w.werr)
	}
	if ctx.Err() != nil {
		return applet.Canceled(ctx)
	}
	return applet.Exit(status)
}

// finish writes the total of n files, and returns status.
func (w *wc) finish(status, n int) int {
	switch w.o.total {
	case totalAlways:
		w.write(w.total, "total", true)
	case totalAuto:
		if n > 1 {
			w.write(w.total, "total", true)
		}
	case totalOnly:
		w.write(w.total, "", false)
	}
	return status
}

// setWidth sets the width of the numbers for the files names, from the
// sizes of the regular files among them, as GNU wc sets it.
func (w *wc) setWidth(names []string) {
	o := w.o
	n := 0
	for _, b := range []bool{o.lines, o.words, o.chars, o.bytes, o.maxLen} {
		if b {
			n++
		}
	}
	w.width = 1
	if n == 1 && len(names) == 1 || o.total == totalOnly {
		return
	}
	minimum := 1
	var size uint64
	for _, name := range names {
		var fi fs.FileInfo
		if name == "-" {
			if f, ok := w.inv.Stdin.(interface{ Stat() (fs.FileInfo, error) }); ok {
				fi, _ = f.Stat()
			}
			if fi == nil {
				minimum = 7
				continue
			}
		} else {
			var err error
			if fi, err = w.inv.Stat(name); err != nil {
				continue
			}
		}
		if fi.Mode().IsRegular() {
			size += uint64(fi.Size())
		} else {
			minimum = 7
		}
	}
	w.width = max(len(strconv.FormatUint(size, 10)), minimum)
}

// quote returns the name of a file as wc writes it. It quotes a name with a
// newline for every output, so that each file has one line.
func (w *wc) quote(name string) string {
	if w.names.Style == quotestyle.Literal && strings.Contains(name, "\n") {
		q := quotestyle.Quoter{Style: quotestyle.ShellEscape, UTF8: w.names.UTF8}
		return q.Name(name)
	}
	return w.names.Name(name)
}

// write writes the counts c and the name name, when hasName is true.
func (w *wc) write(c counts, name string, hasName bool) {
	o := w.o
	var b strings.Builder
	num := func(on bool, v uint64) {
		if !on {
			return
		}
		if b.Len() > 0 {
			b.WriteByte(' ')
		}
		s := strconv.FormatUint(v, 10)
		for i := len(s); i < w.width; i++ {
			b.WriteByte(' ')
		}
		b.WriteString(s)
	}
	num(o.lines, c.lines)
	num(o.words, c.words)
	num(o.chars, c.chars)
	num(o.bytes, c.bytes)
	num(o.maxLen, c.maxLen)
	if hasName {
		b.WriteByte(' ')
		b.WriteString(name)
	}
	b.WriteByte('\n')
	if _, err := w.out.WriteString(b.String()); err != nil && w.werr == nil {
		w.werr = err
	}
}

// file counts the file name, or the standard input for "-", writes its
// counts, and adds them to the total. implicit is true for the standard
// input when no file was named, whose line has no name. It returns false
// after an error, which it writes.
func (w *wc) file(ctx context.Context, name string, implicit bool) bool {
	inv := w.inv
	if name == "" {
		inv.Errorf("invalid zero-length file name")
		return false
	}
	var r io.Reader
	if name == "-" {
		r = inv.Stdin
	} else {
		f, err := inv.Open(name)
		if err != nil {
			inv.Error(err)
			return false
		}
		defer f.Close()
		r = f
		if fi, err := f.Stat(); err == nil && fi.IsDir() {
			r = dirReader{}
		}
	}
	c, err := w.count(ctx, r)
	w.total.add(c)
	if w.o.total != totalOnly {
		w.write(c, w.quote(name), !implicit)
	}
	if err != nil {
		inv.Error(&fs.PathError{Op: "read", Path: name, Err: err})
		return false
	}
	return true
}

// dirReader is a directory, which fails to read as read(2) fails on it.
type dirReader struct{}

func (dirReader) Read([]byte) (int, error) {
	return 0, syscall.EISDIR
}

// count counts r.
func (w *wc) count(ctx context.Context, r io.Reader) (counts, error) {
	o := w.o
	var c counts
	buf := make([]byte, 64*1024)
	// fast counts only lines and bytes.
	fast := !o.words && !o.chars && !o.maxLen
	var ct counter
	ct.o = o
	for {
		if ctx.Err() != nil {
			return c, nil
		}
		n, err := r.Read(buf)
		chunk := buf[:n]
		c.bytes += uint64(n)
		if fast {
			c.lines += uint64(bytes.Count(chunk, []byte{'\n'}))
		} else {
			ct.feed(chunk, &c)
		}
		if err == io.EOF {
			if !fast {
				ct.end(&c)
			}
			return c, nil
		}
		if err != nil {
			if !fast {
				ct.end(&c)
			}
			return c, err
		}
	}
}

// counter counts the words, characters and the widest line across reads.
type counter struct {
	o *options
	// inWord is true inside a word.
	inWord bool
	// col is the column in the current line.
	col uint64
	// part holds the bytes of a character that a read cut.
	part []byte
}

// feed counts the bytes p into c.
func (ct *counter) feed(p []byte, c *counts) {
	if len(ct.part) > 0 {
		p = append(ct.part, p...)
		ct.part = nil
	}
	for i := 0; i < len(p); {
		b := p[i]
		if b < utf8.RuneSelf || !ct.o.utf8 {
			j := i + 1
			for j < len(p) && (p[j] < utf8.RuneSelf || !ct.o.utf8) {
				j++
			}
			ct.bytes(p[i:j], c)
			i = j
			continue
		}
		if !utf8.FullRune(p[i:]) {
			ct.part = append([]byte(nil), p[i:]...)
			return
		}
		r, n := utf8.DecodeRune(p[i:])
		if r == utf8.RuneError && n <= 1 {
			// A byte that is not UTF-8 is part of a word, and is not a
			// character.
			ct.inWord = true
			i++
			continue
		}
		c.chars++
		if ct.space(r) {
			ct.endWord(c)
		} else {
			ct.inWord = true
		}
		if wd := width.Rune(r); wd > 0 {
			ct.col += uint64(wd)
		}
		i += n
	}
}

// end counts what is left at the end of the input.
func (ct *counter) end(c *counts) {
	if len(ct.part) > 0 {
		ct.inWord = true
	}
	ct.part = nil
	ct.endWord(c)
	c.maxLen = max(c.maxLen, ct.col)
}

// endWord ends the current word.
func (ct *counter) endWord(c *counts) {
	if ct.inWord {
		c.words++
		ct.inWord = false
	}
}

// bytes counts the bytes p, each a character of its own. It keeps the
// counts in local variables while it goes, which is many times faster
// under TinyGo than a call for each byte.
func (ct *counter) bytes(p []byte, c *counts) {
	chars, lines, words, maxLen := c.chars, c.lines, c.words, c.maxLen
	col, inWord := ct.col, ct.inWord
	for _, b := range p {
		switch b {
		case '\n':
			lines++
			maxLen = max(maxLen, col)
			col = 0
		case '\r', '\f':
			maxLen = max(maxLen, col)
			col = 0
		case '\t':
			col += 8 - col%8
		case ' ':
			col++
		case '\v':
		default:
			inWord = true
			if b >= 0x20 && b < 0x7f {
				col++
			}
			continue
		}
		// Each byte of the cases above ends a word.
		if inWord {
			words++
			inWord = false
		}
	}
	c.chars, c.lines, c.words, c.maxLen = chars+uint64(len(p)), lines, words, maxLen
	ct.col, ct.inWord = col, inWord
}

// space reports whether the character r, past ASCII, separates words.
func (ct *counter) space(r rune) bool {
	switch r {
	case 0x1680, 0x2028, 0x2029, 0x205f, 0x3000:
		return true
	case 0xa0, 0x2007, 0x202f, 0x2060:
		return ct.o.nbsp
	}
	return r >= 0x2000 && r <= 0x200a && r != 0x2007
}

// files0 counts the files whose names --files0-from gives, and returns the
// status.
func (w *wc) files0(ctx context.Context) int {
	inv := w.inv
	src := w.o.files0
	var r io.Reader
	var regular bool
	if src == "-" {
		r = inv.Stdin
	} else {
		f, err := inv.Open(src)
		if err != nil {
			inv.Errorf("cannot open %s for reading: %s", inv.QuoteAlways(src), applet.ErrorText(err))
			return 1
		}
		defer f.Close()
		r = f
		if fi, err := f.Stat(); err == nil {
			regular = fi.Mode().IsRegular()
			if fi.IsDir() {
				r = dirReader{}
			}
		}
	}
	status := 0
	br := bufio.NewReader(r)
	next := func() (string, bool, error) {
		s, err := br.ReadString(0)
		if err == io.EOF && s == "" {
			return "", false, nil
		}
		if err != nil && err != io.EOF {
			return "", false, err
		}
		return strings.TrimSuffix(s, "\x00"), true, nil
	}
	readErr := func(err error) {
		inv.Errorf("%s: read error: %s", inv.QuoteFile(src), applet.ErrorText(err))
		status = 1
	}
	var names []string
	if regular {
		for {
			s, more, err := next()
			if err != nil {
				readErr(err)
				break
			}
			if !more {
				break
			}
			names = append(names, s)
		}
		var real []string
		for _, s := range names {
			if s != "" && !(src == "-" && s == "-") {
				real = append(real, s)
			}
		}
		w.setWidth(real)
	} else {
		w.width = 1
	}
	n := 0
	for i := 0; ; i++ {
		if ctx.Err() != nil {
			break
		}
		var s string
		if regular {
			if i >= len(names) {
				break
			}
			s = names[i]
		} else {
			var more bool
			var err error
			s, more, err = next()
			if err != nil {
				readErr(err)
				break
			}
			if !more {
				break
			}
		}
		n++
		switch {
		case src == "-" && s == "-":
			inv.Errorf("when reading file names from standard input, no file name of %s allowed", inv.Quote(s))
			status = 1
			continue
		case s == "":
			inv.Errorf("%s:%d: invalid zero-length file name", inv.QuoteFile(src), i+1)
			status = 1
			continue
		}
		if !w.file(ctx, s, false) {
			status = 1
		}
	}
	return w.finish(status, n)
}
