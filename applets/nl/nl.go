// Package nl is the applet nl, which follows nl of GNU coreutils (D47,
// D51). It writes each line with a line number before it. A line that
// holds only the section delimiter once, twice or three times starts a
// footer, a body or a header, and each of them has its own style.
//
// The style pBRE numbers the lines that match a POSIX basic regular
// expression.
package nl

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	"strconv"
	"strings"
	"syscall"
	"unicode/utf8"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/regex"
	"github.com/xo/ox"
)

// Nl is the applet nl.
var Nl = &applet.Command{Name: "nl", Run: run}

// style says which lines of a section get a number.
type style struct {
	// kind is 'a' for every line, 't' for each line that is not empty,
	// 'n' for no line, and 'p' for each line that holds pattern.
	kind    byte
	pattern string
	re      *regex.Regexp
}

// The sections of a page.
const (
	header = iota
	body
	footer
)

// options are the options of nl.
type options struct {
	styles [3]style
	delim  string
	incr   int64
	join   int64
	keep   bool
	sep    string
	start  int64
	width  int
	format string
}

// run runs nl.
func run(ctx context.Context, inv *applet.Invocation) applet.Result {
	o := options{
		styles: [3]style{{kind: 'n'}, {kind: 't'}, {kind: 'n'}},
		delim:  `\:`,
		incr:   1,
		join:   1,
		sep:    "\t",
		start:  1,
		width:  6,
		format: "rn",
	}
	usage := func(format string, args ...any) error {
		inv.Errorf(format, args...)
		return &applet.Stop{Status: 1, Usage: true}
	}
	fail := func(format string, args ...any) error {
		inv.Errorf(format, args...)
		return &applet.Stop{Status: 1}
	}
	styleHook := func(i int, what string) func(*ox.Context, string) error {
		return func(_ *ox.Context, s string) error {
			if s == "" || !strings.ContainsRune("atnp", rune(s[0])) {
				return usage("invalid %s numbering style: %s", what, inv.Quote(s))
			}
			st := style{kind: s[0]}
			if st.kind == 'p' {
				st.pattern = s[1:]
				var flags regex.Flags
				if inv.UTF8() {
					flags = regex.UTF8
				}
				re, err := regex.Compile(st.pattern, flags)
				if err != nil {
					return fail("%v", err)
				}
				st.re = re
			}
			o.styles[i] = st
			return nil
		}
	}
	number := func(what string, lo, hi int64, clamp bool, dst *int64) func(*ox.Context, string) error {
		return func(_ *ox.Context, s string) error {
			v, err := parse(s, lo, hi, clamp)
			if err != nil {
				if errors.Is(err, errInvalid) {
					return fail("invalid %s: %s", what, inv.Quote(s))
				}
				return fail("invalid %s: %s: %s", what, inv.Quote(s), applet.ErrorText(err))
			}
			*dst = v
			return nil
		}
	}
	var width int64 = 6
	files, res, ok := inv.Parse(applet.Spec{
		Usage:    "write each FILE with line numbers",
		Operands: "[FILE]...",
		LongOptions: []string{"header-numbering", "body-numbering", "footer-numbering",
			"starting-line-number", "line-increment", "no-renumber", "join-blank-lines",
			"number-separator", "number-width", "number-format", "section-delimiter", "help", "version"},
		Flags: ox.Flags().
			Var("body-numbering", "number the lines of a body by STYLE: a for all, t for each line that is not empty, n for none, pBRE for each line that matches BRE", ox.HookT,
				ox.Default(styleHook(body, "body")), ox.Short("b"), ox.Spec("STYLE")).
			Var("section-delimiter", "use CC to mark the sections of a page", ox.HookT,
				ox.Default(func(_ *ox.Context, s string) error {
					if n := utf8.RuneCountInString(s); n == 1 && (inv.UTF8() || len(s) == 1) {
						s += ":"
					}
					o.delim = s
					return nil
				}), ox.Short("d"), ox.Spec("CC")).
			Var("footer-numbering", "number the lines of a footer by STYLE", ox.HookT,
				ox.Default(styleHook(footer, "footer")), ox.Short("f"), ox.Spec("STYLE")).
			Var("header-numbering", "number the lines of a header by STYLE", ox.HookT,
				ox.Default(styleHook(header, "header")), ox.Short("h"), ox.Spec("STYLE")).
			Var("line-increment", "add NUMBER to the line number at each line", ox.HookT,
				ox.Default(number("line number increment", math.MinInt64, math.MaxInt64, false, &o.incr)), ox.Short("i"), ox.Spec("NUMBER")).
			Var("join-blank-lines", "count a group of NUMBER empty lines as one", ox.HookT,
				ox.Default(number("line number of blank lines", 0, math.MaxInt64, true, &o.join)), ox.Short("l"), ox.Spec("NUMBER")).
			Var("number-format", "write numbers in FORMAT: ln, rn or rz", ox.HookT,
				ox.Default(func(_ *ox.Context, s string) error {
					switch s {
					case "ln", "rn", "rz":
						o.format = s
						return nil
					}
					return usage("invalid line numbering format: %s", inv.Quote(s))
				}), ox.Short("n"), ox.Spec("FORMAT")).
			Bool("no-renumber", "keep the line number from one section to the next", ox.Short("p"), ox.Bind(&o.keep)).
			String("number-separator", "write STRING after each line number", ox.Short("s"), ox.Spec("STRING"), ox.Bind(&o.sep)).
			Var("starting-line-number", "start each section at NUMBER", ox.HookT,
				ox.Default(number("starting line number", math.MinInt64, math.MaxInt64, false, &o.start)), ox.Short("v"), ox.Spec("NUMBER")).
			Var("number-width", "write each number in NUMBER columns", ox.HookT,
				ox.Default(number("line number field width", 1, math.MaxInt32, false, &width)), ox.Short("w"), ox.Spec("NUMBER")),
	})
	if !ok {
		return res
	}
	o.width = int(width)
	if len(files) == 0 {
		files = []string{"-"}
	}
	out := bufio.NewWriterSize(inv.Stdout, 64*1024)
	n := &numberer{o: &o, out: out, num: o.start, section: body, blank: strings.Repeat(" ", o.width+len(o.sep))}
	status := 0
	for _, name := range files {
		if ctx.Err() != nil {
			out.Flush()
			return applet.Canceled(ctx)
		}
		err := n.file(ctx, inv, name)
		switch {
		case err == nil:
		case errors.Is(err, regex.ErrLimit):
			out.Flush()
			inv.Errorf("%s: %s", inv.QuoteFile(name), err)
			return applet.Exit(1)
		case errors.Is(err, errOverflow):
			out.Flush()
			inv.Errorf("line number overflow")
			return applet.Exit(1)
		case n.werr != nil:
			return inv.WriteError(n.werr)
		case ctx.Err() != nil:
			out.Flush()
			return applet.Canceled(ctx)
		default:
			out.Flush()
			inv.Error(err)
			status = 1
		}
	}
	if err := out.Flush(); err != nil {
		return inv.WriteError(err)
	}
	return applet.Exit(status)
}

