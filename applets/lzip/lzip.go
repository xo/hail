// Package lzip holds the applet lzip, which follows lzip 1.26 (D47, D51). It
// reads and writes the format .lz: members of LZMA data, each with a
// checksum and the sizes in its trailer.
//
// The module github.com/ulikunitz/xz/lzma codes the data, so the compressed
// bytes differ from those of lzip, which D63 allows: lzip reads them, and
// the applet reads what lzip writes. A level from -0 to -9 sets the size of
// the dictionary of lzip. The length of a match of -m is checked, and the
// module does not use it. The applet decodes the data itself, for the
// messages of lzip and for memory that grows with the data.
//
// The applet follows the manual of lzip and the answers of the program. It
// does not follow the source, which is under the GNU GPL.
package lzip

import (
	"context"
	"errors"
	"fmt"
	"math"
	"math/bits"
	"strconv"
	"strings"

	"github.com/xo/hail/applet"
)

// Lzip is the applet lzip.
var Lzip = &applet.Command{Name: "lzip", Run: run}

// The exit statuses of lzip.
const (
	exitError = 1
	// exitData says that a file is corrupt.
	exitData = 2
)

// stdinName names the standard input in the messages, and stdoutName the
// standard output.
const (
	stdinName  = "(stdin)"
	stdoutName = "(stdout)"
)

// emptyMember is the message for a file with a member that has no data and
// with another member.
const emptyMember = "Empty member not allowed."

// mode is the operation of lzip.
type mode int

// The operations.
const (
	modeCompress mode = iota
	modeDecompress
	modeTest
	modeList
)

// options holds what the flags ask for.
type options struct {
	mode                                   mode
	stdout, force, keep, recompress, loose bool
	// strict makes data after the last member an error.
	strict bool
	output string
	// dict is the limit of the dictionary, member that of the size of a
	// member, and volume that of the size of a volume, or 0.
	dict           int
	member, volume int64
}

// lzip runs one command line.
type lzip struct {
	inv *applet.Invocation
	o   options
	// verbosity goes from -1, for -q, to 4.
	verbosity int
	status    int
	// width is the length of the longest name, for -v, and first is true until
	// the name of the file starts a line of the messages.
	width int
	name  string
	first bool
	// shared says that the output of -o does not come from one file, so it
	// gets the attributes of a new file.
	shared bool
	// outErr is the first error of a write of --list.
	outErr error
}

// errorf writes a message, unless -q is set.
func (l *lzip) errorf(format string, args ...any) {
	if l.verbosity >= 0 {
		_, _ = fmt.Fprintf(l.inv.Stderr, "%s: %s\n", l.inv.ShortName(), fmt.Sprintf(format, args...))
	}
}

// usage writes a message about the command line.
func (l *lzip) usage(format string, args ...any) {
	l.errorf(format, args...)
	if l.verbosity >= 0 {
		_, _ = fmt.Fprintf(l.inv.Stderr, "Try '%s --help' for more information.\n", l.inv.Name())
	}
}

// fail sets the exit status, unless a larger one is set.
func (l *lzip) fail(status int) {
	l.status = max(l.status, status)
}

// info writes text for the current file, when the verbosity is at least
// level.
func (l *lzip) info(level int, format string, args ...any) {
	if l.verbosity >= level {
		_, _ = fmt.Fprintf(l.inv.Stderr, format, args...)
	}
}

// start writes the name of the current file, if the line does not have it.
func (l *lzip) start(level int) {
	if l.first && l.verbosity >= level {
		l.first = false
		l.info(level, "  %s: %*s", l.name, max(l.width-len(l.name), 0), "")
	}
}

// message writes text, a line of its own, for the current file.
func (l *lzip) message(text string) {
	l.start(0)
	l.info(0, "%s\n", text)
}

// numberOf returns n with an underscore between each group of three digits,
// when it has more than four digits.
func numberOf(n uint64) string {
	s := strconv.FormatUint(n, 10)
	if len(s) <= 4 {
		return s
	}
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "_" + s[i:]
	}
	return s
}

// number is numberOf for a size or an offset.
func number(n int64) string {
	return numberOf(uint64(n))
}

