// Package diff is the applet diff, which follows diff of GNU diffutils 3.12
// (D47, D51). It compares files line by line, and directories by name.
//
// GNU diff picks one script among the shortest ones, and the applet picks
// the same one, so that its output matches byte for byte. analyze.go holds
// how. On large files with many changes GNU diff gives up the shortest
// script for speed. The applet stops its search at the same limit, and
// takes out the same lines before it, so that it gives the same script
// there too. It reads -H and does nothing with it.
//
// The applet lacks -D and the formats of lines and groups that go with it,
// and -l, which needs pr. Each ends with a usage error.
//
// --sdiff-merge-assist writes the format of -y with a line before each run
// of lines, for sdiff (W132). GNU sdiff reads that output, and the applet
// sdiff reads it from [Diff] in the same way.
package diff

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	"path"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/locale"
	"github.com/xo/hail/regex"
	"github.com/xo/hail/vfs"
	"github.com/xo/ox"
)

// Diff is the applet diff.
var Diff = &applet.Command{Name: "diff", Run: run}

// NoDirectory is the argument that makes a directory beside a file an error.
// Without it, diff compares the file with the file of the same name in the
// directory. diff3 gives it to diff, as GNU diff3 does.
const NoDirectory = "---no-directory"

// format is an output format.
type format int

// The output formats.
const (
	formatNormal format = iota
	formatContext
	formatUnified
	formatEd
	formatForwardEd
	formatRCS
	formatSide
	formatIfdef
)

// options holds what the flags of diff ask for.
type options struct {
	format    format
	formatSet bool
	// context is the number of context lines. contextMax holds the
	// largest of -C, -U, --context=N and --unified=N, and of 3 for -c and
	// -u. digits holds the old form -NUM. explicit is true after a number
	// of -C or -U.
	context    int
	contextMax int
	digits     int
	explicit   bool

	brief, reportIdentical bool

	ignoreCase, ignoreTabExpansion, ignoreTrailingSpace bool
	ignoreSpaceChange, ignoreAllSpace, ignoreBlankLines bool
	ignoreMatching                                      []string
	text, stripCR                                       bool

	labels                     []string
	expandTabs, initialTab     bool
	suppressBlankEmpty         bool
	tabsize, width             int
	leftColumn, suppressCommon bool
	functionRE                 []string
	recursive, noDereference   bool
	newFile, unidirectional    bool
	ignoreFileCase             bool
	exclude                    []string
	startingFile               string
	fromFile, toFile           string
	fromSet, toSet             bool
	minimal                    bool
	// color says that the output is in color: --color=always, or
	// --color=auto on a terminal. colorWhen is the value of --color.
	// paint says that the differences of the files at hand are in color.
	color, paint bool
	colorWhen    string
	// palette is the value of --palette, and pal the colors, which
	// differ.colors reads from it.
	palette  string
	pal      *palette
	horizon  int
	paginate bool
	// noDirectory is true under NoDirectory.
	noDirectory bool
	// ifdef is the name of -D.
	ifdef string
	// mergeAssist is true under --sdiff-merge-assist. Each message then
	// starts with a space, so that sdiff can tell it from the lines of
	// the format.
	mergeAssist bool
}

// longOptions is the table of long options of GNU diff, in its order,
// for the list of an ambiguous abbreviation.
var longOptions = []string{
	"binary", "brief", "changed-group-format", "color", "context", "ed", "exclude",
	"exclude-from", "expand-tabs", "forward-ed", "from-file", "help", "horizon-lines",
	"ifdef", "ignore-all-space", "ignore-blank-lines", "ignore-case",
	"ignore-file-name-case", "ignore-matching-lines", "ignore-space-change",
	"ignore-tab-expansion", "ignore-trailing-space", "inhibit-hunk-merge",
	"initial-tab", "label", "left-column", "line-format", "minimal", "new-file",
	"new-group-format", "new-line-format", "no-dereference",
	"no-ignore-file-name-case", "normal", "old-group-format", "old-line-format",
	"paginate", "palette", "rcs", "recursive", "report-identical-files",
	"sdiff-merge-assist", "show-c-function", "show-function-line", "side-by-side",
	"speed-large-files", "starting-file", "strip-trailing-cr",
	"suppress-blank-empty", "suppress-common-lines", "tabsize", "text", "to-file",
	"unchanged-group-format", "unchanged-line-format", "unidirectional-new-file",
	"unified", "version", "width",
}

// tryWriter writes the line that points to --help as diffutils writes it,
// after the name of the program.
type tryWriter struct {
	w      io.Writer
	prefix string
}

func (t *tryWriter) Write(p []byte) (int, error) {
	if strings.HasPrefix(string(p), "Try '") {
		if _, err := io.WriteString(t.w, t.prefix); err != nil {
			return 0, err
		}
	}
	return t.w.Write(p)
}

