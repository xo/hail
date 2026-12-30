// Package sort is the applet sort, which follows sort of GNU coreutils
// (D47, D51). It sorts, merges or checks lines of text in the C locale. A
// sort that does not fit in its memory goes through temporary files.
package sort

import (
	"bufio"
	"context"
	"errors"
	"io"
	"math"
	"slices"
	"strings"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/argmatch"
	"github.com/xo/hail/applets/internal/num"
	"github.com/xo/hail/applets/internal/oldopt"
	"github.com/xo/hail/internal/numeric"
	"github.com/xo/ox"
)

// Sort is the applet sort.
var Sort = &applet.Command{Name: "sort", Run: run}

// The ways to check.
const (
	checkNone = iota
	checkDiagnose
	checkQuiet
)

// options holds what the flags of sort ask for.
type options struct {
	// global holds the options of order of the command line, which each
	// key without options of its own takes.
	global key
	keys   []*key
	// tab separates fields, or is -1 for blanks.
	tab int
	// eol ends a line: '\n', or 0 for -z.
	eol byte

	check   int
	merge   bool
	stable  bool
	unique  bool
	output  string
	outSet  bool
	tmpDirs []string
	// memory is the most bytes of lines that sort holds before it writes
	// them to a temporary file.
	memory int64
	batch  int
	// parallel is the value of --parallel, or 0.
	parallel int
	// random is the file of --random-source, or "".
	random string
	files0 string
	debug  bool
	// numbers holds the signs of the locale of numbers, for -g, -h and -n.
	numbers numeric.Locale
}

// The default memory and the default number of runs that one merge reads.
// The default memory is an eighth of the memory of the system, which sort
// takes as 4 GiB, as it does for a size of -S in %. GNU sort takes a part
// of the real memory, and holds more.
const (
	defaultMemory = 512 << 20
	minMemory     = 64 << 10
	defaultBatch  = 16
)

// usage is the status of a usage error and of most errors.
const usage = 2

