// Package uniq is the applet uniq, which follows uniq of GNU coreutils
// (D47, D51). It writes the lines of its input without the lines that
// repeat the line before them. -i folds the case of ASCII letters only, as
// in the C locale.
package uniq

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"strings"
	"syscall"
	"unicode/utf8"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/argmatch"
	"github.com/xo/hail/applets/internal/num"
	"github.com/xo/hail/applets/internal/oldopt"
	"github.com/xo/hail/vfs"
	"github.com/xo/ox"
)

// Uniq is the applet uniq.
var Uniq = &applet.Command{Name: "uniq", Run: run}

// The ways to mark the groups of --all-repeated and --group.
const (
	delimNone = iota
	delimPrepend
	delimSeparate
	delimAppend
	delimBoth
)

// options holds what the flags of uniq ask for.
type options struct {
	count bool
	// unique writes the lines that no other line repeats.
	unique bool
	// first writes the first line of each group of repeated lines.
	first bool
	// later writes each later line of a group of repeated lines.
	later bool
	// allRepeated is -D or --all-repeated, and delim how it marks groups.
	allRepeated bool
	delim       int
	// group is --group, and groupHow how it marks groups.
	group    bool
	groupHow int

	skipFields, skipChars, checkChars uint64
	// utf8 is true when a character can take more than one byte.
	utf8       bool
	ignoreCase bool
	eol        byte
}

// flags is how uniq walks its arguments, for [oldopt.Number].
var flags = oldopt.Flags{
	Short:    "cdDfisuzw",
	ShortArg: "fsw",
	LongArg:  []string{"skip-fields", "skip-chars", "check-chars"},
}

// minusZero reports whether s is a zero with a minus sign, which strtoumax
// takes.
func minusZero(s string) bool {
	s, ok := strings.CutPrefix(strings.TrimLeft(s, " \t\n\v\f\r"), "-")
	return ok && s != "" && strings.Trim(s, "0") == ""
}

