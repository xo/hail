// Package utmpdump holds the applet utmpdump, which follows utmpdump of
// util-linux (D51). It writes the records of a file of logins, such as wtmp,
// as text, and makes the records of Linux from that text.
package utmpdump

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/netip"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/ulopt"
	"github.com/xo/hail/applets/internal/utmp"
	"github.com/xo/hail/vfs"
	"github.com/xo/ox"
)

// Utmpdump is the applet utmpdump.
var Utmpdump = &applet.Command{Name: "utmpdump", Run: func(ctx context.Context, inv *applet.Invocation) applet.Result {
	return run(ctx, inv, runtime.GOOS, runtime.GOARCH)
}}

// lastRecords is how many records --follow writes of what the file has at the
// start, and followEvery how often it looks for more.
const (
	lastRecords = 10
	followEvery = time.Second
)

// writeError is an error of the output.
type writeError struct{ error }

// dumper holds what utmpdump reads and writes.
type dumper struct {
	inv *applet.Invocation
	in  io.Reader
	out *bufio.Writer
	// name is the name of the input in a message.
	name string
	goos string
}

// run runs utmpdump on the system goos with processors of the kind goarch.
func run(ctx context.Context, inv *applet.Invocation, goos, goarch string) applet.Result {
	var follow, reverse, hasOutput bool
	var output string
	operands, res, ok := ulopt.Parse(inv, applet.Spec{
		Usage:       "write the records of logins of FILE, or of the standard input, as text",
		Operands:    "[FILE]",
		LongOptions: []string{"follow", "output", "reverse", "help", "version"},
		Flags: ox.Flags().
			Bool("follow", "write the last 10 records, and wait for more at the end of the file", ox.Short("f"), ox.Bind(&follow)).
			String("output", "write to the file OUTPUT in place of the standard output", ox.Short("o"), ox.Spec("OUTPUT"), ox.BindSet(&output, &hasOutput)).
			Bool("reverse", "make records from the text that utmpdump wrote", ox.Short("r"), ox.Bind(&reverse)),
	})
	if !ok {
		return res
	}
	if reverse && goos != "linux" {
		inv.Errorf("--reverse makes the records of Linux, and %s has other ones", goos)
		return applet.Exit(1)
	}
	d := &dumper{inv: inv, in: inv.Stdin, name: "/dev/stdin", goos: goos}
	var file vfs.File
	switch {
	case len(operands) > 0:
		d.name = operands[0]
		f, err := inv.Open(d.name)
		if err != nil {
			return d.cannotOpen(d.name, err)
		}
		defer f.Close()
		file, d.in = f, f
	case follow:
		inv.Errorf("following standard input is unsupported")
		return applet.Exit(1)
	}
	d.out = bufio.NewWriter(inv.Stdout)
	closeOut := func() error { return nil }
	if hasOutput {
		f, err := inv.OpenFile(output, vfs.O_WRONLY|vfs.O_CREATE|vfs.O_TRUNC, 0o666)
		if err != nil {
			return d.cannotOpen(output, err)
		}
		d.out, closeOut = bufio.NewWriter(f), f.Close
	}
	what, act := "dump", d.dump
	switch {
	case reverse:
		what, act = "undump", func(ctx context.Context) error { return d.undump(ctx, goarch) }
	case follow:
		act = func(ctx context.Context) error { return d.follow(ctx, file) }
	}
	fmt.Fprintf(inv.Stderr, "Utmp %s of %s\n", what, applet.SafeText(d.name))
	err := act(ctx)
	if ferr := d.out.Flush(); ferr != nil && err == nil {
		err = &writeError{ferr}
	}
	if cerr := closeOut(); cerr != nil && err == nil {
		err = &writeError{cerr}
	}
	var we *writeError
	switch {
	case ctx.Err() != nil:
		return applet.Canceled(ctx)
	case errors.As(err, &we):
		return inv.WriteError(we.error)
	case errors.Is(err, errExtraNewline):
		inv.Errorf("%s", err)
		return applet.Exit(1)
	case err != nil:
		inv.Errorf("cannot read %s: %s", applet.SafeText(d.name), applet.ErrorText(err))
		return applet.Exit(1)
	}
	return applet.Exit(0)
}