// run runs diff.
func run(ctx context.Context, inv *applet.Invocation) applet.Result {
	o := &options{tabsize: 8, width: 130, contextMax: -1, digits: -1}
	sub := *inv
	sub.Stderr = &tryWriter{w: inv.Stderr, prefix: inv.ShortName() + ": "}
	if i := slices.Index(inv.Args, NoDirectory); i > 0 && !slices.Contains(inv.Args[:i], "--") {
		o.noDirectory = true
		c := *inv
		c.Args = slices.Delete(slices.Clone(inv.Args), i, i+1)
		inv = &c
	}
	args, digits, operandAt := scan(inv.Args[1:], inv.Env)
	sub.Args = append(inv.Args[:1:1], args...)
	o.digits = digits
	fail := func(msg string) error {
		usage(&sub, msg)
		return &applet.Stop{Status: 2}
	}
	failBare := func(msg string) error {
		sub.Errorf("%s", msg)
		return &applet.Stop{Status: 2}
	}
	style := func(f format) error {
		if o.formatSet && o.format != f {
			return fail("conflicting output style options")
		}
		o.format, o.formatSet = f, true
		return nil
	}
	ctxValue := func(f format) func(*ox.Context, string) error {
		return func(_ *ox.Context, s string) error {
			if s == "" {
				o.contextMax = max(o.contextMax, 3)
				return style(f)
			}
			n, ok := number(s)
			if !ok || n < 0 {
				return fail("invalid context length " + inv.Quote(s))
			}
			o.contextMax = max(o.contextMax, n)
			o.explicit = true
			return style(f)
		}
	}
	ctxDefault := func(f format) func(*ox.Context) error {
		return func(*ox.Context) error {
			o.contextMax = max(o.contextMax, 3)
			return style(f)
		}
	}
	styleHook := func(f format) func(*ox.Context) error {
		return func(*ox.Context) error { return style(f) }
	}
	positive := func(dst *int, what string) func(*ox.Context, string) error {
		set := false
		return func(_ *ox.Context, s string) error {
			n, ok := number(s)
			switch {
			case !ok || n <= 0:
				return fail("invalid " + what + " " + inv.Quote(s))
			case set && *dst != n:
				return failBare("conflicting " + what + " options")
			}
			*dst, set = n, true
			return nil
		}
	}
	color := func(_ *ox.Context, s string) error {
		switch s {
		case "auto", "never", "always":
			o.colorWhen = s
		default:
			return fail("invalid color " + inv.Quote(s))
		}
		return nil
	}
	horizon := func(_ *ox.Context, s string) error {
		n, ok := number(s)
		if !ok || n < 0 {
			return fail("invalid horizon length " + inv.Quote(s))
		}
		o.horizon = n
		return nil
	}
	label := func(_ *ox.Context, s string) error {
		if len(o.labels) == 2 {
			return failBare("too many file label options")
		}
		o.labels = append(o.labels, s)
		return nil
	}
	appendTo := func(dst *[]string) func(*ox.Context, string) error {
		return func(_ *ox.Context, s string) error {
			*dst = append(*dst, s)
			return nil
		}
	}
	var excludeFrom []string
	set := func(dst *string, flag *bool) func(*ox.Context, string) error {
		return func(_ *ox.Context, s string) error {
			*dst, *flag = s, true
			return nil
		}
	}
	unsupported := func(name string) func(*ox.Context, string) error {
		return func(*ox.Context, string) error {
			return fail(name + " is not supported by this diff")
		}
	}
	operands, res, ok := sub.Parse(applet.Spec{
		Usage:       "compare files line by line",
		Operands:    "FILES",
		Status:      2,
		LongOptions: longOptions,
		Flags: ox.Flags().
			Hook("normal", "write a normal diff, the default", styleHook(formatNormal)).
			Bool("brief", "say only whether the files differ", ox.Short("q"), ox.Bind(&o.brief)).
			Bool("report-identical-files", "say when two files are the same", ox.Short("s"), ox.Bind(&o.reportIdentical)).
			Hook("c", "write NUM (3) lines of context, in the context format", ctxDefault(formatContext), ox.Short("c"), ox.ShortOnly()).
			Var("C", "write NUM lines of context, in the context format", ox.HookT, ox.Default(ctxValue(formatContext)), ox.Short("C"), ox.ShortOnly(), ox.Spec("NUM")).
			Hook("context", "the same as -C, with 3 when NUM is missing", ctxValue(formatContext), ox.OptionalValue("NUM")).
			Hook("u", "write NUM (3) lines of context, in the unified format", ctxDefault(formatUnified), ox.Short("u"), ox.ShortOnly()).
			Var("U", "write NUM lines of context, in the unified format", ox.HookT, ox.Default(ctxValue(formatUnified)), ox.Short("U"), ox.ShortOnly(), ox.Spec("NUM")).
			Hook("unified", "the same as -U, with 3 when NUM is missing", ctxValue(formatUnified), ox.OptionalValue("NUM")).
			Hook("ed", "write a script of ed", styleHook(formatEd), ox.Short("e")).
			Hook("rcs", "write a diff in the format of RCS", styleHook(formatRCS), ox.Short("n")).
			Hook("side-by-side", "write two columns", styleHook(formatSide), ox.Short("y")).
			Var("width", "write at most NUM (130) columns", ox.HookT, ox.Default(positive(&o.width, "width")), ox.Short("W"), ox.Spec("NUM")).
			Bool("left-column", "write only the left column of the lines that are the same", ox.Bind(&o.leftColumn)).
			Bool("suppress-common-lines", "leave out the lines that are the same", ox.Bind(&o.suppressCommon)).
			Hook("show-c-function", "show the function of C that each change is in", func(*ox.Context) {
				o.functionRE = append(o.functionRE, `^[[:alpha:]$_]`)
			}, ox.Short("p")).
			Var("show-function-line", "show the last line before each change that matches RE", ox.HookT, ox.Default(appendTo(&o.functionRE)), ox.Short("F"), ox.Spec("RE")).
			Var("label", "write LABEL in place of the name and the time of a file", ox.HookT, ox.Default(label), ox.Short("L"), ox.Spec("LABEL")).
			Bool("expand-tabs", "turn tabs into spaces in the output", ox.Short("t"), ox.Bind(&o.expandTabs)).
			Bool("initial-tab", "start each line of text with a tab, so that the tabs line up", ox.Short("T"), ox.Bind(&o.initialTab)).
			Var("tabsize", "put tab stops every NUM (8) columns", ox.HookT, ox.Default(positive(&o.tabsize, "tabsize")), ox.Spec("NUM")).
			Bool("suppress-blank-empty", "write no space or tab before an empty line", ox.Bind(&o.suppressBlankEmpty)).
			Bool("paginate", "pass the output through pr", ox.Short("l"), ox.Bind(&o.paginate)).
			Bool("recursive", "compare the subdirectories too", ox.Short("r"), ox.Bind(&o.recursive)).
			Bool("no-dereference", "do not follow symbolic links", ox.Bind(&o.noDereference)).
			Bool("new-file", "take a missing file as empty", ox.Short("N"), ox.Bind(&o.newFile)).
			Bool("unidirectional-new-file", "take a missing first file as empty", ox.Short("P"), ox.Bind(&o.unidirectional)).
			Bool("ignore-file-name-case", "ignore the case of names of files", ox.Bind(&o.ignoreFileCase)).
			Hook("no-ignore-file-name-case", "do not ignore the case of names of files", func(*ox.Context) { o.ignoreFileCase = false }).
			Var("exclude", "leave out the files whose names match PAT", ox.HookT, ox.Default(appendTo(&o.exclude)), ox.Short("x"), ox.Spec("PAT")).
			Var("exclude-from", "leave out the files whose names match a pattern in FILE", ox.HookT, ox.Default(appendTo(&excludeFrom)), ox.Short("X"), ox.Spec("FILE")).
			String("starting-file", "start with FILE in a comparison of directories", ox.Short("S"), ox.Spec("FILE"), ox.Bind(&o.startingFile)).
			Var("from-file", "compare FILE1, which can be a directory, with each operand", ox.HookT, ox.Default(set(&o.fromFile, &o.fromSet)), ox.Spec("FILE1")).
			Var("to-file", "compare each operand with FILE2, which can be a directory", ox.HookT, ox.Default(set(&o.toFile, &o.toSet)), ox.Spec("FILE2")).
			Bool("ignore-case", "ignore the case of letters", ox.Short("i"), ox.Bind(&o.ignoreCase)).
			Bool("ignore-tab-expansion", "ignore changes of tabs into spaces", ox.Short("E"), ox.Bind(&o.ignoreTabExpansion)).
			Bool("ignore-trailing-space", "ignore white space at the end of a line", ox.Short("Z"), ox.Bind(&o.ignoreTrailingSpace)).
			Bool("ignore-space-change", "ignore changes in the amount of white space", ox.Short("b"), ox.Bind(&o.ignoreSpaceChange)).
			Bool("ignore-all-space", "ignore all white space", ox.Short("w"), ox.Bind(&o.ignoreAllSpace)).
			Bool("ignore-blank-lines", "ignore changes of lines that are all blank", ox.Short("B"), ox.Bind(&o.ignoreBlankLines)).
			Var("ignore-matching-lines", "ignore changes of lines that all match RE", ox.HookT, ox.Default(appendTo(&o.ignoreMatching)), ox.Short("I"), ox.Spec("RE")).
			Bool("text", "take every file as text", ox.Short("a"), ox.Bind(&o.text)).
			Bool("strip-trailing-cr", "remove a carriage return at the end of each line", ox.Bind(&o.stripCR)).
			Var("ifdef", "write the merged files with #ifdef NAME around the differences", ox.HookT, ox.Default(func(_ *ox.Context, s string) error {
				o.ifdef = s
				return style(formatIfdef)
			}), ox.Short("D"), ox.Spec("NAME")).
			Var("line-format", "not supported by this diff", ox.HookT, ox.Default(unsupported("--line-format")), ox.Spec("LFMT")).
			Var("old-line-format", "not supported by this diff", ox.HookT, ox.Default(unsupported("--old-line-format")), ox.Spec("LFMT"), ox.Hidden(true)).
			Var("new-line-format", "not supported by this diff", ox.HookT, ox.Default(unsupported("--new-line-format")), ox.Spec("LFMT"), ox.Hidden(true)).
			Var("unchanged-line-format", "not supported by this diff", ox.HookT, ox.Default(unsupported("--unchanged-line-format")), ox.Spec("LFMT"), ox.Hidden(true)).
			Var("old-group-format", "not supported by this diff", ox.HookT, ox.Default(unsupported("--old-group-format")), ox.Spec("GFMT"), ox.Hidden(true)).
			Var("new-group-format", "not supported by this diff", ox.HookT, ox.Default(unsupported("--new-group-format")), ox.Spec("GFMT"), ox.Hidden(true)).
			Var("unchanged-group-format", "not supported by this diff", ox.HookT, ox.Default(unsupported("--unchanged-group-format")), ox.Spec("GFMT"), ox.Hidden(true)).
			Var("changed-group-format", "not supported by this diff", ox.HookT, ox.Default(unsupported("--changed-group-format")), ox.Spec("GFMT"), ox.Hidden(true)).
			Bool("minimal", "try hard to find the smallest set of changes", ox.Short("d"), ox.Bind(&o.minimal)).
			Var("horizon-lines", "keep NUM lines of the common prefix and suffix", ox.HookT, ox.Default(horizon), ox.Spec("NUM")).
			Hook("speed-large-files", "assume large files with many small changes", func(*ox.Context) {}, ox.Short("H")).
			Hook("color", "color the output: never, always or auto", color, ox.NoArg(true, "auto"), ox.OptionalValue("WHEN")).
			Var("palette", "the colors of --color", ox.HookT, ox.Default(func(_ *ox.Context, s string) {
				o.palette = s
			}), ox.Spec("PALETTE")).
			Hook("forward-ed", "write something like an ed script, in the order of the file", styleHook(formatForwardEd), ox.Short("f"), ox.Hidden(true)).
			Hook("h", "do nothing, for old scripts", func(*ox.Context) {}, ox.Short("h"), ox.ShortOnly(), ox.Hidden(true)).
			Hook("binary", "read and write data in binary mode, which changes nothing here", func(*ox.Context) {}, ox.Hidden(true)).
			Hook("inhibit-hunk-merge", "do not merge hunks", func(*ox.Context) {}, ox.Hidden(true)).
			Hook("sdiff-merge-assist", "write the format of -y for sdiff", func(*ox.Context) error {
				o.mergeAssist = true
				return style(formatSide)
			}, ox.Hidden(true)),
	})
	if !ok {
		return res
	}
	pats, err := readExcludes(inv, excludeFrom)
	o.exclude = append(o.exclude, pats...)
	switch {
	case err != nil:
		inv.Error(err)
		return applet.Exit(2)
	case o.fromSet && o.toSet:
		inv.Errorf("--from-file and --to-file both specified")
		return applet.Exit(2)
	case o.paginate:
		inv.Errorf("-l is not supported by this diff, which has no pr")
		return applet.Exit(2)
	}
	o.context = o.contextMax
	if o.digits >= 0 {
		o.context = o.digits
		if o.explicit {
			o.context = max(o.contextMax, o.digits)
		}
	}
	o.context = max(o.context, 0)
	switch o.colorWhen {
	case "always":
		o.color = true
	case "auto":
		// diff colors a terminal unless TERM is dumb. It colors when
		// TERM is not set.
		o.color = inv.IsTerminal(1) && inv.Env.Get("TERM") != "dumb"
	}
	d := &differ{ctx: ctx, inv: inv, o: o, out: bufio.NewWriterSize(inv.Stdout, 64*1024)}
	if res, ok := d.compile(); !ok {
		return res
	}
	d.switches = switches(inv, inv.Args[1:], operandAt, o.labels)
	status := d.operands(operands)
	if err := d.out.Flush(); err != nil && d.werr == nil {
		d.werr = err
	}
	if d.werr != nil {
		return inv.WriteError(d.werr)
	}
	return applet.Exit(status)
}

