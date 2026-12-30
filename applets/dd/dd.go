// Package dd is the applet dd, which follows GNU dd (D47, D51). It copies
// its input to its output in blocks, and converts the data on the way.
// hail does not print the statistics on SIGUSR1, and takes the flags of
// iflag= and oflag= that only change how the system reads and writes, such
// as direct and nocache, without doing anything for them.
package dd

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"strconv"
	"strings"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/num"
	"github.com/xo/hail/internal/numeric"
	"github.com/xo/hail/vfs"
)

// Dd is the applet dd.
var Dd = &applet.Command{Name: "dd", Run: run}

// The words of conv=, the words of iflag= and oflag=, and the words that
// oflag= refuses, between spaces.
const (
	convWords = "ascii ebcdic ibm block unblock lcase ucase sparse swab sync excl nocreat notrunc noerror fdatasync fsync"
	flagWords = "append direct directory dsync sync fullblock nonblock noatime nocache noctty nofollow count_bytes skip_bytes seek_bytes binary text"
	inputOnly = "fullblock count_bytes skip_bytes"
)

// options holds the operands of dd.
type options struct {
	in, out           string
	ibs, obs, cbs     int64
	bs                bool
	skip, seek, count uint64
	countSet          bool
	// skipB, seekB and countB are true for a number of bytes, which has a
	// suffix that ends with B, and not of blocks.
	skipB, seekB, countB bool
	conv, iflag          map[string]bool
	oflag                map[string]bool
	status               string
}

// stats counts the records.
type stats struct {
	inFull, inPart   uint64
	outFull, outPart uint64
	truncated        uint64
	bytes            int64
}

// run runs dd.
func run(ctx context.Context, inv *applet.Invocation) applet.Result {
	args := inv.Args[1:]
	if len(args) > 0 && args[0] == "--" {
		args = args[1:]
	} else if len(args) > 0 && strings.HasPrefix(args[0], "-") {
		_, res, _ := inv.Parse(applet.Spec{
			Usage:    "copy a file in blocks, and convert it on the way",
			Operands: "[OPERAND]...",
		})
		return res
	}
	o := options{ibs: 512, obs: 512, conv: map[string]bool{}, iflag: map[string]bool{}, oflag: map[string]bool{}}
	for _, a := range args {
		if res, ok := o.operand(inv, a); !ok {
			return res
		}
	}
	if res, ok := o.check(inv); !ok {
		return res
	}
	d := &copier{inv: inv, o: &o, start: inv.Now()}
	return d.run(ctx)
}

// number reads a number of dd: a count with a suffix, or a product such
// as 2x512. The suffix B alone stands for 1.
func number(s string) (uint64, bool) {
	n := uint64(1)
	for _, part := range strings.Split(s, "x") {
		if t := strings.TrimSuffix(part, "B"); t != "" && t[len(t)-1] >= '0' && t[len(t)-1] <= '9' {
			part = t
		}
		v, err := num.Parse(part, "bcEGkKMPQRTwYZ0")
		if err != nil {
			return 0, false
		}
		hi, lo := mul64(n, v)
		if hi != 0 {
			return 0, false
		}
		n = lo
	}
	return n, true
}

// mul64 returns the product of a and b in two words.
func mul64(a, b uint64) (uint64, uint64) {
	if a == 0 || b == 0 {
		return 0, 0
	}
	p := a * b
	if p/b != a {
		return 1, p
	}
	return 0, p
}

