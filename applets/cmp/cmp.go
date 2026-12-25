// Package cmp is the applet cmp, which follows cmp of GNU diffutils (D47,
// D51). It compares two files byte by byte.
package cmp

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	"math/bits"
	"strconv"
	"strings"
	"syscall"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/locale"
	"github.com/xo/hail/applets/internal/num"
	"github.com/xo/hail/vfs"
	"github.com/xo/ox"
)

// Cmp is the applet cmp.
var Cmp = &applet.Command{Name: "cmp", Run: run}

// suffixes are the suffixes that a count of cmp takes.
const suffixes = "kKMGTPEZYRQ0"

// tryWriter writes the line that points to --help as diffutils writes it,
// after the name of the program.
type tryWriter struct {
	w      io.Writer
	prefix string
}

func (t *tryWriter) Write(p []byte) (int, error) {
	if bytes.HasPrefix(p, []byte("Try '")) {
		if _, err := io.WriteString(t.w, t.prefix); err != nil {
			return 0, err
		}
	}
	return t.w.Write(p)
}

// options holds what the flags of cmp ask for.
type options struct {
	printBytes bool
	verbose    bool
	quiet      bool
	skip       [2]uint64
	limit      uint64
	limitSet   bool
}

// run runs cmp.
func run(ctx context.Context, inv *applet.Invocation) applet.Result {
	o := options{limit: math.MaxUint64}
	sub := *inv
	sub.Stderr = &tryWriter{w: inv.Stderr, prefix: inv.ShortName() + ": "}
	sub.Args = append(inv.Args[:1:1], version(inv.Args[1:])...)
	usage := func(format string, a ...any) error {
		sub.Errorf(format, a...)
		_, _ = fmt.Fprintf(sub.Stderr, "Try '%s --help' for more information.\n", inv.Name())
		return &applet.Stop{Status: 2}
	}
	ignore := func(_ *ox.Context, s string) error {
		a, b, two := strings.Cut(s, ":")
		v1, err1 := count(a)
		v2 := v1
		var err2 error
		if two {
			v2, err2 = count(b)
		}
		switch {
		case err1 != nil:
			return usage("invalid --ignore-initial value %s", inv.Quote(s))
		case err2 != nil:
			return usage("invalid --ignore-initial value %s", inv.Quote(b))
		}
		// The largest of all skips counts, as in GNU cmp.
		o.skip = [2]uint64{max(o.skip[0], v1), max(o.skip[1], v2)}
		return nil
	}
	limit := func(_ *ox.Context, s string) error {
		v, err := count(s)
		if err != nil {
			return usage("invalid --bytes value %s", inv.Quote(s))
		}
		o.limit, o.limitSet = v, true
		return nil
	}
	ops, res, ok := sub.Parse(applet.Spec{
		Usage:    "compare two files byte by byte",
		Operands: "FILE1 [FILE2 [SKIP1 [SKIP2]]]",
		Status:   2,
		LongOptions: []string{"print-bytes", "print-chars", "ignore-initial", "verbose", "bytes",
			"silent", "quiet", "version", "help"},
		Flags: ox.Flags().
			Bool("print-bytes", "write the bytes that differ", ox.Short("b"), ox.Bind(&o.printBytes)).
			Bool("print-chars", "the same as --print-bytes", ox.Bind(&o.printBytes)).
			Var("ignore-initial", "skip the first SKIP bytes of both files, or SKIP1 of FILE1 and SKIP2 of FILE2", ox.HookT,
				ox.Default(ignore), ox.Short("i"), ox.Spec("SKIP1[:SKIP2]")).
			Bool("verbose", "write the number and the values of each byte that differs", ox.Short("l"), ox.Bind(&o.verbose)).
			Var("bytes", "compare at most LIMIT bytes", ox.HookT, ox.Default(limit), ox.Short("n"), ox.Spec("LIMIT")).
			Bool("quiet", "write nothing, and give only the status", ox.Short("s"), ox.Aliases("silent"), ox.Bind(&o.quiet)),
	})
	if !ok {
		return res
	}
	switch {
	case o.verbose && o.quiet:
		usage("options -l and -s are incompatible")
		return applet.Exit(2)
	case len(ops) == 0:
		usage("missing operand after %s", inv.Quote(inv.Args[len(inv.Args)-1]))
		return applet.Exit(2)
	case len(ops) > 4:
		usage("extra operand %s", inv.Quote(ops[4]))
		return applet.Exit(2)
	}
	for i := 2; i < len(ops); i++ {
		v, err := count(ops[i])
		if err != nil {
			usage("invalid --ignore-initial value %s", inv.Quote(ops[i]))
			return applet.Exit(2)
		}
		o.skip[i-2] = max(o.skip[i-2], v)
	}
	names := [2]string{ops[0], "-"}
	if len(ops) > 1 {
		names[1] = ops[1]
	}
	c := &comparer{inv: inv, o: &o, names: names}
	return c.run(ctx)
}

