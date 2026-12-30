// Package xz holds the applets xz, lzma, unxz, xzcat, unlzma and lzcat,
// which follow xz of XZ Utils 5.8.5 (D47, D51, W121, W156). They read the
// .xz, .lzma and .lz formats, and write the .xz and .lzma formats. The
// module github.com/ulikunitz/xz codes the LZMA and LZMA2 data, and the
// applets read and write the containers, so that each fault gives the
// message of xz.
//
// The compressed bytes differ from those of xz, which D63 allows: xz reads
// them, and the applets read what xz writes. A level from -0 to -9 sets the
// size of the dictionary of its preset, and -e, the chains of filters and
// --block-list are taken and change nothing. The raw format reads and
// writes LZMA2 with the dictionary of the preset, and refuses a chain of
// filters. The filters of the .xz format that the applets read are LZMA2
// and delta. A file with a filter for executables, such as --x86, gives
// "Unsupported options".
//
// The command line and the messages follow the source of xz, which is
// under the BSD Zero Clause License.
package xz

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/internal/numeric"
	"github.com/xo/ox"
)

// The applets.
var (
	// Unxz is the applet unxz, which is xz -d.
	Unxz = &applet.Command{Name: "unxz", Run: run}
	// Xzcat is the applet xzcat, which is xz -dc.
	Xzcat = &applet.Command{Name: "xzcat", Run: run}
	// Unlzma is the applet unlzma, which is xz -d --format=lzma.
	Unlzma = &applet.Command{Name: "unlzma", Run: run}
	// Lzcat is the applet lzcat, which is xz -dc --format=lzma.
	Lzcat = &applet.Command{Name: "lzcat", Run: run}
	// Xz is the applet xz, which compresses by default.
	Xz = &applet.Command{Name: "xz", Run: run}
	// Lzma is the applet lzma, which is xz --format=lzma.
	Lzma = &applet.Command{Name: "lzma", Run: run}
)

// mode is the operation of xz.
type mode int

// The operations.
const (
	modeCompress mode = iota
	modeDecompress
	modeTest
	modeList
)

// format is a file format.
type format int

// The formats.
const (
	formatAuto format = iota
	formatXZ
	formatLZMA
	formatLzip
	formatRaw
)

// The levels of verbosity of xz.
const (
	vSilent = iota
	vError
	vWarning
	vVerbose
	vDebug
)

// The exit statuses of xz.
const (
	exitError   = 1
	exitWarning = 2
)

// options holds what the flags ask for.
type options struct {
	mode                                            mode
	format                                          format
	stdout, keep, force, single, ignoreCheck, robot bool
	noWarn                                          bool
	suffix                                          string
	// files is the name of the file of --files or --files0, "-" for the
	// standard input, and filesDelim ends each name in it.
	files      string
	filesSet   bool
	filesDelim byte
	// unsupported is a flag that the applet does not do.
	unsupported string
	// preset is the level, from 0 to 9, check the ID of the check of a
	// new .xz file, and blockSize the size of the input of each block,
	// or 0 for one block.
	preset    int
	check     int
	blockSize uint64
	// filters is true when a chain of filters was given, and blockList
	// when --block-list was.
	filters, blockList bool
}

// xzer runs one invocation.
type xzer struct {
	inv *applet.Invocation
	// numbers holds the signs of the locale of numbers, or nil before the
	// first use.
	numbers   *numeric.Locale
	o         options
	verbosity int
	status    int
	out       *bufio.Writer
	// filesTotal is the number of names, or 0 for --files, and filesPos
	// the place of the current one.
	filesTotal, filesPos int
	// totals sums the files of --list, headingDone is set when the
	// heading of --list was written, and namePrinted when a name of a
	// file was.
	totals                   listTotals
	headingDone, namePrinted bool
	// killed is set when a write to the standard output found a pipe
	// without a reader, and outFailed when another error of a write to
	// it was reported.
	killed, outFailed bool
	// operands holds the operands of the command line.
	operands []string
}