// operand reads one operand NAME=VALUE.
func (o *options) operand(inv *applet.Invocation, a string) (applet.Result, bool) {
	name, value, ok := strings.Cut(a, "=")
	if !ok {
		return inv.Usage(1, "unrecognized operand %s", inv.QuoteAlways(a)), false
	}
	number := func() (uint64, bool) {
		n, ok := number(value)
		if (strings.HasPrefix(value, "0x") || strings.Contains(value, "x0x")) && !strings.HasSuffix(value, "x") {
			inv.Errorf("warning: %s is a zero multiplier; use %s if that is intended", inv.Quote("0x"), inv.Quote("00x"))
		}
		return n, ok
	}
	size := func(dst *int64) (applet.Result, bool) {
		n, ok := number()
		if !ok || n == 0 || n > 1<<62 {
			inv.Errorf("invalid number: %s", inv.QuoteAlways(value))
			return applet.Exit(1), false
		}
		*dst = int64(n)
		return applet.Result{}, true
	}
	count := func(dst *uint64, inBytes *bool) (applet.Result, bool) {
		n, ok := number()
		if !ok {
			inv.Errorf("invalid number: %s", inv.QuoteAlways(value))
			return applet.Exit(1), false
		}
		*dst, *inBytes = n, strings.Contains(value, "B")
		return applet.Result{}, true
	}
	words := func(dst map[string]bool, allowed, refused, what string) (applet.Result, bool) {
		for _, w := range strings.Split(value, ",") {
			if !contains(allowed, w) || contains(refused, w) {
				return inv.Usage(1, "invalid %s: %s", what, inv.Quote(w)), false
			}
			dst[w] = true
		}
		return applet.Result{}, true
	}
	switch name {
	case "if":
		o.in = value
	case "of":
		o.out = value
	case "ibs":
		return size(&o.ibs)
	case "obs":
		return size(&o.obs)
	case "bs":
		var bs int64
		if res, ok := size(&bs); !ok {
			return res, false
		}
		o.ibs, o.obs, o.bs = bs, bs, true
	case "cbs":
		return size(&o.cbs)
	case "skip", "iseek":
		return count(&o.skip, &o.skipB)
	case "seek", "oseek":
		return count(&o.seek, &o.seekB)
	case "count":
		o.countSet = true
		return count(&o.count, &o.countB)
	case "conv":
		return words(o.conv, convWords, "", "conversion")
	case "iflag":
		return words(o.iflag, flagWords, "", "input flag")
	case "oflag":
		return words(o.oflag, flagWords, inputOnly, "output flag")
	case "status":
		switch value {
		case "none", "noxfer", "progress":
			o.status = value
		default:
			return inv.Usage(1, "invalid status level: %s", inv.Quote(value)), false
		}
	default:
		return inv.Usage(1, "unrecognized operand %s", inv.QuoteAlways(a)), false
	}
	return applet.Result{}, true
}

// contains reports whether the words of list hold s.
func contains(list, s string) bool {
	for _, w := range strings.Fields(list) {
		if w == s {
			return true
		}
	}
	return false
}

// check refuses conversions that cannot go together.
func (o *options) check(inv *applet.Invocation) (applet.Result, bool) {
	if o.cbs == 0 {
		delete(o.conv, "block")
		delete(o.conv, "unblock")
	}
	n := 0
	for _, w := range []string{"ascii", "ebcdic", "ibm"} {
		if o.conv[w] {
			n++
		}
	}
	var msg string
	switch {
	case n > 1:
		msg = "cannot combine any two of {ascii,ebcdic,ibm}"
	case o.conv["block"] && o.conv["unblock"]:
		msg = "cannot combine block and unblock"
	case o.conv["lcase"] && o.conv["ucase"]:
		msg = "cannot combine lcase and ucase"
	case o.conv["excl"] && o.conv["nocreat"]:
		msg = "cannot combine excl and nocreat"
	case o.iflag["direct"] && o.iflag["nocache"], o.oflag["direct"] && o.oflag["nocache"]:
		msg = "cannot combine direct and nocache"
	}
	if msg != "" {
		inv.Errorf("%s", msg)
		return applet.Exit(1), false
	}
	return applet.Result{}, true
}

// copier copies the input to the output.
type copier struct {
	inv    *applet.Invocation
	o      *options
	st     stats
	start  time.Time
	inName string
	// outName names the output in the messages, and w is the output.
	outName string
	w       io.Writer
	// obuf holds the output that waits for a full block of obs bytes.
	obuf []byte
	// col is the column of block, and cut is true while block drops the
	// rest of a long line.
	col int64
	cut bool
	// ubuf holds the start of a record of unblock.
	ubuf []byte
}

