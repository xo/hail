// Package join is the applet join, which follows join of GNU coreutils
// (D47, D51). It joins the lines of two sorted files that have the same
// join field.
//
// join compares fields byte by byte, as in the C locale, in every locale.
// -i folds only the ASCII letters.
package join

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"io"
	"strings"
	"syscall"
	"unicode/utf8"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/num"
	"github.com/xo/ox"
)

// Join is the applet join.
var Join = &applet.Command{Name: "join", Run: run}

// The ways to check the order of the input.
const (
	// checkDefault checks the order once a line has no pair.
	checkDefault = iota
	checkOn
	checkOff
)

// unset is a join field not given yet.
const unset = ^uint64(0)

// spec is an item of the list of -o: the join field when file is 0, or the
// field field of the file file.
type spec struct {
	file  int
	field uint64
}

// options are the options of join.
type options struct {
	field    [2]uint64
	unpaired [2]bool
	only     bool
	empty    string
	emptySet bool
	ignore   bool
	check    int
	header   bool
	eol      byte
	// sep is the field separator. tab is false when blanks separate the
	// fields, and whole is true when the whole line is the field.
	sep   string
	tab   bool
	whole bool
	list  []spec
	auto  bool
}

// run runs join.
func run(ctx context.Context, inv *applet.Invocation) applet.Result {
	o := options{field: [2]uint64{unset, unset}, eol: '\n'}
	fail := func(format string, args ...any) error {
		inv.Errorf(format, args...)
		return &applet.Stop{Status: 1}
	}
	setField := func(i int, s string) error {
		v, err := fieldNumber(s)
		if err != nil {
			return fail("invalid field number: %s", inv.Quote(s))
		}
		if o.field[i] != unset && o.field[i] != v {
			return fail("incompatible join fields %d, %d", o.field[i], v)
		}
		o.field[i] = v
		return nil
	}
	fileNumber := func(s string) (int, error) {
		v, err := num.Parse(s, "")
		if err != nil || v < 1 || v > 2 {
			return 0, fail("invalid file number: %s", inv.Quote(s))
		}
		return int(v) - 1, nil
	}
	sub := *inv
	sub.Args = append(inv.Args[:1:1], rewrite(inv.Args[1:])...)
	files, res, ok := sub.Parse(applet.Spec{
		Usage:    "join the lines of FILE1 and FILE2 that have the same join field",
		Operands: "FILE1 FILE2",
		LongOptions: []string{"ignore-case", "check-order", "nocheck-order", "zero-terminated",
			"header", "help", "version"},
		Flags: ox.Flags().
			Var("a", "also write the lines of file FILENUM that have no pair", ox.HookT,
				ox.Default(func(_ *ox.Context, s string) error {
					i, err := fileNumber(s)
					if err != nil {
						return err
					}
					o.unpaired[i] = true
					return nil
				}), ox.Short("a"), ox.ShortOnly(), ox.Spec("FILENUM")).
			Var("e", "write EMPTY for each output field that is missing or empty", ox.HookT,
				ox.Default(func(_ *ox.Context, s string) error {
					if o.emptySet && s != o.empty {
						return fail("conflicting empty-field replacement strings")
					}
					o.empty, o.emptySet = s, true
					return nil
				}), ox.Short("e"), ox.ShortOnly(), ox.Spec("EMPTY")).
			Bool("ignore-case", "ignore the case of ASCII letters when comparing fields", ox.Short("i"), ox.Bind(&o.ignore)).
			Var("j", "the same as -1 FIELD -2 FIELD", ox.HookT,
				ox.Default(func(_ *ox.Context, s string) error {
					if err := setField(0, s); err != nil {
						return err
					}
					return setField(1, s)
				}), ox.Short("j"), ox.ShortOnly(), ox.Spec("FIELD")).
			Var("o", "write the fields of FORMAT, or the fields of the first line of each file for auto", ox.HookT,
				ox.Default(func(_ *ox.Context, s string) error {
					if s == "auto" {
						o.auto = true
						return nil
					}
					return o.addList(inv, s)
				}), ox.Short("o"), ox.ShortOnly(), ox.Spec("FORMAT")).
			Var("t", "separate the fields with CHAR", ox.HookT,
				ox.Default(func(_ *ox.Context, s string) error {
					sep, whole := s, false
					switch {
					case s == "":
						sep, whole = " ", true
					case s == `\0`:
						sep = "\x00"
					case len(s) > 1 && !(inv.UTF8() && isRune(s)):
						return fail("multi-character tab %s", inv.Quote(s))
					}
					if o.tab && (sep != o.sep || whole != o.whole) {
						return fail("incompatible tabs")
					}
					o.sep, o.whole, o.tab = sep, whole, true
					return nil
				}), ox.Short("t"), ox.ShortOnly(), ox.Spec("CHAR")).
			Var("v", "write only the lines of file FILENUM that have no pair", ox.HookT,
				ox.Default(func(_ *ox.Context, s string) error {
					i, err := fileNumber(s)
					if err != nil {
						return err
					}
					o.unpaired[i], o.only = true, true
					return nil
				}), ox.Short("v"), ox.ShortOnly(), ox.Spec("FILENUM")).
			Var("1", "join on the field FIELD of FILE1", ox.HookT,
				ox.Default(func(_ *ox.Context, s string) error { return setField(0, s) }),
				ox.Short("1"), ox.ShortOnly(), ox.Spec("FIELD")).
			Var("2", "join on the field FIELD of FILE2", ox.HookT,
				ox.Default(func(_ *ox.Context, s string) error { return setField(1, s) }),
				ox.Short("2"), ox.ShortOnly(), ox.Spec("FIELD")).
			Hook("check-order", "check that the input is sorted, and stop at the first line out of order",
				func(*ox.Context) { o.check = checkOn }).
			Hook("nocheck-order", "do not check that the input is sorted",
				func(*ox.Context) { o.check = checkOff }).
			Bool("header", "join the first lines of the files as headers, without a check of order", ox.Bind(&o.header)).
			Hook("zero-terminated", "end lines with NUL, not newline",
				func(*ox.Context) { o.eol = 0 }, ox.Short("z")),
	})
	if !ok {
		return res
	}
	switch len(files) {
	case 0:
		inv.Usage(1, "missing operand")
		return applet.Exit(1)
	case 1:
		inv.Usage(1, "missing operand after %s", inv.Quote(files[0]))
		return applet.Exit(1)
	case 2:
	default:
		inv.Usage(1, "extra operand %s", inv.QuoteAlways(files[2]))
		return applet.Exit(1)
	}
	if files[0] == "-" && files[1] == "-" {
		inv.Errorf("both files cannot be standard input")
		return applet.Exit(1)
	}
	for i := range o.field {
		if o.field[i] == unset {
			o.field[i] = 0
		}
	}
	if !o.tab {
		o.sep = " "
	}
	j := &joiner{inv: inv, o: &o, out: bufio.NewWriterSize(inv.Stdout, 64*1024)}
	for i, name := range files {
		in, err := j.open(name)
		if err != nil {
			inv.Error(err)
			j.close()
			return applet.Exit(1)
		}
		j.in[i] = in
	}
	defer j.close()
	return j.run(ctx)
}