// run runs uniq.
func run(ctx context.Context, inv *applet.Invocation) applet.Result {
	o := options{unique: true, first: true, checkChars: math.MaxUint64, eol: '\n', utf8: inv.UTF8()}
	number := func(dst *uint64, what string) func(*ox.Context, string) error {
		return func(_ *ox.Context, s string) error {
			v, err := num.Parse(s, "")
			switch {
			case err != nil && minusZero(s):
				v = 0
			case errors.Is(err, num.ErrOverflow):
				v = math.MaxUint64
			case err != nil:
				inv.Errorf("%s: invalid number of %s", inv.Quote(s), what)
				return &applet.Stop{Status: 1}
			}
			*dst = v
			return nil
		}
	}
	allWords := []string{"none", "prepend", "separate"}
	allRepeated := func(_ *ox.Context, s string) error {
		o.allRepeated, o.unique, o.later = true, false, true
		if s == "" && !argmatch.HasValue(inv.Args[1:], "all-repeated") {
			return nil
		}
		i := argmatch.Match(s, allWords, nil)
		if i < 0 {
			return argmatch.Fail(inv, 1, "--all-repeated", s, i, allWords, nil)
		}
		o.delim = i
		return nil
	}
	groupWords := []string{"prepend", "append", "separate", "both"}
	groupValues := []int{delimPrepend, delimAppend, delimSeparate, delimBoth}
	group := func(_ *ox.Context, s string) error {
		o.group, o.groupHow = true, delimSeparate
		if s == "" && !argmatch.HasValue(inv.Args[1:], "group") {
			return nil
		}
		i := argmatch.Match(s, groupWords, nil)
		if i < 0 {
			return argmatch.Fail(inv, 1, "--group", s, i, groupWords, nil)
		}
		o.groupHow = groupValues[i]
		return nil
	}
	f := flags
	_, f.Posix = inv.Env.Lookup("POSIXLY_CORRECT")
	sub := *inv
	args := inv.Args[1:]
	if oldopt.Plus(inv) {
		args = plus(args, &o)
	}
	sub.Args = append(inv.Args[:1:1], oldopt.Number(args, f, 'f')...)
	var mutex bool
	operands, res, ok := sub.Parse(applet.Spec{
		Usage:    "write the lines of the input without the lines that repeat the line before",
		Operands: "[INPUT [OUTPUT]]",
		LongOptions: []string{"count", "repeated", "all-repeated", "group", "skip-fields",
			"skip-chars", "unique", "zero-terminated", "check-chars", "ignore-case", "help", "version"},
		Flags: ox.Flags().
			Bool("count", "write the number of lines of each group before it", ox.Short("c"), ox.Bind(&o.count)).
			Hook("repeated", "write only one line of each group of repeated lines", func(*ox.Context) {
				o.unique, mutex = false, true
			}, ox.Short("d")).
			Hook("D", "write every line of each group of repeated lines", func(*ox.Context) {
				o.allRepeated, o.unique, o.later, mutex = true, false, true, true
			}, ox.Short("D"), ox.ShortOnly()).
			Var("all-repeated", "same as -D, and mark the groups with METHOD: none, prepend or separate", ox.HookT,
				ox.Default(func(c *ox.Context, s string) error { mutex = true; return allRepeated(c, s) }),
				ox.OptionalValue("METHOD")).
			Var("skip-fields", "do not compare the first N fields", ox.HookT,
				ox.Default(number(&o.skipFields, "fields to skip")), ox.Short("f"), ox.Spec("N")).
			Var("group", "write every line, and mark the groups with METHOD: separate, prepend, append or both", ox.HookT,
				ox.Default(group), ox.OptionalValue("METHOD")).
			Bool("ignore-case", "compare without the case of letters", ox.Short("i"), ox.Bind(&o.ignoreCase)).
			Var("skip-chars", "do not compare the first N characters", ox.HookT,
				ox.Default(number(&o.skipChars, "bytes to skip")), ox.Short("s"), ox.Spec("N")).
			Hook("unique", "write only the lines that no other line repeats", func(*ox.Context) {
				o.first, mutex = false, true
			}, ox.Short("u")).
			Hook("zero-terminated", "end lines with NUL, not newline", func(*ox.Context) { o.eol = 0 },
				ox.Short("z")).
			Var("check-chars", "compare at most N bytes of each line", ox.HookT,
				ox.Default(number(&o.checkChars, "bytes to compare")), ox.Short("w"), ox.Spec("N")),
	})
	if !ok {
		return res
	}
	var files []string
	for _, a := range operands {
		if a == plusMark {
			continue
		}
		files = append(files, a)
	}
	switch {
	case len(files) > 2:
		return inv.Usage(1, "extra operand %s", inv.Quote(files[2]))
	case o.group && (mutex || o.count):
		return inv.Usage(1, "--group is mutually exclusive with -c/-d/-D/-u")
	case o.count && o.later:
		return inv.Usage(1, "printing all duplicated lines and repeat counts is meaningless")
	}
	in, out := "-", "-"
	if len(files) > 0 {
		in = files[0]
	}
	if len(files) > 1 {
		out = files[1]
	}
	var r io.Reader = inv.Stdin
	if in != "-" {
		f, err := inv.Open(in)
		if err != nil {
			inv.Error(err)
			return applet.Exit(1)
		}
		defer f.Close()
		r = f
		if fi, err := f.Stat(); err == nil && fi.IsDir() {
			r = dirReader{}
		}
	}
	var w io.Writer = inv.Stdout
	if out != "-" {
		f, err := inv.OpenFile(out, vfs.O_WRONLY|vfs.O_CREATE|vfs.O_TRUNC, 0o666)
		if err != nil {
			inv.Error(err)
			return applet.Exit(1)
		}
		defer f.Close()
		w = f
	}
	bw := bufio.NewWriterSize(w, 64*1024)
	u := &uniquer{o: &o, out: bw}
	err := u.run(ctx, bufio.NewReaderSize(r, 64*1024))
	if u.werr != nil {
		return inv.WriteError(u.werr)
	}
	if err != nil {
		inv.Errorf("error reading %s", inv.QuoteAlways(display(in))+": "+applet.ErrorText(err))
		bw.Flush()
		return applet.Exit(1)
	}
	if err := bw.Flush(); err != nil {
		return inv.WriteError(err)
	}
	if ctx.Err() != nil {
		return applet.Canceled(ctx)
	}
	return applet.Exit(0)
}

// plusMark stands in the arguments for an operand +N that plus read.
const plusMark = "\x00+"

// plus reads each operand +N before --, which skips N bytes as -s N does,
// and puts plusMark in its place.
func plus(args []string, o *options) []string {
	out := make([]string, len(args))
	copy(out, args)
	value := false
	for i, a := range args {
		switch {
		case value:
			value = false
			continue
		case a == "--":
			return out
		case strings.HasPrefix(a, "--"):
			name, _, eq := strings.Cut(a[2:], "=")
			for _, n := range flags.LongArg {
				if !eq && name != "" && strings.HasPrefix(n, name) {
					value = true
				}
			}
		case len(a) > 1 && a[0] == '-':
			for j := 1; j < len(a); j++ {
				if strings.IndexByte(flags.ShortArg, a[j]) >= 0 {
					value = j == len(a)-1
					break
				}
			}
		case len(a) > 1 && a[0] == '+' && strings.Trim(a[1:], "0123456789") == "":
			v, err := num.Parse(a[1:], "")
			if err != nil {
				v = math.MaxUint64
			}
			o.skipChars = v
			out[i] = plusMark
		}
	}
	return out
}

// display returns the name of the input name in messages.
func display(name string) string {
	if name == "-" {
		return "standard input"
	}
	return name
}

// dirReader is a directory, which fails to read as read(2) fails on it.
type dirReader struct{}