// run copies, and writes the statistics.
func (d *copier) run(ctx context.Context) applet.Result {
	o := d.o
	var in io.Reader = d.inv.Stdin
	d.inName = "standard input"
	if o.in != "" {
		f, err := d.inv.Open(o.in)
		if err != nil {
			d.inv.Errorf("failed to open %s: %s", d.inv.QuoteAlways(o.in), applet.ErrorText(err))
			return applet.Exit(1)
		}
		defer f.Close()
		in, d.inName = f, o.in
	}
	d.w = d.inv.Stdout
	d.outName = "standard output"
	if o.out != "" {
		f, res, ok := d.openOut()
		if !ok {
			return res
		}
		defer f.Close()
		d.w, d.outName = f, o.out
	}
	if err := d.skip(in); err != nil {
		d.inv.Errorf("%s: cannot skip to specified offset", d.inv.QuoteFile(d.inName))
	}
	status := 0
	err := d.copy(ctx, in)
	var we *writeError
	switch {
	case errors.As(err, &we) && applet.IsPipe(we.err):
		return d.inv.WriteError(we.err)
	case errors.As(err, &we):
		d.inv.Errorf("error writing %s: %s", d.inv.QuoteAlways(d.outName), applet.ErrorText(we.err))
		status = 1
	case err != nil && ctx.Err() != nil:
		d.summary()
		return applet.Canceled(ctx)
	case err != nil:
		d.inv.Errorf("error reading %s: %s", d.inv.QuoteAlways(d.inName), applet.ErrorText(unwrapPath(err)))
		status = 1
	}
	d.summary()
	return applet.Exit(status)
}

// unwrapPath returns the error of a file operation without the path.
func unwrapPath(err error) error {
	var pe *fs.PathError
	if errors.As(err, &pe) {
		return pe.Err
	}
	return err
}

// openOut opens the file of of=.
func (d *copier) openOut() (vfs.File, applet.Result, bool) {
	o := d.o
	flag := vfs.O_WRONLY
	if o.oflag["append"] {
		flag |= vfs.O_APPEND
	}
	if !o.conv["nocreat"] {
		flag |= vfs.O_CREATE
	}
	if o.conv["excl"] {
		flag |= vfs.O_EXCL
	}
	seek := int64(o.seek)
	if !o.oflag["seek_bytes"] && !o.seekB {
		seek *= o.obs
	}
	if !o.conv["notrunc"] && seek == 0 && !o.oflag["append"] {
		flag |= vfs.O_TRUNC
	}
	f, err := d.inv.OpenFile(o.out, flag, 0o666)
	if err != nil {
		d.inv.Errorf("failed to open %s: %s", d.inv.QuoteAlways(o.out), applet.ErrorText(err))
		return nil, applet.Exit(1), false
	}
	if seek > 0 {
		if t, ok := f.(interface{ Truncate(int64) error }); ok && !o.conv["notrunc"] {
			if fi, err := f.Stat(); err == nil && fi.Mode().IsRegular() && fi.Size() > seek {
				_ = t.Truncate(seek)
			}
		}
		if s, ok := f.(io.Seeker); ok {
			if _, err := s.Seek(seek, io.SeekStart); err != nil {
				d.inv.Errorf("%s: cannot seek: %s", d.inv.QuoteFile(o.out), applet.ErrorText(err))
				f.Close()
				return nil, applet.Exit(1), false
			}
		}
	}
	return f, applet.Result{}, true
}

// skip skips the start of the input for skip=. It returns an error when
// the input ends first.
func (d *copier) skip(in io.Reader) error {
	n := int64(d.o.skip)
	if !d.o.iflag["skip_bytes"] && !d.o.skipB {
		n *= d.o.ibs
	}
	if n == 0 {
		return nil
	}
	if f, ok := in.(vfs.File); ok {
		if s, ok := in.(io.Seeker); ok {
			if fi, err := f.Stat(); err == nil && fi.Mode().IsRegular() {
				if n > fi.Size() {
					_, _ = s.Seek(0, io.SeekEnd)
					return io.EOF
				}
				_, err := s.Seek(n, io.SeekCurrent)
				return err
			}
		}
	}
	got, err := io.CopyN(io.Discard, in, n)
	if got < n {
		return io.EOF
	}
	return err
}

// writeError is an error of a write of the output.
type writeError struct {
	err error
}

