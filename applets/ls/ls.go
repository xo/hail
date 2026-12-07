// Package ls is the applets ls, dir and vdir, which follow the programs of
// the same names of GNU coreutils 9.12 (D47, D51). dir is ls -C -b, and
// vdir is ls -l -b.
//
// The rules come from what GNU ls does in the C locale. No code of GNU is
// in it. hail reads no access control list and no SELinux context, so -l
// never shows + or . after the mode, and -Z shows ?. The file systems of
// hail give no time of birth, so --time=birth shows ?.
package ls

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"syscall"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/argmatch"
	"github.com/xo/hail/applets/internal/blocks"
	"github.com/xo/hail/applets/internal/colordb"
	"github.com/xo/ox"
)

// The applets.
var (
	// Ls is the applet ls.
	Ls = &applet.Command{Name: "ls", Run: func(ctx context.Context, inv *applet.Invocation) applet.Result {
		return run(ctx, inv, modeLs)
	}}
	// Dir is the applet dir.
	Dir = &applet.Command{Name: "dir", Run: func(ctx context.Context, inv *applet.Invocation) applet.Result {
		return run(ctx, inv, modeDir)
	}}
	// Vdir is the applet vdir.
	Vdir = &applet.Command{Name: "vdir", Run: func(ctx context.Context, inv *applet.Invocation) applet.Result {
		return run(ctx, inv, modeVdir)
	}}
)

// cmdName is the name that ran the applet: ls, dir or vdir.
type cmdName int

const (
	modeLs cmdName = iota
	modeDir
	modeVdir
)

// The statuses of ls: a minor problem, such as a directory that it cannot
// read, and a serious one, such as a missing operand or a usage error.
const (
	statusMinor   = 1
	statusSerious = 2
)

// format is the layout of the output.
type format int

const (
	formatNone format = iota
	formatLong
	formatOne
	formatColumns
	formatAcross
	formatCommas
)

// sortKind is the order of the files.
type sortKind int

// The orders, in the order of the words of --sort.
const (
	sortNone sortKind = iota
	sortSize
	sortTime
	sortVersion
	sortExt
	sortName
	sortWidth
)

// timeKind is the time that -l shows and -t sorts by.
type timeKind int

const (
	timeMod timeKind = iota
	timeAccess
	timeChange
	timeBirth
)

// indicator is the style of the character after a name.
type indicator int

// The styles, in the order of the words of --indicator-style.
const (
	indNone indicator = iota
	indSlash
	indFileType
	indClassify
)

// deref says which symbolic links ls follows.
type deref int

const (
	derefUnset deref = iota
	derefNever
	derefDirArgs
	derefArgs
	derefAlways
)

// when is a value of --color, --classify and --hyperlink.
type when int

const (
	whenNever when = iota
	whenAlways
	whenAuto
)

// whenWords are the words of WHEN, and whenValues their values.
var (
	whenWords  = []string{"always", "yes", "force", "never", "no", "none", "auto", "tty", "if-tty"}
	whenValues = []int{1, 1, 1, 0, 0, 0, 2, 2, 2}
)

// options holds what the flags ask for.
type options struct {
	format format
	sort   sortKind
	// sortSet is true when a flag chose the order, so that -c and -u
	// do not choose it.
	sortSet  bool
	time     timeKind
	reverse  bool
	dirFirst bool

	all, almostAll bool
	ignoreBackups  bool
	hide, ignore   []string

	immediate, recursive bool
	deref                deref
	indicator            indicator

	inode, size, numeric   bool
	noOwner, noGroup       bool
	author, context        bool
	blockSize              *blocks.Size
	kibi                   bool
	timeStyle              string
	timeStyleSet           bool
	quoting                style
	quotingSet             bool
	qmark, qmarkSet        bool
	color, classify, links when
	width, tabsize         int
	widthSet, tabsizeSet   bool
	zero, dired            bool

	// cmd is the name that ls runs under, which picks the defaults.
	cmd cmdName
}

