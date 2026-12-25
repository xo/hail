// Package cut is the applet cut, which follows cut of GNU coreutils (D47,
// D51). It writes the selected bytes, characters or fields of each line.
// In a locale of UTF-8 it counts characters as UTF-8, and takes a
// delimiter of more than one byte, as GNU cut 9.12 does.
package cut

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"io"
	"io/fs"
	"syscall"
	"unicode/utf8"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/argmatch"
	"github.com/xo/hail/applets/internal/oldopt"
	"github.com/xo/hail/applets/internal/ranges"
	"github.com/xo/ox"
)

// Cut is the applet cut.
var Cut = &applet.Command{Name: "cut", Run: run}

// The kinds of list.
const (
	listNone = iota
	listBytes
	listChars
	listFields
)

// options holds what the flags of cut ask for.
type options struct {
	kind       int
	list       string
	complement bool
	delim      string
	delimSet   bool
	outDelim   string
	outSet     bool
	noPartial  bool
	only       bool
	white      bool
	trimmed    bool
	eol        byte
	utf8       bool
	// spaceOut is true after -F, whose output delimiter is a space.
	spaceOut bool

	sel ranges.List
}

// flags is how cut walks its arguments, for [oldopt.Alone].
var flags = oldopt.Flags{
	Short:    "bcdfFnOswz",
	ShortArg: "bcdfFO",
	LongArg:  []string{"bytes", "characters", "delimiter", "fields", "output-delimiter"},
}

