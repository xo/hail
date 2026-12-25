// Package truncate is the applet truncate, which follows truncate of GNU
// coreutils (D47, D51).
package truncate

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"math"
	"strings"
	"syscall"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/num"
	"github.com/xo/hail/vfs"
	"github.com/xo/ox"
)

// Truncate is the applet truncate.
var Truncate = &applet.Command{Name: "truncate", Run: run}

// suffixes are the suffixes of a size that truncate takes.
const suffixes = "EgGkKmMPQRtTYZ0"

// size is a size of -s: a number with the way it applies.
type size struct {
	// op is 0 to set the size, or one of + - < > / %.
	op byte
	n  int64
}

// truncater is a file whose size can be set.
type truncater interface {
	Truncate(size int64) error
}

// run runs truncate.
func run(ctx context.Context, inv *applet.Invocation) applet.Result {
	var noCreate, ioBlocks, sizeSet bool
	var sizeText, ref string
	var refSet bool
	files, res, ok := inv.Parse(applet.Spec{
		Usage:    "set the size of each FILE",
		Operands: "FILE...",
		Flags: ox.Flags().
			Bool("no-create", "create no file", ox.Short("c"), ox.Bind(&noCreate)).
			Bool("io-blocks", "count SIZE in blocks of the file system, not in bytes", ox.Short("o"), ox.Bind(&ioBlocks)).
			String("reference", "take the size of RFILE", ox.Short("r"), ox.Spec("RFILE"), ox.BindSet(&ref, &refSet)).
			String("size", "set the size to SIZE, or change it by SIZE after + - < > / or %", ox.Short("s"), ox.Spec("SIZE"), ox.BindSet(&sizeText, &sizeSet)),
	})
	if !ok {
		return res
	}
	var sz size
	if sizeSet {
		var err error
		if sz, err = parse(sizeText); err != nil {
			if errors.Is(err, errModifiers) {
				return inv.Usage(1, "%s", err)
			}
			if errors.Is(err, num.ErrOverflow) {
				inv.Errorf("Invalid number: %s: %s", inv.Quote(sizeText), "Value too large for defined data type")
			} else {
				inv.Errorf("Invalid number: %s", inv.Quote(sizeText))
			}
			return applet.Exit(1)
		}
		if (sz.op == '/' || sz.op == '%') && sz.n == 0 {
			inv.Errorf("division by zero")
			return applet.Exit(1)
		}
	}
	switch {
	case refSet && sizeSet && sz.op == 0:
		return inv.Usage(1, "you must specify a relative %s with %s", inv.Quote("--size"), inv.Quote("--reference"))
	case ioBlocks && !sizeSet:
		return inv.Usage(1, "%s was specified but %s was not", inv.Quote("--io-blocks"), inv.Quote("--size"))
	case !refSet && !sizeSet:
		return inv.Usage(1, "you must specify either %s or %s", inv.Quote("--size"), inv.Quote("--reference"))
	case len(files) == 0:
		return inv.Usage(1, "missing file operand")
	}
	var refSize int64 = -1
	if refSet {
		info, err := inv.Stat(ref)
		if err != nil {
			inv.Errorf("cannot stat %s: %s", inv.QuoteAlways(ref), applet.ErrorText(err))
			return applet.Exit(1)
		}
		if refSize, err = sizeOf(inv, ref, info); err != nil {
			inv.Errorf("cannot get the size of %s: %s", inv.QuoteAlways(ref), applet.ErrorText(applet.Unwrap(err)))
			return applet.Exit(1)
		}
		if !sizeSet {
			sz = size{n: refSize}
		}
	}
	status := 0
	for _, p := range files {
		if ctx.Err() != nil {
			break
		}
		if !truncate(inv, p, sz, refSize, noCreate, ioBlocks) {
			status = 1
		}
	}
	return applet.Exit(status)
}

// errModifiers is the error of a size with two modifiers, such as "<+5".
var errModifiers = errors.New("multiple relative modifiers specified")