// dictText returns the size n of a dictionary with its unit.
func dictText(n int) string {
	if n%1024 != 0 {
		return fmt.Sprintf("%6d B", n)
	}
	n >>= 10
	unit := "KiB"
	if n >= 1024 && n%1024 == 0 {
		n, unit = n>>10, "MiB"
	}
	return fmt.Sprintf("%4d %s", n, unit)
}

// ratioText returns the ratio of a file of size bytes with data bytes of
// data.
func ratioText(data, size int64) string {
	d, s := float64(data), float64(size)
	return fmt.Sprintf("%6.3f:1, %5.2f%% ratio, %5.2f%% saved, ", d/s, 100*s/d, 100-100*s/d)
}

// helpText is the help, after the line of usage.
const helpText = `
Compress or decompress files in the format .lz. With no FILE, or when FILE is
-, read the standard input and write the standard output.

Flags:
  -h, --help                    show this help and exit
  -V, --version                 show the version and exit
  -a, --trailing-error          fail when data follows the last member
  -b, --member-size BYTES       start a new member before BYTES bytes of output
  -c, --stdout                  write to the standard output, and keep the files
  -d, --decompress              decompress
  -f, --force                   overwrite files
  -F, --recompress              compress files that end in .lz or .tlz too
  -k, --keep                    keep the input files
  -l, --list                    show the sizes of the files
  -m, --match-length BYTES      the length of a match that ends a search, 5 to 273
  -o, --output FILE             write to FILE, and keep the input files
  -q, --quiet                   write no messages
  -s, --dictionary-size BYTES   the largest dictionary, 4KiB to 512MiB, or 12 to 29
                                for a power of two
  -S, --volume-size BYTES       write volumes of at most BYTES bytes
  -t, --test                    check the files, and write no data
  -v, --verbose                 write more messages, up to -vvvv
  -0 to -9                      the level of compression (default 6)
      --fast, --best            -0 and -9
      --loose-trailing          take data after the last member that looks like a
                                damaged member

A number can have one of the units k, M, G, T, P and E, or Ki, Mi and so on, and
then a B.

The status is 0 for success, 1 for a problem with a file or a flag, and 2 for a
file that is corrupt.
`

// The flags without a letter.
const (
	flagHelp = 256 + iota
	flagLoose
)

// longFlag is a long flag. Code is the letter of the same flag, or one of the
// constants above.
type longFlag struct {
	name  string
	code  int
	value bool
}

// longFlags holds the long flags. --threads and -n are the flags of plzip,
// which lzip takes and does not use.
var longFlags = []longFlag{
	{"best", '9', false},
	{"decompress", 'd', false},
	{"dictionary-size", 's', true},
	{"fast", '0', false},
	{"force", 'f', false},
	{"help", flagHelp, false},
	{"keep", 'k', false},
	{"list", 'l', false},
	{"loose-trailing", flagLoose, false},
	{"match-length", 'm', true},
	{"member-size", 'b', true},
	{"output", 'o', true},
	{"quiet", 'q', false},
	{"recompress", 'F', false},
	{"stdout", 'c', false},
	{"test", 't', false},
	{"threads", 'n', true},
	{"trailing-error", 'a', false},
	{"verbose", 'v', false},
	{"version", 'V', false},
	{"volume-size", 'S', true},
}

// The letters of the flags, without and with a value.
const (
	plainLetters = "0123456789acdfFhklqtvV"
	valueLetters = "bmnosS"
)

// flag is a flag of the command line.
type flag struct {
	code int
	// name is the flag for the messages.
	name, value string
}

