package zstd

import (
	"fmt"
	"math"
	"slices"
	"strings"
)

// This file reads the command line and the environment. zstd reads its
// flags by hand, among the files, and so does the applet.

// The faults of a number and of a value.
const (
	overflowText   = "error: numeric value overflows 32-bit unsigned int \n"
	intText        = "error: numeric value overflows 32-bit int \n"
	sizeText       = "error: numeric value overflows size_t \n"
	numberText     = "error: only numeric values with optional suffixes K, KB, KiB, M, MB, MiB, G, GB, GiB are allowed \n"
	noValueText    = "error: missing command argument \n"
	flagValueText  = "error: command cannot be separated from its argument by another command \n"
	emptyFolderMsg = "error: output dir cannot be empty string (did you mean to pass '.' instead?)\n"
)

// operation is what zstd does.
type operation int

// The operations.
const (
	opCompress operation = iota
	opDecompress
	opTest
	opList
	opBench
	opTrain
)

// format is the format that zstd writes.
type format int

// The formats.
const (
	formatZstd format = iota
	formatGzip
	formatXZ
	formatLZMA
	formatLZ4
)

// The bounds of the level, and the levels that no flag names.
const (
	levelDefault = 3
	levelPatch   = 12
	levelMax     = 19
	levelUltra   = 22
	levelMin     = -(128 << 10)
)

// threadsUnset is the number of threads before a flag gives one.
const threadsUnset = -1

// options holds the flags.
type options struct {
	op      operation
	format  format
	suffix  string
	level   int
	ultra   bool
	threads int64
	single  bool
	// warnThreads is true after a flag for a number of threads that is not 1.
	warnThreads bool
	// adapt keeps the level between adaptMin and adaptMax.
	adapt              bool
	adaptMin, adaptMax int
	rsyncable          bool
	jobSize            uint64
	// window is the logarithm of the window, or 0, and strategy is the
	// strategy, or 0.
	window, strategy uint32
	// bounded holds each value that the library of zstd compares with its
	// bounds.
	bounded []bound
	dict    string
	hasDict bool
	// patch makes dict the old version of the file, as --patch-from does.
	patch      bool
	memory     uint64
	streamSize uint64
	noSum      bool
	noSize     bool
	noDictID   bool
	force      bool
	// forceStdin and forceStdout allow a terminal.
	forceStdin, forceStdout bool
	followLinks             bool
	blockDevices            bool
	// pass copies data of another format as it is. It counts when passSet
	// is true.
	pass, passSet bool
	remove        bool
	exclude       bool
	recursive     bool
	pause         bool
	progress      bool
	noProgress    bool
	// unsupported is the first flag for work that the applet does not do.
	unsupported string
	out         string
	hasOut      bool
	flat        string
	mirror      string
	lists       []string
}

// bound is a value with its bounds. The value 0 asks for the default.
type bound struct {
	value, low, high uint64
}

// number reads the number at the start of s, with a suffix such as K, KB or
// KiB, and returns the rest of s. No number is 0. ok is false when the
// number is above limit.
func number(s string, limit uint64) (v uint64, rest string, ok bool) {
	for s != "" && s[0] >= '0' && s[0] <= '9' {
		d := uint64(s[0] - '0')
		if v > (limit-d)/10 {
			return 0, s, false
		}
		v = v*10 + d
		s = s[1:]
	}
	if s == "" {
		return v, s, true
	}
	i := strings.IndexByte("KMG", s[0])
	if i < 0 {
		return v, s, true
	}
	shift := 10 * (i + 1)
	if v > limit>>shift {
		return 0, s, false
	}
	s = strings.TrimPrefix(s[1:], "i")
	s = strings.TrimPrefix(s, "B")
	return v << shift, s, true
}

// digits reports whether s starts with a digit.
func digits(s string) bool {
	return s != "" && s[0] >= '0' && s[0] <= '9'
}

// ignore reports that a variable of the environment has no good value.
func (p *prog) ignore(name, value, reason string) {
	p.log(showNormal, "Ignore environment variable setting %s=%s: %s \n", name, value, reason)
}