// cannotOpen writes the error of the file name.
func (d *dumper) cannotOpen(name string, err error) applet.Result {
	d.inv.Errorf("cannot open %s: %s", applet.SafeText(name), applet.ErrorText(err))
	return applet.Exit(1)
}

// dump writes every record of the input.
func (d *dumper) dump(ctx context.Context) error {
	r := utmp.NewReader(d.goos)
	r.Start(d.in, sizeOf(d.in))
	return d.each(ctx, r, d.write)
}

// sizeOf returns the size of the file f, or 0 when it has none.
func sizeOf(f any) int64 {
	if f, ok := f.(interface{ Stat() (fs.FileInfo, error) }); ok {
		if fi, err := f.Stat(); err == nil {
			return fi.Size()
		}
	}
	return 0
}

// each calls do for each record that r has.
func (d *dumper) each(ctx context.Context, r *utmp.Reader, do func(*utmp.Record) error) error {
	for ctx.Err() == nil {
		rec, err := r.Next()
		if err == io.EOF {
			return nil
		}
		if err == nil {
			err = do(&rec)
		}
		if err != nil {
			return err
		}
	}
	return ctx.Err()
}

// write writes the record r as a line of text.
func (d *dumper) write(r *utmp.Record) error {
	if _, err := d.out.WriteString(line(r)); err != nil {
		return &writeError{err}
	}
	return nil
}

// follow writes the last records of the file f, and those that a program adds
// to it. A file that became smaller starts again at its first record.
func (d *dumper) follow(ctx context.Context, f vfs.File) error {
	at, ok := f.(io.ReaderAt)
	if fi, err := f.Stat(); err != nil {
		return err
	} else if !ok || !fi.Mode().IsRegular() {
		return errors.New("only a regular file can be followed")
	}
	r := utmp.NewReader(d.goos)
	var last [lastRecords]utmp.Record
	n := 0
	size := sizeOf(f)
	r.Start(io.NewSectionReader(at, 0, size), size)
	err := d.each(ctx, r, func(rec *utmp.Record) error {
		last[n%lastRecords] = *rec
		n++
		return nil
	})
	if err != nil {
		return err
	}
	for i := max(n-lastRecords, 0); i < n; i++ {
		if err := d.write(&last[i%lastRecords]); err != nil {
			return err
		}
	}
	for {
		if err := d.out.Flush(); err != nil {
			return &writeError{err}
		}
		if err := d.inv.Sleep(ctx, followEvery); err != nil {
			return err
		}
		fi, err := f.Stat()
		if err != nil {
			return err
		}
		switch size := fi.Size(); {
		case size < r.Offset() || r.Offset() == 0:
			r.Start(io.NewSectionReader(at, 0, size), size)
		case size == r.Offset():
			continue
		default:
			r.Continue(io.NewSectionReader(at, r.Offset(), size-r.Offset()))
		}
		if err := d.each(ctx, r, d.write); err != nil {
			return err
		}
	}
}

// line returns the record r as text. Its time is in UTC.
func line(r *utmp.Record) string {
	usec := r.Usec
	if usec < 0 || usec >= 1e6 {
		usec = 0
	}
	return fmt.Sprintf("[%d] [%05d] [%-4.4s] [%-8.32s] [%-12.32s] [%-20.256s] [%-15s] [%s,%06d+00:00]\n",
		r.Type, r.PID, clean(r.ID), clean(r.User), clean(r.Line), clean(r.Host), address(r.Addr),
		time.Unix(r.Sec, 0).UTC().Format("2006-01-02T15:04:05"), usec)
}

// clean returns s with a "?" for each byte that does not print, and for each
// bracket, which ends a field.
func clean(s string) string {
	b := []byte(s)
	for i, c := range b {
		if c < ' ' || c > '~' || c == '[' || c == ']' {
			b[i] = '?'
		}
	}
	return string(b)
}

// address returns the text of the address a, which is one of IPv4 when only
// its first word has a value.
func address(a [16]byte) string {
	if [12]byte(a[4:]) == [12]byte{} {
		return netip.AddrFrom4([4]byte(a[:4])).String()
	}
	return netip.AddrFrom16(a).String()
}

