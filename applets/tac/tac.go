// Package tac is the applet tac, which follows tac of GNU coreutils (D47,
// D51). It writes each file with its records in reverse order. A record
// ends with the separator, a newline by default.
//
// tac reads a regular file from the end in blocks, as the reference does
// for a file that it can seek, when the separator is a string. It reads
// any other input whole before it writes it, as the reference does for an
// input that it cannot seek. With -r the separator is a POSIX basic
// regular expression.
package tac

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"io"
	"io/fs"
	"syscall"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/regex"
	"github.com/xo/ox"
)

// Tac is the applet tac.
var Tac = &applet.Command{Name: "tac", Run: run}

// options are the options of tac.
type options struct {
	before bool
	regex  bool
	sep    string
}

// run runs tac.
func run(ctx context.Context, inv *applet.Invocation) applet.Result {
	o := options{sep: "\n"}
	files, res, ok := inv.Parse(applet.Spec{
		Usage:       "write each FILE with its last record first",
		Operands:    "[FILE]...",
		LongOptions: []string{"before", "regex", "separator", "help", "version"},
		Flags: ox.Flags().
			Bool("before", "put the separator before each record, not after it", ox.Short("b"), ox.Bind(&o.before)).
			Bool("regex", "read the separator as a regular expression", ox.Short("r"), ox.Bind(&o.regex)).
			String("separator", "end each record with STRING, not a newline", ox.Short("s"), ox.Spec("STRING"), ox.Bind(&o.sep)),
	})
	if !ok {
		return res
	}
	if o.sep == "" && o.regex {
		inv.Errorf("separator cannot be empty")
		return applet.Exit(1)
	}
	if o.sep == "" {
		o.sep = "\x00"
	}
	var find finder = plain([]byte(o.sep))
	if o.regex {
		// GNU tac reads the expression in the syntax of Emacs, where ^
		// and $ also match at a newline.
		re, err := regex.Compile(o.sep, regex.EmacsSyntax|regex.NewlineAnchor|locale(inv))
		if err != nil {
			inv.Errorf("%v", err)
			return applet.Exit(1)
		}
		find = backward(re)
	}
	if len(files) == 0 {
		files = []string{"-"}
	}
	out := bufio.NewWriterSize(inv.Stdout, 64*1024)
	status := 0
	for _, name := range files {
		if ctx.Err() != nil {
			out.Flush()
			return applet.Canceled(ctx)
		}
		if !o.regex && name != "-" {
			done, err := reverseFile(ctx, inv, out, name, []byte(o.sep), o.before)
			var re *readError
			switch {
			case !done:
			case errors.As(err, &re):
				status = 1
				inv.Errorf("%s: read error: %s", inv.QuoteFile(name), applet.ErrorText(re.err))
			case ctx.Err() != nil:
				out.Flush()
				return applet.Canceled(ctx)
			case err != nil:
				return inv.WriteError(err)
			}
			if done {
				continue
			}
		}
		data, err := read(inv, name)
		if err != nil {
			status = 1
			var pe *fs.PathError
			if errors.As(err, &pe) && pe.Op == "open" {
				inv.Errorf("failed to open %s for reading: %s", inv.QuoteAlways(name), applet.ErrorText(pe.Err))
			} else {
				if errors.As(err, &pe) {
					err = pe.Err
				}
				inv.Errorf("%s: read error: %s", inv.QuoteFile(name), applet.ErrorText(err))
			}
			continue
		}
		if err := reverse(ctx, out, data, find, o.before); err != nil {
			if ctx.Err() != nil {
				out.Flush()
				return applet.Canceled(ctx)
			}
			if errors.Is(err, regex.ErrLimit) {
				if err := out.Flush(); err != nil {
					return inv.WriteError(err)
				}
				inv.Errorf("%s: %s", inv.QuoteFile(name), err)
				return applet.Exit(1)
			}
			return inv.WriteError(err)
		}
	}
	if err := out.Flush(); err != nil {
		return inv.WriteError(err)
	}
	return applet.Exit(status)
}

// read reads the whole file name, or the standard input for "-".
func read(inv *applet.Invocation, name string) ([]byte, error) {
	if name == "-" {
		return io.ReadAll(inv.Stdin)
	}
	f, err := inv.Open(name)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	if fi, err := f.Stat(); err == nil && fi.IsDir() {
		return nil, syscall.EISDIR
	}
	return io.ReadAll(f)
}

// exactSize reports whether r holds size bytes. A file of /proc or /sys can
// hold more or fewer bytes than the size that it gives.
func exactSize(r io.ReaderAt, size int64) bool {
	var b [1]byte
	if n, err := r.ReadAt(b[:], size); n != 0 || err != nil && !errors.Is(err, io.EOF) {
		return false
	}
	if size == 0 {
		return true
	}
	n, _ := r.ReadAt(b[:], size-1)
	return n == 1
}