// usage writes a usage error of diff, and returns the status 2.
func usage(inv *applet.Invocation, msg string) applet.Result {
	inv.Errorf("%s", msg)
	_, _ = fmt.Fprintf(inv.Stderr, "Try '%s --help' for more information.\n", inv.Name())
	return applet.Exit(2)
}

// number reads a decimal number. A number too large for an int is the
// largest int, as GNU diff takes it.
func number(s string) (int, bool) {
	if s == "" {
		return 0, false
	}
	n := 0
	for _, c := range []byte(s) {
		if c < '0' || c > '9' {
			return 0, false
		}
		if n > (math.MaxInt-9)/10 {
			n = math.MaxInt
			continue
		}
		n = n*10 + int(c-'0')
	}
	return n, true
}

// shortArgs holds the short flags of diff that take a value, and longArgs
// the long flags.
const shortArgs = "CDFILSUWXx"

var longArgs = []string{
	"changed-group-format", "exclude", "exclude-from", "from-file", "horizon-lines",
	"ifdef", "ignore-matching-lines", "label", "line-format", "new-group-format",
	"new-line-format", "old-group-format", "old-line-format", "palette",
	"show-function-line", "starting-file", "tabsize", "to-file",
	"unchanged-group-format", "unchanged-line-format", "width",
}