// fatal is an error that ends xz with the status 1, after its message.
type fatal struct{}

func (fatal) Error() string {
	return "fatal"
}

// run runs one of the applets.
func run(ctx context.Context, inv *applet.Invocation) applet.Result {
	x := &xzer{inv: inv, verbosity: vWarning, out: bufio.NewWriterSize(inv.Stdout, 64<<10)}
	x.o.preset, x.o.check = 6, checkCRC64
	name := inv.ShortName()
	switch {
	case strings.Contains(name, "xzcat"):
		x.o.mode, x.o.stdout = modeDecompress, true
	case strings.Contains(name, "unxz"):
		x.o.mode = modeDecompress
	case strings.Contains(name, "lzcat"):
		x.o.format, x.o.mode, x.o.stdout = formatLZMA, modeDecompress, true
	case strings.Contains(name, "unlzma"):
		x.o.format, x.o.mode = formatLZMA, modeDecompress
	case strings.Contains(name, "lzma"):
		x.o.format = formatLZMA
	}
	for _, v := range []string{"XZ_DEFAULTS", "XZ_OPT"} {
		env, ok := inv.Env.Lookup(v)
		if !ok {
			continue
		}
		if res, ok := x.parse(append([]string{inv.Name()}, strings.FieldsFunc(env, isSpace)...)); !ok {
			return res
		}
	}
	res, ok := x.parse(inv.Args)
	if !ok {
		return res
	}
	operands := x.operands
	if err := x.check(operands); err != nil {
		return x.end(exitError)
	}
	if x.o.filesSet {
		x.filesTotal = 0
	} else {
		x.filesTotal = max(len(operands), 1)
	}
	if len(operands) == 0 && !x.o.filesSet {
		operands = []string{"-"}
	}
	compress := x.o.mode == modeCompress
	if compress && (x.o.stdout || len(operands) == 1 && operands[0] == "-") && x.inv.IsTerminal(1) {
		x.errorf("Compressed data cannot be written to a terminal")
		x.message(vWarning, "Try '%s --help' for more information.", inv.Name())
		return x.end(exitError)
	}
	for _, name := range operands {
		if ctx.Err() != nil || x.killed {
			break
		}
		if name == "-" {
			switch {
			case compress && x.inv.IsTerminal(1):
				x.errorf("Compressed data cannot be written to a terminal")
				continue
			case !compress && x.inv.IsTerminal(0):
				x.errorf("Compressed data cannot be read from a terminal")
				continue
			}
			if x.o.files == "-" {
				x.errorf("Cannot read data from standard input when reading filenames from standard input")
				continue
			}
			name = stdinName
		}
		x.file(ctx, name)
	}
	if x.o.filesSet && !x.killed {
		x.names(ctx)
	}
	if x.o.mode == modeList {
		x.listTotals()
	}
	if ctx.Err() != nil {
		_ = x.out.Flush()
		return applet.Canceled(ctx)
	}
	status := x.status
	if status == exitWarning && x.o.noWarn {
		status = 0
	}
	return x.end(status)
}

// stdinName and stdoutName name the standard input and output in the
// messages.
const (
	stdinName  = "(stdin)"
	stdoutName = "(stdout)"
)

// end flushes the standard output and returns the status status.
func (x *xzer) end(status int) applet.Result {
	if x.killed {
		return applet.Killed(applet.SIGPIPE)
	}
	if err := x.out.Flush(); err != nil && !x.outFailed {
		return x.inv.WriteError(err)
	}
	return applet.Exit(status)
}

// isSpace reports whether r is a space for isspace of the C locale.
func isSpace(r rune) bool {
	return r == ' ' || r >= '\t' && r <= '\r'
}