// levelEnv returns the level that ZSTD_CLEVEL gives, or the default.
func (p *prog) levelEnv() int {
	const name = "ZSTD_CLEVEL"
	s, ok := p.inv.Env.Lookup(name)
	if !ok {
		return levelDefault
	}
	v, negative := strings.CutPrefix(s, "-")
	if !negative {
		v = strings.TrimPrefix(v, "+")
	}
	if digits(v) {
		n, rest, ok := number(v, math.MaxUint32)
		if !ok {
			p.ignore(name, s, "numeric value too large")
			return levelDefault
		}
		if rest == "" {
			if negative {
				return -int(int32(uint32(n)))
			}
			return int(int32(uint32(n)))
		}
	}
	p.ignore(name, s, "not a valid integer value")
	return levelDefault
}

// threadsEnv returns the number of threads that ZSTD_NBTHREADS gives, or
// other.
func (p *prog) threadsEnv(other int64) int64 {
	const name = "ZSTD_NBTHREADS"
	s, ok := p.inv.Env.Lookup(name)
	if !ok {
		return other
	}
	if digits(s) {
		n, rest, ok := number(s, math.MaxUint32)
		if !ok {
			p.ignore(name, s, "numeric value too large")
			return other
		}
		if rest == "" {
			return int64(n)
		}
	}
	p.ignore(name, s, "not a valid unsigned value")
	return other
}

// parser reads the arguments of one command line.
type parser struct {
	*prog
	args []string
	i    int
}