// spec returns the command line of ls, whose hooks fill o.
func spec(inv *applet.Invocation, o *options) applet.Spec {
	args := inv.Args[1:]
	setFormat := func(f format) func(*ox.Context) {
		return func(*ox.Context) { o.format = f }
	}
	setSort := func(s sortKind) func(*ox.Context) {
		return func(*ox.Context) { o.sort, o.sortSet = s, true }
	}
	setQuote := func(s style) func(*ox.Context) {
		return func(*ox.Context) { o.quoting, o.quotingSet = s, true }
	}
	setInd := func(i indicator) func(*ox.Context) {
		return func(*ox.Context) { o.indicator = i }
	}
	setDeref := func(d deref) func(*ox.Context) {
		return func(*ox.Context) { o.deref = d }
	}
	setLong := func(f func()) func(*ox.Context) {
		return func(*ox.Context) { o.format = formatLong; f() }
	}
	// pick reads a value of a list of words, as argmatch of GNU does.
	pick := func(flag string, words []string, values []int, set func(int)) func(*ox.Context, string) error {
		return func(_ *ox.Context, s string) error {
			i := argmatch.Match(s, words, values)
			if i < 0 {
				return argmatch.Fail(inv, statusMinor, "--"+flag, s, i, words, values)
			}
			v := i
			if values != nil {
				v = values[i]
			}
			set(v)
			return nil
		}
	}
	// optional reads the optional WHEN of a flag: always without one.
	optional := func(flag string, set func(when)) func(*ox.Context, string) error {
		return func(c *ox.Context, s string) error {
			if s == "" && !argmatch.HasValue(args, flag) {
				set(whenAlways)
				return nil
			}
			return pick(flag, whenWords, whenValues, func(v int) { set(when(v)) })(c, s)
		}
	}
	size := func(f func() (blocks.Size, error), arg string) error {
		sz, err := f()
		if err != nil {
			blockError(inv, err, arg)
			return &applet.Stop{Status: statusSerious}
		}
		o.blockSize = &sz
		return nil
	}
	return applet.Spec{
		Usage:    "list information about each FILE, or the working directory",
		Operands: "[FILE]...",
		Status:   statusSerious,
		LongOptions: []string{"all", "escape", "directory", "dired", "full-time",
			"group-directories-first", "human-readable", "inode", "kibibytes",
			"numeric-uid-gid", "no-group", "hide-control-chars", "reverse", "size",
			"width", "almost-all", "ignore-backups", "classify", "file-type", "si",
			"dereference-command-line", "dereference-command-line-symlink-to-dir",
			"hide", "ignore", "indicator-style", "dereference", "literal",
			"quote-name", "quoting-style", "recursive", "format", "show-control-chars",
			"sort", "tabsize", "time", "time-style", "zero", "color", "hyperlink",
			"block-size", "context", "author", "help", "version"},
		Flags: ox.Flags().
			Hook("all", "show the entries whose names start with .", func(*ox.Context) { o.all, o.almostAll = true, false }, ox.Short("a")).
			Hook("almost-all", "show the entries whose names start with ., but not . and ..", func(*ox.Context) { o.all, o.almostAll = false, true }, ox.Short("A")).
			Bool("author", "with -l, show the author of each file, which is its owner", ox.Bind(&o.author)).
			Hook("escape", "show each character that does not print as an escape of C", setQuote(styleEscape), ox.Short("b")).
			Var("block-size", "show sizes in units of SIZE, such as K, M or 1000", ox.HookT, ox.Default(func(_ *ox.Context, s string) error {
				return size(func() (blocks.Size, error) { return blocks.Parse(s) }, s)
			}), ox.Spec("SIZE")).
			Bool("ignore-backups", "hide the entries whose names end with ~", ox.Short("B"), ox.Bind(&o.ignoreBackups)).
			Hook("c", "show and sort by the time of the last change of the status", func(*ox.Context) { o.time = timeChange }, ox.Short("c"), ox.ShortOnly()).
			Hook("C", "list the entries in columns, down and then across", setFormat(formatColumns), ox.Short("C"), ox.ShortOnly()).
			Hook("color", "color the names WHEN: always, auto or never; always without WHEN", optional("color", func(w when) { o.color = w }), ox.OptionalValue("WHEN")).
			Bool("directory", "list each directory itself, and not its entries", ox.Short("d"), ox.Bind(&o.immediate)).
			Hook("dired", "write the output that the dired mode of Emacs reads", func(*ox.Context) { o.dired, o.format = true, formatLong }, ox.Short("D")).
			Hook("f", "same as -a -U", func(*ox.Context) {
				o.all, o.almostAll = true, false
				o.sort, o.sortSet = sortNone, true
			}, ox.Short("f"), ox.ShortOnly()).
			Hook("F", "add a character that shows the kind of each file", func(*ox.Context) { o.classify, o.indicator = whenAlways, indClassify }, ox.Short("F"), ox.ShortOnly()).
			Hook("classify", "add a character that shows the kind of each file WHEN: always, auto or never; always without WHEN", optional("classify", func(w when) { o.classify, o.indicator = w, indClassify }), ox.OptionalValue("WHEN")).
			Hook("file-type", "like -F, without * for a program", setInd(indFileType)).
			Var("format", "list across (-x), commas (-m), long (-l), single-column (-1), verbose (-l) or vertical (-C)", ox.HookT, ox.Default(pick("format", []string{"verbose", "long", "commas", "horizontal", "across", "vertical", "single-column"},
				[]int{int(formatLong), int(formatLong), int(formatCommas), int(formatAcross), int(formatAcross), int(formatColumns), int(formatOne)},
				func(v int) { o.format = format(v) })), ox.Spec("WORD")).
			Hook("full-time", "like -l --time-style=full-iso", func(*ox.Context) {
				o.format, o.timeStyle, o.timeStyleSet = formatLong, "full-iso", true
			}).
			Hook("g", "like -l, without the owner", setLong(func() { o.noOwner = true }), ox.Short("g"), ox.ShortOnly()).
			Bool("group-directories-first", "list the directories before the other files", ox.Bind(&o.dirFirst)).
			Bool("no-group", "with -l, do not show the group", ox.Short("G"), ox.Bind(&o.noGroup)).
			Hook("human-readable", "with -l and -s, show sizes such as 1K, 234M and 2G", func(*ox.Context) {
				o.blockSize = &blocks.Size{Block: 1, Human: true, Base: 1024}
			}, ox.Short("h")).
			Hook("si", "like -h, in powers of 1000", func(*ox.Context) {
				o.blockSize = &blocks.Size{Block: 1, Human: true, Base: 1000}
			}).
			Hook("dereference-command-line", "follow the symbolic links of the command line", setDeref(derefArgs), ox.Short("H")).
			Hook("dereference-command-line-symlink-to-dir", "follow each symbolic link of the command line that names a directory", setDeref(derefDirArgs)).
			Var("hide", "hide the entries that match the pattern PATTERN, unless -a or -A", ox.HookT, ox.Default(func(_ *ox.Context, s string) { o.hide = append(o.hide, s) }), ox.Spec("PATTERN")).
			Hook("hyperlink", "make each name a link to its file WHEN", optional("hyperlink", func(w when) { o.links = w }), ox.OptionalValue("WHEN")).
			Var("indicator-style", "add the characters of WORD after the names: none, slash (-p), file-type (--file-type) or classify (-F)", ox.HookT, ox.Default(pick("indicator-style", []string{"none", "slash", "file-type", "classify"}, nil, func(v int) {
				o.indicator, o.classify = indicator(v), whenAlways
			})), ox.Spec("WORD")).
			Bool("inode", "show the number of the inode of each file", ox.Short("i"), ox.Bind(&o.inode)).
			Var("ignore", "hide the entries that match the pattern PATTERN", ox.HookT, ox.Default(func(_ *ox.Context, s string) { o.ignore = append(o.ignore, s) }), ox.Short("I"), ox.Spec("PATTERN")).
			Bool("kibibytes", "count blocks of 1024 bytes for -s and the totals", ox.Short("k"), ox.Bind(&o.kibi)).
			Hook("l", "list the details of each file", setFormat(formatLong), ox.Short("l"), ox.ShortOnly()).
			Hook("dereference", "show the details of the file that a symbolic link names", setDeref(derefAlways), ox.Short("L")).
			Hook("m", "list the entries across, separated by commas", setFormat(formatCommas), ox.Short("m"), ox.ShortOnly()).
			Hook("numeric-uid-gid", "like -l, with the numbers of the owner and the group", setLong(func() { o.numeric = true }), ox.Short("n")).
			Hook("literal", "show the names as they are, without quotes", setQuote(styleLiteral), ox.Short("N")).
			Hook("o", "like -l, without the group", setLong(func() { o.noGroup = true }), ox.Short("o"), ox.ShortOnly()).
			Hook("p", "add / after the name of each directory", setInd(indSlash), ox.Short("p"), ox.ShortOnly()).
			Hook("hide-control-chars", "show ? for each character that does not print", func(*ox.Context) { o.qmark, o.qmarkSet = true, true }, ox.Short("q")).
			Hook("show-control-chars", "show each character that does not print as it is", func(*ox.Context) { o.qmark, o.qmarkSet = false, true }).
			Hook("quote-name", "put each name in double quotes", setQuote(styleC), ox.Short("Q")).
			Var("quoting-style", "quote the names in the style WORD: literal, locale, shell, shell-always, shell-escape, shell-escape-always, c or escape", ox.HookT, ox.Default(pick("quoting-style", styleWords, nil, func(v int) { o.quoting, o.quotingSet = style(v), true })), ox.Spec("WORD")).
			Bool("reverse", "reverse the order", ox.Short("r"), ox.Bind(&o.reverse)).
			Bool("recursive", "list each directory below, too", ox.Short("R"), ox.Bind(&o.recursive)).
			Bool("size", "show the space that each file takes, in blocks", ox.Short("s"), ox.Bind(&o.size)).
			Hook("S", "sort by size, the largest first", setSort(sortSize), ox.Short("S"), ox.ShortOnly()).
			Var("sort", "sort by WORD: none (-U), size (-S), time (-t), version (-v), extension (-X), name or width", ox.HookT, ox.Default(pick("sort", []string{"none", "size", "time", "version", "extension", "name", "width"}, nil, func(v int) {
				o.sort, o.sortSet = sortKind(v), true
			})), ox.Spec("WORD")).
			Var("time", "show and sort by the time WORD: atime (-u), ctime (-c), mtime or birth", ox.HookT, ox.Default(pick("time", []string{"atime", "access", "use", "ctime", "status", "mtime", "modification", "birth", "creation"},
				[]int{int(timeAccess), int(timeAccess), int(timeAccess), int(timeChange), int(timeChange), int(timeMod), int(timeMod), int(timeBirth), int(timeBirth)},
				func(v int) { o.time = timeKind(v) })), ox.Spec("WORD")).
			Var("time-style", "show the times of -l in the style TIME_STYLE: full-iso, long-iso, iso, locale or +FORMAT", ox.HookT, ox.Default(func(_ *ox.Context, s string) {
				o.timeStyle, o.timeStyleSet = s, true
			}), ox.Spec("TIME_STYLE")).
			Hook("t", "sort by time, the newest first", setSort(sortTime), ox.Short("t"), ox.ShortOnly()).
			Var("tabsize", "put the tab stops every COLS columns, or use no tabs for 0", ox.HookT, ox.Default(func(_ *ox.Context, s string) error {
				n, err := parseNumber(s)
				switch {
				case errors.Is(err, errRange):
					inv.Errorf("invalid tab size: %s: %s", inv.Quote(s), applet.ErrorText(syscall.EOVERFLOW))
					return &applet.Stop{Status: statusSerious}
				case err != nil || n > uint64(maxInt):
					inv.Errorf("invalid tab size: %s", inv.Quote(s))
					return &applet.Stop{Status: statusSerious}
				}
				o.tabsize, o.tabsizeSet = int(n), true
				return nil
			}), ox.Short("T"), ox.Spec("COLS")).
			Hook("u", "show and sort by the time of the last access", func(*ox.Context) { o.time = timeAccess }, ox.Short("u"), ox.ShortOnly()).
			Hook("U", "do not sort the entries", setSort(sortNone), ox.Short("U"), ox.ShortOnly()).
			Hook("v", "sort the numbers in the names as numbers", setSort(sortVersion), ox.Short("v"), ox.ShortOnly()).
			Var("width", "fill lines of COLS columns, or of any length for 0", ox.HookT, ox.Default(func(_ *ox.Context, s string) error {
				n, err := parseNumber(s)
				if err != nil && !errors.Is(err, errRange) {
					inv.Errorf("invalid line width: %s", inv.Quote(s))
					return &applet.Stop{Status: statusSerious}
				}
				o.width, o.widthSet = clampWidth(n, err), true
				return nil
			}), ox.Short("w"), ox.Spec("COLS")).
			Hook("x", "list the entries in rows, across and then down", setFormat(formatAcross), ox.Short("x"), ox.ShortOnly()).
			Hook("X", "sort by the extension of the names", setSort(sortExt), ox.Short("X"), ox.ShortOnly()).
			Bool("context", "show the security context of each file, which is ? in hail", ox.Short("Z"), ox.Bind(&o.context)).
			Hook("zero", "end each line with a NUL byte, not a newline", func(*ox.Context) {
				o.zero = true
				if o.format != formatLong {
					o.format = formatOne
				}
			}).
			Hook("1", "list one entry on each line", func(*ox.Context) {
				if o.format != formatLong {
					o.format = formatOne
				}
			}, ox.Short("1"), ox.ShortOnly()),
	}
}

