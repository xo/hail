// Package csplit is the applet csplit, which follows csplit of GNU
// coreutils (D47, D51). It cuts a file into pieces at lines that a line
// number or a regular expression names, and writes the size of each piece.
package csplit

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	"strings"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/num"
	"github.com/xo/hail/regex"
	"github.com/xo/hail/vfs"
	"github.com/xo/ox"
)

// Csplit is the applet csplit.
var Csplit = &applet.Command{Name: "csplit", Run: run}

// options holds what the flags of csplit ask for.
type options struct {
	prefix     string
	format     *suffixFormat
	keep       bool
	suppress   bool
	quiet      bool
	elide      bool
	digits     int
	formatText string
}

// pattern is one pattern of the command line.
type pattern struct {
	// arg is the argument, as the user wrote it.
	arg string
	// re is the expression, or nil for a line number.
	re *regex.Regexp
	// skip is true for %REGEXP%.
	skip bool
	// line is the line number.
	line int64
	// offset is the offset after the expression.
	offset int64
	// repeat is the number of repetitions, and forever is true for {*}.
	repeat  uint64
	forever bool
}

// run runs csplit.
func run(ctx context.Context, inv *applet.Invocation) applet.Result {
	o := options{prefix: "xx", digits: 2}
	digits := func(_ *ox.Context, s string) error {
		v, err := num.Parse(s, "")
		switch {
		case errors.Is(err, num.ErrOverflow) || err == nil && v > math.MaxInt32:
			inv.Errorf("invalid number: %s: Value too large for defined data type", inv.Quote(s))
			return &applet.Stop{Status: 1}
		case err != nil:
			inv.Errorf("invalid number: %s", inv.Quote(s))
			return &applet.Stop{Status: 1}
		}
		o.digits = int(v)
		return nil
	}
	operands, res, ok := inv.Parse(applet.Spec{
		Usage:    "write the pieces of FILE between the lines that each PATTERN names to xx00, xx01 and so on",
		Operands: "FILE PATTERN...",
		LongOptions: []string{"digits", "quiet", "silent", "keep-files", "elide-empty-files",
			"prefix", "suffix-format", "suppress-matched", "help", "version"},
		Flags: ox.Flags().
			String("suffix-format", "make suffixes with the printf FORMAT, not %02d", ox.Short("b"),
				ox.Bind(&o.formatText), ox.Spec("FORMAT")).
			String("prefix", "start the names with PREFIX, not xx", ox.Short("f"), ox.Bind(&o.prefix),
				ox.Spec("PREFIX")).
			Bool("keep-files", "keep the files after an error", ox.Short("k"), ox.Bind(&o.keep)).
			Bool("suppress-matched", "leave out the line at each cut", ox.Bind(&o.suppress)).
			Var("digits", "make suffixes of DIGITS digits, not 2", ox.HookT, ox.Default(digits),
				ox.Short("n"), ox.Spec("DIGITS")).
			Bool("quiet", "write no sizes", ox.Short("s"), ox.Bind(&o.quiet)).
			Bool("silent", "same as --quiet", ox.Bind(&o.quiet)).
			Bool("elide-empty-files", "make no empty files", ox.Short("z"), ox.Bind(&o.elide)),
	})
	if !ok {
		return res
	}
	switch len(operands) {
	case 0:
		return inv.Usage(1, "missing operand")
	case 1:
		return inv.Usage(1, "missing operand after %s", inv.Quote(operands[0]))
	}
	if o.formatText != "" {
		f, err := parseFormat(o.formatText)
		if err != nil {
			inv.Errorf("%v", err)
			return applet.Exit(1)
		}
		o.format = f
	} else {
		o.format = &suffixFormat{zero: true, width: o.digits, conv: 'd'}
	}
	name := operands[0]
	var r io.Reader
	if name == "-" {
		r = inv.Stdin
	} else {
		f, err := inv.Open(name)
		if err != nil {
			inv.Errorf("cannot open %s for reading: %s", inv.QuoteAlways(name), applet.ErrorText(err))
			return applet.Exit(1)
		}
		defer f.Close()
		r = f
	}
	pats, ok := parsePatterns(inv, operands[1:])
	if !ok {
		return applet.Exit(1)
	}
	out := bufio.NewWriter(inv.Stdout)
	c := &cutter{inv: inv, o: &o, out: out, in: newLines(r), next: 1, from: 1}
	if f, ok := r.(fs.File); ok {
		c.input, _ = f.Stat()
	}
	err := c.run(ctx, pats)
	status := 0
	if err != nil {
		status = 1
		c.endChunk()
		if !o.keep {
			c.removeAll()
		}
	}
	for _, done := range c.dones {
		done()
	}
	if ferr := out.Flush(); ferr != nil {
		return inv.WriteError(ferr)
	}
	if ctx.Err() != nil {
		return applet.Canceled(ctx)
	}
	return applet.Exit(status)
}