// split separates the flags of args from the names. lzip reads all of the
// command line before it uses a flag.
func (l *lzip) split(args []string) (flags []flag, names []string, ok bool) {
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "--":
			return flags, append(names, args[i+1:]...), true
		case !strings.HasPrefix(a, "-") || a == "-":
			names = append(names, a)
			continue
		case strings.HasPrefix(a, "--"):
			key, value, has := strings.Cut(a[2:], "=")
			f, text := findLong(key)
			if text != "" {
				l.usage(text, a)
				return nil, nil, false
			}
			if has && !f.value {
				l.usage("option '--%s' doesn't allow an argument", f.name)
				return nil, nil, false
			}
			if f.value && !has {
				if i++; i < len(args) {
					value = args[i]
				}
			}
			if f.value && value == "" {
				l.usage("option '--%s' requires an argument", f.name)
				return nil, nil, false
			}
			flags = append(flags, flag{f.code, "--" + f.name, value})
			continue
		}
		for j := 1; j < len(a); j++ {
			f := flag{code: int(a[j]), name: "-" + a[j:j+1]}
			switch {
			case strings.IndexByte(plainLetters, a[j]) >= 0:
				flags = append(flags, f)
				continue
			case strings.IndexByte(valueLetters, a[j]) < 0:
				l.usage("invalid option -- '%s'", a[j:j+1])
				return nil, nil, false
			}
			if f.value = a[j+1:]; f.value == "" {
				if i++; i < len(args) {
					f.value = args[i]
				}
			}
			if f.value == "" {
				l.usage("option requires an argument -- '%s'", a[j:j+1])
				return nil, nil, false
			}
			flags = append(flags, f)
			break
		}
	}
	return flags, names, true
}

// findLong finds the long flag that key starts. Without one, it returns the
// format of the message.
func findLong(key string) (longFlag, string) {
	var found []longFlag
	for _, f := range longFlags {
		if f.name == key {
			return f, ""
		}
		if strings.HasPrefix(f.name, key) {
			found = append(found, f)
		}
	}
	switch len(found) {
	case 0:
		return longFlag{}, "unrecognized option '%s'"
	case 1:
		return found[0], ""
	}
	return longFlag{}, "option '%s' is ambiguous"
}

// parse reads the flags. It returns false when lzip must end with the status
// status.
func (l *lzip) parse(args []string) (names []string, status int, ok bool) {
	flags, names, ok := l.split(args)
	if !ok {
		return nil, exitError, false
	}
	o := &l.o
	o.dict = levels[6].dict
	o.member = 2 << 50
	for _, f := range flags {
		switch f.code {
		case 'a':
			o.strict = true
		case 'b':
			if o.member, ok = l.number(f, 100_000, 2<<50, "100k", "2Pi"); !ok {
				return nil, exitError, false
			}
		case 'c':
			o.stdout = true
		case 'd', 'l', 't':
			m := map[int]mode{'d': modeDecompress, 'l': modeList, 't': modeTest}[f.code]
			if o.mode != modeCompress && o.mode != m {
				l.usage("Only one operation can be specified.")
				return nil, exitError, false
			}
			o.mode = m
		case 'f':
			o.force = true
		case 'F':
			o.recompress = true
		case 'h', flagHelp:
			_, _ = fmt.Fprintf(l.inv.Stdout, "Usage: %s [OPTION]... [FILE]...\n%s", l.inv.ShortName(), helpText)
			return nil, 0, false
		case 'k':
			o.keep = true
		case 'm':
			if _, ok := l.number(f, 5, 273, "5", "273"); !ok {
				return nil, exitError, false
			}
		case 'n':
		case 'o':
			o.output = f.value
			if f.value == "-" {
				o.stdout = true
			}
		case 'q':
			l.verbosity = -1
		case 's':
			n, ok := l.dictSize(f)
			if !ok {
				return nil, exitError, false
			}
			o.dict = n
		case 'S':
			if o.volume, ok = l.number(f, 100_000, 4<<60, "100k", "4Ei"); !ok {
				return nil, exitError, false
			}
		case 'v':
			l.verbosity = min(l.verbosity+1, 4)
		case 'V':
			l.inv.WriteVersion()
			return nil, 0, false
		case flagLoose:
			o.loose = true
		default:
			o.dict = levels[f.code-'0'].dict
		}
	}
	return names, 0, true
}

// units holds the letters of the units, each 1000 or 1024 times the one
// before it.
const units = "kMGTPEZYRQ"

