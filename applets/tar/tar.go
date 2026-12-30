// Package tar is the applet tar, which follows GNU tar 1.35 (D47, D51). It
// creates, lists, extracts and appends to archives in the formats gnu,
// oldgnu, ustar, posix and v7. It reads archives that gzip, bzip2 and lzop
// compressed, and writes archives that gzip or lzop compresses. It never writes
// outside the folder of the extraction: a member whose name holds ".."
// is skipped, a leading "/" is removed, and a symbolic link is made only
// at the end, as GNU tar does (D56).
//
// GNU tar runs an external program for each compression. The applet has
// gzip and lzop in Go, and bzip2 for reading only. It cannot write bzip2 or xz, and
// cannot read xz. GNU tar applies -C to the names that follow it. The
// applet applies it to every name. GNU tar walks a folder in the order of
// the file system, unless --sort=name is given. The applet always walks in
// the order of the names.
package tar

import (
	"bufio"
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/date"
	"github.com/xo/ox"
)

// Tar is the applet tar.
var Tar = &applet.Command{Name: "tar", Run: run}

// statusFail is the status of tar when it fails, and statusDiffer the
// status when files differ.
const statusFail = 2

// statusUsage is the status of tar after an option that it does not know.
const statusUsage = 64

// options holds what the flags of tar ask for.
type options struct {
	op              byte
	ops             int
	file            string
	dir             string
	verbose         int
	gzip, bzip2, xz bool
	lzop            bool
	auto            bool
	toStdout        bool
	preserve        bool
	strip           int
	excludes        []string
	excludeFrom     []string
	filesFrom       []string
	null            bool
	noRecursion     bool
	owner, group    string
	mtimeText       string
	numericOwner    bool
	// sameOwner gives each file the owner of the archive.
	sameOwner bool
	format    string
	// old says what tar does with a file in the place of a member, and
	// existing is the option that chose it.
	old       oldFiles
	existing  string
	touch     bool
	deref     bool
	absolute  bool
	stripText string
	blockText string
	blocking  int
	wildcards bool
	mtime     time.Time
	hasMtime  bool
	// interactive asks before each member, for -w.
	interactive bool
	// oldOwner is set for -o.
	oldOwner bool
}

// oldFiles is what an extraction does with a file in the place of a member.
type oldFiles int

const (
	// oldReplace removes the file before tar writes the member, the default.
	oldReplace oldFiles = iota
	// oldKeep keeps the file, and is an error.
	oldKeep
	// oldSkip keeps the file.
	oldSkip
	// oldOverwrite writes the member into the file.
	oldOverwrite
	// oldUnlink removes the file before tar looks at the member.
	oldUnlink
)

// tarrer holds the state of one run of tar.
type tarrer struct {
	ctx context.Context
	inv *applet.Invocation
	o   *options
	// buf takes the data of a file that goes into the archive.
	buf []byte
	// out takes the listing and the names of -v. It is the standard
	// error when the archive goes to the standard output.
	out *bufio.Writer
	// failed is true after an error that tar goes on after.
	failed bool
	// removed holds the prefixes that a message already named.
	removed map[string]bool
	// waiting holds the index of the symbolic link that waits for each place,
	// by the clean name of the member.
	waiting map[string]int
	// width is the width of the owner, the group and the size in a
	// long listing. It grows with the widest one so far.
	width int
	loc   *time.Location
	// names holds the operands, and found tells which of them matched a
	// member.
	names []string
	found []bool
	// ids holds the users and the groups that owners looked up.
	ids idCache
	// answers reads the answers to the questions of -w.
	answers *bufio.Reader
}

// opFlag returns a hook that selects the operation op.
func opFlag(o *options, op byte) func(*ox.Context) {
	return func(*ox.Context) {
		if o.op != op {
			o.ops++
		}
		o.op = op
	}
}