// parsePatterns reads the patterns args. It writes an error and returns
// false for a bad one.
func parsePatterns(inv *applet.Invocation, args []string) ([]*pattern, bool) {
	var pats []*pattern
	var last *pattern
	prevLine, hasPrev := int64(0), false
	for _, a := range args {
		switch {
		case strings.HasPrefix(a, "{"):
			if last == nil {
				inv.Errorf("%s: invalid pattern", inv.Quote(a))
				return nil, false
			}
			if !strings.HasSuffix(a, "}") {
				inv.Errorf("%s: '}' is required in repeat count", inv.Quote(a))
				return nil, false
			}
			inner := a[1 : len(a)-1]
			if inner == "*" {
				last.forever = true
			} else {
				v, err := num.Parse(inner, "")
				if err != nil {
					inv.Errorf("%s: integer required between '{' and '}'", inv.Quote(a))
					return nil, false
				}
				last.repeat = v
			}
			last = nil
		case strings.HasPrefix(a, "/") || strings.HasPrefix(a, "%"):
			end := strings.LastIndexByte(a[1:], a[0])
			if end < 0 {
				inv.Errorf("%s: closing delimiter '%c' missing", inv.Quote(a), a[0])
				return nil, false
			}
			end++
			p := &pattern{arg: a, skip: a[0] == '%'}
			if rest := a[end+1:]; rest != "" {
				v, ok := offset(rest)
				if !ok {
					inv.Errorf("%s: integer expected after delimiter", inv.Quote(a))
					return nil, false
				}
				p.offset = v
			}
			var flags regex.Flags
			if inv.UTF8() {
				flags = regex.UTF8
			}
			re, err := regex.Compile(a[1:end], flags)
			if err != nil {
				inv.Errorf("%s: invalid regular expression: %v", inv.Quote(a), err)
				return nil, false
			}
			p.re = re
			pats = append(pats, p)
			last = p
		default:
			v, err := num.Parse(a, "")
			if err != nil || v > math.MaxInt64 {
				inv.Errorf("%s: invalid pattern", inv.Quote(a))
				return nil, false
			}
			if v == 0 {
				inv.Errorf("%s: line number must be greater than zero", inv.QuoteFile(a))
				return nil, false
			}
			line := int64(v)
			switch {
			case hasPrev && line < prevLine:
				inv.Errorf("line number %s is smaller than preceding line number, %d", inv.Quote(a), prevLine)
				return nil, false
			case hasPrev && line == prevLine:
				inv.Errorf("warning: line number %s is the same as preceding line number", inv.Quote(a))
			}
			prevLine, hasPrev = line, true
			p := &pattern{arg: a, line: line}
			pats = append(pats, p)
			last = p
		}
	}
	return pats, true
}

// offset reads the offset s after an expression: white space, an optional
// sign and digits.
func offset(s string) (int64, bool) {
	t := strings.TrimLeft(s, " \t\n\v\f\r")
	neg := false
	if t != "" && (t[0] == '+' || t[0] == '-') {
		neg = t[0] == '-'
		t = t[1:]
	}
	if t == "" {
		return 0, false
	}
	var v int64
	for i := 0; i < len(t); i++ {
		c := t[i]
		if c < '0' || c > '9' {
			return 0, false
		}
		if v > (math.MaxInt64-int64(c-'0'))/10 {
			return 0, false
		}
		v = v*10 + int64(c-'0')
	}
	if neg {
		v = -v
	}
	return v, true
}

// lines reads the input one line at a time, and holds the lines that
// csplit has not yet written or skipped.
type lines struct {
	br *bufio.Reader
	// buf holds the lines from the number base on.
	buf  [][]byte
	base int64
	eof  bool
	err  error
}

// newLines returns the lines of r.
func newLines(r io.Reader) *lines {
	return &lines{br: bufio.NewReaderSize(r, 64*1024), base: 1}
}

// get returns the line n, and false when the input ends before it.
func (l *lines) get(n int64) ([]byte, bool) {
	for n >= l.base+int64(len(l.buf)) {
		if l.eof {
			return nil, false
		}
		line, err := l.br.ReadBytes('\n')
		if len(line) > 0 {
			l.buf = append(l.buf, line)
		}
		if err != nil {
			l.eof = true
			if err != io.EOF {
				l.err = err
			}
		}
	}
	if n < l.base {
		return nil, false
	}
	return l.buf[n-l.base], true
}

// drop forgets the lines before the line n.
func (l *lines) drop(n int64) {
	k := n - l.base
	if k <= 0 {
		return
	}
	if k > int64(len(l.buf)) {
		k = int64(len(l.buf))
	}
	clear(l.buf[:k])
	l.buf = l.buf[k:]
	l.base += k
}

