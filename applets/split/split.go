// Package split is the applet split, which follows split of GNU coreutils
// (D47, D51). It cuts its input into files of a number of lines, of bytes
// or of records up to a size, or into a number of chunks.
package split

import (
	"bufio"
	"context"
	"errors"
	"io"
	"io/fs"
	"math"
	"strconv"
	"strings"
	"syscall"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/num"
	"github.com/xo/hail/vfs"
	"github.com/xo/ox"
)

// Split is the applet split.
var Split = &applet.Command{Name: "split", Run: run}

// The ways to split.
const (
	byNone = iota
	byDigits
	byLines
	byBytes
	byLineBytes
	byChunks
	byLineChunks
	byRoundRobin
)

// options holds what the flags of split ask for.
type options struct {
	// mode is how split cuts the input, from the constants above.
	mode int
	// size is the number of lines or bytes of each file, or the number of
	// chunks.
	size uint64
	// chunk is the one chunk to write to the standard output, or 0.
	chunk uint64
	// digits is the value of the old option -NUM.
	digits string

	// suffixLen is the length of the suffix, and suffixSet is true when
	// -a gave it.
	suffixLen int
	suffixSet bool
	// alphabet holds the characters of the suffix.
	alphabet string
	// from is the first suffix, in digits, and fromSet is true when it
	// was given.
	from    string
	fromSet bool
	// additional is added after the suffix.
	additional string

	// sep ends a record.
	sep    byte
	sepSet bool

	elide      bool
	unbuffered bool
	verbose    bool
	filter     string
}

const (
	lower  = "abcdefghijklmnopqrstuvwxyz"
	digits = "0123456789"
	hexa   = "0123456789abcdef"
)

