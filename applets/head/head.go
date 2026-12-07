// Package head is the applet head, which follows head of GNU coreutils
// (D47, D51). It writes the first part of each file, or each file but its
// last part.
package head

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"io"
	"math"
	"strings"
	"syscall"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/num"
	"github.com/xo/hail/applets/internal/oldopt"
	"github.com/xo/ox"
)

// Head is the applet head.
var Head = &applet.Command{Name: "head", Run: run}

// options holds what the flags of head ask for.
type options struct {
	// bytes is true when head counts bytes, and false for lines.
	bytes bool
	// count is the number of lines or bytes.
	count uint64
	// elide is true when head writes all but the last count.
	elide bool
	// headers is 1 to always write the name of each file, -1 to never
	// write it, and 0 to write it when there is more than one file.
	headers int
	// eol ends a line: '\n', or 0 for -z.
	eol byte
}

// flags is how head walks its arguments, for [oldopt.Digit].
var flags = oldopt.Flags{
	Short:    "cnqvz",
	ShortArg: "cn",
	LongArg:  []string{"bytes", "lines"},
}

// run runs head.
func run(ctx context.Context, inv *applet.Invocation) applet.Result {
	o := options{count: 10, eol: '\n'}
	args := inv.Args
	if len(args) > 1 {
		var bad byte
		var ok bool
		args, bad, ok = old(args, &o)
		if !ok {
			return trailing(inv, bad)
		}
	}
	f := flags
	_, f.Posix = inv.Env.Lookup("POSIXLY_CORRECT")
	if c, ok := oldopt.Digit(args[1:], f); ok {
		return trailing(inv, c)
	}
	count := func(isBytes bool) func(*ox.Context, string) error {
		return func(_ *ox.Context, s string) error {
			o.bytes = isBytes
			if err := o.setCount(s); err != nil {
				what := "lines"
				if isBytes {
					what = "bytes"
				}
				inv.Errorf("invalid number of %s: %s", what, inv.Quote(s))
				return &applet.Stop{Status: 1}
			}
			return nil
		}
	}
	sub := *inv
	sub.Args = args
	files, res, ok := sub.Parse(applet.Spec{
		Usage:    "write the first part of each file to the standard output",
		Operands: "[FILE]...",
		LongOptions: []string{"bytes", "lines", "quiet", "silent", "verbose",
			"zero-terminated", "help", "version"},
		Flags: ox.Flags().
			Var("bytes", "write the first NUM bytes, or with a leading -, all but the last NUM bytes", ox.HookT,
				ox.Default(count(true)), ox.Short("c"), ox.Spec("[-]NUM")).
			Var("lines", "write the first NUM lines, or with a leading -, all but the last NUM lines", ox.HookT,
				ox.Default(count(false)), ox.Short("n"), ox.Spec("[-]NUM")).
			Hook("quiet", "never write the names of the files", func(*ox.Context) { o.headers = -1 },
				ox.Short("q"), ox.Aliases("silent")).
			Hook("verbose", "always write the names of the files", func(*ox.Context) { o.headers = 1 },
				ox.Short("v")).
			Hook("zero-terminated", "end lines with NUL, not newline", func(*ox.Context) { o.eol = 0 },
				ox.Short("z")),
	})
	if !ok {
		return res
	}
	if len(files) == 0 {
		files = []string{"-"}
	}
	if o.headers == 0 && len(files) > 1 {
		o.headers = 1
	}
	out := bufio.NewWriterSize(inv.Stdout, 64*1024)
	h := &header{inv: inv, out: out, first: true}
	status := 0
	for _, name := range files {
		if ctx.Err() != nil {
			return applet.Canceled(ctx)
		}
		err := o.file(ctx, inv, h, name)
		var we *writeError
		switch {
		case errors.As(err, &we):
			return inv.WriteError(we.err)
		case err != nil:
			status = 1
		}
	}
	if err := out.Flush(); err != nil {
		return inv.WriteError(err)
	}
	if ctx.Err() != nil {
		return applet.Canceled(ctx)
	}
	return applet.Exit(status)
}