// version turns -v into --version, as diffutils takes it.
func version(args []string) []string {
	out := make([]string, 0, len(args))
	for i, a := range args {
		if a == "--" {
			return append(out, args[i:]...)
		}
		if len(a) > 1 && a[0] == '-' && a[1] != '-' {
			if j := strings.IndexByte(a, 'v'); j > 0 && !strings.ContainsAny(a[1:j], "in") {
				if j > 1 {
					out = append(out, a[:j])
				}
				out = append(out, "--version")
				continue
			}
		}
		out = append(out, a)
	}
	return out
}

// count reads a count of bytes. A count too large for 64 bits counts
// everything.
func count(s string) (uint64, error) {
	v, err := parseCount(s)
	if errors.Is(err, num.ErrOverflow) {
		return math.MaxUint64, nil
	}
	return v, err
}

// parseCount reads s as a number with a suffix: hexadecimal after "0x",
// octal after "0", and decimal otherwise.
func parseCount(s string) (uint64, error) {
	base, digits, set := 0, s, "01234567"
	switch {
	case len(s) > 2 && s[0] == '0' && (s[1] == 'x' || s[1] == 'X'):
		base, digits, set = 16, s[2:], "0123456789abcdefABCDEF"
	case len(s) > 1 && s[0] == '0':
		base = 8
	default:
		return num.Parse(s, suffixes)
	}
	suffix := strings.TrimLeft(digits, set)
	v, err := strconv.ParseUint(digits[:len(digits)-len(suffix)], base, 64)
	if errors.Is(err, strconv.ErrRange) {
		return 0, num.ErrOverflow
	}
	if err != nil {
		return 0, err
	}
	if suffix != "" && suffix[0] >= '0' && suffix[0] <= '9' {
		return 0, strconv.ErrSyntax
	}
	scale, err := num.Parse("1"+suffix, suffixes)
	if err != nil {
		return 0, err
	}
	hi, lo := bits.Mul64(v, scale)
	if hi != 0 {
		return 0, num.ErrOverflow
	}
	return lo, nil
}

// comparer compares two files.
type comparer struct {
	inv   *applet.Invocation
	o     *options
	names [2]string
}

// input is one of the two files.
type input struct {
	r    *bufio.Reader
	size int64
	// known is true when size is the size of a regular file.
	known bool
	// fi is the information of the file, or nil.
	fi fs.FileInfo
	// dir is true when the file is a directory.
	dir bool
}

// open opens the file name, or gives the standard input for "-".
func (c *comparer) open(name string) (*input, io.Closer, error) {
	var r io.Reader
	var cl io.Closer
	var fi fs.FileInfo
	if name == "-" {
		r = c.inv.Stdin
		if f, ok := r.(interface{ Stat() (fs.FileInfo, error) }); ok {
			fi, _ = f.Stat()
		}
	} else {
		f, err := c.inv.Open(name)
		if err != nil {
			return nil, nil, err
		}
		r, cl = f, f
		fi, _ = f.Stat()
	}
	in := &input{r: bufio.NewReaderSize(r, 64*1024), fi: fi, dir: fi != nil && fi.IsDir()}
	if fi != nil && fi.Mode().IsRegular() {
		in.size, in.known = fi.Size(), true
	}
	return in, cl, nil
}