// run runs split.
func run(ctx context.Context, inv *applet.Invocation) applet.Result {
	o := options{suffixLen: 2, alphabet: lower, sep: '\n', size: 1000}
	_, posix := inv.Env.Lookup("POSIXLY_CORRECT")
	args, digitArg, digitSet := oldDigits(inv.Args, posix)
	if digitSet {
		o.mode, o.digits = byDigits, digitArg
	}
	fail := func(format string, a ...any) error {
		inv.Errorf(format, a...)
		return &applet.Stop{Status: 1}
	}
	usage := func(format string, a ...any) error {
		inv.Errorf(format, a...)
		return &applet.Stop{Status: 1, Usage: true}
	}
	setMode := func(m int) error {
		if o.mode != byNone {
			return usage("cannot split in more than one way")
		}
		o.mode = m
		return nil
	}
	size := func(m int, what, suffixes string) func(*ox.Context, string) error {
		return func(_ *ox.Context, s string) error {
			if err := setMode(m); err != nil {
				return err
			}
			v, err := num.Parse(s, suffixes)
			switch {
			case errors.Is(err, num.ErrOverflow):
				v = math.MaxUint64
			case err != nil || v == 0:
				return fail("invalid number of %s: %s", what, inv.Quote(s))
			}
			o.size = v
			return nil
		}
	}
	number := func(_ *ox.Context, s string) error {
		if err := setMode(byChunks); err != nil {
			return err
		}
		return o.setChunks(inv, s)
	}
	suffixLength := func(_ *ox.Context, s string) error {
		v, err := num.Parse(s, "")
		switch {
		case errors.Is(err, num.ErrOverflow) || err == nil && v > math.MaxInt32 || negative(s):
			return fail("invalid suffix length: %s: Value too large for defined data type", inv.Quote(s))
		case err != nil:
			return fail("invalid suffix length: %s", inv.Quote(s))
		}
		if v != 0 {
			o.suffixLen, o.suffixSet = int(v), true
		}
		return nil
	}
	start := func(alphabet, what string) func(*ox.Context, string) error {
		return func(_ *ox.Context, s string) error {
			// The last option sets the first suffix, also without FROM.
			o.alphabet, o.from, o.fromSet = alphabet, "", false
			if s == "" {
				return nil
			}
			if strings.Trim(s, alphabet) != "" {
				return usage("%s: invalid start value for %s suffix", inv.Quote(s), what)
			}
			o.from, o.fromSet = s, true
			return nil
		}
	}
	addSuffix := func(_ *ox.Context, s string) error {
		if strings.Contains(s, "/") {
			return usage("invalid suffix %s, contains directory separator", inv.Quote(s))
		}
		o.additional = s
		return nil
	}
	separator := func(_ *ox.Context, s string) error {
		var b byte
		switch {
		case s == "":
			return fail("empty record separator")
		case s == `\0`:
			b = 0
		case len(s) > 1:
			return fail("multi-character separator %s", inv.Quote(s))
		default:
			b = s[0]
		}
		if o.sepSet && o.sep != b {
			return fail("multiple separator characters specified")
		}
		o.sep, o.sepSet = b, true
		return nil
	}
	sub := *inv
	sub.Args = args
	operands, res, ok := sub.Parse(applet.Spec{
		Usage:    "write pieces of a file to PREFIXaa, PREFIXab and so on",
		Operands: "[FILE [PREFIX]]",
		LongOptions: []string{"bytes", "lines", "line-bytes", "number", "elide-empty-files",
			"unbuffered", "suffix-length", "additional-suffix", "numeric-suffixes",
			"hex-suffixes", "filter", "verbose", "separator", "help", "version"},
		Flags: ox.Flags().
			Var("suffix-length", "make suffixes of N characters, 2 by default", ox.HookT,
				ox.Default(suffixLength), ox.Short("a"), ox.Spec("N")).
			Var("additional-suffix", "add SUFFIX to the name of each file", ox.HookT,
				ox.Default(addSuffix), ox.Spec("SUFFIX")).
			Var("bytes", "write SIZE bytes to each file", ox.HookT,
				ox.Default(size(byBytes, "bytes", num.Size)), ox.Short("b"), ox.Spec("SIZE")).
			Var("line-bytes", "write whole records of at most SIZE bytes to each file", ox.HookT,
				ox.Default(size(byLineBytes, "lines", num.Size)), ox.Short("C"), ox.Spec("SIZE")).
			Hook("d", "use suffixes of digits from 0", func(*ox.Context) { o.alphabet, o.from, o.fromSet = digits, "", false },
				ox.Short("d"), ox.ShortOnly()).
			Var("numeric-suffixes", "same as -d, from FROM", ox.HookT,
				ox.Default(start(digits, "numerical")), ox.OptionalValue("FROM")).
			Hook("x", "use suffixes of hexadecimal digits from 0", func(*ox.Context) { o.alphabet, o.from, o.fromSet = hexa, "", false },
				ox.Short("x"), ox.ShortOnly()).
			Var("hex-suffixes", "same as -x, from FROM", ox.HookT,
				ox.Default(start(hexa, "hexadecimal")), ox.OptionalValue("FROM")).
			Hook("elide-empty-files", "with -n, make no empty files", func(*ox.Context) { o.elide = true },
				ox.Short("e")).
			Var("filter", "write to the standard input of the shell COMMAND, with the name in $FILE", ox.HookT,
				ox.Default(func(_ *ox.Context, s string) error { o.filter = s; return nil }), ox.Spec("COMMAND")).
			Var("lines", "write NUMBER lines or records to each file", ox.HookT,
				ox.Default(size(byLines, "lines", "")), ox.Short("l"), ox.Spec("NUMBER")).
			Var("number", "make CHUNKS files: N, K/N, l/N, l/K/N, r/N or r/K/N", ox.HookT,
				ox.Default(number), ox.Short("n"), ox.Spec("CHUNKS")).
			Var("separator", "end records with SEP, not newline, or with NUL for '\\0'", ox.HookT,
				ox.Default(separator), ox.Short("t"), ox.Spec("SEP")).
			Hook("unbuffered", "with -n r, copy each record at once", func(*ox.Context) { o.unbuffered = true },
				ox.Short("u")).
			Hook("verbose", "say when each file opens", func(*ox.Context) { o.verbose = true }),
	})
	if !ok {
		return res
	}
	if len(operands) > 2 {
		return inv.Usage(1, "extra operand %s", inv.Quote(operands[2]))
	}
	if o.mode == byDigits {
		v, err := num.Parse(o.digits, "")
		switch {
		case errors.Is(err, num.ErrOverflow):
			v = math.MaxUint64
		case err != nil || v == 0:
			return inv.Usage(1, "invalid number of lines: %s", inv.Quote(o.digits))
		}
		o.mode, o.size = byLines, v
	}
	if o.mode == byNone {
		o.mode = byLines
	}
	if res, ok := o.check(inv); !ok {
		return res
	}
	name, prefix := "-", "x"
	if len(operands) > 0 {
		name = operands[0]
	}
	if len(operands) > 1 {
		prefix = operands[1]
	}
	out := bufio.NewWriterSize(inv.Stdout, 64*1024)
	s := &splitter{inv: inv, o: &o, out: out}
	s.names = newNamer(prefix, &o)
	status := s.run(ctx, name)
	s.closeAll()
	if s.result != nil {
		return *s.result
	}
	if err := out.Flush(); err != nil {
		return inv.WriteError(err)
	}
	if ctx.Err() != nil {
		return applet.Canceled(ctx)
	}
	return applet.Exit(status)
}