// trailing returns the usage error for the digit c as a short flag.
func trailing(inv *applet.Invocation, c byte) applet.Result {
	return inv.Usage(1, "invalid trailing option -- %c", c)
}

// setCount reads the count s of -c or -n, with an optional leading '-'.
// A count too large for 64 bits counts everything.
func (o *options) setCount(s string) error {
	o.elide = false
	if rest, ok := strings.CutPrefix(s, "-"); ok {
		o.elide = true
		s = rest
	}
	v, err := num.Parse(s, num.Size)
	switch {
	case errors.Is(err, num.ErrOverflow):
		v = math.MaxUint64
	case err != nil:
		return err
	}
	o.count = v
	return nil
}

// old reads the old form -NUM[bkm][cqlvz] in args[1], and returns the
// arguments without it. ok is false for a letter that the old form does
// not take, which it returns.
func old(args []string, o *options) (rest []string, bad byte, ok bool) {
	a := args[1]
	if len(a) < 2 || a[0] != '-' || a[1] < '0' || a[1] > '9' {
		return args, 0, true
	}
	i := 1
	for i < len(a) && '0' <= a[i] && a[i] <= '9' {
		i++
	}
	digits := a[1:i]
	suffix := ""
	o.bytes = false
	for ; i < len(a); i++ {
		switch c := a[i]; c {
		case 'c':
			o.bytes, suffix = true, ""
		case 'b', 'k', 'm':
			o.bytes, suffix = true, string(c)
		case 'l':
			o.bytes = false
		case 'q':
			o.headers = -1
		case 'v':
			o.headers = 1
		case 'z':
			o.eol = 0
		default:
			return nil, c, false
		}
	}
	v, err := num.Parse(digits+suffix, num.Size)
	if err != nil {
		v = math.MaxUint64
	}
	o.count = v
	rest = append([]string{args[0]}, args[2:]...)
	return rest, 0, true
}

// writeError is an error of a write to the standard output, which ends
// head.
type writeError struct {
	err error
}

func (e *writeError) Error() string {
	return e.err.Error()
}

// header writes the line that names each file.
type header struct {
	inv   *applet.Invocation
	out   *bufio.Writer
	first bool
}

// write writes the header of the file name.
func (h *header) write(name string) {
	if !h.first {
		h.out.WriteByte('\n')
	}
	h.first = false
	h.out.WriteString("==> " + h.inv.QuoteFile(name) + " <==\n")
}

// file writes the part of the file name, or of the standard input for
// "-". It writes each error that is not a write error itself.
func (o *options) file(ctx context.Context, inv *applet.Invocation, h *header, name string) error {
	var r io.Reader
	display := name
	if name == "-" {
		r = inv.Stdin
		display = "standard input"
	} else {
		f, err := inv.Open(name)
		if err != nil {
			inv.Errorf("cannot open %s for reading: %s", inv.QuoteAlways(name), applet.ErrorText(err))
			return err
		}
		defer f.Close()
		r = f
		if fi, err := f.Stat(); err == nil && fi.IsDir() {
			r = dirReader{}
		}
	}
	if o.headers > 0 {
		h.write(display)
	}
	err := o.copy(ctx, r, h.out)
	var we *writeError
	if err != nil && !errors.As(err, &we) {
		inv.Errorf("error reading %s: %s", inv.QuoteAlways(display), applet.ErrorText(err))
	}
	return err
}

// dirReader is a directory, which fails to read as read(2) fails on it.
type dirReader struct{}

func (dirReader) Read([]byte) (int, error) {
	return 0, syscall.EISDIR
}

// copy writes the part of r that the options ask for to out.
func (o *options) copy(ctx context.Context, r io.Reader, out *bufio.Writer) error {
	switch {
	case o.bytes && !o.elide:
		return copyBytes(ctx, r, out, o.count)
	case o.bytes:
		return elideBytes(ctx, r, out, o.count)
	case !o.elide:
		return copyLines(ctx, r, out, o.count, o.eol)
	}
	return elideLines(ctx, r, out, o.count, o.eol)
}

// bufSize is the size of a read.
const bufSize = 64 * 1024