// run runs sort.
func run(ctx context.Context, inv *applet.Invocation) applet.Result {
	o := options{tab: -1, eol: '\n', batch: defaultBatch}
	args, oldKeys, err := takeOldKeys(inv.Args, !oldopt.Plus(inv))
	if err != nil {
		inv.Errorf("%s", errorText(inv, err))
		return inv.Usage(usage, "")
	}
	_, posix := inv.Env.Lookup("POSIXLY_CORRECT")
	args = append(args[:1:1], oldopt.Alone(args[1:], oldopt.Flags{
		Short:    "bcCdfghiMmnRrsuVyz",
		ShortArg: "koSTty",
		LongArg: []string{"batch-size", "buffer-size", "compress-program", "field-separator",
			"files0-from", "key", "output", "parallel", "random-source", "sort", "temporary-directory"},
		Posix: posix,
	}, "c")...)
	stop := func(format string, a ...any) error {
		inv.Errorf(format, a...)
		return &applet.Stop{Status: usage}
	}
	opt := func(c byte) func(*ox.Context) {
		return func(*ox.Context) { o.global.setOption(c, true); o.global.setOption(c, false) }
	}
	sortWords := []string{"general-numeric", "human-numeric", "month", "numeric", "random", "version"}
	sortLetters := "ghMnRV"
	sortBy := func(_ *ox.Context, s string) error {
		i := argmatch.Match(s, sortWords, nil)
		if i < 0 {
			return argmatch.Fail(inv, 1, "--sort", s, i, sortWords, nil)
		}
		o.global.setOption(sortLetters[i], true)
		return nil
	}
	checkWords := []string{"quiet", "silent", "diagnose-first"}
	checkValues := []int{checkQuiet, checkQuiet, checkDiagnose}
	setCheck := func(c int) error {
		if o.check != checkNone && o.check != c {
			return stop("options '-cC' are incompatible")
		}
		o.check = c
		return nil
	}
	check := func(_ *ox.Context, s string) error {
		if s == "" && !argmatch.HasValue(args[1:], "check") {
			return setCheck(checkDiagnose)
		}
		i := argmatch.Match(s, checkWords, checkValues)
		if i < 0 {
			return argmatch.Fail(inv, 1, "--check", s, i, checkWords, checkValues)
		}
		return setCheck(checkValues[i])
	}
	keyFlag := func(_ *ox.Context, s string) error {
		k, err := parseKey(s)
		if err != nil {
			return stop("%s", errorText(inv, err))
		}
		o.keys = append(o.keys, k)
		return nil
	}
	tabFlag := func(_ *ox.Context, s string) error {
		var t int
		switch {
		case s == "":
			return stop("empty tab")
		case s == `\0`:
			t = 0
		case len(s) > 1:
			return stop("multi-character tab %s", inv.Quote(s))
		default:
			t = int(s[0])
		}
		if o.tab >= 0 && o.tab != t {
			return stop("incompatible tabs")
		}
		o.tab = t
		return nil
	}
	outFlag := func(_ *ox.Context, s string) error {
		if o.outSet && o.output != s {
			return stop("multiple output files specified")
		}
		o.output, o.outSet = s, true
		return nil
	}
	memFlag := func(_ *ox.Context, s string) error {
		v, err := memory(s)
		switch {
		case errors.Is(err, num.ErrOverflow):
			return stop("-S argument %s too large", inv.Quote(s))
		case errors.Is(err, errSuffix):
			return stop("invalid suffix in -S argument %s", inv.Quote(s))
		case err != nil:
			return stop("invalid -S argument %s", inv.Quote(s))
		}
		o.memory = v
		return nil
	}
	batchFlag := func(_ *ox.Context, s string) error {
		v, err := num.Parse(s, "")
		switch {
		case errors.Is(err, num.ErrOverflow) || err == nil && v > math.MaxInt32:
			v = math.MaxInt32
		case err != nil:
			return stop("invalid --batch-size argument %s", inv.Quote(s))
		case v < 2:
			inv.Errorf("invalid --batch-size argument %s", inv.Quote(s))
			return stop("minimum --batch-size argument is '2'")
		}
		o.batch = int(v)
		return nil
	}
	parallel := func(_ *ox.Context, s string) error {
		v, err := num.Parse(s, "")
		switch {
		case errors.Is(err, num.ErrOverflow):
			v = math.MaxInt32
		case err != nil:
			return stop("invalid --parallel argument %s", inv.Quote(s))
		case v == 0:
			return stop("number in parallel must be nonzero")
		}
		o.parallel = int(min(v, math.MaxInt32))
		return nil
	}
	sub := *inv
	sub.Args = args
	files, res, ok := sub.Parse(applet.Spec{
		Usage:    "write the sorted lines of each FILE to the standard output",
		Operands: "[FILE]...",
		Status:   usage,
		LongOptions: []string{"ignore-leading-blanks", "batch-size", "buffer-size", "check",
			"compress-program", "debug", "dictionary-order", "files0-from", "field-separator",
			"general-numeric-sort", "human-numeric-sort", "help", "ignore-case",
			"ignore-nonprinting", "key", "merge", "month-sort", "numeric-sort", "output",
			"parallel", "random-sort", "random-source", "reverse", "sort", "stable",
			"temporary-directory", "unique", "version-sort", "version", "zero-terminated"},
		Flags: ox.Flags().
			Hook("ignore-leading-blanks", "ignore blanks at the start of a field", opt('b'), ox.Short("b")).
			Hook("dictionary-order", "compare only blanks, letters and digits", opt('d'), ox.Short("d")).
			Hook("ignore-case", "compare lower case letters as upper case", opt('f'), ox.Short("f")).
			Hook("general-numeric-sort", "compare as floating point numbers", opt('g'), ox.Short("g")).
			Hook("ignore-nonprinting", "compare only printable characters", opt('i'), ox.Short("i")).
			Hook("month-sort", "compare as names of months: unknown < JAN < ... < DEC", opt('M'), ox.Short("M")).
			Hook("human-numeric-sort", "compare numbers with suffixes, such as 2K and 1G", opt('h'), ox.Short("h")).
			Hook("numeric-sort", "compare as numbers", opt('n'), ox.Short("n")).
			Hook("random-sort", "sort by a random hash of the keys", opt('R'), ox.Short("R")).
			String("random-source", "take random bytes from FILE", ox.Bind(&o.random), ox.Spec("FILE")).
			Hook("reverse", "reverse the order", opt('r'), ox.Short("r")).
			Var("sort", "sort as WORD: general-numeric, human-numeric, month, numeric, random or version", ox.HookT,
				ox.Default(sortBy), ox.Spec("WORD")).
			Hook("version-sort", "compare as version numbers", opt('V'), ox.Short("V")).
			Var("batch-size", "merge at most NMERGE inputs at once", ox.HookT, ox.Default(batchFlag), ox.Spec("NMERGE")).
			Var("check", "check that the input is sorted, and do not sort", ox.HookT, ox.Default(check),
				ox.Short("c"), ox.OptionalValue("diagnose-first")).
			Hook("C", "same as -c, but write no line", func(*ox.Context) error { return setCheck(checkQuiet) },
				ox.Short("C"), ox.ShortOnly()).
			String("compress-program", "taken, and not used", ox.Spec("PROG")).
			Hook("debug", "taken, and not used", func(*ox.Context) { o.debug = true }).
			String("files0-from", "read the names of the input files from F, each ended by NUL", ox.Bind(&o.files0), ox.Spec("F")).
			Var("key", "sort by a key from KEYDEF: F[.C][OPTS][,F[.C][OPTS]]", ox.HookT, ox.Default(keyFlag),
				ox.Short("k"), ox.Spec("KEYDEF")).
			Hook("merge", "merge files that are sorted, and do not sort", func(*ox.Context) { o.merge = true }, ox.Short("m")).
			Var("output", "write to FILE, not to the standard output", ox.HookT, ox.Default(outFlag),
				ox.Short("o"), ox.Spec("FILE")).
			Hook("stable", "keep the order of the input for lines with equal keys", func(*ox.Context) { o.stable = true },
				ox.Short("s")).
			Var("buffer-size", "hold SIZE of lines in memory", ox.HookT, ox.Default(memFlag), ox.Short("S"), ox.Spec("SIZE")).
			Var("field-separator", "separate fields with SEP, not blanks", ox.HookT, ox.Default(tabFlag),
				ox.Short("t"), ox.Spec("SEP")).
			Var("temporary-directory", "put temporary files in DIR", ox.HookT,
				ox.Default(func(_ *ox.Context, s string) error { o.tmpDirs = append(o.tmpDirs, s); return nil }),
				ox.Short("T"), ox.Spec("DIR")).
			Var("parallel", "sort on at most N threads at once", ox.HookT, ox.Default(parallel), ox.Spec("N")).
			Hook("unique", "write only the first of lines with equal keys", func(*ox.Context) { o.unique = true },
				ox.Short("u")).
			String("y", "ignored", ox.Short("y"), ox.ShortOnly(), ox.Spec("STRING")).
			Hook("zero-terminated", "end lines with NUL, not newline", func(*ox.Context) { o.eol = 0 }, ox.Short("z")),
	})
	if !ok {
		return res
	}
	o.keys = append(oldKeys, o.keys...)
	if res, ok := o.finish(inv, files); !ok {
		return res
	}
	if o.files0 != "" {
		if len(files) > 0 {
			inv.Errorf("extra operand %s", inv.Quote(files[0]))
			_, _ = io.WriteString(inv.Stderr, "file operands cannot be combined with --files0-from\n")
			return inv.Usage(usage, "")
		}
		var res applet.Result
		files, res, ok = readFiles0(ctx, inv, o.files0)
		if !ok {
			return res
		}
	}
	if len(files) == 0 {
		files = []string{"-"}
	}
	if slices.ContainsFunc(o.keys, func(k *key) bool { return k.numeric || k.human || k.general }) {
		o.numbers = inv.Numbers()
	}
	if o.check != checkNone {
		if len(files) > 1 {
			inv.Errorf("extra operand %s not allowed with -c", inv.QuoteAlways(files[1]))
			return applet.Exit(usage)
		}
		return checkFile(ctx, inv, &o, files[0])
	}
	s := newSorter(ctx, inv, &o)
	return s.run(ctx, files)
}