// setChunks reads the value s of -n: N, K/N, l/N, l/K/N, r/N or r/K/N.
func (o *options) setChunks(inv *applet.Invocation, s string) error {
	fail := func(format string, a ...any) error {
		inv.Errorf(format, a...)
		return &applet.Stop{Status: 1}
	}
	rest := s
	switch {
	case strings.HasPrefix(s, "l/"):
		o.mode, rest = byLineChunks, s[2:]
	case strings.HasPrefix(s, "r/"):
		o.mode, rest = byRoundRobin, s[2:]
	}
	k, n, slash := strings.Cut(rest, "/")
	if !slash {
		k, n = "", rest
	}
	var chunk uint64
	if slash {
		v, err := num.Parse(k, "")
		switch {
		case errors.Is(err, num.ErrOverflow):
			v = math.MaxUint64
		case err != nil:
			return fail("invalid number of chunks: %s", inv.Quote(rest))
		}
		chunk = v
	}
	v, err := num.Parse(n, "")
	switch {
	case errors.Is(err, num.ErrOverflow):
		v = math.MaxUint64
	case err != nil || v == 0:
		return fail("invalid number of chunks: %s", inv.Quote(n))
	}
	if slash && (chunk == 0 || chunk > v) {
		return fail("invalid chunk number: %s", inv.Quote(k))
	}
	o.size, o.chunk = v, chunk
	return nil
}

// maxRoundRobin is the largest number of files of -n r/N. GNU split has all of
// them in memory, and fails for a larger number.
const maxRoundRobin = 1 << 32

// check checks the options against each other after the parse, and sets
// the length of the suffix for -n.
func (o *options) check(inv *applet.Invocation) (applet.Result, bool) {
	chunks := o.mode == byChunks || o.mode == byLineChunks || o.mode == byRoundRobin
	if o.mode == byRoundRobin && o.chunk == 0 && o.size > maxRoundRobin {
		inv.Errorf("memory exhausted")
		return applet.Exit(1), false
	}
	if chunks && o.chunk == 0 {
		need, last := 1, o.size-1
		// A FROM below the number of files moves the last suffix. A larger one
		// is of a later run, whose suffixes keep the length of the first.
		if from, err := strconv.ParseUint(o.from, len(o.alphabet), 64); err == nil && from < o.size {
			last += from
		}
		for v := last; v >= uint64(len(o.alphabet)); v /= uint64(len(o.alphabet)) {
			need++
		}
		switch {
		case !o.suffixSet && need > o.suffixLen:
			o.suffixLen = need
		case need > o.suffixLen:
			inv.Errorf("the suffix length needs to be at least %d", need)
			return applet.Exit(1), false
		}
	}
	if o.fromSet {
		from := strings.TrimLeft(o.from, "0")
		if len(from) > o.suffixLen {
			return inv.Usage(1, "numerical suffix start value is too large for the suffix length"), false
		}
	}
	if o.filter != "" && o.chunk != 0 {
		return inv.Usage(1, "--filter does not process a chunk extracted to standard output"), false
	}
	return applet.Result{}, true
}