// isRune reports whether s is one valid UTF-8 character.
func isRune(s string) bool {
	return utf8.ValidString(s) && utf8.RuneCountInString(s) == 1
}

// fieldNumber reads a field number, counted from 1, and returns it counted
// from 0. A number too large for 64 bits names a field that no line has.
func fieldNumber(s string) (uint64, error) {
	v, err := num.Parse(s, "")
	switch {
	case errors.Is(err, num.ErrOverflow):
		return unset - 1, nil
	case err != nil:
		return 0, err
	case v == 0:
		return 0, num.ErrInvalid
	}
	return v - 1, nil
}

// addList adds the items of the list s of -o. A comma, a space or a tab
// ends an item.
func (o *options) addList(inv *applet.Invocation, s string) error {
	for {
		item, rest, more := s, "", false
		if i := strings.IndexAny(s, ", \t"); i >= 0 {
			item, rest, more = s[:i], s[i+1:], true
		}
		sp, err := o.item(inv, item)
		if err != nil {
			return err
		}
		o.list = append(o.list, sp)
		if !more || rest == "" {
			return nil
		}
		s = rest
	}
}

// item reads one item of the list of -o.
func (o *options) item(inv *applet.Invocation, s string) (spec, error) {
	fail := func(format string, args ...any) (spec, error) {
		inv.Errorf(format, args...)
		return spec{}, &applet.Stop{Status: 1}
	}
	switch {
	case s == "0":
		return spec{}, nil
	case s != "" && s[0] == '0':
		return fail("invalid field specifier: %s", inv.Quote(s))
	case s == "" || s[0] != '1' && s[0] != '2':
		return fail("invalid file number in field spec: %s", inv.Quote(s))
	case len(s) < 2 || s[1] != '.':
		return fail("invalid field specifier: %s", inv.Quote(s))
	}
	v, err := fieldNumber(s[2:])
	if err != nil {
		return fail("invalid field number: %s", inv.Quote(s[2:]))
	}
	return spec{file: int(s[0] - '0'), field: v}, nil
}

