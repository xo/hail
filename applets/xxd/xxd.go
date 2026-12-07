// Package xxd is the applet xxd, which follows xxd of Vim (D47, D51). It
// dumps a file in hexadecimal or in bits, as plain hexadecimal or as an
// array of C, and turns a dump back into bytes. xxd reads its options by
// hand, not with getopt, and so does the applet.
package xxd

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"strings"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/vfs"
	"github.com/xo/ox"
)

// Xxd is the applet xxd.
var Xxd = &applet.Command{Name: "xxd", Run: run}

// The kinds of dump.
const (
	kindNormal = iota
	kindBits
	kindLittle
	kindPlain
	kindInclude
)

// options holds what the command line asks for.
type options struct {
	kind int
	// bits is true for -i with -b: an array of C with numbers in bits.
	bits      bool
	autoskip  bool
	capital   bool
	ebcdic    bool
	upper     bool
	revert    bool
	decimal   bool
	terminate bool
	cols      int
	colsSet   bool
	group     int
	groupSet  bool
	length    int64
	offset    int64
	seek      int64
	seekSet   bool
	relative  bool
	fromEnd   bool
	name      string
	nameSet   bool
	// color is the value of -R: always, auto or never.
	color string
}

// spec returns the flags of xxd, for the help.
func spec() applet.Spec {
	return applet.Spec{
		Usage:    "dump a file in hexadecimal, or turn a dump back into bytes",
		Operands: "[INFILE [OUTFILE]]",
		Flags: ox.Flags().
			Bool("a", "replace a run of lines of zero bytes with a line *, or a second -a turns it off", ox.Short("a"), ox.ShortOnly()).
			Bool("b", "dump each byte as 8 bits, not in hexadecimal", ox.Short("b"), ox.ShortOnly()).
			Bool("C", "write the names of -i in upper case", ox.Short("C"), ox.ShortOnly()).
			String("c", "dump COLS bytes on each line: 16 by default, 6 with -b, 12 with -i and 30 with -p, where 0 with -p means all", ox.Short("c"), ox.ShortOnly(), ox.Spec("COLS")).
			Bool("d", "show the offsets in decimal", ox.Short("d"), ox.ShortOnly()).
			Bool("E", "show the text column as EBCDIC", ox.Short("E"), ox.ShortOnly()).
			Bool("e", "show each group as a little endian number", ox.Short("e"), ox.ShortOnly()).
			String("g", "put BYTES bytes in each group: 2 by default, 4 with -e and 1 with -b, where 0 means one group", ox.Short("g"), ox.ShortOnly(), ox.Spec("BYTES")).
			Bool("h", "show this help on the standard error", ox.Short("h"), ox.ShortOnly()).
			Bool("i", "write an array of C", ox.Short("i"), ox.ShortOnly()).
			String("l", "stop after LEN bytes", ox.Short("l"), ox.ShortOnly(), ox.Spec("LEN")).
			String("n", "name the array of -i NAME", ox.Short("n"), ox.ShortOnly(), ox.Spec("NAME")).
			String("o", "add OFF to each offset that the dump shows", ox.Short("o"), ox.ShortOnly(), ox.Spec("OFF")).
			Bool("p", "dump plain hexadecimal, as -ps, -plain and -postscript also do", ox.Short("p"), ox.ShortOnly()).
			String("R", "color the dump: always, auto or never, where auto colors a terminal", ox.Short("R"), ox.ShortOnly(), ox.Spec("WHEN")).
			Bool("r", "turn a dump back into bytes, and write them into OUTFILE without truncating it", ox.Short("r"), ox.ShortOnly()).
			String("s", "start at the byte SEEK, from the end when negative, or from where the input is with +, or with -r add SEEK to each offset", ox.Short("s"), ox.ShortOnly(), ox.Spec("[+][-]SEEK")).
			Bool("t", "end the array of -i with a zero byte", ox.Short("t"), ox.ShortOnly()).
			Bool("u", "use upper case hexadecimal", ox.Short("u"), ox.ShortOnly()).
			Bool("v", "show the version", ox.Short("v"), ox.ShortOnly()),
	}
}

// usage writes the help to the standard error, as xxd does for a bad
// command line, and returns the status 1.
func usage(inv *applet.Invocation) applet.Result {
	c := *inv
	c.Args = []string{inv.Args[0], "--help"}
	c.Stdout = inv.Stderr
	c.Parse(spec())
	return applet.Exit(1)
}