// readError is an error of a read in reverseAt, which tac reports and
// then goes on with the next file.
type readError struct {
	err error
}

func (e *readError) Error() string {
	return e.err.Error()
}

// reverseFile writes the records of the file name to w, last first, with
// reverseAt, when the file is a regular file that can be read at any
// offset. It reports false, and does nothing, when it cannot open the
// file or the file is not such a file.
func reverseFile(ctx context.Context, inv *applet.Invocation, w io.Writer, name string, sep []byte, before bool) (bool, error) {
	f, err := inv.Open(name)
	if err != nil {
		return false, nil
	}
	defer f.Close()
	ra, ok := f.(io.ReaderAt)
	if !ok {
		return false, nil
	}
	fi, err := f.Stat()
	if err != nil || !fi.Mode().IsRegular() || !exactSize(ra, fi.Size()) {
		return false, nil
	}
	return true, reverseAt(ctx, w, ra, fi.Size(), sep, before)
}

// reverseAt writes the records of r, which holds size bytes, to w, last
// first, as reverse does for the string sep. It reads r from the end in
// blocks, as the reference reads a file that it can seek, so that it holds
// about twice the longest record and not the whole file.
func reverseAt(ctx context.Context, w io.Writer, r io.ReaderAt, size int64, sep []byte, before bool) error {
	const block = 64 * 1024
	// data holds the bytes of r from base that are not written yet. The
	// offsets end and limit are those of reverse, from base.
	var data []byte
	base := size
	end, limit := 0, 0
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		i := bytes.LastIndex(data[:limit], sep)
		if i < 0 && base > 0 {
			// Read the bytes before data, as many as data holds, so that
			// a long record takes time that grows with its length.
			n := int(min(int64(max(block, end)), base))
			grown := make([]byte, n+end)
			if _, err := r.ReadAt(grown[:n], base-int64(n)); err != nil && !errors.Is(err, io.EOF) {
				return &readError{err}
			}
			copy(grown[n:], data[:end])
			data, base = grown, base-int64(n)
			end, limit = end+n, limit+n
			continue
		}
		if i < 0 {
			break
		}
		start := i + len(sep)
		if before {
			start = i
		}
		if _, err := w.Write(data[start:end]); err != nil {
			return err
		}
		end, limit = start, i
	}
	_, err := w.Write(data[:end])
	return err
}

// finder returns, for the text data, a function that returns where the
// last separator in data[:limit] starts and ends, or -1.
type finder func(data []byte) func(limit int) (int, int, error)

// plain returns the finder of the string sep.
func plain(sep []byte) finder {
	return func(data []byte) func(int) (int, int, error) {
		return func(limit int) (int, int, error) {
			i := bytes.LastIndex(data[:limit], sep)
			return i, i + len(sep), nil
		}
	}
}

// backward returns the finder of the expression re. It tries each start
// from the end back, and takes the first one where re matches, with the
// longest match there, as GNU tac does. The match can be empty. It can
// end at the limit, where $ matches, and the text before the start counts
// for ^, \< and \b. A start whose byte cannot start a match is skipped.
// The text is prepared once, so that each try takes time that grows with
// the length of its match and not with the length of the text.
func backward(re *regex.Regexp) finder {
	set, skip := re.StartBytes()
	return func(data []byte) func(int) (int, int, error) {
		in := re.Prepare(string(data))
		return func(limit int) (int, int, error) {
			for p := limit - 1; p >= 0; p-- {
				if skip && !set[data[p]] {
					continue
				}
				m, err := re.MatchAt(in, p, limit)
				if err != nil {
					return -1, -1, err
				}
				if m != nil {
					return p, m[1], nil
				}
			}
			return -1, -1, nil
		}
	}
}

// reverse writes the records of data to w, last first. A record ends
// after a separator, or begins at it when before is true. tac looks for
// the separator from the end of data, and the next one must end before
// the start of the last one.
func reverse(ctx context.Context, w io.Writer, data []byte, find finder, before bool) error {
	last := find(data)
	end := len(data)
	limit := len(data)
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		i, j, err := last(limit)
		if err != nil {
			return err
		}
		if i < 0 {
			break
		}
		start := j
		if before {
			start = i
		}
		if _, err := w.Write(data[start:end]); err != nil {
			return err
		}
		end, limit = start, i
	}
	_, err := w.Write(data[:end])
	return err
}

// locale returns the flag of the regular expressions for the locale of inv.
func locale(inv *applet.Invocation) regex.Flags {
	if inv.UTF8() {
		return regex.UTF8
	}
	return 0
}