// run runs cut.
func run(ctx context.Context, inv *applet.Invocation) applet.Result {
	o := options{eol: '\n', utf8: inv.UTF8()}
	usage := func(format string, a ...any) error {
		inv.Errorf(format, a...)
		return &applet.Stop{Status: 1, Usage: true}
	}
	setList := func(kind int) func(*ox.Context, string) error {
		return func(_ *ox.Context, s string) error {
			if o.kind != listNone {
				return usage("only one list may be specified")
			}
			o.kind, o.list = kind, s
			return nil
		}
	}
	delimiter := func(_ *ox.Context, s string) error {
		n := len(s)
		if o.utf8 && n > 1 {
			if r, size := utf8.DecodeRuneInString(s); r != utf8.RuneError || size > 1 {
				n = len(s) - size + 1
			}
		}
		if n > 1 {
			return usage("the delimiter must be a single character")
		}
		if s == "" {
			s = "\x00"
		}
		o.delim, o.delimSet = s, true
		return nil
	}
	white := func(_ *ox.Context, s string) error {
		o.white = true
		if s == "" && !argmatch.HasValue(inv.Args[1:], "whitespace-delimited") {
			return nil
		}
		words := []string{"trimmed"}
		if i := argmatch.Match(s, words, nil); i < 0 {
			return argmatch.Fail(inv, 1, "--whitespace-delimited", s, i, words, nil)
		}
		o.trimmed = true
		return nil
	}
	outDelim := func(_ *ox.Context, s string) {
		if s == "" {
			s = "\x00"
		}
		o.outDelim, o.outSet = s, true
	}
	f := flags
	_, f.Posix = inv.Env.Lookup("POSIXLY_CORRECT")
	sub := *inv
	sub.Args = append(inv.Args[:1:1], oldopt.Alone(inv.Args[1:], f, "w")...)
	files, res, ok := sub.Parse(applet.Spec{
		Usage:    "write the selected parts of each line of each file",
		Operands: "[FILE]...",
		LongOptions: []string{"bytes", "characters", "fields", "delimiter", "no-partial",
			"only-delimited", "output-delimiter", "whitespace-delimited", "complement",
			"zero-terminated", "help", "version"},
		Flags: ox.Flags().
			Var("bytes", "select the bytes at these positions", ox.HookT,
				ox.Default(setList(listBytes)), ox.Short("b"), ox.Spec("LIST")).
			Var("characters", "select the characters at these positions", ox.HookT,
				ox.Default(setList(listChars)), ox.Short("c"), ox.Spec("LIST")).
			Bool("complement", "select what the list does not select", ox.Bind(&o.complement)).
			Var("delimiter", "separate fields with DELIM, not a tab", ox.HookT,
				ox.Default(delimiter), ox.Short("d"), ox.Spec("DELIM")).
			Var("fields", "select these fields, and write each line that has no delimiter, unless -s", ox.HookT,
				ox.Default(setList(listFields)), ox.Short("f"), ox.Spec("LIST")).
			Var("F", "same as -f with -w and -O ' '", ox.HookT,
				ox.Default(func(c *ox.Context, s string) error {
					if err := setList(listFields)(c, s); err != nil {
						return err
					}
					o.white, o.spaceOut = true, true
					return nil
				}), ox.Short("F"), ox.ShortOnly(), ox.Spec("LIST")).
			Bool("no-partial", "with -b, leave out a character of more than one byte unless its last byte is selected", ox.Short("n"), ox.Bind(&o.noPartial)).
			Var("output-delimiter", "separate the selected parts with STRING; the default is the delimiter of the input", ox.HookT,
				ox.Default(outDelim), ox.Short("O"), ox.Spec("STRING")).
			Bool("only-delimited", "leave out the lines that have no delimiter", ox.Short("s"), ox.Bind(&o.only)).
			Var("whitespace-delimited", "separate fields with runs of blanks; with trimmed, leave out the blanks at the start and the end", ox.HookT,
				ox.Default(white), ox.Short("w"), ox.OptionalValue("trimmed")).
			Hook("zero-terminated", "end lines with NUL, not newline", func(*ox.Context) { o.eol = 0 },
				ox.Short("z")),
	})
	if !ok {
		return res
	}
	if r, done := o.check(inv); done {
		return r
	}
	if len(files) == 0 {
		files = []string{"-"}
	}
	out := bufio.NewWriterSize(inv.Stdout, 64*1024)
	status := 0
	for _, name := range files {
		if ctx.Err() != nil {
			return applet.Canceled(ctx)
		}
		err := o.file(ctx, inv, out, name)
		var we *writeError
		switch {
		case errors.As(err, &we):
			return inv.WriteError(we.err)
		case err != nil:
			inv.Error(err)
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

// check checks the flags together and reads the list. done is true when
// cut must end with the result r.
func (o *options) check(inv *applet.Invocation) (r applet.Result, done bool) {
	switch {
	case o.kind == listNone:
		return inv.Usage(1, "you must specify a list of bytes, characters, or fields"), true
	case o.kind != listFields && (o.delimSet || o.white):
		return inv.Usage(1, "an input delimiter makes sense\n\tonly when operating on fields"), true
	case o.kind != listFields && o.only:
		return inv.Usage(1, "suppressing non-delimited lines makes sense\n\tonly when operating on fields"), true
	case o.delimSet && o.white:
		return inv.Usage(1, "-d and -w are mutually exclusive"), true
	}
	sel, err := ranges.Parse(o.list)
	var re *ranges.Error
	if errors.As(err, &re) {
		fields := o.kind == listFields
		var msg string
		switch re.Kind {
		case ranges.Zero:
			msg = "byte/character positions are numbered from 1"
			if fields {
				msg = "fields are numbered from 1"
			}
		case ranges.Decreasing:
			msg = "invalid decreasing range"
		case ranges.NoEndpoint:
			msg = "invalid range with no endpoint: -"
		case ranges.BadRange:
			msg = "invalid byte or character range"
			if fields {
				msg = "invalid field range"
			}
		case ranges.Invalid:
			msg = "invalid byte/character position " + inv.Quote(re.Text)
			if fields {
				msg = "invalid field value " + inv.Quote(re.Text)
			}
		case ranges.TooLarge:
			msg = "byte/character offset " + inv.Quote(re.Text) + " is too large"
			if fields {
				msg = "field number " + inv.Quote(re.Text) + " is too large"
			}
		}
		return inv.Usage(1, "%s", msg), true
	}
	if o.complement {
		sel = sel.Complement()
	}
	o.sel = sel
	if !o.delimSet {
		o.delim = "\t"
	}
	switch {
	case o.outSet:
	case o.spaceOut:
		o.outDelim = " "
	case o.kind != listFields:
		o.outDelim = ""
	default:
		o.outDelim = o.delim
	}
	return applet.Result{}, false
}

// writeError is an error of a write to the standard output, which ends cut.
type writeError struct {
	err error
}

func (e *writeError) Error() string {
	return e.err.Error()
}

// file cuts the file name, or the standard input for "-".
func (o *options) file(ctx context.Context, inv *applet.Invocation, out *bufio.Writer, name string) error {
	var r io.Reader
	if name == "-" {
		r = inv.Stdin
	} else {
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
	var line []byte
	for {
		if ctx.Err() != nil {
			return nil
		}
		chunk, err := br.ReadSlice(o.eol)
		if err == bufio.ErrBufferFull {
			line = append(line, chunk...)
			continue
		}
		if len(line) > 0 {
			line = append(line, chunk...)
			chunk = line
		}
		if len(chunk) > 0 {
			if werr := o.line(out, bytes.TrimSuffix(chunk, []byte{o.eol})); werr != nil {
				return &writeError{werr}
			}
		}
		line = line[:0]
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return &fs.PathError{Op: "read", Path: name, Err: err}
		}
	}
}

// line cuts one line, without its end, and writes it.
func (o *options) line(out *bufio.Writer, p []byte) error {
	switch o.kind {
	case listBytes:
		o.bytes(out, p)
	case listChars:
		o.chars(out, p)
	default:
		if skip := o.fields(out, p); skip {
			return nil
		}
	}
	return out.WriteByte(o.eol)
}

// bytes writes the selected bytes of p.
func (o *options) bytes(out *bufio.Writer, p []byte) {
	wrote := false
	if !o.noPartial || !o.utf8 {
		// The ranges are sorted and do not overlap, so that each range
		// is one run of bytes, and the output delimiter goes between
		// two runs.
		n := uint64(len(p))
		for _, r := range o.sel {
			if r.Lo > n {
				return
			}
			if wrote {
				out.WriteString(o.outDelim)
			}
			out.Write(p[r.Lo-1 : min(r.Hi, n)])
			wrote = true
		}
		return
	}
	c := o.sel.Cursor()
	// With -n, a character is written whole when its last byte is
	// selected.
	for i := 0; i < len(p); {
		n := charLen(p[i:])
		var in, start bool
		for k := 0; k < n; k++ {
			in, start = c.Next()
		}
		if in {
			if start && wrote {
				out.WriteString(o.outDelim)
			}
			out.Write(p[i : i+n])
			wrote = true
		}
		i += n
	}
}

// charLen returns the length of the character of UTF-8 at the start of p,
// or 1 for a byte that is not UTF-8.
func charLen(p []byte) int {
	if p[0] < utf8.RuneSelf {
		return 1
	}
	_, n := utf8.DecodeRune(p)
	return n
}

// chars writes the selected characters of p.
func (o *options) chars(out *bufio.Writer, p []byte) {
	if !o.utf8 {
		o.bytes(out, p)
		return
	}
	c := o.sel.Cursor()
	wrote := false
	for i := 0; i < len(p); {
		n := charLen(p[i:])
		in, start := c.Next()
		if in {
			if start && wrote {
				out.WriteString(o.outDelim)
			}
			out.Write(p[i : i+n])
			wrote = true
		} else if c.Past() {
			return
		}
		i += n
	}
}

// fields writes the selected fields of p. skip is true when the line has
// no delimiter and -s leaves it out.
func (o *options) fields(out *bufio.Writer, p []byte) (skip bool) {
	if !o.white {
		return o.delimFields(out, p)
	}
	if o.trimmed {
		p = trim(p, o.utf8)
	}
	fields := o.splitBlanks(p)
	if len(fields) < 2 {
		if o.only {
			return true
		}
		out.Write(p)
		return false
	}
	c := o.sel.Cursor()
	wrote := false
	for _, f := range fields {
		in, _ := c.Next()
		if !in {
			if c.Past() {
				break
			}
			continue
		}
		if wrote {
			out.WriteString(o.outDelim)
		}
		out.Write(f)
		wrote = true
	}
	return false
}

// delimFields is fields for a delimiter that is a string. It finds each
// field as it goes, and stops after the last selected field.
func (o *options) delimFields(out *bufio.Writer, p []byte) (skip bool) {
	delim := []byte(o.delim)
	i := bytes.Index(p, delim)
	if i < 0 {
		if o.only {
			return true
		}
		out.Write(p)
		return false
	}
	c := o.sel.Cursor()
	wrote := false
	for rest := p; ; {
		f := rest
		if i >= 0 {
			f = rest[:i]
		}
		in, _ := c.Next()
		if in {
			if wrote {
				out.WriteString(o.outDelim)
			}
			out.Write(f)
			wrote = true
		} else if c.Past() {
			break
		}
		if i < 0 {
			break
		}
		rest = rest[i+len(delim):]
		i = bytes.Index(rest, delim)
	}
	return false
}

// splitBlanks splits p at runs of blanks, for -w.
func (o *options) splitBlanks(p []byte) [][]byte {
	if o.trimmed && len(p) == 0 {
		return nil
	}
	var fields [][]byte
	start := 0
	for i := 0; i < len(p); {
		n, ok := blank(p[i:], o.utf8)
		if !ok {
			i += n
			continue
		}
		fields = append(fields, p[start:i])
		for i < len(p) {
			m, ok := blank(p[i:], o.utf8)
			if !ok {
				break
			}
			i += m
		}
		start = i
	}
	return append(fields, p[start:])
}

// trim returns p without the blanks at its start and its end.
func trim(p []byte, isUTF8 bool) []byte {
	for len(p) > 0 {
		n, ok := blank(p, isUTF8)
		if !ok {
			break
		}
		p = p[n:]
	}
	for len(p) > 0 {
		i := len(p) - 1
		if isUTF8 {
			for i > 0 && len(p)-i < utf8.UTFMax && !utf8.RuneStart(p[i]) {
				i--
			}
		}
		n, ok := blank(p[i:], isUTF8)
		if !ok || i+n != len(p) {
			break
		}
		p = p[:i]
	}
	return p
}

// blank returns the length of the character at the start of p, and whether
// it is a blank, as iswblank of glibc says.
func blank(p []byte, isUTF8 bool) (int, bool) {
	if p[0] == ' ' || p[0] == '\t' {
		return 1, true
	}
	if !isUTF8 || p[0] < utf8.RuneSelf {
		return 1, false
	}
	r, n := utf8.DecodeRune(p)
	switch {
	case r == 0x1680 || r == 0x205f || r == 0x3000:
		return n, true
	case r >= 0x2000 && r <= 0x200a && r != 0x2007:
		return n, true
	}
	return n, false
}