// envOptions reads the options of TAR_OPTIONS, before the command line and
// apart from it, as GNU tar does. It returns false with the result of a
// value that tar refuses.
func envOptions(inv *applet.Invocation, spec func() applet.Spec) (applet.Result, bool) {
	v, set := inv.Env.Lookup("TAR_OPTIONS")
	if !set {
		return applet.Result{}, true
	}
	words, err := applet.ShellWords(v)
	if err != nil {
		inv.Errorf("cannot split TAR_OPTIONS: %s", err)
		inv.Errorf("Error is not recoverable: exiting now")
		return applet.Exit(statusFail), false
	}
	if len(words) == 0 {
		return applet.Result{}, true
	}
	c := *inv
	c.Args = append([]string{inv.Name()}, words...)
	operands, res, ok := c.Parse(spec())
	switch {
	case !ok && res.Status != 0:
		inv.Errorf("error parsing TAR_OPTIONS")
		return applet.Exit(64), false
	case !ok:
		return res, false
	case len(operands) > 0:
		return c.Usage(statusFail, "non-option arguments in TAR_OPTIONS"), false
	}
	return applet.Result{}, true
}

// run runs tar.
func run(ctx context.Context, inv *applet.Invocation) applet.Result {
	o := &options{}
	if users := inv.Host.Users; users != nil {
		// GNU tar extracts the owners and the modes of the archive when
		// root runs it, unless a flag says otherwise.
		if ids, err := users.IDs(); err == nil && ids.EUID == 0 {
			o.preserve, o.sameOwner = true, true
		}
	}
	existing := func(name string, old oldFiles) func(*ox.Context) error {
		return func(*ox.Context) error {
			if o.existing != "" && o.old != old {
				inv.Usage(statusFail, "'--%s' cannot be used with '--%s'", name, o.existing)
				return &applet.Stop{Status: statusFail}
			}
			o.old, o.existing = old, name
			return nil
		}
	}
	args, bad := oldStyle(inv.Args)
	if bad != "" {
		inv.Errorf("Old option '%s' requires an argument.", bad)
		fmt.Fprintf(inv.Stderr, "Try '%s --help' or '%[1]s --usage' for more information.\n", inv.Applet)
		return applet.Exit(statusFail)
	}
	inv.Args = args
	spec := func() applet.Spec {
		return applet.Spec{
			Usage:    "store files in an archive, and list and extract them",
			Operands: "[FILE]...",
			Status:   statusUsage,
			Argp:     true,
			Flags: ox.Flags().
				Hook("catenate", "append the members of archives to an archive", opFlag(o, 'A'), ox.Short("A")).
				Hook("concatenate", "the same as --catenate", opFlag(o, 'A')).
				Hook("create", "create a new archive", opFlag(o, 'c'), ox.Short("c")).
				Hook("list", "list the members of an archive", opFlag(o, 't'), ox.Short("t")).
				Hook("append", "append files to the end of an archive", opFlag(o, 'r'), ox.Short("r")).
				Hook("update", "append only the files that are newer than their copy in the archive", opFlag(o, 'u'), ox.Short("u")).
				Hook("extract", "extract the members of an archive", opFlag(o, 'x'), ox.Short("x")).
				Hook("get", "the same as --extract", opFlag(o, 'x')).
				String("file", "use the archive ARCHIVE, or - for the standard input or output", ox.Short("f"), ox.Spec("ARCHIVE"), ox.Bind(&o.file)).
				String("directory", "change to the folder DIR first", ox.Short("C"), ox.Spec("DIR"), ox.Bind(&o.dir)).
				Hook("verbose", "list the members that tar handles, twice for a long listing", func(*ox.Context) { o.verbose++ }, ox.Short("v")).
				Bool("gzip", "compress the archive with gzip", ox.Short("z"), ox.Bind(&o.gzip)).
				Bool("gunzip", "the same as --gzip", ox.Bind(&o.gzip)).
				Bool("ungzip", "the same as --gzip", ox.Bind(&o.gzip)).
				Bool("bzip2", "compress the archive with bzip2", ox.Short("j"), ox.Bind(&o.bzip2)).
				Bool("xz", "compress the archive with xz", ox.Short("J"), ox.Bind(&o.xz)).
				Bool("lzop", "compress the archive with lzop", ox.Bind(&o.lzop)).
				Bool("auto-compress", "choose the compression from the suffix of the archive", ox.Short("a"), ox.Bind(&o.auto)).
				Bool("to-stdout", "extract the files to the standard output", ox.Short("O"), ox.Bind(&o.toStdout)).
				Bool("preserve-permissions", "extract the modes of the archive, without the umask", ox.Short("p"), ox.Bind(&o.preserve)).
				Bool("same-permissions", "the same as --preserve-permissions", ox.Bind(&o.preserve)).
				Hook("no-same-permissions", "apply the umask to the modes of the archive", func(*ox.Context) { o.preserve = false }).
				Bool("same-owner", "give the files the owners of the archive, the default for root", ox.Bind(&o.sameOwner)).
				Hook("no-same-owner", "extract the files as the user who runs tar", func(*ox.Context) { o.sameOwner = false }).
				String("strip-components", "remove NUMBER leading parts of each name on extraction", ox.Spec("NUMBER"), ox.Bind(&o.stripText)).
				Array("exclude", "leave out the files that match PATTERN", ox.Spec("PATTERN"), ox.Bind(&o.excludes)).
				Array("exclude-from", "leave out the files that match a pattern of FILE", ox.Short("X"), ox.Spec("FILE"), ox.Bind(&o.excludeFrom)).
				Array("files-from", "take the names of the files from FILE", ox.Short("T"), ox.Spec("FILE"), ox.Bind(&o.filesFrom)).
				Bool("null", "names of -T end with a NUL", ox.Bind(&o.null)).
				Hook("no-null", "names of -T end with a newline", func(*ox.Context) { o.null = false }).
				Bool("wildcards", "match the names of members with patterns", ox.Bind(&o.wildcards)).
				Hook("no-wildcards", "match the names of members exactly, the default", func(*ox.Context) { o.wildcards = false }).
				Bool("no-recursion", "do not descend into folders", ox.Bind(&o.noRecursion)).
				Hook("recursion", "descend into folders, the default", func(*ox.Context) { o.noRecursion = false }).
				String("owner", "store NAME, or NAME:UID, as the owner of each file", ox.Spec("NAME"), ox.Bind(&o.owner)).
				String("group", "store NAME, or NAME:GID, as the group of each file", ox.Spec("NAME"), ox.Bind(&o.group)).
				String("mtime", "store DATE as the time of each file", ox.Spec("DATE"), ox.Bind(&o.mtimeText)).
				Bool("numeric-owner", "use the numbers of the owner and the group, and not the names", ox.Bind(&o.numericOwner)).
				String("format", "write the archive in FORMAT: gnu, oldgnu, ustar, posix or v7", ox.Short("H"), ox.Spec("FORMAT"), ox.Bind(&o.format)).
				String("sort", "the order of the names in a folder: name, the only order", ox.Spec("ORDER")).
				Hook("keep-old-files", "do not replace a file that exists, and fail", existing("keep-old-files", oldKeep), ox.Short("k")).
				Hook("skip-old-files", "do not replace a file that exists", existing("skip-old-files", oldSkip)).
				Hook("overwrite", "write into a file that exists, and do not make a new one", existing("overwrite", oldOverwrite)).
				Hook("unlink-first", "remove a file that exists before the extraction of a member", existing("unlink-first", oldUnlink), ox.Short("U")).
				Bool("touch", "do not extract the times of the files", ox.Short("m"), ox.Bind(&o.touch)).
				Bool("interactive", "ask before each file", ox.Short("w"), ox.Bind(&o.interactive)).
				Bool("confirmation", "the same as --interactive", ox.Bind(&o.interactive)).
				Bool("seek", "the archive can be read from any place, which tar finds on its own", ox.Short("n")).
				Hook("old-owner", "extract the files as the user who runs tar, or create an archive in the format v7", func(*ox.Context) { o.oldOwner = true }, ox.Short("o"), ox.ShortOnly()).
				Bool("dereference", "store the files that symbolic links point to", ox.Short("h"), ox.Bind(&o.deref)).
				Bool("absolute-names", "keep a leading / in the names", ox.Short("P"), ox.Bind(&o.absolute)).
				String("blocking-factor", "write records of BLOCKS blocks of 512 bytes, 20 by default", ox.Short("b"), ox.Spec("BLOCKS"), ox.Bind(&o.blockText)),
		}
	}
	if res, ok := envOptions(inv, spec); !ok {
		return res
	}
	operands, res, ok := inv.Parse(spec())
	if !ok {
		return res
	}
	if o.ops > 1 {
		return inv.Usage(statusFail, "You may not specify more than one '-Acdtrux', '--delete' or  '--test-label' option")
	}
	if o.op == 0 {
		return inv.Usage(statusFail, "You must specify one of the '-Acdtrux', '--delete' or '--test-label' options")
	}
	t := &tarrer{ctx: ctx, inv: inv, o: o, removed: map[string]bool{}, waiting: map[string]int{}, width: 19}
	t.loc = inv.Zone()
	if o.oldOwner {
		if o.op == 'x' {
			o.sameOwner = false
		} else {
			o.format = formatV7
		}
	}
	if o.stripText != "" {
		n, err := strconv.Atoi(o.stripText)
		if err != nil || n < 0 {
			return inv.Usage(statusFail, "%s: Invalid number of elements", o.stripText)
		}
		o.strip = n
	}
	o.blocking = 20
	if o.blockText != "" {
		n, err := strconv.Atoi(o.blockText)
		if err != nil || n < 1 || n > 4096 {
			return inv.Usage(statusFail, "%s: Invalid blocking factor", o.blockText)
		}
		o.blocking = n
	}
	switch o.format {
	case "":
		o.format = formatGNU
	case formatGNU, formatOldGNU, formatUstar, formatPosix, formatV7:
	case "pax":
		o.format = formatPosix
	default:
		return inv.Usage(statusFail, "%s: Invalid archive format", o.format)
	}
	if o.file == "" {
		o.file = inv.Env.Get("TAPE")
		if o.file == "" {
			o.file = "-"
		}
	}
	if o.lzop && (o.gzip || o.bzip2 || o.xz) {
		return inv.Usage(statusFail, "Conflicting compression options")
	}
	if o.auto && o.file != "-" {
		switch {
		case hasSuffix(o.file, ".gz", ".tgz", ".taz"):
			o.gzip = true
		case hasSuffix(o.file, ".bz2", ".tbz", ".tbz2", ".tz2"):
			o.bzip2 = true
		case hasSuffix(o.file, ".xz", ".txz"):
			o.xz = true
		case hasSuffix(o.file, ".lzo"):
			o.lzop = true
		}
	}
	names, ok := t.readNames(operands)
	if !ok {
		return applet.Exit(statusFail)
	}
	t.names, t.found = names, make([]bool, len(names))
	if !t.readExcludes() {
		return applet.Exit(statusFail)
	}
	if o.mtimeText != "" && !t.parseMtime() {
		return t.end()
	}
	stdout := bufio.NewWriter(inv.Stdout)
	t.out = stdout
	if o.file == "-" && o.op != 't' && o.op != 'x' {
		t.out = bufio.NewWriter(inv.Stderr)
	}
	if o.op == 'x' && o.toStdout {
		t.out = bufio.NewWriter(inv.Stderr)
	}
	if o.interactive {
		if res, ok := t.openAnswers(); !ok {
			return res
		}
	}
	var st applet.Result
	switch o.op {
	case 'c':
		st = t.create()
	case 'r', 'u':
		st = t.appendTo()
	case 'A':
		st = t.catenate()
	default:
		st = t.read()
	}
	if err := t.out.Flush(); err != nil {
		return inv.WriteError(err)
	}
	return st
}