// parse reads the size s of -s.
func parse(s string) (size, error) {
	var sz size
	t := strings.TrimLeft(s, " \t\n\v\f\r")
	if t != "" && strings.IndexByte("<>/%", t[0]) >= 0 {
		sz.op, t = t[0], t[1:]
	}
	t = strings.TrimLeft(t, " \t\n\v\f\r")
	if t != "" && (t[0] == '+' || t[0] == '-') {
		if sz.op != 0 {
			return sz, errModifiers
		}
		sz.op, t = t[0], t[1:]
		if t != "" && strings.IndexByte("+- \t\n\v\f\r", t[0]) >= 0 {
			return sz, num.ErrInvalid
		}
	}
	v, err := num.Parse(t, suffixes)
	if err != nil {
		return sz, err
	}
	if v > math.MaxInt64 {
		return sz, num.ErrOverflow
	}
	sz.n = int64(v)
	return sz, nil
}

// sizeOf returns the size of the file at the path p, which info describes.
// The size of a device or a pipe is the offset of its end.
func sizeOf(inv *applet.Invocation, p string, info fs.FileInfo) (int64, error) {
	if info.Mode().IsRegular() || info.IsDir() {
		return info.Size(), nil
	}
	if info.Mode()&(fs.ModeNamedPipe|fs.ModeSocket) != 0 {
		// To open a pipe can stop a program that writes to it.
		return 0, syscall.ESPIPE
	}
	f, err := inv.OpenFile(p, vfs.O_RDONLY|vfs.O_NONBLOCK, 0)
	if err != nil {
		return 0, err
	}
	defer f.Close()
	s, ok := f.(io.Seeker)
	if !ok {
		return 0, syscall.ESPIPE
	}
	return s.Seek(0, io.SeekEnd)
}

// truncate sets the size of the file p. It reports whether it passed.
func truncate(inv *applet.Invocation, p string, sz size, refSize int64, noCreate, ioBlocks bool) bool {
	flag := vfs.O_WRONLY | vfs.O_NONBLOCK
	if !noCreate {
		flag |= vfs.O_CREATE
	}
	f, err := inv.OpenFile(p, flag, 0o666)
	if err != nil {
		if noCreate && errors.Is(err, fs.ErrNotExist) {
			return true
		}
		inv.Errorf("cannot open %s for writing: %s", inv.QuoteAlways(p), applet.ErrorText(err))
		return false
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		inv.Errorf("cannot fstat %s: %s", inv.QuoteAlways(p), applet.ErrorText(err))
		return false
	}
	n := sz.n
	if ioBlocks {
		block := int64(512)
		if st, ok := vfs.StatOf(info); ok && st.Blksize > 0 {
			block = st.Blksize
		}
		if n > math.MaxInt64/block {
			inv.Errorf("overflow in %d * %d byte blocks for file %s", n, block, inv.QuoteAlways(p))
			return false
		}
		n *= block
	}
	cur := info.Size()
	if refSize >= 0 {
		cur = refSize
	}
	var want int64
	switch sz.op {
	case 0:
		want = n
	case '+':
		if cur > math.MaxInt64-n {
			inv.Errorf("overflow extending size of file %s", inv.QuoteAlways(p))
			return false
		}
		want = cur + n
	case '-':
		want = max(cur-n, 0)
	case '<':
		want = min(cur, n)
	case '>':
		want = max(cur, n)
	case '/':
		want = cur / n * n
	case '%':
		if cur > math.MaxInt64-n {
			inv.Errorf("overflow rounding up size of file %s", inv.QuoteAlways(p))
			return false
		}
		want = (cur + n - 1) / n * n
	}
	t, ok := f.(truncater)
	if !ok {
		err = errors.ErrUnsupported
	} else {
		err = t.Truncate(want)
	}
	if err != nil {
		inv.Errorf("failed to truncate %s at %d bytes: %s", inv.QuoteAlways(p), want, applet.ErrorText(err))
		return false
	}
	return true
}