// line is a line of input and its fields.
type line struct {
	text   []byte
	fields [][]byte
}

// input is one of the two files.
type input struct {
	name   string
	n      int
	r      *bufio.Reader
	closer io.Closer
	prev   *line
	warned bool
}

// joiner joins the two files.
type joiner struct {
	inv      *applet.Invocation
	o        *options
	out      *bufio.Writer
	in       [2]*input
	unpaired bool
	disorder bool
	// count is the count of fields of the first line of each file, for
	// -o auto.
	count [2]int
}

// errDisorder ends join at a line out of order, under --check-order.
var errDisorder = errors.New("disorder")

// open opens the file name, or the standard input for "-".
func (j *joiner) open(name string) (*input, error) {
	in := &input{name: name}
	if name == "-" {
		in.r = bufio.NewReaderSize(j.inv.Stdin, 64*1024)
		return in, nil
	}
	f, err := j.inv.Open(name)
	if err != nil {
		return nil, err
	}
	in.closer = f
	if fi, err := f.Stat(); err == nil && fi.IsDir() {
		in.r = bufio.NewReader(dirReader{})
	} else {
		in.r = bufio.NewReaderSize(f, 64*1024)
	}
	return in, nil
}

// dirReader reads a directory: every read fails with EISDIR.
type dirReader struct{}

// Read fails with EISDIR.
func (dirReader) Read([]byte) (int, error) { return 0, syscall.EISDIR }

// close closes the files.
func (j *joiner) close() {
	for _, in := range j.in {
		if in != nil && in.closer != nil {
			in.closer.Close()
		}
	}
}

// split splits text into fields.
func (j *joiner) split(text []byte) [][]byte {
	o := j.o
	switch {
	case o.whole:
		return [][]byte{text}
	case o.tab:
		return bytes.Split(text, []byte(o.sep))
	}
	var fields [][]byte
	isBlank := func(c byte) bool { return c == ' ' || c == '\t' || c == '\n' }
	i := 0
	for {
		for i < len(text) && isBlank(text[i]) {
			i++
		}
		if i == len(text) {
			return fields
		}
		k := i
		for k < len(text) && !isBlank(text[k]) {
			k++
		}
		fields = append(fields, text[i:k])
		i = k
	}
}

// key returns the join field of l, a line of the file i.
func (j *joiner) key(l *line, i int) []byte {
	if f := j.o.field[i]; f < uint64(len(l.fields)) {
		return l.fields[f]
	}
	return nil
}

// compare compares the join fields a and b.
func (j *joiner) compare(a, b []byte) int {
	if !j.o.ignore {
		return bytes.Compare(a, b)
	}
	for k := 0; k < len(a) && k < len(b); k++ {
		ca, cb := upper(a[k]), upper(b[k])
		if ca != cb {
			return int(ca) - int(cb)
		}
	}
	return len(a) - len(b)
}

// upper returns the upper case of the ASCII letter c, or c.
func upper(c byte) byte {
	if 'a' <= c && c <= 'z' {
		return c - 'a' + 'A'
	}
	return c
}

// get reads the next line of the file i. It returns nil at the end. check
// is false for a header.
func (j *joiner) get(i int, check bool) (*line, error) {
	in := j.in[i]
	text, err := in.r.ReadBytes(j.o.eol)
	if err != nil && err != io.EOF {
		return nil, err
	}
	if err == io.EOF && len(text) == 0 {
		return nil, nil
	}
	in.n++
	text = bytes.TrimSuffix(text, []byte{j.o.eol})
	l := &line{text: text, fields: j.split(text)}
	if !check {
		return l, nil
	}
	if o := j.o; o.check == checkOn || o.check == checkDefault && j.unpaired {
		if in.prev != nil && j.compare(j.key(in.prev, i), j.key(l, i)) > 0 {
			if !in.warned {
				j.out.Flush()
				j.inv.Errorf("%s:%d: is not sorted: %s", in.name, in.n, text)
				in.warned = true
			}
			j.disorder = true
			if o.check == checkOn {
				return nil, errDisorder
			}
		}
	}
	in.prev = l
	return l, nil
}