// openAnswers opens the input of the answers for -w: the standard input,
// or the terminal when the archive comes from the standard input.
func (t *tarrer) openAnswers() (applet.Result, bool) {
	t.answers = bufio.NewReader(t.inv.Stdin)
	if t.o.file != "-" || t.o.op != 'x' && t.o.op != 't' {
		return applet.Result{}, true
	}
	f, err := t.inv.Open("/dev/tty")
	if err != nil {
		return t.fatal("/dev/tty: Cannot open: %s", applet.ErrorText(err)), false
	}
	t.answers = bufio.NewReader(f)
	return applet.Result{}, true
}

// confirm asks whether to do what to the file name, for -w. An answer
// that starts with "y" is a yes. The end of the input is a no for each
// file that is left.
func (t *tarrer) confirm(what, name string) bool {
	if !t.o.interactive {
		return true
	}
	fmt.Fprintf(t.out, "%s %s?", what, t.inv.Quote(name))
	_ = t.out.Flush()
	line, err := t.answers.ReadString('\n')
	if err != nil {
		fmt.Fprintln(t.out)
		return false
	}
	return line[0] == 'y' || line[0] == 'Y'
}

// end ends a run: status 2 after an error, with the message of GNU tar.
func (t *tarrer) end() applet.Result {
	if t.out != nil {
		if err := t.out.Flush(); err != nil {
			return t.inv.WriteError(err)
		}
	}
	if t.failed {
		t.inv.Errorf("Exiting with failure status due to previous errors")
		return applet.Exit(statusFail)
	}
	return applet.Exit(0)
}