// run compares the files and returns the result.
func (c *comparer) run(ctx context.Context) applet.Result {
	inv, o := c.inv, c.o
	var ins [2]*input
	for i, name := range c.names {
		in, cl, err := c.open(name)
		if err != nil {
			if !o.quiet {
				inv.Error(err)
			}
			return applet.Exit(2)
		}
		if cl != nil {
			defer cl.Close()
		}
		ins[i] = in
	}
	// A file compared with itself at the same offset is the same.
	if o.skip[0] == o.skip[1] && (c.names[0] == c.names[1] ||
		ins[0].fi != nil && ins[1].fi != nil && vfs.SameFile(ins[0].fi, ins[1].fi)) {
		return applet.Exit(0)
	}
	for i, in := range ins {
		if in.dir {
			inv.Error(&fs.PathError{Op: "read", Path: c.names[i], Err: syscall.EISDIR})
			return applet.Exit(2)
		}
	}
	for i, in := range ins {
		if _, err := in.r.Discard(int(min(o.skip[i], math.MaxInt))); err != nil && err != io.EOF {
			if !o.quiet {
				inv.Error(&fs.PathError{Op: "read", Path: c.names[i], Err: err})
			}
			return applet.Exit(2)
		}
	}
	out := bufio.NewWriterSize(inv.Stdout, 64*1024)
	width := c.width(ins)
	var offset, line uint64 = 0, 1
	var last byte
	status := 0
	for offset < o.limit {
		if ctx.Err() != nil {
			return applet.Canceled(ctx)
		}
		if k := skipSame(ins, o.limit-offset, &line, &last); k > 0 {
			offset += k
			continue
		}
		b0, err0 := ins[0].r.ReadByte()
		b1, err1 := ins[1].r.ReadByte()
		for i, err := range []error{err0, err1} {
			if err != nil && err != io.EOF {
				if !o.quiet {
					inv.Error(&fs.PathError{Op: "read", Path: c.names[i], Err: err})
				}
				out.Flush()
				return applet.Exit(2)
			}
		}
		if err0 == io.EOF || err1 == io.EOF {
			if err0 == io.EOF && err1 == io.EOF {
				break
			}
			short := 0
			if err1 == io.EOF {
				short = 1
			}
			if err := out.Flush(); err != nil {
				return inv.WriteError(err)
			}
			if !o.quiet {
				switch {
				case offset == 0:
					inv.Errorf("EOF on %s which is empty", inv.Quote(c.names[short]))
				case o.verbose:
					inv.Errorf("EOF on %s after byte %d", inv.Quote(c.names[short]), offset)
				default:
					inv.Errorf("EOF on %s after byte %d, %s", inv.Quote(c.names[short]), offset, c.lineAt(line, last))
				}
			}
			return applet.Exit(1)
		}
		offset++
		if b0 != b1 {
			status = 1
			switch {
			case o.quiet:
				return applet.Exit(1)
			case o.verbose:
				fmt.Fprintf(out, "%*d %3o", width, offset, b0)
				if o.printBytes {
					fmt.Fprintf(out, " %-4s", show(b0))
				}
				fmt.Fprintf(out, " %3o", b1)
				if o.printBytes {
					fmt.Fprintf(out, " %s", show(b1))
				}
				out.WriteByte('\n')
			case o.printBytes:
				fmt.Fprintf(out, "%s %s differ: byte %d, line %d is %3o %s %3o %s\n",
					c.names[0], c.names[1], offset, line, b0, show(b0), b1, show(b1))
				return c.end(out, 1)
			default:
				// POSIX fixes the text of the POSIX locale, and GNU cmp
				// says byte in every other one.
				unit := "char"
				if locale.Hard(inv, applet.LCMessages) {
					unit = "byte"
				}
				fmt.Fprintf(out, "%s %s differ: %s %d, line %d\n", c.names[0], c.names[1], unit, offset, line)
				return c.end(out, 1)
			}
		}
		last = b0
		if b0 == '\n' {
			line++
		}
	}
	return c.end(out, status)
}

// skipSame skips the bytes at the start of the two inputs that are the
// same, up to most bytes, out of the bytes that their readers hold. It
// counts the lines of the bytes that it skips into line, sets last to the
// last of them, and returns their number. It returns 0 when the next bytes
// differ, or when a reader holds no byte, and the loop of run then reads a
// byte of each input. That loop reports the difference, the end of a file
// and an error.
func skipSame(ins [2]*input, most uint64, line *uint64, last *byte) uint64 {
	for _, in := range ins {
		if in.r.Buffered() == 0 {
			// An error is left for ReadByte to give again.
			_, _ = in.r.Peek(1)
		}
	}
	n := min(ins[0].r.Buffered(), ins[1].r.Buffered())
	if uint64(n) > most {
		n = int(most)
	}
	if n == 0 {
		return 0
	}
	p0, _ := ins[0].r.Peek(n)
	p1, _ := ins[1].r.Peek(n)
	k := 0
	for k+256 <= n && bytes.Equal(p0[k:k+256], p1[k:k+256]) {
		k += 256
	}
	for k < n && p0[k] == p1[k] {
		k++
	}
	if k == 0 {
		return 0
	}
	*line += uint64(bytes.Count(p0[:k], []byte{'\n'}))
	*last = p0[k-1]
	_, _ = ins[0].r.Discard(k)
	_, _ = ins[1].r.Discard(k)
	return uint64(k)
}

// lineAt names the line of an EOF. line is the number of the line that
// follows the bytes read so far, and last is the last byte read. A file
// that ends inside a line ends "in" that line.
func (c *comparer) lineAt(line uint64, last byte) string {
	if last == '\n' {
		return fmt.Sprintf("line %d", line-1)
	}
	return fmt.Sprintf("in line %d", line)
}

// end flushes out and returns the result with the status status.
func (c *comparer) end(out *bufio.Writer, status int) applet.Result {
	if err := out.Flush(); err != nil {
		return c.inv.WriteError(err)
	}
	return applet.Exit(status)
}

// width returns the width of the numbers of bytes of -l: the digits of
// the most bytes that cmp can compare.
func (c *comparer) width(ins [2]*input) int {
	most := c.o.limit
	for i, in := range ins {
		if !in.known {
			continue
		}
		n := uint64(0)
		if uint64(in.size) > c.o.skip[i] {
			n = uint64(in.size) - c.o.skip[i]
		}
		most = min(most, n)
	}
	if most == math.MaxUint64 {
		most = math.MaxInt64
	}
	return len(strconv.FormatUint(most, 10))
}

// show returns the byte b as cat -v shows it.
func show(b byte) string {
	var s string
	if b >= 128 {
		s = "M-"
		b -= 128
	}
	switch {
	case b < 32:
		return s + "^" + string(rune(b+64))
	case b == 127:
		return s + "^?"
	}
	return s + string(rune(b))
}