// oldDigits takes the old option -NUM, the number of lines, out of args, as
// getopt finds each digit as a short flag. The digits of one word make one
// number, and the last word wins, so that "-1 -2" is 2, and "-12" and
// "-1x2" are 12.
func oldDigits(args []string, posix bool) (out []string, number string, set bool) {
	const shortArg = "abClnt"
	long := []string{"suffix-length", "additional-suffix", "bytes", "line-bytes",
		"lines", "number", "separator", "filter"}
	out = append(out, args[0])
	for i := 1; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "--":
			return append(out, args[i:]...), number, set
		case strings.HasPrefix(a, "--"):
			out = append(out, a)
			name, _, eq := strings.Cut(a[2:], "=")
			if !eq && takesArg(name, long) && i+1 < len(args) {
				i++
				out = append(out, args[i])
			}
			continue
		case len(a) < 2 || a[0] != '-':
			if posix {
				return append(out, args[i:]...), number, set
			}
			out = append(out, a)
			continue
		}
		var b strings.Builder
		b.WriteByte('-')
		var word []byte
		for j := 1; j < len(a); j++ {
			c := a[j]
			if '0' <= c && c <= '9' {
				word = append(word, c)
				continue
			}
			b.WriteByte(c)
			if strings.IndexByte(shortArg, c) >= 0 {
				b.WriteString(a[j+1:])
				if j == len(a)-1 && i+1 < len(args) {
					// The value is the next word.
					i++
					out = append(out, b.String(), args[i])
					b.Reset()
				}
				break
			}
		}
		if w := b.String(); w != "-" && w != "" {
			out = append(out, w)
		}
		if word != nil {
			number, set = string(word), true
		}
	}
	return out, number, set
}

// takesArg reports whether the long flag name, which can be an
// abbreviation, is one of the names names.
func takesArg(name string, names []string) bool {
	for _, n := range names {
		if name != "" && strings.HasPrefix(n, name) {
			return true
		}
	}
	return false
}

// sameFile reports whether the two infos name one file.
func sameFile(a, b fs.FileInfo) bool {
	// vfs.SameFile also compares the files of Windows, which have no
	// device and inode in their information.
	return vfs.SameFile(a, b)
}

// readError is an error of a read of the input.
type readError struct {
	err error
}

func (e *readError) Error() string {
	return e.err.Error()
}

// isDir returns the error of a read of a directory.
func isDir(name string) error {
	return &fs.PathError{Op: "read", Path: name, Err: syscall.EISDIR}
}

// input is the input of split, open.
type input struct {
	name string
	r    io.Reader
	// info is the information of the file, or nil for a stream.
	info fs.FileInfo
	// close closes the file, or is nil.
	close func() error
}

// open opens the input name, or the standard input for "-".
func (s *splitter) openInput(name string) (*input, error) {
	if name == "-" {
		in := &input{name: name, r: s.inv.Stdin}
		if st, ok := s.inv.Stdin.(interface{ Stat() (fs.FileInfo, error) }); ok {
			if fi, err := st.Stat(); err == nil {
				in.info = fi
			}
		}
		return in, nil
	}
	f, err := s.inv.Open(name)
	if err != nil {
		s.inv.Errorf("cannot open %s for reading: %s", s.inv.QuoteAlways(name), applet.ErrorText(err))
		return nil, errReported
	}
	in := &input{name: name, r: f, close: f.Close}
	if fi, err := f.Stat(); err == nil {
		in.info = fi
	}
	return in, nil
}

// errReported is an error that split already wrote.
var errReported = errors.New("reported")

// negative reports whether s is a whole number below 0, which the GNU
// programs refuse as out of range.
func negative(s string) bool {
	d, ok := strings.CutPrefix(s, "-")
	return ok && d != "" && strings.Trim(d, "0123456789") == ""
}