// run runs xxd.
func run(ctx context.Context, inv *applet.Invocation) applet.Result {
	if len(inv.Args) > 1 && (inv.Args[1] == "--help" || inv.Args[1] == "--version") {
		c := *inv
		c.Args = inv.Args[:2]
		_, res, _ := c.Parse(spec())
		return res
	}
	o := options{length: -1}
	operands, res, ok := parseArgs(inv, &o)
	if !ok {
		return res
	}
	if len(operands) > 2 {
		return usage(inv)
	}
	// A group wider than a line is as wide as the line, and xxd takes
	// it then without the check.
	if cols := o.cols; o.kind == kindLittle && o.group&(o.group-1) != 0 && (cols == 0 || o.group <= cols) {
		inv.Errorf("number of octets per group must be a power of 2 with -e.")
		return applet.Exit(1)
	}
	if o.cols < 0 || o.cols > 256 && o.kind != kindPlain {
		inv.Errorf("invalid number of columns (max. 256).")
		return applet.Exit(1)
	}
	var in io.Reader = inv.Stdin
	file := false
	name := ""
	if len(operands) > 0 && operands[0] != "-" {
		f, err := inv.Open(operands[0])
		if err != nil {
			inv.Errorf("%s: %s", operands[0], applet.ErrorText(err))
			return applet.Exit(2)
		}
		defer f.Close()
		in, file, name = f, true, operands[0]
	} else if _, isFile := inv.Stdin.(fs.File); isFile {
		// A file on the standard input can seek. A pipe cannot, and the
		// seek finds that out.
		file = true
	}
	out := inv.Stdout
	toFile := false
	if len(operands) == 2 && operands[1] != "-" {
		flag := vfs.O_WRONLY | vfs.O_CREATE
		if !o.revert {
			flag |= vfs.O_TRUNC
		}
		f, err := inv.OpenFile(operands[1], flag, 0o666)
		if err != nil {
			inv.Errorf("%s: %s", operands[1], applet.ErrorText(err))
			return applet.Exit(3)
		}
		defer f.Close()
		out, toFile = f, true
	}
	if o.revert {
		return revert(ctx, inv, &o, in, out, toFile)
	}
	start, res, ok := seek(inv, &o, in, file)
	if !ok {
		return res
	}
	if o.length >= 0 {
		in = io.LimitReader(in, o.length)
	}
	d := &dumper{o: &o, inv: inv, toFile: toFile, addr: uint64(o.offset + start), color: colored(inv, &o, toFile)}
	return d.dump(ctx, in, out, name, operands)
}

// colored reports whether the dump is in color. -R always colors. -R auto,
// the default, colors when the standard output is a terminal, TERM is set
// and is not dumb, and NO_COLOR is empty.
func colored(inv *applet.Invocation, o *options, toFile bool) bool {
	switch o.color {
	case "always":
		return true
	case "never":
		return false
	}
	term := inv.Env.Get("TERM")
	return !toFile && term != "" && term != "dumb" && inv.Env.Get("NO_COLOR") == "" && inv.IsTerminal(1)
}

// seek moves the input to the byte of -s and returns the offset where the
// dump starts. A file seeks. A pipe reads the bytes before the offset, and
// cannot seek from the end or back.
func seek(inv *applet.Invocation, o *options, in io.Reader, file bool) (int64, applet.Result, bool) {
	if !o.seekSet {
		return 0, applet.Result{}, true
	}
	if s, ok := in.(io.Seeker); ok && file {
		whence := io.SeekStart
		switch {
		case o.relative:
			whence = io.SeekCurrent
		case o.fromEnd:
			whence = io.SeekEnd
		}
		if pos, err := s.Seek(o.seek, whence); err == nil {
			return pos, applet.Result{}, true
		}
		if _, err := s.Seek(0, io.SeekCurrent); err == nil {
			inv.Errorf("Sorry, cannot seek.")
			return 0, applet.Exit(4), false
		}
	}
	if o.fromEnd || o.seek < 0 {
		inv.Errorf("Sorry, cannot seek.")
		return 0, applet.Exit(4), false
	}
	n, err := io.CopyN(io.Discard, in, o.seek)
	switch {
	case errors.Is(err, io.EOF):
		inv.Errorf("Sorry, cannot seek.")
		return 0, applet.Exit(4), false
	case err != nil:
		inv.Errorf("%s", applet.ErrorText(readError(err)))
		return 0, applet.Exit(2), false
	}
	return n, applet.Result{}, true
}

// longValue holds the long spelling of each option with a value, without
// its first letter. xxd takes the value of such an option from the next
// word when the word starts with the long spelling.
var longValue = map[byte]string{
	'c': "ols",
	'g': "roup",
	'l': "en",
	'n': "ame",
	'o': "ffset",
	's': "eek",
	'R': "\x00",
}