// cutter holds the state of one run.
type cutter struct {
	inv *applet.Invocation
	o   *options
	out *bufio.Writer
	in  *lines
	// input describes the file of in, or is nil when in is not a file.
	input fs.FileInfo
	// next is the first line that is not yet written or skipped, and
	// from is the line where the next search starts.
	next, from int64
	// count is the number of the next file.
	count int
	// The piece that is open: active is true between its start and its
	// end, and f is nil until the first write, or until its end.
	active bool
	f      vfs.File
	w      *bufio.Writer
	name   string
	size   int64
	// made holds the names of the files made, to remove after an error.
	made []string
	// dones holds the done of [applet.Invocation.OpenUnfinished] of each file
	// made, without -k.
	dones []func()
}

// errFatal ends the run after an error that csplit wrote.
var errFatal = errors.New("fatal")

// errDone ends the run without an error, after {*} found no more.
var errDone = errors.New("done")

// run applies the patterns pats, and writes the last piece.
func (c *cutter) run(ctx context.Context, pats []*pattern) error {
	for _, p := range pats {
		for rep := uint64(0); ; rep++ {
			if err := ctx.Err(); err != nil {
				return err
			}
			var err error
			if p.re == nil {
				err = c.lineNumber(ctx, p, rep)
			} else {
				err = c.search(ctx, p, rep)
			}
			if err == errDone {
				return c.check(c.endChunk())
			}
			if err != nil {
				return err
			}
			if !p.forever && rep >= p.repeat {
				break
			}
		}
	}
	c.startChunk()
	if err := c.rest(ctx); err != nil {
		return err
	}
	return c.check(c.endChunk())
}

// check returns an error of a read of the input, which csplit writes,
// or err.
func (c *cutter) check(err error) error {
	if err == nil && c.in.err != nil {
		c.inv.Errorf("read error: %s", applet.ErrorText(c.in.err))
		return errFatal
	}
	return err
}

// repetition returns the words that name the repetition rep in a message.
func repetition(rep uint64) string {
	if rep == 0 {
		return ""
	}
	return fmt.Sprintf(" on repetition %d", rep)
}

// lineNumber applies the line number of p, for the repetition rep.
func (c *cutter) lineNumber(ctx context.Context, p *pattern, rep uint64) error {
	c.startChunk()
	target := p.line
	if rep > 0 {
		if uint64(p.line) > math.MaxInt64/(rep+1) {
			target = math.MaxInt64
		} else {
			target = p.line * int64(rep+1)
		}
	}
	if _, ok := c.in.get(target); !ok && target >= c.next {
		if err := c.check(nil); err != nil {
			return err
		}
		c.inv.Errorf("%s: line number out of range%s", c.inv.Quote(p.arg), repetition(rep))
		if err := c.rest(ctx); err != nil {
			return err
		}
		return errFatal
	}
	for ; c.next < target; c.next++ {
		if err := ctx.Err(); err != nil {
			return err
		}
		line, _ := c.in.get(c.next)
		if err := c.write(line); err != nil {
			return err
		}
		c.in.drop(c.next + 1)
	}
	if target > c.from {
		c.from = target
	}
	if err := c.endChunk(); err != nil {
		return err
	}
	c.suppressLine()
	return nil
}

// search applies the expression of p, for the repetition rep.
func (c *cutter) search(ctx context.Context, p *pattern, rep uint64) error {
	if !p.skip {
		c.startChunk()
	}
	// keep is the number of lines before the line that the search tests
	// that a negative offset can still need.
	keep := int64(0)
	if p.offset < 0 {
		keep = -p.offset
	}
	n := max(c.from, c.next)
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		line, ok := c.in.get(n)
		if !ok {
			break
		}
		match, err := p.re.Match(strings.TrimSuffix(string(line), "\n"))
		if err != nil {
			c.inv.Errorf("%s: %s", c.inv.Quote(p.arg), err)
			return errFatal
		}
		if match {
			return c.cut(ctx, p, n)
		}
		// Write or skip the lines that no offset can need.
		for c.next < n+1-keep {
			if err := c.emit(p, c.next); err != nil {
				return err
			}
		}
		n++
	}
	if err := c.check(nil); err != nil {
		return err
	}
	// The input ended before a match.
	if !p.forever {
		c.inv.Errorf("%s: match not found%s", c.inv.Quote(p.arg), repetition(rep))
	}
	if err := c.restOf(ctx, p); err != nil {
		return err
	}
	if p.forever {
		return errDone
	}
	return errFatal
}