// scan walks the arguments as getopt walks them. It takes the digits out
// of the clusters of short flags, where GNU diff reads them as the old
// form -NUM of the number of context lines, and returns the last such
// number, or -1. operandAt marks the arguments that are operands.
func scan(args []string, env applet.Environ) (out []string, digits int, operandAt []bool) {
	_, posix := env.Lookup("POSIXLY_CORRECT")
	digits = -1
	operandAt = make([]bool, len(args))
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "--":
			out = append(out, args[i:]...)
			for j := i + 1; j < len(args); j++ {
				operandAt[j] = true
			}
			return out, digits, operandAt
		case strings.HasPrefix(a, "--"):
			out = append(out, a)
			name, _, eq := strings.Cut(a[2:], "=")
			if !eq && takesLong(name) && i+1 < len(args) {
				i++
				out = append(out, args[i])
			}
			continue
		case len(a) < 2 || a[0] != '-':
			out = append(out, a)
			operandAt[i] = true
			if posix {
				out = append(out, args[i+1:]...)
				for j := i + 1; j < len(args); j++ {
					operandAt[j] = true
				}
				return out, digits, operandAt
			}
			continue
		}
		kept := []byte{'-'}
		n := -1
		value := false
		for k := 1; k < len(a); k++ {
			c := a[k]
			if c >= '0' && c <= '9' {
				if n < 0 {
					n = 0
				}
				if n <= (math.MaxInt-9)/10 {
					n = n*10 + int(c-'0')
				}
				continue
			}
			if n >= 0 {
				digits = max(digits, n)
				n = -1
			}
			if c == 'v' {
				if len(kept) > 1 {
					out = append(out, string(kept))
				}
				out = append(out, "--version")
				kept = kept[:1]
				continue
			}
			kept = append(kept, c)
			if strings.IndexByte(shortArgs, c) >= 0 {
				kept = append(kept, a[k+1:]...)
				value = k+1 == len(a)
				break
			}
		}
		if n >= 0 {
			digits = max(digits, n)
		}
		if len(kept) > 1 {
			out = append(out, string(kept))
		}
		if value && i+1 < len(args) {
			i++
			out = append(out, args[i])
		}
	}
	return out, digits, operandAt
}