// parseArgs reads the options as xxd reads them: an option is a word that
// starts with its letter, so -ps and -plain are -p, and the value of an
// option is the rest of its word or the next word. It returns the
// operands, or the result of a command line that ends the run.
func parseArgs(inv *applet.Invocation, o *options) ([]string, applet.Result, bool) {
	args := inv.Args[1:]
	kindSet := false
	setKind := func(k int) bool {
		switch {
		case !kindSet:
			o.kind, kindSet = k, true
		case o.kind == k:
		case o.kind == kindInclude && k == kindBits:
			o.bits = true
		case o.kind == kindBits && k == kindInclude:
			o.kind, o.bits = kindInclude, true
		default:
			return false
		}
		return true
	}
	for len(args) > 0 {
		a := args[0]
		if len(a) < 2 || a[0] != '-' {
			break
		}
		args = args[1:]
		if a == "--" {
			break
		}
		letter := a[1]
		var value string
		if long, ok := longValue[letter]; ok {
			switch {
			case len(a) > 2 && !strings.HasPrefix(a[2:], long):
				value = a[2:]
			case len(args) == 0:
				return nil, usage(inv), false
			default:
				value, args = args[0], args[1:]
			}
		}
		ok := true
		switch letter {
		case 'a':
			o.autoskip = !o.autoskip
		case 'b':
			ok = setKind(kindBits)
		case 'e':
			ok = setKind(kindLittle)
		case 'p':
			ok = setKind(kindPlain)
		case 'i':
			ok = setKind(kindInclude)
		case 'u':
			o.upper = true
		case 'C':
			o.capital = true
		case 'd':
			o.decimal = true
		case 'E':
			o.ebcdic = true
		case 'r':
			o.revert = true
		case 't':
			o.terminate = true
		case 'h':
			return nil, usage(inv), false
		case 'v':
			inv.WriteVersion()
			return nil, applet.Exit(0), false
		case 'c':
			o.cols, o.colsSet = int(clamp(strtol(value))), true
		case 'g':
			o.group, o.groupSet = int(clamp(strtol(value))), true
		case 'l':
			o.length = strtol(value)
		case 'o':
			o.offset = strtol(value)
		case 's':
			o.seekSet = true
			v := value
			if strings.HasPrefix(v, "+") {
				o.relative, v = true, v[1:]
			}
			o.fromEnd = strings.HasPrefix(v, "-")
			o.seek = strtol(v)
		case 'n':
			o.name, o.nameSet = value, true
		case 'R':
			switch value {
			case "always", "auto", "never":
				o.color = value
			default:
				return nil, usage(inv), false
			}
		default:
			return nil, usage(inv), false
		}
		if !ok {
			inv.Errorf("only one of -b, -e, -u, -p, -i can be used")
			return nil, applet.Exit(1), false
		}
	}
	// A group of less than 0 bytes is the default group.
	if !o.groupSet || o.group < 0 {
		switch o.kind {
		case kindBits:
			o.group = 1
		case kindLittle:
			o.group = 4
		default:
			o.group = 2
		}
	}
	return args, applet.Result{}, true
}

// clamp keeps n in the range of an int of 32 bits, as the int of C.
func clamp(n int64) int64 {
	switch {
	case n > 1<<31-1:
		return 1<<31 - 1
	case n < -1<<31:
		return -1 << 31
	}
	return n
}

// strtol reads the number s as strtol of C reads it with the base 0: the
// digits at the start, in decimal, in octal after 0, or in hexadecimal
// after 0x. It gives 0 when there are none.
func strtol(s string) int64 {
	t := strings.TrimLeft(s, " \t\n\v\f\r")
	neg := false
	switch {
	case strings.HasPrefix(t, "-"):
		neg, t = true, t[1:]
	case strings.HasPrefix(t, "+"):
		t = t[1:]
	}
	base := uint64(10)
	switch {
	case len(t) > 2 && t[0] == '0' && (t[1] == 'x' || t[1] == 'X') && hexValue(t[2]) >= 0:
		base, t = 16, t[2:]
	case len(t) > 1 && t[0] == '0':
		base = 8
	}
	var n uint64
	over := false
	for i := 0; i < len(t); i++ {
		d := hexValue(t[i])
		if d < 0 || uint64(d) >= base {
			break
		}
		if n > (1<<63-uint64(d))/base {
			over = true
			continue
		}
		n = n*base + uint64(d)
	}
	switch {
	case over && neg:
		return -1 << 63
	case over:
		return 1<<63 - 1
	case neg:
		return -int64(n)
	}
	return int64(n)
}

// hexValue returns the value of the hexadecimal digit c, or -1.
func hexValue(c byte) int {
	switch {
	case c >= '0' && c <= '9':
		return int(c - '0')
	case c >= 'a' && c <= 'f':
		return int(c-'a') + 10
	case c >= 'A' && c <= 'F':
		return int(c-'A') + 10
	}
	return -1
}

// readError returns the error err of a read without the name of the file,
// as xxd writes it.
func readError(err error) error {
	var pe *fs.PathError
	if errors.As(err, &pe) {
		return pe.Err
	}
	return err
}