// copyBytes writes the first n bytes of r.
func copyBytes(ctx context.Context, r io.Reader, out *bufio.Writer, n uint64) error {
	buf := make([]byte, bufSize)
	for n > 0 {
		if ctx.Err() != nil {
			return nil
		}
		want := uint64(len(buf))
		if n < want {
			want = n
		}
		m, err := r.Read(buf[:want])
		if m > 0 {
			if _, werr := out.Write(buf[:m]); werr != nil {
				return &writeError{werr}
			}
			n -= uint64(m)
		}
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// copyLines writes the first n lines of r.
func copyLines(ctx context.Context, r io.Reader, out *bufio.Writer, n uint64, eol byte) error {
	buf := make([]byte, bufSize)
	for n > 0 {
		if ctx.Err() != nil {
			return nil
		}
		m, err := r.Read(buf)
		chunk := buf[:m]
		for n > 0 && len(chunk) > 0 {
			i := bytes.IndexByte(chunk, eol)
			if i < 0 {
				break
			}
			if _, werr := out.Write(chunk[:i+1]); werr != nil {
				return &writeError{werr}
			}
			chunk = chunk[i+1:]
			n--
		}
		if n > 0 && len(chunk) > 0 {
			if _, werr := out.Write(chunk); werr != nil {
				return &writeError{werr}
			}
		}
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// elideBytes writes all of r but its last n bytes. It holds at most n
// bytes, and holds them only as they come.
func elideBytes(ctx context.Context, r io.Reader, out *bufio.Writer, n uint64) error {
	var held []byte
	buf := make([]byte, bufSize)
	for {
		if ctx.Err() != nil {
			return nil
		}
		m, err := r.Read(buf)
		held = append(held, buf[:m]...)
		if uint64(len(held)) > n {
			k := uint64(len(held)) - n
			if _, werr := out.Write(held[:k]); werr != nil {
				return &writeError{werr}
			}
			held = append(held[:0], held[k:]...)
		}
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
	}
}

// elideLines writes all of r but its last n lines. It holds the last n
// lines that it read, and a line without its end.
func elideLines(ctx context.Context, r io.Reader, out *bufio.Writer, n uint64, eol byte) error {
	// held holds the bytes that wait from the offset from on, and base is
	// the offset in the input of held[0]. ends holds the offset in the
	// input after each whole line that waits, oldest first, from the
	// index first on.
	var held []byte
	from, base := 0, int64(0)
	var ends []int64
	first := 0
	buf := make([]byte, bufSize)
	for {
		if ctx.Err() != nil {
			return nil
		}
		m, err := r.Read(buf)
		chunk := buf[:m]
		at := base + int64(len(held))
		for i := 0; i < len(chunk); {
			k := bytes.IndexByte(chunk[i:], eol)
			if k < 0 {
				break
			}
			i += k + 1
			ends = append(ends, at+int64(i))
		}
		held = append(held, chunk...)
		// Write the whole lines before the last n.
		if waiting := uint64(len(ends) - first); waiting > n {
			first += int(waiting - n)
			cut := int(ends[first-1] - base)
			if _, werr := out.Write(held[from:cut]); werr != nil {
				return &writeError{werr}
			}
			from = cut
		}
		// Move what waits to the start, once the bytes written are
		// more than half, so that each byte moves a few times at most.
		if from > len(held)/2 {
			k := copy(held, held[from:])
			held = held[:k]
			base += int64(from)
			from = 0
		}
		if first > len(ends)/2 {
			k := copy(ends, ends[first:])
			ends = ends[:k]
			first = 0
		}
		if err == io.EOF {
			// A last line without its end counts as a line. With it,
			// one more line than n can wait, and the oldest goes out.
			waiting := uint64(len(ends) - first)
			last := base + int64(from)
			if waiting > 0 {
				last = ends[len(ends)-1]
			}
			if last == base+int64(len(held)) || waiting+1 <= n {
				return nil
			}
			line := held[from:]
			if waiting > 0 {
				line = held[from : ends[first]-base]
			}
			if _, werr := out.Write(line); werr != nil {
				return &writeError{werr}
			}
			return nil
		}
		if err != nil {
			return err
		}
	}
}
