// Package ptx is the applet ptx, which follows ptx of GNU coreutils (D47,
// D51). It writes a permuted index: one line for each word of the input,
// with the word in the middle of the line and the text around it on each
// side.
//
// ptx reads bytes, as in the C locale, in every locale. -S and -W take an
// expression in the syntax of GNU Emacs, which the package regex matches.
package ptx

import (
	"bufio"
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"strconv"
	"syscall"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/argmatch"
	"github.com/xo/hail/regex"
	"github.com/xo/ox"
)

// Ptx is the applet ptx.
var Ptx = &applet.Command{Name: "ptx", Run: run}

// The formats of the output.
const (
	formatUnknown = iota
	formatDumb
	formatRoff
	formatTex
)

// The default expressions of the end of a sentence and of a line. The first
// is the one of GNU Emacs, which GNU ptx takes.
const (
	sentenceEnd = "[.?!][]\"')}]*\\($\\|\t\\|  \\)[ \t\n]*"
	lineEnd     = "\n"
)

// sentenceBRE is sentenceEnd for the package regex. A newline in place of
// $ matches where $ before a newline would, since [ \t\n]* follows.
const sentenceBRE = "[.?!][]\"')}]*\\($\\|\n\\|\t\\|  \\)[ \t\n]*"

// options holds what the flags of ptx ask for.
type options struct {
	traditional bool
	autoRef     bool
	inputRef    bool
	rightRef    bool
	fold        bool
	typeset     bool
	format      int
	trunc       string
	macro       string
	gap         int
	width       int
	widthSet    bool

	sentence, word       string
	sentenceSet, wordSet bool
	breakFile            string
	ignoreFile           string
	onlyFile             string
}

// run runs ptx.
func run(ctx context.Context, inv *applet.Invocation) applet.Result {
	o := options{trunc: "/", macro: "xx", gap: 3, width: 72}
	number := func(what string, dst *int, set *bool) func(*ox.Context, string) error {
		return func(_ *ox.Context, s string) error {
			v, ok := parseNumber(s)
			if !ok {
				inv.Errorf("invalid %s width: %s", what, inv.Quote(s))
				return &applet.Stop{Status: 1}
			}
			*dst = v
			if set != nil {
				*set = true
			}
			return nil
		}
	}
	formats := []string{"roff", "tex"}
	operands, res, ok := inv.Parse(applet.Spec{
		Usage:    "write a permuted index of the words of the input, each in its context",
		Operands: "[INPUT]... | -G [INPUT [OUTPUT]]",
		LongOptions: []string{"auto-reference", "break-file", "flag-truncation", "format",
			"gap-size", "ignore-case", "ignore-file", "macro-name", "only-file", "references",
			"right-side-refs", "sentence-regexp", "traditional", "typeset-mode", "width",
			"word-regexp", "help", "version"},
		Flags: ox.Flags().
			Bool("auto-reference", "put the name of the file and the number of the line before each line", ox.Short("A"), ox.Bind(&o.autoRef)).
			Bool("traditional", "act more as ptx of System V", ox.Short("G"), ox.Bind(&o.traditional)).
			String("flag-truncation", "mark a cut in the context with STRING, / by default", ox.Short("F"), ox.Spec("STRING"), ox.Bind(&o.trunc)).
			String("macro-name", "name the macro of roff or TeX STRING, not xx", ox.Short("M"), ox.Spec("STRING"), ox.Bind(&o.macro)).
			Hook("O", "write directives of roff, as --format=roff", func(*ox.Context) { o.format = formatRoff }, ox.Short("O"), ox.ShortOnly()).
			Bool("right-side-refs", "put the references at the right, outside the width", ox.Short("R"), ox.Bind(&o.rightRef)).
			String("sentence-regexp", "end each line or sentence where REGEXP matches", ox.Short("S"), ox.Spec("REGEXP"), ox.BindSet(&o.sentence, &o.sentenceSet)).
			Hook("T", "write directives of TeX, as --format=tex", func(*ox.Context) { o.format = formatTex }, ox.Short("T"), ox.ShortOnly()).
			Var("format", "write directives of FORMAT: roff or tex", ox.HookT,
				ox.Default(func(_ *ox.Context, s string) error {
					i := argmatch.Match(s, formats, nil)
					if i < 0 {
						return argmatch.Fail(inv, 1, "--format", s, i, formats, nil)
					}
					o.format = formatRoff + i
					return nil
				}), ox.Spec("FORMAT")).
			String("word-regexp", "take each match of REGEXP as a word", ox.Short("W"), ox.Spec("REGEXP"), ox.BindSet(&o.word, &o.wordSet)).
			String("break-file", "take the bytes of FILE as the bytes between words", ox.Short("b"), ox.Spec("FILE"), ox.Bind(&o.breakFile)).
			Bool("ignore-case", "sort lower case letters as upper case", ox.Short("f"), ox.Bind(&o.fold)).
			Var("gap-size", "put NUMBER columns between the fields", ox.HookT, ox.Default(number("gap", &o.gap, nil)), ox.Short("g"), ox.Spec("NUMBER")).
			String("ignore-file", "leave out the words that FILE lists, one on each line", ox.Short("i"), ox.Spec("FILE"), ox.Bind(&o.ignoreFile)).
			String("only-file", "keep only the words that FILE lists, one on each line", ox.Short("o"), ox.Spec("FILE"), ox.Bind(&o.onlyFile)).
			Bool("references", "take the first field of each line as its reference", ox.Short("r"), ox.Bind(&o.inputRef)).
			Bool("typeset-mode", "make the width 100 by default, not 72", ox.Short("t"), ox.Bind(&o.typeset)).
			Var("width", "make each line NUMBER columns wide, without the reference", ox.HookT, ox.Default(number("line", &o.width, &o.widthSet)), ox.Short("w"), ox.Spec("NUMBER")),
	})
	if !ok {
		return res
	}
	o.trunc, o.sentence, o.word = unescape(o.trunc), unescape(o.sentence), unescape(o.word)
	if o.typeset && !o.widthSet {
		o.width = 100
	}
	x := &indexer{inv: inv, o: &o, out: inv.Stdout}
	// names holds the names of the input files, with "" for the standard
	// input.
	var names []string
	switch {
	case !o.traditional:
		for _, name := range operands {
			if name == "-" {
				name = ""
			}
			names = append(names, name)
		}
		if len(names) == 0 {
			names = []string{""}
		}
	default:
		names = []string{""}
		if len(operands) > 0 && operands[0] != "-" {
			names[0] = operands[0]
		}
		if len(operands) > 1 {
			f, err := inv.OpenFile(operands[1], os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o666)
			if err != nil {
				inv.Error(err)
				return applet.Exit(1)
			}
			defer f.Close()
			x.out = f
		}
		if len(operands) > 2 {
			return inv.Usage(1, "extra operand %s", inv.Quote(operands[2]))
		}
	}
	if err := x.setup(); err != nil {
		var re *regex.Error
		if errors.As(err, &re) {
			inv.Errorf("%s (for regexp %s)", re.Msg, inv.Quote(x.badExpr))
		} else {
			inv.Error(err)
		}
		return applet.Exit(1)
	}
	for i, name := range names {
		if err := ctx.Err(); err != nil {
			return applet.Canceled(ctx)
		}
		text, err := x.read(name)
		if err != nil {
			inv.Error(err)
			return applet.Exit(1)
		}
		if !x.find(ctx, i, text) {
			inv.Errorf("error: regular expression has a match of length zero: %s", inv.Quote(x.contextExpr))
			return applet.Exit(1)
		}
		if x.err != nil {
			inv.Errorf("%s", x.err)
			return applet.Exit(1)
		}
		x.lineCounts = append(x.lineCounts, x.lines)
	}
	x.names = names
	w := bufio.NewWriterSize(x.out, 64*1024)
	x.w = w
	if err := x.output(ctx); err != nil {
		return applet.Canceled(ctx)
	}
	if x.err != nil {
		inv.Errorf("%s", x.err)
		return applet.Exit(1)
	}
	if err := w.Flush(); err != nil {
		return inv.WriteError(err)
	}
	return applet.Exit(0)
}