// field returns the field f of l and whether l has it.
func field(l *line, f uint64) ([]byte, bool) {
	if l == nil || f >= uint64(len(l.fields)) {
		return nil, false
	}
	return l.fields[f], true
}

// put writes one output field. A field that is missing or empty becomes
// the text of -e.
func (j *joiner) put(first *bool, b []byte) {
	if !*first {
		j.out.WriteString(j.o.sep)
	}
	*first = false
	if len(b) == 0 && j.o.emptySet {
		j.out.WriteString(j.o.empty)
		return
	}
	j.out.Write(b)
}

// write writes the join of l1 and l2. One of them is nil for a line that
// has no pair.
func (j *joiner) write(l1, l2 *line) {
	o := j.o
	first := true
	keyOf := func() []byte {
		if l1 != nil {
			return j.key(l1, 0)
		}
		return j.key(l2, 1)
	}
	if len(o.list) > 0 {
		for _, sp := range o.list {
			switch sp.file {
			case 0:
				j.put(&first, keyOf())
			case 1:
				b, _ := field(l1, sp.field)
				j.put(&first, b)
			default:
				b, _ := field(l2, sp.field)
				j.put(&first, b)
			}
		}
		j.out.WriteByte(o.eol)
		return
	}
	j.put(&first, keyOf())
	for i, l := range [2]*line{l1, l2} {
		n := uint64(j.count[i])
		if !o.auto {
			if l == nil {
				continue
			}
			n = uint64(len(l.fields))
		}
		for f := uint64(0); f < n; f++ {
			if f == o.field[i] {
				continue
			}
			b, _ := field(l, f)
			j.put(&first, b)
		}
	}
	j.out.WriteByte(o.eol)
}

// run joins the files and returns the result.
func (j *joiner) run(ctx context.Context) applet.Result {
	inv, o := j.inv, j.o
	fail := func(err error) applet.Result {
		if werr := j.out.Flush(); werr != nil {
			return inv.WriteError(werr)
		}
		if !errors.Is(err, errDisorder) {
			inv.Errorf("read error: %s", applet.ErrorText(err))
		}
		return applet.Exit(1)
	}
	var cur [2]*line
	for i := range cur {
		l, err := j.get(i, !o.header)
		if err != nil {
			return fail(err)
		}
		cur[i] = l
		if l != nil {
			j.count[i] = len(l.fields)
		}
	}
	if o.header && (cur[0] != nil || cur[1] != nil) {
		j.write(cur[0], cur[1])
		for i := range cur {
			l, err := j.get(i, true)
			if err != nil {
				return fail(err)
			}
			cur[i] = l
		}
	}
	pairs := !o.only
	for cur[0] != nil && cur[1] != nil {
		if ctx.Err() != nil {
			j.out.Flush()
			return applet.Canceled(ctx)
		}
		d := j.compare(j.key(cur[0], 0), j.key(cur[1], 1))
		if d != 0 {
			i := 0
			if d > 0 {
				i = 1
			}
			if o.unpaired[i] {
				if i == 0 {
					j.write(cur[0], nil)
				} else {
					j.write(nil, cur[1])
				}
			}
			l, err := j.get(i, true)
			if err != nil {
				return fail(err)
			}
			cur[i] = l
			j.unpaired = true
			continue
		}
		var groups [2][]*line
		for i := range cur {
			key := j.key(cur[i], i)
			groups[i] = append(groups[i], cur[i])
			for {
				if ctx.Err() != nil {
					j.out.Flush()
					return applet.Canceled(ctx)
				}
				l, err := j.get(i, true)
				if err != nil {
					return fail(err)
				}
				cur[i] = l
				if l == nil || j.compare(j.key(l, i), key) != 0 {
					break
				}
				groups[i] = append(groups[i], l)
			}
		}
		if pairs {
			for _, a := range groups[0] {
				for _, b := range groups[1] {
					j.write(a, b)
				}
			}
		}
	}
	for i := range cur {
		for cur[i] != nil {
			if ctx.Err() != nil {
				j.out.Flush()
				return applet.Canceled(ctx)
			}
			if o.unpaired[i] {
				if i == 0 {
					j.write(cur[0], nil)
				} else {
					j.write(nil, cur[1])
				}
			}
			l, err := j.get(i, true)
			if err != nil {
				return fail(err)
			}
			cur[i] = l
		}
	}
	if err := j.out.Flush(); err != nil {
		return inv.WriteError(err)
	}
	if j.disorder {
		inv.Errorf("input is not in sorted order")
		return applet.Exit(1)
	}
	return applet.Exit(0)
}