// emit writes the line n, or skips it for %REGEXP%, and moves on.
func (c *cutter) emit(p *pattern, n int64) error {
	line, _ := c.in.get(n)
	if !p.skip {
		if err := c.write(line); err != nil {
			return err
		}
	}
	c.next = n + 1
	c.in.drop(c.next)
	return nil
}

// cut cuts at the line that the expression of p matched, at the number m,
// and its offset.
func (c *cutter) cut(ctx context.Context, p *pattern, m int64) error {
	at := m + p.offset
	if at < c.next {
		c.inv.Errorf("%s: line number out of range", c.inv.Quote(p.arg))
		return errFatal
	}
	if at > m+1 {
		if _, ok := c.in.get(at - 1); !ok {
			if err := c.check(nil); err != nil {
				return err
			}
			c.inv.Errorf("%s: line number out of range", c.inv.Quote(p.arg))
			if err := c.restOf(ctx, p); err != nil {
				return err
			}
			return errFatal
		}
	}
	for c.next < at {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := c.emit(p, c.next); err != nil {
			return err
		}
	}
	c.from = max(m, at) + 1
	if !p.skip {
		if err := c.endChunk(); err != nil {
			return err
		}
	}
	c.suppressLine()
	return nil
}

// suppressLine skips the line at the cut, for --suppress-matched.
func (c *cutter) suppressLine() {
	if !c.o.suppress {
		return
	}
	if _, ok := c.in.get(c.next); ok {
		c.next++
		c.in.drop(c.next)
		if c.from < c.next {
			c.from = c.next
		}
	}
}

// restOf writes the rest of the input to the piece, or skips it for
// %REGEXP%.
func (c *cutter) restOf(ctx context.Context, p *pattern) error {
	if p.skip {
		for {
			if err := ctx.Err(); err != nil {
				return err
			}
			if _, ok := c.in.get(c.next); !ok {
				return c.check(nil)
			}
			c.next++
			c.in.drop(c.next)
		}
	}
	return c.rest(ctx)
}

// rest writes the rest of the input to the piece.
func (c *cutter) rest(ctx context.Context) error {
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		line, ok := c.in.get(c.next)
		if !ok {
			return c.check(nil)
		}
		if err := c.write(line); err != nil {
			return err
		}
		c.next++
		c.in.drop(c.next)
	}
}

// startChunk starts a piece, if none is open.
func (c *cutter) startChunk() {
	if !c.active {
		c.active, c.size = true, 0
	}
}

// create makes the file of the piece.
func (c *cutter) create() error {
	name, err := c.o.format.name(c.o.prefix, c.count)
	if err == nil && c.input != nil {
		if fi, serr := c.inv.Stat(name); serr == nil && vfs.SameFile(fi, c.input) {
			c.inv.Errorf("%s would overwrite input; aborting", c.inv.Quote(name))
			c.active = false
			return errFatal
		}
	}
	if err == nil {
		c.count++
		c.name = name
		if flag := vfs.O_WRONLY | vfs.O_CREATE | vfs.O_TRUNC; c.o.keep {
			c.f, err = c.inv.OpenFile(name, flag, 0o666)
		} else {
			var done func()
			c.f, done, err = c.inv.OpenUnfinished(name, flag, 0o666)
			c.dones = append(c.dones, done)
		}
	}
	if err != nil {
		c.inv.Error(err)
		c.active = false
		return errFatal
	}
	c.made = append(c.made, name)
	c.w = bufio.NewWriterSize(c.f, 64*1024)
	return nil
}

// write writes line to the piece.
func (c *cutter) write(line []byte) error {
	if c.f == nil {
		if err := c.create(); err != nil {
			return err
		}
	}
	if _, err := c.w.Write(line); err != nil {
		c.inv.Error(&fs.PathError{Op: "write", Path: c.name, Err: err})
		return errFatal
	}
	c.size += int64(len(line))
	return nil
}

// endChunk ends the piece that is open, and writes its size.
func (c *cutter) endChunk() error {
	if !c.active {
		return nil
	}
	c.active = false
	if c.f == nil {
		if c.o.elide {
			return nil
		}
		if err := c.create(); err != nil {
			return err
		}
	}
	err := c.w.Flush()
	if cerr := c.f.Close(); err == nil {
		err = cerr
	}
	c.f, c.w = nil, nil
	if err != nil {
		c.inv.Error(&fs.PathError{Op: "write", Path: c.name, Err: err})
		return errFatal
	}
	if !c.o.quiet {
		fmt.Fprintf(c.out, "%d\n", c.size)
	}
	return nil
}

// removeAll removes the files that csplit made.
func (c *cutter) removeAll() {
	for _, name := range c.made {
		fsys, rel, err := c.inv.Resolve(name)
		if err == nil {
			err = vfs.Remove(fsys, rel)
		}
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			c.inv.Error(&fs.PathError{Op: "remove", Path: name, Err: err})
		}
	}
}