func (dirReader) Read([]byte) (int, error) {
	return 0, syscall.EISDIR
}

// uniquer finds the groups of lines.
type uniquer struct {
	o    *options
	out  *bufio.Writer
	werr error
}

// write writes the line p and its end.
func (u *uniquer) write(p []byte) {
	if u.werr != nil {
		return
	}
	if _, err := u.out.Write(p); err != nil {
		u.werr = err
		return
	}
	if err := u.out.WriteByte(u.o.eol); err != nil {
		u.werr = err
	}
}

// key returns the part of the line p that uniq compares.
func (u *uniquer) key(p []byte) []byte {
	o := u.o
	for n := o.skipFields; n > 0 && len(p) > 0; n-- {
		i := 0
		for i < len(p) && (p[i] == ' ' || p[i] == '\t') {
			i++
		}
		for i < len(p) && p[i] != ' ' && p[i] != '\t' {
			i++
		}
		p = p[i:]
	}
	p = p[o.chars(p, o.skipChars):]
	return p[:o.chars(p, o.checkChars)]
}

// chars returns the length of the first n characters of p in bytes, or the
// length of p when p holds fewer.
func (o *options) chars(p []byte, n uint64) int {
	if n >= uint64(len(p)) {
		return len(p)
	}
	if !o.utf8 {
		return int(n)
	}
	i := 0
	for ; n > 0 && i < len(p); n-- {
		_, size := utf8.DecodeRune(p[i:])
		i += size
	}
	return i
}

// equal reports whether the lines a and b are the same for uniq.
func (u *uniquer) equal(a, b []byte) bool {
	ka, kb := u.key(a), u.key(b)
	if u.o.ignoreCase {
		return len(ka) == len(kb) && foldEqual(ka, kb)
	}
	return bytes.Equal(ka, kb)
}

// foldEqual reports whether a and b are equal when ASCII letters are folded
// to upper case, as toupper folds them in the C locale.
func foldEqual(a, b []byte) bool {
	for i := range a {
		x, y := a[i], b[i]
		if 'a' <= x && x <= 'z' {
			x -= 'a' - 'A'
		}
		if 'a' <= y && y <= 'z' {
			y -= 'a' - 'A'
		}
		if x != y {
			return false
		}
	}
	return true
}

// readLine reads the next line of br, without its end. ok is false at the
// end of the input.
func (u *uniquer) readLine(br *bufio.Reader) (line []byte, ok bool, err error) {
	b, err := br.ReadBytes(u.o.eol)
	if err == io.EOF {
		if len(b) == 0 {
			return nil, false, nil
		}
		return b, true, nil
	}
	if err != nil {
		return nil, false, err
	}
	return b[:len(b)-1], true, nil
}

// run reads the lines of br and writes the groups.
func (u *uniquer) run(ctx context.Context, br *bufio.Reader) error {
	o := u.o
	prev, ok, err := u.readLine(br)
	if err != nil || !ok {
		return err
	}
	// n counts the lines of the current group.
	var n uint64 = 1
	groups := 0
	// startGroup writes the mark before a group of --group.
	startGroup := func() {
		if o.group && (o.groupHow == delimPrepend || o.groupHow == delimBoth ||
			groups > 0 && o.groupHow == delimSeparate) {
			u.write(nil)
		}
		groups++
	}
	if o.group {
		startGroup()
		u.write(prev)
	}
	// repeats counts the groups of repeated lines that -D wrote.
	repeats := 0
	for {
		if ctx.Err() != nil {
			return nil
		}
		cur, ok, err := u.readLine(br)
		if err != nil {
			return err
		}
		if !ok {
			break
		}
		if u.equal(prev, cur) {
			n++
			if o.later {
				if n == 2 {
					if o.allRepeated && (o.delim == delimPrepend || o.delim == delimSeparate && repeats > 0) {
						u.write(nil)
					}
					repeats++
					if o.first {
						u.write(prev)
					}
				}
				u.write(cur)
			}
			if o.group {
				u.write(cur)
			}
			// Keep the first line of the group, which uniq writes.
			continue
		}
		u.end(prev, n)
		if o.group {
			if o.groupHow == delimAppend {
				u.write(nil)
			}
			startGroup()
			u.write(cur)
		}
		prev, n = cur, 1
	}
	u.end(prev, n)
	if o.group && (o.groupHow == delimAppend || o.groupHow == delimBoth) {
		u.write(nil)
	}
	return nil
}

// end writes the group of n lines whose first line is first, in the modes
// that write one line for a group.
func (u *uniquer) end(first []byte, n uint64) {
	o := u.o
	if o.group || o.later {
		return
	}
	if n == 1 && !o.unique || n > 1 && !o.first {
		return
	}
	if o.count {
		if u.werr == nil {
			_, u.werr = fmt.Fprintf(u.out, "%7d ", n)
		}
	}
	u.write(first)
}