var (
	// errInvalid is the error of a number that does not parse.
	errInvalid = errors.New("invalid number")
	// errOverflow is the error of a line number past the range of 64 bits.
	errOverflow = errors.New("line number overflow")
)

// parse reads a decimal number between lo and hi. A number out of the
// range of an int gives EOVERFLOW, and a number in that range but outside
// lo and hi gives ERANGE, as the reference does. With clamp, a number too
// large for 64 bits gives hi.
func parse(s string, lo, hi int64, clamp bool) (int64, error) {
	t := strings.TrimLeft(s, " \t\n\v\f\r")
	digits := strings.TrimLeft(t, "+-")
	if len(t)-len(digits) > 1 || digits == "" || strings.Trim(digits, "0123456789") != "" {
		return 0, errInvalid
	}
	t = strings.TrimPrefix(t, "+")
	v, err := strconv.ParseInt(t, 10, 64)
	switch {
	case err != nil && clamp && t[0] != '-':
		return hi, nil
	case err != nil && clamp:
		return 0, syscall.ERANGE
	case err != nil:
		return 0, syscall.EOVERFLOW
	case v < lo || v > hi:
		if v < math.MinInt32 || v > math.MaxInt32 {
			return 0, syscall.EOVERFLOW
		}
		return 0, syscall.ERANGE
	}
	return v, nil
}

// numberer numbers the lines of each file. The line number, the section
// and the count of empty lines go on from one file to the next.
type numberer struct {
	o       *options
	out     *bufio.Writer
	num     int64
	over    bool
	section int
	blanks  int64
	blank   string
	werr    error
}

// file numbers the lines of the file name, or of the standard input for
// "-".
func (n *numberer) file(ctx context.Context, inv *applet.Invocation, name string) error {
	var r io.Reader = inv.Stdin
	if name != "-" {
		f, err := inv.Open(name)
		if err != nil {
			return err
		}
		defer f.Close()
		if fi, err := f.Stat(); err == nil && fi.IsDir() {
			return &fs.PathError{Op: "read", Path: name, Err: syscall.EISDIR}
		}
		r = f
	}
	br := bufio.NewReaderSize(r, 64*1024)
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		line, err := br.ReadBytes('\n')
		if len(line) > 0 {
			if e := n.line(bytes.TrimSuffix(line, []byte("\n"))); e != nil {
				return e
			}
		}
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return &fs.PathError{Op: "read", Path: name, Err: err}
		}
	}
}

// line writes one line, without its newline.
func (n *numberer) line(text []byte) error {
	o := n.o
	d := o.delim
	switch {
	case d == "":
		// No line starts a section.
	case string(text) == d+d+d:
		return n.start(header)
	case string(text) == d+d:
		return n.start(body)
	case string(text) == d:
		return n.start(footer)
	}
	numbered := false
	switch st := o.styles[n.section]; st.kind {
	case 'a':
		if len(text) == 0 {
			n.blanks++
			if n.blanks >= o.join {
				numbered, n.blanks = true, 0
			}
		} else {
			numbered, n.blanks = true, 0
		}
	case 't':
		numbered = len(text) > 0
	case 'p':
		var err error
		if numbered, err = st.re.Match(string(text)); err != nil {
			return err
		}
	}
	if numbered {
		if n.over {
			return errOverflow
		}
		switch o.format {
		case "ln":
			fmt.Fprintf(n.out, "%-*d", o.width, n.num)
		case "rz":
			fmt.Fprintf(n.out, "%0*d", o.width, n.num)
		default:
			fmt.Fprintf(n.out, "%*d", o.width, n.num)
		}
		n.out.WriteString(o.sep)
		next := n.num + o.incr
		n.over = (o.incr > 0 && next < n.num) || (o.incr < 0 && next > n.num)
		n.num = next
	} else {
		n.out.WriteString(n.blank)
	}
	n.out.Write(text)
	return n.newline()
}

// start starts the section s, and writes an empty line for its delimiter.
func (n *numberer) start(s int) error {
	n.section = s
	if !n.o.keep {
		n.num, n.over = n.o.start, false
	}
	return n.newline()
}

// newline writes a newline, and keeps the first error of a write.
func (n *numberer) newline() error {
	if err := n.out.WriteByte('\n'); err != nil {
		n.werr = err
		return err
	}
	return nil
}