// parseNumber reads a number of the command line, as an integer constant of
// C++ with underscores between groups of digits, and with a unit. bad is the
// message of an error. The result is at most the largest int64, and
// negative for a number with a minus sign.
func parseNumber(s string) (n int64, bad string) {
	const (
		missing    = "Bad or missing numerical argument in"
		multiplier = "Bad multiplier in numerical argument of"
	)
	s = strings.TrimLeft(s, " \t\n\v\f\r")
	neg := strings.HasPrefix(s, "-")
	if neg || strings.HasPrefix(s, "+") {
		s = s[1:]
	}
	base, group := uint64(10), 3
	switch {
	case len(s) > 2 && s[0] == '0' && s[1]|0x20 == 'x' && digit(s[2]) < 16:
		base, group, s = 16, 2, s[2:]
	case strings.HasPrefix(s, "0x") || strings.HasPrefix(s, "0X"):
		return 0, missing
	case strings.HasPrefix(s, "0"):
		base = 8
	}
	if s == "" || digit(s[0]) >= base {
		return 0, missing
	}
	var v uint64
	add := func(by, plus uint64) {
		hi, lo := bits.Mul64(v, by)
		lo, carry := bits.Add64(lo, plus, 0)
		if v = lo; hi != 0 || carry != 0 || lo > math.MaxInt64 {
			v = math.MaxInt64
		}
	}
	i, since, split := 0, 0, false
	for ; i < len(s); i++ {
		if s[i] == '_' {
			if split && since < group {
				return 0, missing
			}
			split, since = true, 0
			continue
		}
		d := digit(s[i])
		if d >= base {
			break
		}
		since++
		add(base, d)
	}
	if split && since < group {
		return 0, missing
	}
	if s = s[i:]; s != "" {
		c, by := s[0], uint64(1000)
		if strings.HasPrefix(s[1:], "i") {
			// The units are k and Ki, and neither K nor ki. lzip does not
			// look at what follows, which is mostly a B.
			by = 1024
			switch c {
			case 'K':
				c = 'k'
			case 'k':
				c = 0
			}
		}
		k := strings.IndexByte(units, c)
		if k < 0 {
			return 0, multiplier
		}
		for range k + 1 {
			add(by, 0)
		}
	}
	if neg {
		return -int64(v), ""
	}
	return int64(v), ""
}

// digit returns the value of the digit c, or 255.
func digit(c byte) uint64 {
	switch {
	case c >= '0' && c <= '9':
		return uint64(c - '0')
	case c|0x20 >= 'a' && c|0x20 <= 'f':
		return uint64(c|0x20-'a') + 10
	}
	return 255
}

// number reads the value of the flag f, which must be from lo to hi. The
// message of an error has them as loText and hiText.
func (l *lzip) number(f flag, lo, hi int64, loText, hiText string) (int64, bool) {
	n, bad := parseNumber(f.value)
	if bad == "" && n >= lo && n <= hi {
		return n, true
	}
	if bad == "" {
		bad = fmt.Sprintf("Value out of limits [%s,%s] in", loText, hiText)
	}
	l.errorf("'%s': %s option '%s'.", f.value, bad, f.name)
	return 0, false
}

// dictSize reads the value of -s.
func (l *lzip) dictSize(f flag) (int, bool) {
	if n, bad := parseNumber(f.value); bad == "" && n >= minDictBits && n <= maxDictBits {
		return 1 << n, true
	}
	n, ok := l.number(f, minDictSize, maxDictSize, "4096", "512Mi")
	return int(n), ok
}

// run runs lzip.
func run(ctx context.Context, inv *applet.Invocation) applet.Result {
	l := &lzip{inv: inv}
	names, status, ok := l.parse(inv.Args[1:])
	if !ok {
		return applet.Exit(status)
	}
	if len(names) == 0 {
		names = []string{"-"}
	}
	if l.o.mode == modeList {
		l.list(names)
		if l.outErr != nil {
			if applet.IsPipe(l.outErr) && !inv.PipeIgnored {
				return inv.WriteError(l.outErr)
			}
			l.fileError(stdoutName, "Write error", l.outErr)
			l.fail(exitError)
		}
		return applet.Exit(l.status)
	}
	if err := l.files(ctx, names); err != nil {
		if errors.Is(err, errPipe) {
			return applet.Killed(applet.SIGPIPE)
		}
		return applet.Canceled(ctx)
	}
	return applet.Exit(l.status)
}

// errPipe says that no process reads the pipe of the standard output.
var errPipe = errors.New("no reader")

// pipe reports whether err is an error of a write to the standard output
// that ends the applet by SIGPIPE.
func (l *lzip) pipe(err error, stdout bool) bool {
	return stdout && applet.IsPipe(err) && !l.inv.PipeIgnored
}