func (e *writeError) Error() string {
	return e.err.Error()
}

// copy copies the blocks.
func (d *copier) copy(ctx context.Context, in io.Reader) error {
	o := d.o
	buf := make([]byte, o.ibs)
	limit := o.count
	countBytes := o.iflag["count_bytes"] || o.countB
	var read uint64
	for !o.countSet || read < limit {
		if err := ctx.Err(); err != nil {
			return err
		}
		want := buf
		if countBytes && limit-read < uint64(len(want)) {
			want = buf[:limit-read]
		}
		n, err := d.read(in, want)
		if n == 0 && err != nil && !errors.Is(err, io.EOF) {
			if !o.conv["noerror"] {
				return err
			}
			d.inv.Errorf("error reading %s: %s", d.inv.QuoteAlways(d.inName), applet.ErrorText(unwrapPath(err)))
			continue
		}
		if n == 0 {
			break
		}
		if n == len(buf) {
			d.st.inFull++
		} else {
			d.st.inPart++
		}
		if countBytes {
			read += uint64(n)
		} else {
			read++
		}
		block := buf[:n]
		if o.conv["sync"] && n < len(buf) {
			fill := byte(0)
			if o.conv["block"] || o.conv["unblock"] {
				fill = ' '
			}
			for i := n; i < len(buf); i++ {
				buf[i] = fill
			}
			block = buf
		}
		if err := d.convert(block); err != nil {
			return err
		}
		if err != nil {
			break
		}
	}
	return d.finish()
}

// read reads one block, or with iflag=fullblock, as much as fills it.
func (d *copier) read(in io.Reader, buf []byte) (int, error) {
	if d.o.iflag["fullblock"] {
		n, err := io.ReadFull(in, buf)
		if errors.Is(err, io.ErrUnexpectedEOF) {
			err = io.EOF
		}
		return n, err
	}
	for {
		n, err := in.Read(buf)
		if n > 0 || err != nil {
			return n, err
		}
	}
}

// convert converts one block and passes it to the output.
func (d *copier) convert(block []byte) error {
	o := d.o
	if o.conv["swab"] {
		for i := 0; i+1 < len(block); i += 2 {
			block[i], block[i+1] = block[i+1], block[i]
		}
	}
	if o.conv["ascii"] {
		translate(block, toASCII)
	}
	if !o.conv["ebcdic"] && !o.conv["ibm"] {
		changeCase(block, o.conv)
	}
	switch {
	case o.conv["block"]:
		return d.block(block)
	case o.conv["unblock"]:
		return d.unblock(block)
	}
	return d.emit(block)
}

// translate maps each byte of b through the table t.
func translate(b []byte, t string) {
	for i, c := range b {
		b[i] = t[c]
	}
}

// changeCase does conv=lcase and conv=ucase.
func changeCase(b []byte, conv map[string]bool) {
	switch {
	case conv["lcase"]:
		for i, c := range b {
			if c >= 'A' && c <= 'Z' {
				b[i] = c + 'a' - 'A'
			}
		}
	case conv["ucase"]:
		for i, c := range b {
			if c >= 'a' && c <= 'z' {
				b[i] = c - 'a' + 'A'
			}
		}
	}
}

// emit passes converted bytes to the output, after the conversions that
// come last.
func (d *copier) emit(b []byte) error {
	o := d.o
	if o.conv["ebcdic"] || o.conv["ibm"] {
		changeCase(b, o.conv)
		t := toEBCDIC
		if o.conv["ibm"] {
			t = toIBM
		}
		translate(b, t)
	}
	if o.bs && !o.conv["block"] && !o.conv["unblock"] {
		return d.write(b)
	}
	d.obuf = append(d.obuf, b...)
	for int64(len(d.obuf)) >= o.obs {
		if err := d.write(d.obuf[:o.obs]); err != nil {
			return err
		}
		d.obuf = d.obuf[o.obs:]
	}
	if len(d.obuf) == 0 {
		d.obuf = nil
	}
	return nil
}