// check makes the checks of args_parse and main of xz after the flags. It
// returns fatal after its message.
func (x *xzer) check(operands []string) error {
	o := &x.o
	switch {
	case o.unsupported != "":
		x.errorf("%s", o.unsupported)
		return fatal{}
	case o.mode == modeCompress && o.format == formatLzip:
		x.errorf("Compression of lzip files (.lz) is not supported")
		return fatal{}
	}
	if o.stdout || o.mode == modeTest {
		o.keep, o.stdout = true, true
	}
	if o.mode == modeCompress && o.format == formatAuto {
		o.format = formatXZ
	}
	if o.blockList && (o.mode != modeCompress || o.format != formatXZ) {
		x.message(vWarning, "--block-list is ignored unless compressing to the .xz format")
	}
	if o.format == formatRaw && o.suffix == "" && !o.stdout && (o.mode == modeCompress || o.mode == modeDecompress) {
		bad := o.filesSet
		for _, name := range operands {
			bad = bad || name != "-"
		}
		if bad {
			x.errorf("With --format=raw, --suffix=.SUF is required unless writing to stdout")
			return fatal{}
		}
	}
	if o.mode == modeCompress || o.format == formatRaw && o.mode != modeList {
		if o.format == formatRaw && o.filters {
			x.errorf("A chain of filters with --format=raw is not supported by this applet")
			return fatal{}
		}
		if o.format == formatRaw {
			x.message(vWarning, "Using a preset in raw mode is discouraged.")
			x.message(vWarning, "The exact options of the presets may vary between software versions.")
		}
	}
	switch {
	case o.mode != modeList && o.robot:
		x.errorf("Compression and decompression with --robot are not supported yet.")
		return fatal{}
	case o.mode == modeList && o.format != formatXZ && o.format != formatAuto:
		x.errorf("--list works only on .xz files (--format=xz or --format=auto)")
		if o.format == formatLZMA {
			x.errorf("Try 'lzmainfo' with .lzma files.")
		}
		return fatal{}
	case o.mode == modeList && x.verbosity >= vDebug:
		x.errorf("--list with -vv is not supported by this applet")
		return fatal{}
	}
	if o.mode == modeList {
		o.force, o.stdout = true, false
	}
	return nil
}