// finish checks the options after the parse, and gives the global options
// to the keys without options of their own.
func (o *options) finish(inv *applet.Invocation, files []string) (applet.Result, bool) {
	if o.check != checkNone && o.outSet {
		inv.Errorf("options '-co' are incompatible")
		return applet.Exit(usage), false
	}
	if len(o.keys) == 0 {
		k := o.global
		k.eword = -1
		o.keys = []*key{&k}
	} else {
		for _, k := range o.keys {
			if !k.hasOptions() {
				k.inherit(&o.global)
			}
		}
	}
	for _, k := range append([]*key{&o.global}, o.keys...) {
		if k.incompatible() {
			inv.Errorf("options '-%s' are incompatible", k.letters())
			return applet.Exit(usage), false
		}
	}
	if o.memory == 0 {
		o.memory = defaultMemory
	}
	o.memory = max(o.memory, minMemory)
	return applet.Result{}, true
}

// errSuffix is a size of -S with a bad suffix.
var errSuffix = errors.New("bad suffix")

// memory reads the size s of -S. A number without a suffix counts KiB, and
// a suffix % counts a part of the memory of the system, which sort takes
// as 4 GiB.
func memory(s string) (int64, error) {
	t := strings.TrimSpace(s)
	if t == "" || t[0] < '0' || t[0] > '9' {
		return 0, num.ErrInvalid
	}
	i := 0
	for i < len(t) && '0' <= t[i] && t[i] <= '9' {
		i++
	}
	digits, suffix := t[:i], t[i:]
	switch {
	case suffix == "":
		suffix = "K"
	case suffix[0] == '%':
		if len(suffix) > 1 {
			return 0, errSuffix
		}
		v, err := num.Parse(digits, "")
		if err != nil || v > 100 {
			return 1 << 32, nil
		}
		return int64(v) << 32 / 100, nil
	case len(suffix) > 1 || strings.IndexByte("bkKmMgGtTpPeEzZyYrRqQ", suffix[0]) < 0:
		return 0, errSuffix
	}
	v, err := num.Parse(digits+suffix, "bkKmMgGtTpPeEzZyYrRqQ")
	if errors.Is(err, num.ErrOverflow) || err == nil && v > math.MaxInt64 {
		return 0, num.ErrOverflow
	}
	if err != nil {
		return 0, err
	}
	return int64(v), nil
}