// The errors of undump. errLine is that of a line that holds no record.
var (
	errLine         = errors.New("parse error")
	errExtraNewline = errors.New("Extraneous newline in file. Exiting.") //nolint:staticcheck // The reference writes it so.
)

// maxLine is the longest line that undump reads.
const maxLine = 1 << 20

// undump writes the records that the lines of the input hold. It leaves out a
// line that holds none, and says so.
func (d *dumper) undump(ctx context.Context, goarch string) error {
	in := bufio.NewReaderSize(d.in, 4096)
	for ctx.Err() == nil {
		s, err := readLine(in)
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		r, err := parse(strings.TrimSuffix(s, "\n"))
		switch {
		case errors.Is(err, errLine):
			// The reference writes the line with its end.
			d.inv.Errorf("%s: %s\n", err, applet.SafeText(strings.TrimSuffix(s, "\n")))
			continue
		case err != nil:
			return err
		}
		b := r.Bytes()
		if goarch == "arm64" || goarch == "loong64" {
			b = r.Bytes400()
		}
		if _, err := d.out.Write(b); err != nil {
			return &writeError{err}
		}
	}
	return ctx.Err()
}

// readLine reads a line with its end. It fails for a line that is too long.
func readLine(in *bufio.Reader) (string, error) {
	var b []byte
	for {
		part, err := in.ReadSlice('\n')
		b = append(b, part...)
		switch {
		case len(b) > maxLine:
			return "", errors.New("a line is too long")
		case err == bufio.ErrBufferFull:
		case err == io.EOF && len(b) > 0, err == nil:
			return string(b), nil
		default:
			return "", err
		}
	}
}

// parse reads the line s of utmpdump. It fails with errLine when the first
// fields hold no number, or the last one no time, and with errExtraNewline
// when the line ends before its last field.
func parse(s string) (*utmp.Record, error) {
	if !strings.HasPrefix(s, "[") {
		return nil, errLine
	}
	var fields [8]string
	short := false
	for i := range fields {
		// A field has no bracket, so what is between two fields says nothing.
		_, rest, ok := strings.Cut(s, "[")
		if ok {
			fields[i], s, ok = strings.Cut(rest, "]")
		}
		if !ok {
			short = true
			break
		}
		fields[i] = strings.TrimRight(fields[i], " ")
	}
	typ, err := strconv.ParseInt(fields[0], 10, 16)
	if err != nil {
		return nil, errLine
	}
	pid, err := strconv.ParseInt(fields[1], 10, 32)
	if err != nil {
		return nil, errLine
	}
	if short {
		return nil, errExtraNewline
	}
	r := &utmp.Record{Type: int(typ), PID: int(pid), ID: fields[2], User: fields[3], Line: fields[4], Host: fields[5]}
	if a, err := netip.ParseAddr(fields[6]); err == nil && a.Zone() == "" {
		if a.Is4() {
			v4 := a.As4()
			copy(r.Addr[:], v4[:])
		} else {
			r.Addr = a.As16()
		}
	}
	var ok bool
	if r.Sec, r.Usec, ok = parseTime(fields[7]); !ok {
		return nil, errLine
	}
	return r, nil
}

// parseTime reads a time that utmpdump wrote, in UTC. Older releases wrote
// "Wed Dec 30 10:00:00 2026", which utmpdump takes as UTC too. A record holds
// the seconds in 32 bits without a sign.
func parseTime(s string) (sec, usec int64, ok bool) {
	const iso, old = "2006-01-02T15:04:05", "Mon Jan _2 15:04:05 2006"
	head, tail := s, ""
	layout := old
	if len(s) >= len(iso) && s[4] == '-' {
		head, tail, layout = s[:len(iso)], s[len(iso):], iso
		if head[10] == ' ' {
			layout = "2006-01-02 15:04:05"
		}
	} else {
		head = s[:min(len(s), len(old))]
	}
	t, err := time.Parse(layout, head)
	if err != nil || t.Unix() < 0 || t.Unix() > 1<<32-1 {
		return 0, 0, false
	}
	if digits, ok := strings.CutPrefix(tail, ","); ok {
		n := 0
		for n < len(digits) && n < 6 && '0' <= digits[n] && digits[n] <= '9' {
			usec = usec*10 + int64(digits[n]-'0')
			n++
		}
	}
	return t.Unix(), usec, true
}