// parse reads the flags in args, after args[0]. It returns false with the
// result to return when xz must end.
func (x *xzer) parse(args []string) (applet.Result, bool) {
	inv := x.inv
	o := &x.o
	set := func(f func()) func(*ox.Context) {
		return func(*ox.Context) { f() }
	}
	stop := func() error {
		return &applet.Stop{Status: exitError}
	}
	value := func(f func(string) error) ox.Option {
		return ox.Default(func(_ *ox.Context, s string) error { return f(s) })
	}
	uint64Flag := func(name string, lo, hi uint64, v *uint64) func(string) error {
		return func(s string) error {
			n, err := x.uint64(name, s, lo, hi)
			if err != nil {
				return stop()
			}
			if v != nil {
				*v = n
			}
			return nil
		}
	}
	memlimit := func(name string) func(string) error {
		return func(s string) error {
			var err error
			if p, ok := strings.CutSuffix(s, "%"); ok {
				_, err = x.uint64(name+"%", p, 1, 100)
			} else {
				_, err = x.uint64(name, s, 0, 1<<64-1)
			}
			if err != nil {
				return stop()
			}
			return nil
		}
	}
	files := func(delim byte) func(*ox.Context, string) error {
		return func(_ *ox.Context, s string) error {
			if o.filesSet {
				x.errorf("Only one file can be specified with '--files' or '--files0'.")
				return stop()
			}
			if s == "" {
				s = "-"
			} else {
				// xz opens the file as it reads the flag.
				f, err := inv.Open(s)
				if err != nil {
					x.errorf("%s: %s", x.mask(s), errText(err))
					return stop()
				}
				_ = f.Close()
			}
			o.files, o.filesSet, o.filesDelim = s, true, delim
			return nil
		}
	}
	unsupported := func(flag string) func(*ox.Context) {
		return func(*ox.Context) {
			if o.unsupported == "" {
				o.unsupported = flag + " is not supported by this applet"
			}
		}
	}
	filter := func(*ox.Context, string) error {
		o.filters = true
		return nil
	}
	preset := func(n int) func(*ox.Context) {
		return func(*ox.Context) { o.preset = n }
	}
	var longHelp bool
	var stderr bytes.Buffer
	pinv := *inv
	pinv.Args = args
	pinv.Stderr = &stderr
	fs := ox.Flags().
		Hook("compress", "compress", set(func() { o.mode = modeCompress }), ox.Short("z")).
		Hook("decompress", "decompress", set(func() { o.mode = modeDecompress }), ox.Short("d")).
		Hook("uncompress", "decompress", set(func() { o.mode = modeDecompress })).
		Hook("test", "test the integrity of compressed files", set(func() { o.mode = modeTest }), ox.Short("t")).
		Hook("list", "list what .xz files hold", set(func() { o.mode = modeList }), ox.Short("l")).
		Hook("keep", "keep the input files", set(func() { o.keep = true }), ox.Short("k")).
		Hook("force", "overwrite output files, follow links, and copy data in an unknown format with -c", set(func() { o.force = true }), ox.Short("f")).
		Hook("stdout", "write to the standard output and keep the input files", set(func() { o.stdout = true }), ox.Short("c")).
		Hook("to-stdout", "same as --stdout", set(func() { o.stdout = true })).
		Hook("no-sync", "ignored: the applet does not sync output files", set(func() {})).
		Hook("single-stream", "decompress only the first stream, and ignore the rest of the input", set(func() {
			o.single, o.keep = true, true
		})).
		Hook("no-sparse", "ignored: the applet makes no sparse files", set(func() {})).
		Var("suffix", "take .SUF as the suffix of compressed files", ox.HookT, ox.Short("S"), ox.Spec(".SUF"), value(func(s string) error {
			if s == "" || strings.Contains(s, "/") {
				x.errorf("%s: Invalid filename suffix", x.mask(s))
				return stop()
			}
			o.suffix = s
			return nil
		})).
		Var("files", "read the names of the files from FILE, or from the standard input, one on each line", ox.HookT,
			ox.OptionalValue("FILE"), ox.Default(files('\n'))).
		Var("files0", "as --files, with names that end with a NUL", ox.HookT, ox.OptionalValue("FILE"), ox.Default(files(0))).
		Var("format", "the format FORMAT: auto, xz, lzma, alone, lzip or raw", ox.HookT, ox.Short("F"), ox.Spec("FORMAT"),
			value(func(s string) error {
				f, ok := map[string]format{"auto": formatAuto, "xz": formatXZ, "lzma": formatLZMA, "alone": formatLZMA,
					"lzip": formatLzip, "raw": formatRaw}[s]
				if !ok {
					x.errorf("%s: Unknown file format type", x.mask(s))
					return stop()
				}
				o.format = f
				return nil
			})).
		Var("check", "the check of new files: none, crc32, crc64 or sha256", ox.HookT, ox.Short("C"), ox.Spec("NAME"),
			value(func(s string) error {
				id, ok := map[string]int{"none": checkNone, "crc32": checkCRC32, "crc64": checkCRC64, "sha256": checkSHA256}[s]
				if !ok {
					x.errorf("%s: Unsupported integrity check type", x.mask(s))
					return stop()
				}
				o.check = id
				return nil
			})).
		Hook("ignore-check", "do not verify the check of each block", set(func() { o.ignoreCheck = true })).
		Var("block-size", "start a new block of .xz after each SIZE bytes of input", ox.HookT, ox.Spec("SIZE"), value(uint64Flag("block-size", 0, 1<<63-1, &o.blockSize))).
		Var("block-list", "taken, and the blocks follow --block-size", ox.HookT, ox.Spec("BLOCKS"), value(func(string) error {
			o.blockList = true
			return nil
		})).
		Var("memlimit-compress", "taken and not applied", ox.HookT, ox.Spec("LIMIT"), value(memlimit("memlimit-compress"))).
		Var("memlimit-decompress", "taken and not applied", ox.HookT, ox.Spec("LIMIT"), value(memlimit("memlimit-decompress"))).
		Var("memlimit-mt-decompress", "taken and not applied", ox.HookT, ox.Spec("LIMIT"), value(memlimit("memlimit-mt-decompress"))).
		Var("memlimit", "taken and not applied", ox.HookT, ox.Short("M"), ox.Spec("LIMIT"), value(memlimit("memlimit"))).
		Var("memory", "same as --memlimit", ox.HookT, ox.Spec("LIMIT"), value(memlimit("memlimit"))).
		Hook("no-adjust", "taken and not applied", set(func() {})).
		Var("threads", "taken: the applet codes with one thread", ox.HookT, ox.Short("T"), ox.Spec("NUM"), value(func(s string) error {
			if _, err := x.uint64("threads", strings.TrimPrefix(s, "+"), 0, 16384); err != nil {
				return stop()
			}
			return nil
		})).
		Var("flush-timeout", "taken and not applied", ox.HookT, ox.Spec("NUM"), value(uint64Flag("flush-timeout", 0, 1<<64-1, nil))).
		Hook("extreme", "taken: the level alone sets the dictionary", set(func() {}), ox.Short("e")).
		Hook("fast", "the level 0", preset(0)).
		Hook("best", "the level 9", preset(9))
	for d := 0; d <= 9; d++ {
		fs = fs.Hook(strconv.Itoa(d), "the level, which sets the size of the dictionary", preset(d), ox.Short(strconv.Itoa(d)), ox.ShortOnly())
	}
	for _, f := range []string{"filters", "filters1", "filters2", "filters3", "filters4", "filters5", "filters6",
		"filters7", "filters8", "filters9"} {
		fs = fs.Var(f, "taken, and the applet uses LZMA2 alone", ox.HookT, ox.Spec("FILTERS"), ox.Default(filter))
	}
	fs = fs.Hook("filters-help", "not supported by this applet", unsupported("--filters-help"))
	for _, f := range []string{"lzma1", "lzma2", "x86", "powerpc", "ia64", "arm", "armthumb", "arm64", "sparc", "riscv", "delta"} {
		fs = fs.Var(f, "taken, and the applet uses LZMA2 or LZMA1 alone", ox.HookT, ox.OptionalValue("OPTS"), ox.Default(filter))
	}
	fs = fs.
		Hook("quiet", "show fewer messages; twice, show no errors", set(func() { x.verbosity = max(x.verbosity-1, vSilent) }), ox.Short("q")).
		Hook("verbose", "show the sizes of each file", set(func() { x.verbosity = min(x.verbosity+1, vDebug) }), ox.Short("v")).
		Hook("no-warn", "do not let warnings change the exit status", set(func() { o.noWarn = true }), ox.Short("Q")).
		Hook("robot", "messages for programs, only with --list", set(func() { o.robot = true })).
		Hook("info-memory", "not supported by this applet", unsupported("--info-memory")).
		Hook("long-help", "show this help and exit", func(*ox.Context) error {
			longHelp = true
			return &applet.Stop{}
		}, ox.Short("H"))
	// Parse adds --help and --version to fs, so -H parses again with a copy
	// of the flags from before.
	own := slices.Clone(fs.Flags)
	operands, res, ok := pinv.Parse(applet.Spec{
		Usage:        "compress or decompress .xz and .lzma files, and decompress .lz files",
		Operands:     "[FILE]...",
		HelpShort:    "h",
		VersionShort: "V",
		Flags:        fs,
		LongOptions: []string{"compress", "decompress", "uncompress", "test", "list", "keep", "force", "stdout",
			"to-stdout", "no-sync", "single-stream", "no-sparse", "suffix", "files", "files0", "format", "check",
			"ignore-check", "block-size", "block-list", "memlimit-compress", "memlimit-decompress",
			"memlimit-mt-decompress", "memlimit", "memory", "no-adjust", "threads", "flush-timeout", "extreme",
			"fast", "best", "filters", "filters1", "filters2", "filters3", "filters4", "filters5", "filters6",
			"filters7", "filters8", "filters9", "filters-help", "lzma1", "lzma2", "x86", "powerpc", "ia64", "arm",
			"armthumb", "arm64", "sparc", "riscv", "delta", "quiet", "verbose", "no-warn", "robot", "info-memory",
			"help", "long-help", "version"},
	})
	if longHelp {
		pinv.Args = []string{args[0], "--help"}
		pinv.Stderr = inv.Stderr
		_, res, _ = pinv.Parse(applet.Spec{
			Usage: "compress or decompress .xz and .lzma files, and decompress .lz files", Operands: "[FILE]...",
			HelpShort: "h", VersionShort: "V", Flags: &ox.FlagSet{Flags: own},
		})
		return res, false
	}
	// xz writes "Try ... --help" as a warning, after the name of the
	// program.
	text := stderr.String()
	if i := strings.Index(text, "Try '"); i >= 0 {
		try := ""
		if x.verbosity >= vWarning {
			try = inv.Name() + ": " + text[i:]
		}
		text = text[:i] + try
	}
	_, _ = io.WriteString(inv.Stderr, text)
	if !ok {
		return res, false
	}
	x.operands = operands
	return applet.Result{}, true
}