// parseNumber reads s as strtoimax of glibc reads it in base 0: white
// space, a sign, and then a number in hex after 0x, in octal after 0, or
// in decimal. The whole of s must be a number above 0 that fits in 63 bits.
func parseNumber(s string) (int, bool) {
	i := 0
	for i < len(s) && isSpace(s[i]) {
		i++
	}
	neg := false
	if i < len(s) && (s[i] == '+' || s[i] == '-') {
		neg = s[i] == '-'
		i++
	}
	base := 10
	switch {
	case i+2 < len(s) && s[i] == '0' && s[i+1]|0x20 == 'x' && digit(s[i+2], 16) >= 0:
		base = 16
		i += 2
	case i < len(s) && s[i] == '0':
		base = 8
	}
	if i >= len(s) {
		return 0, false
	}
	var v uint64
	for ; i < len(s); i++ {
		d := digit(s[i], base)
		if d < 0 {
			return 0, false
		}
		v = v*uint64(base) + uint64(d)
		if v > 1<<63-1 {
			return 0, false
		}
	}
	if neg || v == 0 || v > uint64(int(^uint(0)>>1)) {
		return 0, false
	}
	return int(v), true
}

// digit returns the value of the digit c in base base, or -1.
func digit(c byte, base int) int {
	d := -1
	switch {
	case c >= '0' && c <= '9':
		d = int(c - '0')
	case c|0x20 >= 'a' && c|0x20 <= 'z':
		d = int(c|0x20-'a') + 10
	}
	if d >= base {
		return -1
	}
	return d
}

// isSpace reports whether c is white space in the C locale.
func isSpace(c byte) bool {
	return c == ' ' || c >= '\t' && c <= '\r'
}

// isAlpha reports whether c is a letter in the C locale.
func isAlpha(c byte) bool {
	return c|0x20 >= 'a' && c|0x20 <= 'z'
}

// toUpper returns c in upper case in the C locale.
func toUpper(c byte) byte {
	if c >= 'a' && c <= 'z' {
		return c - 32
	}
	return c
}

// read returns the whole of the file name, or of the standard input for "".
func (x *indexer) read(name string) (string, error) {
	if name == "" {
		b, err := io.ReadAll(x.inv.Stdin)
		if err != nil {
			return "", &fs.PathError{Op: "read", Path: "-", Err: err}
		}
		return string(b), nil
	}
	f, err := x.inv.Open(name)
	if err != nil {
		return "", err
	}
	defer f.Close()
	if fi, err := f.Stat(); err == nil && fi.IsDir() {
		return "", &fs.PathError{Op: "read", Path: name, Err: syscall.EISDIR}
	}
	b, err := io.ReadAll(f)
	if err != nil {
		var pe *fs.PathError
		if !errors.As(err, &pe) {
			err = &fs.PathError{Op: "read", Path: name, Err: err}
		}
		return "", err
	}
	return string(b), nil
}

// itoa formats n in decimal.
func itoa(n int) string {
	return strconv.Itoa(n)
}