// write writes one output block.
func (d *copier) write(b []byte) error {
	if len(b) == 0 {
		return nil
	}
	n, err := d.w.Write(b)
	d.st.bytes += int64(n)
	if err != nil {
		if n > 0 {
			d.st.outPart++
		}
		return &writeError{err}
	}
	if int64(len(b)) == d.o.obs {
		d.st.outFull++
	} else {
		d.st.outPart++
	}
	return nil
}

// block turns lines into records of cbs bytes, padded with spaces.
func (d *copier) block(b []byte) error {
	var out []byte
	for _, c := range b {
		if c == '\n' {
			out = append(out, bytes.Repeat([]byte{' '}, int(d.o.cbs-d.col))...)
			d.col, d.cut = 0, false
			continue
		}
		if d.col == d.o.cbs {
			if !d.cut {
				d.st.truncated++
				d.cut = true
			}
			continue
		}
		out = append(out, c)
		d.col++
	}
	return d.emit(out)
}

// unblock turns records of cbs bytes into lines, without the spaces at
// their ends.
func (d *copier) unblock(b []byte) error {
	var out []byte
	d.ubuf = append(d.ubuf, b...)
	for int64(len(d.ubuf)) >= d.o.cbs {
		out = append(out, bytes.TrimRight(d.ubuf[:d.o.cbs], " ")...)
		out = append(out, '\n')
		d.ubuf = d.ubuf[d.o.cbs:]
	}
	return d.emit(out)
}

// finish writes what waits at the end of the input.
func (d *copier) finish() error {
	switch {
	case d.o.conv["block"] && d.col > 0:
		pad := bytes.Repeat([]byte{' '}, int(d.o.cbs-d.col))
		d.col = 0
		if err := d.emit(pad); err != nil {
			return err
		}
	case d.o.conv["unblock"] && len(d.ubuf) > 0:
		out := append(bytes.TrimRight(d.ubuf, " "), '\n')
		d.ubuf = nil
		if err := d.emit(out); err != nil {
			return err
		}
	}
	b := d.obuf
	d.obuf = nil
	return d.write(b)
}

// summary writes the statistics on the standard error, as status= asks.
func (d *copier) summary() {
	if d.o.status == "none" {
		return
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%d+%d records in\n%d+%d records out\n", d.st.inFull, d.st.inPart, d.st.outFull, d.st.outPart)
	if d.st.truncated > 0 {
		s := "s"
		if d.st.truncated == 1 {
			s = ""
		}
		fmt.Fprintf(&b, "%d truncated record%s\n", d.st.truncated, s)
	}
	if d.o.status != "noxfer" {
		b.WriteString(transfer(d.st.bytes, d.inv.Now().Sub(d.start), d.inv.Numbers()))
	}
	_, _ = io.WriteString(d.inv.Stderr, b.String())
}

// transfer returns the line of the bytes, the time and the rate, with the
// decimal sign of the locale l.
func transfer(n int64, elapsed time.Duration, l numeric.Locale) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%d byte", n)
	if n != 1 {
		b.WriteString("s")
	}
	if n >= 1000 {
		fmt.Fprintf(&b, " (%s, %s)", l.Swap(human(float64(n), 1000, "B")), l.Swap(human(float64(n), 1024, "iB")))
	}
	secs := elapsed.Seconds()
	rate := "Infinity B"
	if secs > 0 {
		rate = human(float64(n)/secs, 1000, "B")
	}
	fmt.Fprintf(&b, " copied, %s s, %s/s\n", l.Swap(strconv.FormatFloat(secs, 'g', 6, 64)), l.Swap(rate))
	return b.String()
}

// human writes v with a prefix of the base, as 1.5 MB or 1.4 MiB.
func human(v float64, base float64, unit string) string {
	prefixes := "kMGTPEZYRQ"
	if v < base {
		if unit == "B" && base == 1000 {
			return fmt.Sprintf("%.1f kB", v/1000)
		}
		return fmt.Sprintf("%.0f B", v)
	}
	i := -1
	for v >= base && i < len(prefixes)-1 {
		v /= base
		i++
	}
	p := string(prefixes[i])
	if base == 1024 {
		p = strings.ToUpper(p)
	}
	if v < 100 {
		return fmt.Sprintf("%.1f %s%s", v, p, unit)
	}
	return fmt.Sprintf("%.0f %s%s", v, p, unit)
}
