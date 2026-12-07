// Package fallocate is the applet fallocate, which follows fallocate of
// util-linux 2.42 (D47, D51). It allocates, frees and zeros ranges of a
// file.
package fallocate

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math/big"
	"strconv"
	"strings"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/vfs"
	"github.com/xo/ox"
)

// Fallocate is the applet fallocate.
var Fallocate = &applet.Command{Name: "fallocate", Run: run}

// run runs fallocate.
func run(ctx context.Context, inv *applet.Invocation) applet.Result {
	var collapse, dig, insert, keep, punch, zero, posix, verbose bool
	var lengthText, offsetText string
	var lengthSet, offsetSet bool
	ops, res, ok := inv.Parse(applet.Spec{
		Usage:    "allocate, free or zero a range of FILE",
		Operands: "FILE",
		Flags: ox.Flags().
			Bool("collapse-range", "take the range out of the file", ox.Short("c"), ox.Bind(&collapse)).
			Bool("dig-holes", "free each block of the file that holds only zeros", ox.Short("d"), ox.Bind(&dig)).
			Bool("insert-range", "put a hole at the offset, and move the data after it", ox.Short("i"), ox.Bind(&insert)).
			String("length", "the length of the range, in bytes, with a suffix such as KiB or MB", ox.Short("l"), ox.Spec("NUM"), ox.BindSet(&lengthText, &lengthSet)).
			Bool("keep-size", "keep the size of the file", ox.Short("n"), ox.Bind(&keep)).
			String("offset", "the start of the range, in bytes", ox.Short("o"), ox.Spec("NUM"), ox.BindSet(&offsetText, &offsetSet)).
			Bool("punch-hole", "free the range, which then reads as zeros", ox.Short("p"), ox.Bind(&punch)).
			Bool("posix", "allocate as posix_fallocate(3) does", ox.Short("x"), ox.Bind(&posix)).
			Bool("zero-range", "fill the range with zeros", ox.Short("z"), ox.Bind(&zero)).
			Bool("verbose", "report what changed", ox.Short("v"), ox.Bind(&verbose)),
	})
	if !ok {
		return res
	}
	var length, offset int64
	if lengthSet {
		v, err := parseSize(lengthText)
		if err != nil || v <= 0 {
			inv.Errorf("invalid length")
			return applet.Exit(1)
		}
		length = v
	}
	if offsetSet {
		v, err := parseSize(offsetText)
		if err != nil || v < 0 {
			inv.Errorf("invalid offset")
			return applet.Exit(1)
		}
		offset = v
	}
	if !lengthSet && !dig {
		inv.Errorf("no length argument specified")
		return applet.Exit(1)
	}
	if len(ops) == 0 {
		inv.Errorf("no filename specified")
		return applet.Exit(1)
	}
	if len(ops) > 1 {
		inv.Errorf("unexpected number of arguments")
		return applet.Exit(1)
	}
	var mode uint32
	what := "allocated"
	switch {
	case collapse:
		mode, what = vfs.FallocCollapseRange, "removed"
	case insert:
		mode, what = vfs.FallocInsertRange, "inserted"
	case punch:
		mode, what = vfs.FallocPunchHole|vfs.FallocKeepSize, "hole created"
	case zero:
		mode, what = vfs.FallocZeroRange, "zeroed"
	}
	if keep {
		mode |= vfs.FallocKeepSize
	}
	p := ops[0]
	flag := vfs.O_RDWR
	if mode == 0 && !dig {
		flag |= vfs.O_CREATE
	}
	f, err := inv.OpenFile(p, flag, 0o644)
	if err != nil {
		inv.Errorf("cannot open %s: %s", p, applet.ErrorText(applet.Unwrap(err)))
		return applet.Exit(1)
	}
	defer f.Close()
	if dig {
		return digHoles(ctx, inv, f, p, offset, length, verbose)
	}
	if err := vfs.Fallocate(f, mode, offset, length); err != nil {
		inv.Errorf("fallocate failed: %s", applet.ErrorText(applet.Unwrap(err)))
		return applet.Exit(1)
	}
	if verbose {
		fmt.Fprintf(inv.Stdout, "%s: %s (%d bytes) %s.\n", p, Human(uint64(length)), length, what)
	}
	return applet.Exit(0)
}