// takesLong reports whether the long flag that name abbreviates takes a
// value in the next argument.
func takesLong(name string) bool {
	var match []string
	for _, l := range longOptions {
		if l == name {
			return slices.Contains(longArgs, l)
		}
		if strings.HasPrefix(l, name) {
			match = append(match, l)
		}
	}
	return len(match) == 1 && slices.Contains(longArgs, match[0])
}

// switches returns the flags of the command line as GNU diff writes them
// in the line "diff FLAGS A B" before each pair of files of directories
// that differ: each argument that is not an operand, quoted for a shell.
func switches(inv *applet.Invocation, args []string, operandAt []bool, labels []string) string {
	var b strings.Builder
	for i, a := range args {
		if operandAt[i] {
			continue
		}
		b.WriteByte(' ')
		b.WriteString(inv.QuoteFile(a))
	}
	return b.String()
}

// readExcludes reads the patterns of the files of -X, one on each line.
func readExcludes(inv *applet.Invocation, files []string) ([]string, error) {
	var pats []string
	for _, name := range files {
		f, err := inv.Open(name)
		if err != nil {
			return nil, err
		}
		data, _ := io.ReadAll(io.LimitReader(f, 1<<24))
		f.Close()
		for line := range strings.SplitSeq(string(data), "\n") {
			if line != "" {
				pats = append(pats, line)
			}
		}
	}
	return pats, nil
}

// differ compares files and writes the result.
type differ struct {
	ctx context.Context
	inv *applet.Invocation
	o   *options
	out *bufio.Writer
	// werr is the first error of a write to the standard output.
	werr error
	// fatal is true after an error that ends diff at once.
	fatal bool
	// ig decides the lines that -B and -I ignore, or is nil.
	ig *ignorer
	// fn finds the lines of -p and -F, or is nil.
	fn *regex.Regexp
	// switches holds the flags for the line "diff FLAGS A B".
	switches string
	// loc is the time zone of the times in the headers.
	loc *time.Location
	// stdin holds the standard input once it is read.
	stdin     []byte
	stdinRead bool
	stdinErr  error
}

// compile compiles the expressions of -I, -F and -p.
func (d *differ) compile() (applet.Result, bool) {
	o := d.o
	if o.ignoreBlankLines || len(o.ignoreMatching) > 0 {
		d.ig = &ignorer{blank: o.ignoreBlankLines, o: o}
		if len(o.ignoreMatching) > 0 {
			re, res, ok := d.compileList(o.ignoreMatching)
			if !ok {
				return res, false
			}
			d.ig.re = re
		}
	}
	if len(o.functionRE) > 0 {
		re, res, ok := d.compileList(o.functionRE)
		if !ok {
			return res, false
		}
		d.fn = re
	}
	return applet.Result{}, true
}

// compileList compiles the expressions exprs as one that matches where any
// of them matches.
func (d *differ) compileList(exprs []string) (*regex.Regexp, applet.Result, bool) {
	var flags regex.Flags
	for _, e := range exprs {
		if _, err := regex.Compile(e, flags); err != nil {
			d.inv.Errorf("'%s': %s", e, err)
			return nil, applet.Exit(2), false
		}
	}
	re, err := regex.CompileAll(exprs, flags)
	if err != nil {
		d.inv.Errorf("%s", err)
		return nil, applet.Exit(2), false
	}
	return re, applet.Result{}, true
}

// operands compares the files that the operands name, and returns the
// status.
func (d *differ) operands(ops []string) int {
	o := d.o
	switch {
	case o.fromSet || o.toSet:
		if len(ops) == 0 {
			return 0
		}
		status := 0
		for _, op := range ops {
			if d.ctx.Err() != nil || d.werr != nil || d.fatal {
				break
			}
			if o.fromSet {
				status = max(status, d.top(o.fromFile, op))
			} else {
				status = max(status, d.top(op, o.toFile))
			}
		}
		return status
	case len(ops) < 2:
		last := d.inv.Args[len(d.inv.Args)-1]
		if len(d.inv.Args) == 1 {
			last = d.inv.Args[0]
		}
		d.usage("missing operand after " + d.inv.Quote(last))
		return 2
	case len(ops) > 2:
		d.usage("extra operand " + d.inv.Quote(ops[2]))
		return 2
	}
	return d.top(ops[0], ops[1])
}

// usage writes a usage error found after the parse.
func (d *differ) usage(msg string) {
	d.inv.Errorf("%s", msg)
	d.inv.Errorf("Try '%s --help' for more information.", d.inv.Name())
}

// file is one side of a comparison.
type file struct {
	// name is the name as diff writes it, and path the name to open: "-"
	// is the standard input.
	name, path string
	// fi is the information of the file, or nil when it is missing and
	// counts as empty.
	fi fs.FileInfo
}

// isDir reports whether f is a directory.
func (f *file) isDir() bool {
	return f.fi != nil && f.fi.IsDir()
}

// stat returns the information of the file p, without following a link
// at its end under --no-dereference below the operands.
func (d *differ) stat(p string, top bool) (fs.FileInfo, error) {
	if p == "-" {
		if st, ok := d.inv.Stdin.(interface{ Stat() (fs.FileInfo, error) }); ok {
			if fi, err := st.Stat(); err == nil {
				return fi, nil
			}
		}
		return stdinInfo{}, nil
	}
	if d.o.noDereference && !top {
		return d.inv.Lstat(p)
	}
	return d.inv.Stat(p)
}