// maxInt is the largest width and tab size.
const maxInt = int(^uint(0) >> 1)

// clampWidth returns the width n, or no limit for a width too large.
func clampWidth(n uint64, err error) int {
	if err != nil || n > uint64(maxInt) {
		return 0
	}
	return int(n)
}

// blockError writes the error of the bad block size arg.
func blockError(inv *applet.Invocation, err error, arg string) {
	switch {
	case errors.Is(err, blocks.ErrTooLarge):
		inv.Errorf("--block-size argument %s too large", inv.Quote(arg))
	case errors.Is(err, blocks.ErrSuffix):
		inv.Errorf("invalid suffix in --block-size argument %s", inv.Quote(arg))
	default:
		inv.Errorf("invalid --block-size argument %s", inv.Quote(arg))
	}
}

// errRange is the error of a number too large for parseNumber.
var errRange = errors.New("number too large")

// parseNumber reads s as strtoumax of C reads it with the base 0: blanks,
// an optional +, then a number in decimal, in octal after 0, in hex after
// 0x and in binary after 0b, and nothing after it.
func parseNumber(s string) (uint64, error) {
	s = strings.TrimLeft(s, " \t\n\v\f\r")
	s = strings.TrimPrefix(s, "+")
	base := uint64(10)
	switch {
	case len(s) > 2 && (s[:2] == "0x" || s[:2] == "0X") && hexDigit(s[2]) >= 0:
		base, s = 16, s[2:]
	case len(s) > 2 && (s[:2] == "0b" || s[:2] == "0B") && (s[2] == '0' || s[2] == '1'):
		base, s = 2, s[2:]
	case len(s) > 1 && s[0] == '0':
		base = 8
	}
	if s == "" {
		return 0, strconv.ErrSyntax
	}
	var n uint64
	over := false
	for i := 0; i < len(s); i++ {
		d := hexDigit(s[i])
		if d < 0 || uint64(d) >= base {
			return 0, strconv.ErrSyntax
		}
		if n > (^uint64(0)-uint64(d))/base {
			over = true
		}
		n = n*base + uint64(d)
	}
	if over {
		return 0, errRange
	}
	return n, nil
}