// parseSize reads a size of util-linux: a number with an optional suffix
// K, M, G, T, P, E, Z or Y, or KiB and so on for powers of 1024, and KB
// and so on for powers of 1000.
func parseSize(s string) (int64, error) {
	i := 0
	for i < len(s) && s[i] >= '0' && s[i] <= '9' {
		i++
	}
	if i == 0 {
		return 0, strconv.ErrSyntax
	}
	n, ok := new(big.Int).SetString(s[:i], 10)
	if !ok {
		return 0, strconv.ErrSyntax
	}
	suffix := s[i:]
	if suffix != "" {
		p := strings.IndexByte("KMGTPEZY", upper(suffix[0]))
		if p < 0 {
			return 0, strconv.ErrSyntax
		}
		base := int64(1024)
		switch suffix[1:] {
		case "", "iB":
		case "B":
			base = 1000
		default:
			return 0, strconv.ErrSyntax
		}
		n.Mul(n, new(big.Int).Exp(big.NewInt(base), big.NewInt(int64(p+1)), nil))
	}
	if !n.IsInt64() {
		return 0, strconv.ErrRange
	}
	return n.Int64(), nil
}

// upper returns the letter c in upper case.
func upper(c byte) byte {
	if c >= 'a' && c <= 'z' {
		return c - 'a' + 'A'
	}
	return c
}

// Human returns the size n as util-linux shows it: a power of 1024 with
// one decimal when it is not zero, such as "15 B", "1 KiB" and "1.5 MiB".
func Human(n uint64) string {
	units := []string{"B", "KiB", "MiB", "GiB", "TiB", "PiB", "EiB"}
	exp := 0
	for exp < len(units)-1 && n >= 1<<(10*(exp+1)) {
		exp++
	}
	if exp == 0 {
		return strconv.FormatUint(n, 10) + " B"
	}
	shift := uint(10 * exp)
	whole := n >> shift
	frac := n & (1<<shift - 1)
	dec := (frac*10 + 1<<(shift-1)) >> shift
	if dec == 10 {
		whole, dec = whole+1, 0
	}
	if dec == 0 {
		return strconv.FormatUint(whole, 10) + " " + units[exp]
	}
	return fmt.Sprintf("%d.%d %s", whole, dec, units[exp])
}

// digHoles punches a hole in each run of blocks of f that hold only zeros,
// in the range of length bytes at offset, or to the end without a length.
func digHoles(ctx context.Context, inv *applet.Invocation, f vfs.File, p string, offset, length int64, verbose bool) applet.Result {
	info, err := f.Stat()
	if err != nil {
		inv.Errorf("stat of %s failed: %s", p, applet.ErrorText(err))
		return applet.Exit(1)
	}
	size := info.Size()
	end := size
	if length > 0 && offset+length < size {
		end = offset + length
	}
	block := int64(4096)
	if st, ok := vfs.StatOf(info); ok && st.Blksize > 0 {
		block = st.Blksize
	}
	r, ok := f.(io.ReaderAt)
	if !ok {
		inv.Errorf("%s: %s", p, applet.ErrorText(errors.ErrUnsupported))
		return applet.Exit(1)
	}
	buf := make([]byte, block)
	var holes, bytes int64
	inHole := false
	holeStart := int64(0)
	punch := func(from, to int64) error {
		return vfs.Fallocate(f, vfs.FallocPunchHole|vfs.FallocKeepSize, from, to-from)
	}
	for off := offset; off < end; off += block {
		if ctx.Err() != nil {
			return applet.Exit(1)
		}
		n := min(block, end-off)
		if _, err := r.ReadAt(buf[:n], off); err != nil && !errors.Is(err, io.EOF) {
			inv.Errorf("%s: read failed: %s", p, applet.ErrorText(err))
			return applet.Exit(1)
		}
		zero := allZero(buf[:n])
		switch {
		case zero && !inHole:
			inHole, holeStart = true, off
			holes++
			bytes += n
		case zero:
			bytes += n
		case inHole:
			inHole = false
			if err := punch(holeStart, off); err != nil {
				inv.Errorf("fallocate failed: %s", applet.ErrorText(applet.Unwrap(err)))
				return applet.Exit(1)
			}
		}
	}
	if inHole {
		if err := punch(holeStart, end); err != nil {
			inv.Errorf("fallocate failed: %s", applet.ErrorText(applet.Unwrap(err)))
			return applet.Exit(1)
		}
	}
	if verbose {
		pct := 0.0
		if size > 0 {
			pct = float64(bytes) * 100 / float64(size)
		}
		fmt.Fprintf(inv.Stdout, "%s: %d holes, %s (%d bytes, %.2f%% of the file) converted to sparse holes.\n", p, holes, Human(uint64(bytes)), bytes, pct)
	}
	return applet.Exit(0)
}

// allZero reports whether b holds only zeros.
func allZero(b []byte) bool {
	for _, c := range b {
		if c != 0 {
			return false
		}
	}
	return true
}