// stdinInfo describes a standard input that cannot tell more.
type stdinInfo struct{}

func (stdinInfo) Name() string       { return "-" }
func (stdinInfo) Size() int64        { return 0 }
func (stdinInfo) Mode() fs.FileMode  { return fs.ModeNamedPipe }
func (stdinInfo) ModTime() time.Time { return time.Time{} }
func (stdinInfo) IsDir() bool        { return false }
func (stdinInfo) Sys() any           { return nil }

// top compares the operands a and b.
func (d *differ) top(a, b string) int {
	o := d.o
	fa, erra := d.stat(a, true)
	fb, errb := d.stat(b, true)
	switch {
	case erra != nil && errb == nil && (o.newFile || o.unidirectional) && notExist(erra):
		erra = nil
	case errb != nil && erra == nil && o.newFile && notExist(errb):
		errb = nil
	}
	if erra != nil || errb != nil {
		if erra != nil {
			d.inv.Error(erra)
		}
		if errb != nil {
			d.inv.Error(errb)
		}
		return 2
	}
	x := &file{name: d.label(0, a), path: a, fi: fa}
	y := &file{name: d.label(1, b), path: b, fi: fb}
	if o.noDirectory && fa != nil && fb != nil && x.isDir() != y.isDir() {
		dir := a
		if y.isDir() {
			dir = b
		}
		d.inv.Error(&fs.PathError{Op: "read", Path: dir, Err: syscall.EISDIR})
		return 2
	}
	switch {
	case x.isDir() && y.fi != nil && !y.isDir():
		if b == "-" {
			d.inv.Errorf("cannot compare '-' to a directory")
			return 2
		}
		x.path = join(a, path.Base(b))
		x.name = d.label(0, x.path)
		fi, err := d.stat(x.path, true)
		if err != nil {
			d.inv.Error(err)
			return 2
		}
		x.fi = fi
	case y.isDir() && x.fi != nil && !x.isDir():
		if a == "-" {
			d.inv.Errorf("cannot compare '-' to a directory")
			return 2
		}
		y.path = join(b, path.Base(a))
		y.name = d.label(1, y.path)
		fi, err := d.stat(y.path, true)
		if err != nil {
			d.inv.Error(err)
			return 2
		}
		y.fi = fi
	}
	return d.compare(x, y, true)
}

// notExist reports whether err says that a file does not exist.
func notExist(err error) bool {
	return errors.Is(err, fs.ErrNotExist)
}

// join joins the directory dir and the name name, as GNU diff joins them:
// with one slash.
func join(dir, name string) string {
	if strings.HasSuffix(dir, "/") {
		return strings.TrimRight(dir, "/") + "/" + name
	}
	return dir + "/" + name
}

// compare compares x and y. top is true for the operands.
func (d *differ) compare(x, y *file, top bool) int {
	if d.ctx.Err() != nil {
		return 2
	}
	switch {
	case x.isDir() && y.isDir():
		if sameFile(x.fi, y.fi) && !d.showsSame() {
			return 0
		}
		return d.subdirs(x, y, top)
	case x.fi == nil && y.isDir(), y.fi == nil && x.isDir():
		return d.subdirs(x, y, top)
	case !top && x.fi != nil && y.fi != nil && kind(x.fi) != kind(y.fi):
		d.message("File %s is a %s while file %s is a %s\n", x.name, kindName(x.fi), y.name, kindName(y.fi))
		return 1
	case !top && x.fi != nil && x.fi.Mode()&fs.ModeSymlink != 0:
		return d.links(x, y)
	}
	return d.files(x, y, top)
}

// subdirs compares the directories x and y, or only names them when they
// are not operands and -r is not given. One of the two can be missing.
func (d *differ) subdirs(x, y *file, top bool) int {
	switch {
	case d.o.format == formatIfdef:
		d.inv.Errorf("-D option not supported with directories")
		d.fatal = true
		return 2
	case top || d.o.recursive:
		return d.dirs(x, y, top)
	}
	d.message("Common subdirectories: %s and %s\n", x.name, y.name)
	return 0
}

// showsSame reports whether the format shows the lines of two files that
// are the same.
func (d *differ) showsSame() bool {
	switch d.o.format {
	case formatSide:
		return !d.o.suppressCommon
	case formatIfdef:
		return true
	}
	return false
}

// kind returns the type of the file of fi.
func kind(fi fs.FileInfo) fs.FileMode {
	return fi.Mode().Type()
}

// kindName names the type of the file of fi, as GNU diff names it.
func kindName(fi fs.FileInfo) string {
	m := fi.Mode()
	switch {
	case m.IsRegular() && fi.Size() == 0:
		return "regular empty file"
	case m.IsRegular():
		return "regular file"
	case m.IsDir():
		return "directory"
	case m&fs.ModeSymlink != 0:
		return "symbolic link"
	case m&fs.ModeNamedPipe != 0:
		return "fifo"
	case m&fs.ModeSocket != 0:
		return "socket"
	case m&fs.ModeCharDevice != 0:
		return "character special file"
	case m&fs.ModeDevice != 0:
		return "block special file"
	}
	return "weird file"
}

// links compares two symbolic links under --no-dereference by their
// targets.
func (d *differ) links(x, y *file) int {
	tx, err := d.readLink(x.path)
	if err != nil {
		d.inv.Error(err)
		return 2
	}
	ty, err := d.readLink(y.path)
	if err != nil {
		d.inv.Error(err)
		return 2
	}
	if tx == ty {
		d.identical(x, y)
		return 0
	}
	q := d.inv.Quote
	d.message("Symbolic links %s -> %s and %s -> %s differ\n", q(x.name), q(tx), q(y.name), q(ty))
	return 1
}