// takeOldKeys takes the old keys +POS1 [-POS2] out of args, as GNU sort
// reads them. When strict is true, as under POSIX 2001, a +POS1 is an
// operand until a +POS1 -POS2 came.
func takeOldKeys(args []string, strict bool) ([]string, []*key, error) {
	out := []string{args[0]}
	var keys []*key
	for i := 1; i < len(args); i++ {
		if args[i] == "--" {
			return append(out, args[i:]...), keys, nil
		}
		k, used, err := oldKey(args, i)
		switch {
		case errors.Is(err, errNotOld):
			out = append(out, args[i])
			continue
		case err != nil:
			return nil, nil, err
		}
		if strict && used == 1 && len(keys) == 0 {
			out = append(out, args[i])
			continue
		}
		keys = append(keys, k)
		i += used - 1
	}
	return out, keys, nil
}

// readFiles0 reads the names of the input files of --files0-from from the
// file name.
func readFiles0(ctx context.Context, inv *applet.Invocation, name string) ([]string, applet.Result, bool) {
	var r io.Reader
	if name == "-" {
		r = inv.Stdin
	} else {
		f, err := inv.Open(name)
		if err != nil {
			inv.Errorf("open failed: %s: %s", inv.QuoteFile(name), applet.ErrorText(err))
			return nil, applet.Exit(usage), false
		}
		defer f.Close()
		r = f
	}
	br := bufio.NewReader(r)
	var files []string
	for n := 1; ; n++ {
		if ctx.Err() != nil {
			return nil, applet.Canceled(ctx), false
		}
		s, err := br.ReadString(0)
		if err != nil && err != io.EOF {
			inv.Errorf("cannot read file names from %s", inv.QuoteAlways(name))
			return nil, applet.Exit(usage), false
		}
		if s == "" && err == io.EOF {
			break
		}
		s = strings.TrimSuffix(s, "\x00")
		switch {
		case name == "-" && s == "-":
			inv.Errorf("when reading file names from standard input, no file name of %s allowed", inv.QuoteAlways(s))
			return nil, applet.Exit(usage), false
		case s == "":
			inv.Errorf("%s:%d: invalid zero-length file name", inv.QuoteFile(name), n)
			return nil, applet.Exit(usage), false
		}
		files = append(files, s)
		if err == io.EOF {
			break
		}
	}
	if len(files) == 0 {
		inv.Errorf("no input from %s", inv.QuoteAlways(name))
		return nil, applet.Exit(usage), false
	}
	return files, applet.Result{}, true
}