// uint64 reads the value s of the option name as str_to_uint64 of xz
// does: digits, "max", and a suffix of KiB, MiB or GiB.
func (x *xzer) uint64(name, s string, lo, hi uint64) (uint64, error) {
	s = strings.TrimLeft(s, " \t")
	if s == "max" {
		return hi, nil
	}
	if s == "" || s[0] < '0' || s[0] > '9' {
		x.errorf("%s: Value is not a non-negative decimal integer", x.mask(s))
		return 0, fatal{}
	}
	rangeErr := func() (uint64, error) {
		x.errorf("Value of the option '%s' must be in the range [%d, %d]", name, lo, hi)
		return 0, fatal{}
	}
	var v uint64
	i := 0
	for ; i < len(s) && s[i] >= '0' && s[i] <= '9'; i++ {
		d := uint64(s[i] - '0')
		if v > (1<<64-1-d)/10 {
			return rangeErr()
		}
		v = v*10 + d
	}
	if rest := s[i:]; rest != "" {
		var mul uint64
		switch rest[0] {
		case 'k', 'K':
			mul = 1 << 10
		case 'm', 'M':
			mul = 1 << 20
		case 'g', 'G':
			mul = 1 << 30
		}
		switch rest[1:] {
		case "", "i", "iB", "B":
		default:
			mul = 0
		}
		if mul == 0 {
			x.message(vError, "%s: Invalid multiplier suffix", x.mask(rest))
			x.errorf("Valid suffixes are 'KiB' (2^10), 'MiB' (2^20), and 'GiB' (2^30).")
			return 0, fatal{}
		}
		if v > (1<<64-1)/mul {
			return rangeErr()
		}
		v *= mul
	}
	if v < lo || v > hi {
		return rangeErr()
	}
	return v, nil
}

// message writes the message of the level v, after the name of the
// program, when the verbosity shows it.
func (x *xzer) message(v int, format string, args ...any) {
	if v <= x.verbosity {
		_, _ = fmt.Fprintf(x.inv.Stderr, "%s: %s\n", x.inv.Name(), fmt.Sprintf(format, args...))
	}
}

// errorf writes an error and sets the status 1.
func (x *xzer) errorf(format string, args ...any) {
	x.message(vError, format, args...)
	x.status = exitError
}

// warnf writes a warning and sets the status 2, unless the status is 1.
func (x *xzer) warnf(format string, args ...any) {
	x.message(vWarning, format, args...)
	if x.status == 0 {
		x.status = exitWarning
	}
}

// mask returns s with each character that does not print as "?", as
// tuklib_mask_nonprint does.
func (x *xzer) mask(s string) string {
	isUTF8 := x.inv.UTF8()
	var b strings.Builder
	for len(s) > 0 {
		r, n, ok := decode(s, isUTF8)
		if ok && printable(r) {
			b.WriteString(s[:n])
		} else {
			b.WriteByte('?')
		}
		s = s[n:]
	}
	return b.String()
}