// readLink returns the target of the symbolic link p.
func (d *differ) readLink(p string) (string, error) {
	fsys, name, err := d.inv.Resolve(p)
	if err != nil {
		return "", err
	}
	t, err := fs.ReadLink(fsys, name)
	if err != nil {
		return "", &fs.PathError{Op: "readlink", Path: p, Err: unwrap(err)}
	}
	return t, nil
}

// unwrap returns the error inside a *fs.PathError.
func unwrap(err error) error {
	var pe *fs.PathError
	if errors.As(err, &pe) {
		return pe.Err
	}
	return err
}

// printf writes to the standard output.
func (d *differ) printf(format string, args ...any) {
	if d.werr != nil {
		return
	}
	if _, err := fmt.Fprintf(d.out, format, args...); err != nil {
		d.werr = err
	}
}

// message writes a message of diff, such as "Only in DIR: NAME", to the
// standard output. Under --sdiff-merge-assist it starts with a space.
func (d *differ) message(format string, args ...any) {
	if d.o.mergeAssist {
		d.printf(" ")
	}
	d.printf(format, args...)
}

// identical writes the line of -s for two files that are the same.
func (d *differ) identical(x, y *file) {
	if d.o.reportIdentical {
		d.message("Files %s and %s are identical\n", x.name, y.name)
	}
}

// read returns the content of f. A missing file is empty.
func (d *differ) read(f *file) ([]byte, error) {
	if f.fi == nil {
		return nil, nil
	}
	if f.path == "-" {
		if !d.stdinRead {
			d.stdinRead = true
			d.stdin, d.stdinErr = d.readAll(d.inv.Stdin, 0)
			if d.stdinErr != nil {
				d.stdinErr = &fs.PathError{Op: "read", Path: "-", Err: d.stdinErr}
			}
		}
		return d.stdin, d.stdinErr
	}
	r, err := d.inv.Open(f.path)
	if err != nil {
		return nil, err
	}
	defer r.Close()
	data, err := d.readAll(r, f.fi.Size())
	if err != nil {
		return nil, &fs.PathError{Op: "read", Path: f.path, Err: unwrap(err)}
	}
	return data, nil
}

// readAll reads r to its end, and stops when the context ends. size is
// the size of a regular file, and room is made for it at the start. A
// file that grows still reads to its end.
func (d *differ) readAll(r io.Reader, size int64) ([]byte, error) {
	const block = 64 * 1024
	var data []byte
	if size > 0 && size < math.MaxInt-block {
		data = make([]byte, 0, int(size)+block)
	}
	for {
		if err := d.ctx.Err(); err != nil {
			return nil, err
		}
		data = slices.Grow(data, block)
		n, err := r.Read(data[len(data):cap(data)])
		data = data[:len(data)+n]
		switch {
		case err == io.EOF:
			return data, nil
		case err != nil:
			return nil, err
		}
	}
}

// files compares the content of the files x and y.
func (d *differ) files(x, y *file, top bool) int {
	o := d.o
	// The format of -y shows the lines of files that are the same too.
	side := o.format == formatSide && !o.brief
	merged := o.format == formatIfdef && !o.brief
	if !side && !merged && x.fi != nil && y.fi != nil && x.path != "-" && y.path != "-" && sameFile(x.fi, y.fi) {
		d.identical(x, y)
		return 0
	}
	da, err := d.read(x)
	if err != nil {
		d.inv.Error(err)
		return 2
	}
	db, err := d.read(y)
	if err != nil {
		d.inv.Error(err)
		return 2
	}
	if string(da) == string(db) && (x.fi != nil) == (y.fi != nil) {
		if side && !o.suppressCommon && (o.text || !isBinary(da)) {
			// GNU diff writes the whole of two files that are the same
			// under -y, with the line "diff FLAGS A B" below the
			// operands.
			a := split(da, o.stripCR)
			d.sideHeader(x, y, top)
			p := &printer{o: o, w: d.out, a: a, b: a}
			newSide(p).write(nil)
		}
		if merged && (o.text || !isBinary(da)) {
			a := split(da, o.stripCR)
			(&printer{o: o, w: d.out, a: a, b: a}).ifdef(nil)
		}
		d.identical(x, y)
		return 0
	}
	if !o.text && (isBinary(da) || isBinary(db)) {
		if string(da) == string(db) {
			d.identical(x, y)
			return 0
		}
		if o.brief {
			d.message("Files %s and %s differ\n", x.name, y.name)
		} else {
			d.message("Binary files %s and %s differ\n", x.name, y.name)
		}
		return 1
	}
	a, b := split(da, o.stripCR), split(db, o.stripCR)
	classify(o, a, b)
	ca, cb := compare(d.ctx.Done(), a.classes, b.classes, a.raw, b.raw, max(o.horizon, o.context), o.minimal)
	if err := d.ctx.Err(); err != nil {
		return 2
	}
	hs := script(ca, cb)
	markIgnored(hs, a, b, d.ig)
	if d.ig != nil && d.ig.err != nil {
		return d.searchError(d.ig.err)
	}
	status := 1
	if (o.format == formatEd || o.format == formatForwardEd) && !o.brief {
		// The formats of ed cannot say that a file ends without a
		// newline. GNU diff warns, and ends in trouble.
		wa, wb := d.noNewlineWarning(x, a), d.noNewlineWarning(y, b)
		if wa || wb {
			status = 2
		}
	}
	if len(reported(hs)) == 0 {
		if status == 2 {
			return status
		}
		if side && !o.suppressCommon {
			// Under -y, GNU diff writes the files when -B and -I
			// ignore every change, as it writes files that are the
			// same.
			d.sideHeader(x, y, top)
			newSide(&printer{o: o, w: d.out, a: a, b: b}).write(hs)
		}
		if merged {
			(&printer{o: o, w: d.out, a: a, b: b}).ifdef(hs)
		}
		d.identical(x, y)
		return 0
	}
	if o.brief {
		d.message("Files %s and %s differ\n", x.name, y.name)
		return 1
	}
	if !top {
		d.printf("diff%s %s %s\n", d.switches, d.quoteName(x.name), d.quoteName(y.name))
	}
	d.colors()
	p := &printer{o: o, w: d.out, a: a, b: b, fn: d.fn}
	switch o.format {
	case formatNormal:
		p.normal(hs)
	case formatContext:
		d.header("***", x, 0)
		d.header("---", y, 1)
		p.context(hs)
	case formatUnified:
		d.header("---", x, 0)
		d.header("+++", y, 1)
		p.unified(hs)
	case formatEd:
		p.ed(hs)
	case formatForwardEd:
		p.forwardEd(hs)
	case formatRCS:
		p.rcs(hs)
	case formatSide:
		newSide(p).write(hs)
	case formatIfdef:
		p.ifdef(hs)
	}
	if p.err != nil {
		return d.searchError(p.err)
	}
	return status
}