// parse reads the arguments args.
func (p *prog) parse(args []string) error {
	q := &parser{prog: p, args: args}
	flags := true
	for ; q.i < len(args); q.i++ {
		a := args[q.i]
		var err error
		switch {
		case !flags:
			p.files = append(p.files, a)
		case a == "-":
			p.files = append(p.files, stdinName)
		case a == "--":
			flags = false
		case strings.HasPrefix(a, "--"):
			err = q.long(a)
		case strings.HasPrefix(a, "-"):
			err = q.short(a[1:])
		default:
			p.files = append(p.files, a)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// message writes text, and ends the run with the status 1.
func (p *prog) message(text string) error {
	p.log(showErrors, "%s", text)
	return &stop{1}
}

// field returns the value of a flag. rest is what follows the name of the
// flag in the same word: a value after "=", or anything else, which zstd
// leaves out to take the next word.
func (q *parser) field(rest string) (string, error) {
	if v, ok := strings.CutPrefix(rest, "="); ok {
		return v, nil
	}
	q.i++
	if q.i >= len(q.args) {
		return "", q.message(noValueText)
	}
	v := q.args[q.i]
	if strings.HasPrefix(v, "-") {
		return "", q.message(flagValueText)
	}
	return v, nil
}

// shortField returns the value of a short flag. more holds the short flags
// after it in the same word. They count when the value is the next word.
func (q *parser) shortField(s string) (v, more string, err error) {
	v, err = q.field(s)
	if strings.HasPrefix(s, "=") {
		s = ""
	}
	return v, s, err
}

// size reads the value of a flag as a number up to limit. text is the
// message for a number above it.
func (q *parser) size(rest string, limit uint64, text string) (uint64, error) {
	s, err := q.field(rest)
	if err != nil {
		return 0, err
	}
	n, rest, ok := number(s, limit)
	switch {
	case !ok:
		return 0, q.message(text)
	case rest != "":
		return 0, q.message(numberText)
	}
	return n, nil
}

// count reads a number at the start of s, and returns the rest.
func (q *parser) count(s string) (uint64, string, error) {
	n, rest, ok := number(s, math.MaxUint32)
	if !ok {
		return 0, "", q.message(overflowText)
	}
	return n, rest, nil
}

// overwrite takes the flag -f.
func (o *options) overwrite() {
	o.force, o.forceStdin, o.forceStdout, o.followLinks, o.blockDevices = true, true, true, true, true
}

// stdout takes the flag -c.
func (o *options) stdout() {
	o.forceStdout, o.out, o.hasOut = true, stdoutName, true
}

// long reads the long flag a.
func (q *parser) long(a string) error {
	o := &q.o
	switch a {
	case "--list":
		o.op = opList
	case "--compress":
		o.op = opCompress
	case "--decompress", "--uncompress":
		o.op = opDecompress
	case "--test":
		o.op = opTest
	case "--force":
		o.overwrite()
	case "--version":
		return q.version()
	case "--help":
		q.help(q.inv.Stdout)
		return &stop{0}
	case "--verbose":
		q.show++
	case "--quiet":
		q.show--
	case "--stdout":
		o.stdout()
	case "--ultra":
		o.ultra = true
	case "--check":
		o.noSum = false
	case "--no-check":
		o.noSum = true
	case "--pass-through":
		o.pass, o.passSet = true, true
	case "--no-pass-through":
		o.pass, o.passSet = false, true
	case "--no-dictID":
		o.noDictID = true
	case "--keep":
		o.remove = false
	case "--rm":
		o.remove = true
	case "--content-size":
		o.noSize = false
	case "--no-content-size":
		o.noSize = true
	case "--adapt":
		o.adapt = true
	case "--single-thread":
		o.threads, o.single = 0, true
	case "--format=zstd":
		o.format, o.suffix = formatZstd, ".zst"
	case "--format=gzip":
		o.format, o.suffix = formatGzip, ".gz"
	case "--format=lzma":
		o.format, o.suffix = formatLZMA, ".lzma"
	case "--format=xz":
		o.format, o.suffix = formatXZ, ".xz"
	case "--format=lz4":
		o.format, o.suffix = formatLZ4, ".lz4"
	case "--rsyncable":
		o.rsyncable = true
	case "--no-progress":
		o.progress, o.noProgress = false, true
	case "--progress":
		o.progress, o.noProgress = true, false
	case "--exclude-compressed":
		o.exclude = true
	case "--max":
		o.ultra, o.window, o.strategy = true, maxWindowLog, 9
	case "--show-default-cparams", "--trace-file-stat":
		q.refuse(a)
	case "--sparse", "--no-sparse", "--asyncio", "--no-asyncio", "--priority=rt",
		"--no-row-match-finder", "--row-match-finder", "--mmap-dict", "--no-mmap-dict",
		"--compress-literals", "--no-compress-literals",
		"--fake-stdin-is-console", "--fake-stdout-is-console", "--fake-stderr-is-console":
		// The applet writes each byte, works in one thread, and has one way
		// to do the rest.
	default:
		return q.value(a)
	}
	return nil
}

// refuse remembers the flag a, for work that the applet does not do.
func (p *prog) refuse(a string) {
	if p.o.unsupported == "" {
		p.o.unsupported = a
	}
}

// valueFlags holds the long flags with a value, in the order in which zstd
// compares the start of a word with them.
var valueFlags = [...]string{
	"--adapt=", "--train", "--threads", "--memlimit-decompress", "--memlimit", "--memory",
	"--block-size", "--split", "--jobsize", "--maxdict", "--dictID", "--zstd=", "--stream-size",
	"--target-compressed-block-size", "--size-hint", "--output-dir-flat", "--auto-threads",
	"--output-dir-mirror", "--trace", "--patch-from", "--patch-apply", "--long", "--fast", "--filelist",
}

// value reads the long flag a, when it takes a value.
func (q *parser) value(a string) (err error) {
	i := slices.IndexFunc(valueFlags[:], func(f string) bool { return strings.HasPrefix(a, f) })
	if i < 0 {
		return q.badUsage(a)
	}
	o := &q.o
	rest := a[len(valueFlags[i]):]
	switch valueFlags[i] {
	case "--adapt=":
		return q.adapt(a, rest)
	case "--train":
		name, _, _ := strings.Cut(rest, "=")
		if !slices.Contains([]string{"", "-cover", "-fastcover", "-legacy"}, name) || name == "" && rest != "" {
			return q.badUsage(a)
		}
		o.op = opTrain
	case "--threads":
		n, err := q.size(rest, math.MaxUint32, overflowText)
		if err != nil {
			return err
		}
		o.threads, o.warnThreads = int64(n), n != 1
	case "--memlimit-decompress", "--memlimit", "--memory":
		o.memory, err = q.size(rest, math.MaxUint32, overflowText)
	case "--block-size", "--split", "--jobsize":
		o.jobSize, err = q.size(rest, math.MaxUint, sizeText)
	case "--maxdict", "--dictID":
		_, err = q.size(rest, math.MaxUint32, overflowText)
	case "--zstd=":
		return q.parameters(a, rest)
	case "--stream-size":
		o.streamSize, err = q.size(rest, math.MaxUint, sizeText)
	case "--target-compressed-block-size", "--size-hint":
		_, err = q.size(rest, math.MaxUint, sizeText)
	case "--output-dir-flat", "--output-dir-mirror":
		dir, err := q.field(rest)
		if err != nil {
			return err
		}
		if dir == "" {
			return q.message(emptyFolderMsg)
		}
		if valueFlags[i] == "--output-dir-flat" {
			o.flat = dir
		} else {
			o.mirror = dir
		}
	case "--auto-threads":
		_, err = q.field(rest)
	case "--trace":
		q.refuse("--trace")
		_, err = q.field(rest)
	case "--patch-from":
		o.dict, err = q.patch(rest)
		o.ultra = true
	case "--patch-apply":
		o.op = opDecompress
		o.dict, err = q.patch(rest)
		o.memory = 1 << maxWindowLog
	case "--long":
		return q.longMode(a, rest)
	case "--fast":
		return q.fast(a, rest)
	case "--filelist":
		list, err := q.field(rest)
		if err != nil {
			return err
		}
		o.lists = append(o.lists, list)
	}
	return err
}

// patch reads the name of the old version of a file.
func (q *parser) patch(rest string) (string, error) {
	name, err := q.field(rest)
	if err != nil {
		return "", err
	}
	if q.o.hasDict && !q.o.patch {
		q.both = true
	}
	q.o.patch, q.o.hasDict = true, true
	return name, nil
}

// longMode reads the value of --long, in the flag a.
func (q *parser) longMode(a, rest string) error {
	log := uint64(27)
	if v, ok := strings.CutPrefix(rest, "="); ok {
		var err error
		if log, _, err = q.count(v); err != nil {
			return err
		}
	} else if rest != "" {
		return q.badUsage(a)
	}
	q.o.ultra = true
	if q.o.window == 0 {
		q.o.window = uint32(log)
	}
	return nil
}

// fast reads the value of --fast, in the flag a.
func (q *parser) fast(a, rest string) error {
	n := uint64(1)
	if v, ok := strings.CutPrefix(rest, "="); ok {
		var err error
		if n, _, err = q.count(v); err != nil {
			return err
		}
		if n == 0 {
			return q.badUsage(a)
		}
	} else if rest != "" {
		return q.badUsage(a)
	}
	q.o.level = -int(min(n, -levelMin))
	return nil
}

// adapt reads the values s of the flag a, which starts with --adapt=.
func (q *parser) adapt(a, s string) error {
	o := &q.o
	o.adapt = true
	for {
		to := &o.adaptMin
		v, ok := strings.CutPrefix(s, "min=")
		if !ok {
			to = &o.adaptMax
			if v, ok = strings.CutPrefix(s, "max="); !ok {
				q.log(showMore, "invalid compression parameter \n")
				return q.badUsage(a)
			}
		}
		v, negative := strings.CutPrefix(v, "-")
		n, rest, ok := number(v, math.MaxInt32)
		if !ok {
			return q.message(intText)
		}
		*to = int(n)
		if negative {
			*to = -*to
		}
		if s, ok = strings.CutPrefix(rest, ","); !ok {
			if rest != "" {
				return q.badUsage(a)
			}
			break
		}
	}
	o.adaptMin = min(max(o.adaptMin, levelMin), levelUltra)
	o.adaptMax = min(max(o.adaptMax, levelMin), levelUltra)
	if o.adaptMin > o.adaptMax {
		q.log(showMore, "incoherent adaptation limits \n")
		return q.badUsage(a)
	}
	return nil
}

// parameter is a value of --zstd=, with its two names and its bounds.
type parameter struct {
	long, short string
	low, high   uint64
}

// knownParameters holds the values of --zstd=.
var knownParameters = [...]parameter{
	{"windowLog", "wlog", 10, maxWindowLog},
	{"strategy", "strat", 1, 9},
	{"chainLog", "clog", 6, maxWindowLog - 1},
	{"hashLog", "hlog", 6, 30},
	{"searchLog", "slog", 1, maxWindowLog - 1},
	{"minMatch", "mml", 3, 7},
	{"targetLength", "tlen", 0, maxBlock},
	{"overlapLog", "ovlog", 0, 9},
	{"ldmHashLog", "lhlog", 6, 30},
	{"ldmMinMatch", "lmml", 4, 4096},
	{"ldmBucketSizeLog", "lblog", 1, 8},
	{"ldmHashRateLog", "lhrlog", 0, maxWindowLog - 6},
}

// parameters reads the values s of the flag a, which starts with --zstd=.
// The applet uses the window and the strategy.
func (q *parser) parameters(a, s string) error {
	for {
		name, v, ok := strings.Cut(s, "=")
		i := slices.IndexFunc(knownParameters[:], func(k parameter) bool { return name == k.long || name == k.short })
		if !ok || i < 0 {
			q.log(showMore, "invalid compression parameter \n")
			return q.badUsage(a)
		}
		n, rest, err := q.count(v)
		if err != nil {
			return err
		}
		k := knownParameters[i]
		switch i {
		case 0:
			q.o.window = uint32(n)
		case 1:
			q.o.strategy = uint32(n)
		default:
			q.o.bounded = append(q.o.bounded, bound{n, k.low, k.high})
		}
		if s, ok = strings.CutPrefix(rest, ","); !ok {
			if rest != "" {
				return q.badUsage(a)
			}
			break
		}
	}
	q.o.format = formatZstd
	return nil
}

// version writes the version, and ends the run. With -q it is the number
// alone, and with -v the formats follow.
func (p *prog) version() error {
	if p.show < showNormal {
		fmt.Fprintln(p.inv.Stdout, known().Release)
		return &stop{0}
	}
	p.inv.WriteVersion()
	if p.show >= showVerbose {
		fmt.Fprint(p.inv.Stdout, "*** supports: zstd, gzip, lz4, lzma, xz \n")
	}
	return &stop{0}
}

// short reads the word s of short flags, without its dash.
func (q *parser) short(s string) (err error) {
	o := &q.o
	for s != "" {
		if digits(s) {
			var n uint64
			if n, s, err = q.count(s); err != nil {
				return err
			}
			o.level = int(int32(uint32(n)))
			continue
		}
		c := s[0]
		s = s[1:]
		switch c {
		case 'V':
			return q.version()
		case 'h', 'H':
			q.help(q.inv.Stdout)
			return &stop{0}
		case 'z':
			o.op = opCompress
		case 'd':
			if o.op != opBench {
				o.op = opDecompress
			}
		case 't':
			o.op = opTest
		case 'l':
			o.op = opList
		case 'b':
			o.op = opBench
		case 'c':
			o.stdout()
		case 'f':
			o.overwrite()
		case 'v':
			q.show++
		case 'q':
			q.show--
		case 'k':
			o.remove = false
		case 'r':
			o.recursive = true
		case 'C':
			o.noSum = false
		case 'n', 'S':
		case 'o':
			o.out, s, err = q.shortField(s)
			o.hasOut = true
		case 'D':
			o.dict, s, err = q.shortField(s)
			q.both = q.both || o.patch
			o.hasDict = true
		case 'M':
			o.memory, s, err = q.count(s)
		case 'B':
			o.jobSize, s, err = q.count(s)
		case 'T':
			var n uint64
			n, s, err = q.count(s)
			o.threads, o.warnThreads = int64(n), n != 1
		case 'e', 'i', 's', 'P':
			_, s, err = q.count(s)
		case 'p':
			if digits(s) {
				_, s, err = q.count(s)
			} else {
				o.pause = true
			}
		default:
			return q.badUsage("-" + string(c))
		}
		if err != nil {
			return err
		}
	}
	return nil
}