// run runs ls, dir or vdir.
func run(ctx context.Context, inv *applet.Invocation, m cmdName) applet.Result {
	o := &options{tabsize: 8, cmd: m}
	operands, res, ok := inv.Parse(spec(inv, o))
	if !ok {
		return res
	}
	tty := inv.IsTerminal(1)
	// The flags see no format before they set one, so -1 and --zero
	// change the long format of vdir.
	if o.format == formatNone {
		switch {
		case m == modeDir, m == modeLs && tty:
			o.format = formatColumns
		case m == modeVdir:
			o.format = formatLong
		default:
			o.format = formatOne
		}
	}
	if o.format != formatLong {
		o.dired = false
	}
	l := &lister{inv: inv, o: o, tty: tty}
	if ok, try := l.setup(); !ok {
		if try {
			return inv.Usage(statusSerious, "")
		}
		return applet.Exit(statusSerious)
	}
	return l.run(ctx, operands)
}

// setup reads the environment and finishes the options, after the flags.
// It returns false for ok after it wrote a serious error, and true for try
// when the line that points to --help follows the error.
func (l *lister) setup() (ok, try bool) {
	inv, o := l.inv, l.o
	needWidth := o.format == formatColumns || o.format == formatAcross || o.format == formatCommas
	// The width of a line.
	if o.color == whenAuto && !l.tty {
		o.color = whenNever
	}
	if !o.widthSet && (needWidth || o.color == whenAlways || o.color == whenAuto) {
		// The size of a terminal wins, and then ls does not read
		// COLUMNS.
		o.width = 80
		if ws, err := inv.TerminalSize(1); err == nil && ws.Cols > 0 {
			o.width = int(ws.Cols)
		} else if v := inv.Env.Get("COLUMNS"); v != "" {
			n, err := parseNumber(v)
			if err != nil && !errors.Is(err, errRange) {
				inv.Errorf("ignoring invalid width in environment variable COLUMNS: %s", inv.Quote(v))
			} else {
				o.width = clampWidth(n, err)
			}
		}
	}
	if !o.tabsizeSet && needWidth {
		if v, ok := inv.Env.Lookup("TABSIZE"); ok {
			n, err := parseNumber(v)
			if err != nil || n > uint64(maxInt) {
				inv.Errorf("ignoring invalid tab size in environment variable TABSIZE: %s", inv.Quote(v))
			} else {
				o.tabsize = int(n)
			}
		}
	}
	// The quoting.
	if !o.quotingSet {
		// A QUOTING_STYLE that is not valid, even empty, gives a warning
		// and the default style.
		envStyle := false
		if v, set := inv.Env.Lookup("QUOTING_STYLE"); set {
			if i := argmatch.Match(v, styleWords, nil); i >= 0 {
				o.quoting, envStyle = style(i), true
			} else {
				inv.Errorf("ignoring invalid value of environment variable QUOTING_STYLE: %s", inv.Quote(v))
			}
		}
		switch {
		case envStyle:
		case o.cmd != modeLs:
			o.quoting = styleEscape
		case l.tty:
			o.quoting = styleShellEscape
		default:
			o.quoting = styleLiteral
		}
	}
	if o.zero && !o.quotingSet {
		o.quoting = styleLiteral
	}
	l.q = quoter{Style: o.quoting, UTF8: inv.UTF8(), Space: true}
	switch {
	case o.qmarkSet:
		l.q.QMark = o.qmark
	case o.zero:
	case l.tty:
		l.q.QMark = true
	default:
		l.q.Newline = true
	}
	if l.q.QMark && (o.quoting != styleLiteral && o.quoting != styleShell && o.quoting != styleShellAlways) {
		l.q.QMark = false
	}
	l.align = (o.quoting == styleShell || o.quoting == styleShellEscape || o.quoting == styleCMaybe) &&
		(o.format == formatColumns || o.format == formatAcross || o.format == formatLong) &&
		(o.width > 0 || o.format == formatLong)
	// The indicator after the names.
	if o.indicator == indClassify && o.classify == whenAuto && !l.tty {
		o.indicator = indNone
	}
	if o.indicator == indClassify && o.classify == whenNever {
		o.indicator = indNone
	}
	// The links that ls follows.
	if o.deref == derefUnset {
		o.deref = derefDirArgs
		if o.immediate || o.indicator == indClassify || o.format == formatLong {
			o.deref = derefNever
		}
	}
	// The colors.
	if o.color != whenNever {
		v := inv.Env.Get("LS_COLORS")
		switch {
		case v != "":
			c, errs := newColors(v)
			for _, err := range errs {
				var pe *errPrefix
				if errors.As(err, &pe) {
					inv.Errorf("unrecognized prefix: %s", inv.Quote(pe.key))
				} else {
					inv.Errorf("%s", err)
				}
			}
			l.colors = c
		case inv.Env.Get("COLORTERM") != "" || colordb.TermColors(inv.Env.Get("TERM")):
			l.colors, _ = newColors("")
		}
	}
	if l.colors != nil {
		// The sequences of the colors take no columns, so tabs would
		// not land where ls counts them.
		o.tabsize = 0
	}
	if o.links == whenAuto && !l.tty {
		o.links = whenNever
	}
	// The sizes: LS_BLOCK_SIZE when it is set, even empty, and then
	// BLOCK_SIZE and BLOCKSIZE. The sizes of -l take the same unit when
	// LS_BLOCK_SIZE or BLOCK_SIZE is set, and are in bytes otherwise.
	l.blocks = blocks.Size{Block: 1024, Base: 1024}
	if _, ok := inv.Env.Lookup("POSIXLY_CORRECT"); ok {
		l.blocks.Block = 512
	}
	spec, lsSet := inv.Env.Lookup("LS_BLOCK_SIZE")
	_, bsSet := inv.Env.Lookup("BLOCK_SIZE")
	specSet := lsSet
	if !specSet {
		spec, specSet = inv.Env.Lookup("BLOCK_SIZE")
	}
	if !specSet {
		spec, specSet = inv.Env.Lookup("BLOCKSIZE")
	}
	if specSet {
		if sz, ok := blocks.ParseEnv(spec); ok {
			l.blocks = sz
		}
	}
	l.sizes = blocks.Size{Block: 1, Base: 1024}
	if lsSet || bsSet {
		l.sizes = l.blocks
	}
	switch {
	case o.blockSize != nil:
		l.blocks, l.sizes = *o.blockSize, *o.blockSize
	case o.kibi:
		l.blocks = blocks.Size{Block: 1024, Base: 1024}
	}
	// The times.
	if o.format == formatLong {
		style := o.timeStyle
		if !o.timeStyleSet {
			// An empty TIME_STYLE is an error, as an empty
			// --time-style is.
			var set bool
			if style, set = inv.Env.Lookup("TIME_STYLE"); !set {
				style = "locale"
			}
		}
		tf, ok, try := parseTimeStyle(inv, style, l.posixLocale())
		if !ok {
			return false, try
		}
		l.times = tf
	}
	if o.time != timeMod && !o.sortSet && o.format != formatLong {
		o.sort = sortTime
	}
	if !o.sortSet && o.sort == sortNone {
		o.sort = sortName
	}
	return true, false
}

// posixLocale reports whether the locale of the times is C or POSIX.
func (l *lister) posixLocale() bool {
	for _, name := range []string{"LC_ALL", "LC_TIME", "LANG"} {
		if v := l.inv.Env.Get(name); v != "" {
			return v == "C" || v == "POSIX"
		}
	}
	return true
}