// searchError writes the error of a search with the expression of -I, -F or
// -p that did not end, which ends diff, and returns the status.
func (d *differ) searchError(err error) int {
	if ferr := d.out.Flush(); ferr != nil && d.werr == nil {
		d.werr = ferr
	}
	d.inv.Errorf("%s", err)
	d.fatal = true
	return 2
}

// sideHeader writes the line "diff FLAGS A B" below the operands, and sets
// the colors, before the format of -y for files that do not differ.
func (d *differ) sideHeader(x, y *file, top bool) {
	if !top {
		d.printf("diff%s %s %s\n", d.switches, d.quoteName(x.name), d.quoteName(y.name))
	}
	d.colors()
}

// noNewlineWarning warns, as GNU diff does for the formats of ed, which
// cannot say it, when the text t of the file f ends without a newline. It
// reports whether it warned.
func (d *differ) noNewlineWarning(f *file, t *text) bool {
	if !t.noNewline {
		return false
	}
	d.inv.Errorf("%s: No newline at end of file\n", f.name)
	return true
}

// sameFile reports whether a and b describe one file.
func sameFile(a, b fs.FileInfo) bool {
	return vfs.SameFile(a, b)
}

// label returns the label of the file i, or name when it has none.
func (d *differ) label(i int, name string) string {
	if i < len(d.o.labels) {
		return d.o.labels[i]
	}
	return name
}

// header writes the line of the name and the time of the file f, the
// file i, for the context and the unified formats, after the mark mark.
func (d *differ) header(mark string, f *file, i int) {
	on, off := d.o.start(colorHeader), d.o.end(colorHeader)
	if i < len(d.o.labels) {
		d.printf("%s%s %s%s\n", on, mark, d.o.labels[i], off)
		return
	}
	var t time.Time
	switch {
	case f.fi == nil:
		t = time.Unix(0, 0)
	case f.path == "-" && f.fi.ModTime().IsZero():
		t = d.now()
	default:
		t = f.fi.ModTime()
	}
	t = t.In(d.zone())
	stamp := t.Format("2006-01-02 15:04:05.000000000 -0700")
	if d.o.format == formatContext && !locale.Hard(d.inv, applet.LCTime) {
		stamp = t.Format("Mon Jan _2 15:04:05 2006")
	}
	d.printf("%s%s %s\t%s%s\n", on, mark, d.quoteName(f.name), stamp, off)
}

// now returns the time of the host.
func (d *differ) now() time.Time {
	return d.inv.Now()
}

// zone returns the time zone of TZ.
func (d *differ) zone() *time.Location {
	if d.loc == nil {
		d.loc = d.inv.Zone()
	}
	return d.loc
}

// quoteName quotes a name in a header as GNU diff does: in double quotes,
// with the escapes of C, when it holds a space, a double quote, or a byte
// that does not print.
func (d *differ) quoteName(name string) string {
	needs := false
	for i := 0; i < len(name); i++ {
		c := name[i]
		if c <= ' ' || c == '"' || c >= 0x7f {
			needs = true
			break
		}
	}
	if !needs {
		return name
	}
	var b strings.Builder
	b.WriteByte('"')
	for i := 0; i < len(name); i++ {
		c := name[i]
		switch c {
		case '\a':
			b.WriteString(`\a`)
		case '\b':
			b.WriteString(`\b`)
		case '\t':
			b.WriteString(`\t`)
		case '\n':
			b.WriteString(`\n`)
		case '\v':
			b.WriteString(`\v`)
		case '\f':
			b.WriteString(`\f`)
		case '\r':
			b.WriteString(`\r`)
		case '"':
			b.WriteString(`\"`)
		case '\\':
			b.WriteString(`\\`)
		default:
			if c < ' ' || c >= 0x7f {
				b.WriteString(`\` + strconv.FormatInt(int64(c)>>6, 8) + strconv.FormatInt(int64(c)>>3&7, 8) + strconv.FormatInt(int64(c)&7, 8))
				continue
			}
			b.WriteByte(c)
		}
	}
	b.WriteByte('"')
	return b.String()
}