// fatal writes the message of an error that ends tar at once.
func (t *tarrer) fatal(format string, args ...any) applet.Result {
	if t.out != nil {
		_ = t.out.Flush()
	}
	t.inv.Errorf(format, args...)
	t.inv.Errorf("Error is not recoverable: exiting now")
	return applet.Exit(statusFail)
}

// warn writes the message of an error that tar goes on after.
func (t *tarrer) warn(format string, args ...any) {
	if t.out != nil {
		_ = t.out.Flush()
	}
	t.inv.Errorf(format, args...)
	t.failed = true
}

// esc returns the name s as GNU tar writes it, in the style escape. A name
// of an archive must not reach the terminal with an escape sequence, or
// with a newline that makes it look like two names.
func (t *tarrer) esc(s string) string {
	return t.inv.QuoteEscape(s)
}

// hasSuffix reports whether s ends with one of the suffixes.
func hasSuffix(s string, suffixes ...string) bool {
	for _, x := range suffixes {
		if strings.HasSuffix(s, x) {
			return true
		}
	}
	return false
}

// takesArg holds the letters of the old style that take an argument.
const takesArg = "fbCHTXgKLNV"

// oldStyle returns args with an old-style first argument, such as "cvf",
// written as flags: "-c -v -f", each with its argument from the words
// after it.
func oldStyle(args []string) ([]string, string) {
	if len(args) < 2 || args[1] == "" || args[1][0] == '-' {
		return args, ""
	}
	out := []string{args[0]}
	rest := args[2:]
	for _, c := range args[1] {
		out = append(out, "-"+string(c))
		if strings.ContainsRune(takesArg, c) {
			if len(rest) == 0 {
				return nil, string(c)
			}
			out = append(out, rest[0])
			rest = rest[1:]
		}
	}
	return append(out, rest...), ""
}

// parseMtime reads the date of --mtime. With -v, it says how it read a
// date that it wrote in another way.
func (t *tarrer) parseMtime() bool {
	s := t.o.mtimeText
	tm, err := date.Parse(s, t.inv.Now(), t.loc, nil)
	if err != nil {
		t.warn("Substituting -9223372036854775807 for unknown date format %s", t.inv.QuoteAlways(s))
		t.failed = false
		tm = time.Unix(-9223372036854775807, 0)
	} else if t.o.verbose > 0 {
		text := tm.In(t.loc).Format("2006-01-02 15:04:05")
		if ns := tm.Nanosecond(); ns != 0 {
			text += "." + strings.TrimRight(strconv.Itoa(1e9 + ns)[1:], "0")
		}
		if text != s {
			t.inv.Errorf("Option --mtime: Treating date %s as %s", t.inv.QuoteAlways(s), text)
		}
	}
	t.o.mtime, t.o.hasMtime = tm, true
	return true
}
