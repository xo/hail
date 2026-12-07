// Package basenc holds the applets base64, base32 and basenc, which follow
// the programs of the same names in GNU coreutils (D47, D51). They encode
// a file in a text alphabet, or decode it back, and wrap the encoded lines.
package basenc

import (
	"bufio"
	"context"
	"errors"
	"io"
	"io/fs"
	"strconv"
	"strings"
	"syscall"

	"github.com/xo/hail/applet"
	"github.com/xo/ox"
)

// Base64 is the applet base64.
var Base64 = &applet.Command{Name: "base64", Run: func(ctx context.Context, inv *applet.Invocation) applet.Result {
	return run(ctx, inv, "Base64 encode or decode FILE, or the standard input, to the standard output", &base64Std)
}}

// Base32 is the applet base32.
var Base32 = &applet.Command{Name: "base32", Run: func(ctx context.Context, inv *applet.Invocation) applet.Result {
	return run(ctx, inv, "Base32 encode or decode FILE, or the standard input, to the standard output", &base32Std)
}}

// Basenc is the applet basenc.
var Basenc = &applet.Command{Name: "basenc", Run: func(ctx context.Context, inv *applet.Invocation) applet.Result {
	return run(ctx, inv, "encode or decode FILE, or the standard input, in the encoding of a flag", nil)
}}

// options holds what the flags ask for.
type options struct {
	enc    *encoding
	decode bool
	ignore bool
	wrap   string
	set    bool
}

// run runs base64, base32 or basenc. enc is the encoding of base64 and
// base32, and nil for basenc, which takes it from a flag.
func run(ctx context.Context, inv *applet.Invocation, usage string, enc *encoding) applet.Result {
	o := options{enc: enc}
	flags := ox.Flags()
	var order []string
	if enc == nil {
		for _, e := range []*encoding{&base64Std, &base64URL, &base58, &base32Std, &base32Hex, &base16, &base2MSB, &base2LSB} {
			flags = flags.Hook(e.name, e.usage, func(*ox.Context) { o.enc = e })
			order = append(order, e.name)
		}
	}
	flags = flags.
		Bool("decode", "decode the data", ox.Short("d"), ox.Bind(&o.decode)).
		Bool("ignore-garbage", "when decoding, skip bytes that are not in the alphabet", ox.Short("i"), ox.Bind(&o.ignore)).
		String("wrap", "break encoded lines after COLS characters, 76 by default, and 0 for no breaks", ox.Short("w"), ox.Spec("COLS"), ox.BindSet(&o.wrap, &o.set))
	order = append(order, "decode", "ignore-garbage", "wrap")
	if enc == nil {
		flags = flags.Hook(z85.name, z85.usage, func(*ox.Context) { o.enc = &z85 })
		order = append(order, z85.name)
	}
	operands, res, ok := inv.Parse(applet.Spec{
		Usage:       usage,
		Operands:    "[FILE]",
		Flags:       flags,
		LongOptions: append(order, "help", "version"),
	})
	if !ok {
		return res
	}
	wrap := 76
	if o.set {
		w, ok := parseWrap(o.wrap)
		if !ok {
			inv.Errorf("invalid wrap size: %s", applet.Quote(o.wrap, inv.UTF8()))
			return applet.Exit(1)
		}
		wrap = w
	}
	switch {
	case len(operands) > 1:
		return inv.Usage(1, "extra operand %s", applet.Quote(operands[1], inv.UTF8()))
	case o.enc == nil:
		return inv.Usage(1, "missing encoding type")
	}
	name := "-"
	if len(operands) == 1 {
		name = operands[0]
	}
	var r io.Reader = inv.Stdin
	if name != "-" {
		f, err := inv.Open(name)
		if err != nil {
			inv.Error(err)
			return applet.Exit(1)
		}
		defer f.Close()
		if fi, err := f.Stat(); err == nil && fi.IsDir() {
			inv.Errorf("read error: %s", applet.ErrorText(syscall.EISDIR))
			return applet.Exit(1)
		}
		r = f
	}
	out := bufio.NewWriterSize(inv.Stdout, 64*1024)
	var err error
	if o.decode {
		err = decode(ctx, r, out, o.enc, o.ignore)
	} else {
		w := &wrapper{w: out, cols: wrap}
		var wrote bool
		wrote, err = encode(ctx, r, w, o.enc)
		if err == nil && wrap > 0 && wrote && w.col > 0 {
			err = out.WriteByte('\n')
			if err != nil {
				err = &writeError{err}
			}
		}
	}
	var we *writeError
	var re *readError
	status := 0
	switch {
	case errors.As(err, &we):
		return inv.WriteError(we.err)
	case errors.As(err, &re):
		inv.Errorf("read error: %s", applet.ErrorText(re.err))
		status = 1
	case errors.Is(err, errInvalid):
		if ferr := out.Flush(); ferr != nil {
			return inv.WriteError(ferr)
		}
		inv.Errorf("%s", err.Error())
		status = 1
	case err != nil:
		inv.Errorf("%s", err.Error())
		status = 1
	}
	if err := out.Flush(); err != nil {
		return inv.WriteError(err)
	}
	return applet.Exit(status)
}

// parseWrap reads the number of columns of -w, as strtoimax of C reads it:
// spaces and a sign may come first, and the base is 10. A number past the
// largest int64 means no wrap, as in GNU.
func parseWrap(s string) (int, bool) {
	t := strings.TrimLeft(s, " \t\n\v\f\r")
	t = strings.TrimPrefix(t, "+")
	if t == "" || t[0] < '0' || t[0] > '9' {
		return 0, false
	}
	for _, c := range []byte(t) {
		if c < '0' || c > '9' {
			return 0, false
		}
	}
	n, err := strconv.ParseInt(t, 10, 64)
	if err != nil {
		return 0, true
	}
	if n > int64(maxInt) {
		return 0, true
	}
	return int(n), true
}

// maxInt is the largest int.
const maxInt = int(^uint(0) >> 1)

// errInvalid is the error of input that does not decode.
var errInvalid = errors.New("invalid input")

// errZ85Length is the error of z85 input whose length is not a multiple
// of 4.
var errZ85Length = errors.New("invalid input (length must be multiple of 4 characters)")

// writeError is an error of a write to the standard output.
type writeError struct {
	err error
}

func (e *writeError) Error() string {
	return e.err.Error()
}

// readError is an error of a read of the input.
type readError struct {
	err error
}

func (e *readError) Error() string {
	return e.err.Error()
}

// readErr turns the error err of a read into a *readError, and keeps a
// *fs.PathError as the error that it holds.
func readErr(err error) error {
	var pe *fs.PathError
	if errors.As(err, &pe) {
		err = pe.Err
	}
	return &readError{err}
}

// wrapper writes encoded text and breaks it into lines of cols characters.
type wrapper struct {
	w    *bufio.Writer
	cols int
	col  int
}

// write writes the encoded text p.
func (w *wrapper) write(p []byte) error {
	if w.cols <= 0 {
		if _, err := w.w.Write(p); err != nil {
			return &writeError{err}
		}
		return nil
	}
	for len(p) > 0 {
		n := min(w.cols-w.col, len(p))
		if _, err := w.w.Write(p[:n]); err != nil {
			return &writeError{err}
		}
		p = p[n:]
		w.col += n
		if w.col == w.cols {
			if err := w.w.WriteByte('\n'); err != nil {
				return &writeError{err}
			}
			w.col = 0
		}
	}
	return nil
}

// encode encodes r in the encoding enc to w. It reports whether it wrote
// any text.
func encode(ctx context.Context, r io.Reader, w *wrapper, enc *encoding) (bool, error) {
	wrote := false
	if enc.whole != nil {
		var all []byte
		buf := make([]byte, 32*1024)
		for {
			if err := ctx.Err(); err != nil {
				return false, err
			}
			n, err := r.Read(buf)
			all = append(all, buf[:n]...)
			if err == io.EOF {
				break
			}
			if err != nil {
				return false, readErr(err)
			}
		}
		text := enc.whole(all)
		return len(text) > 0, w.write(text)
	}
	block := enc.block
	buf := make([]byte, 30*1024)
	pending := 0
	var text []byte
	for {
		if err := ctx.Err(); err != nil {
			return wrote, err
		}
		n, err := io.ReadFull(r, buf[pending:])
		n += pending
		eof := err == io.EOF || err == io.ErrUnexpectedEOF
		if err != nil && !eof {
			return wrote, readErr(err)
		}
		full := n - n%block
		if eof && full != n && enc.exact {
			return wrote, errZ85Length
		}
		if eof {
			full = n
		}
		if full > 0 {
			text = enc.encode(text[:0], buf[:full])
			wrote = true
			if err := w.write(text); err != nil {
				return wrote, err
			}
		}
		pending = copy(buf, buf[full:n])
		if eof {
			return wrote, nil
		}
	}
}

// decode decodes r in the encoding enc to w. ignore drops each byte that
// is not in the alphabet. Without it only newlines are dropped.
func decode(ctx context.Context, r io.Reader, w *bufio.Writer, enc *encoding, ignore bool) error {
	buf := make([]byte, 32*1024)
	// q holds the k bytes of the quantum so far. out holds the bytes that
	// the quanta of one read decode to, which go to w in one write.
	q, k := make([]byte, enc.quantum), 0
	var all []byte
	var out []byte
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		n, rerr := r.Read(buf)
		out = out[:0]
		ok := true
		for _, c := range buf[:n] {
			if c == '\n' || ignore && !enc.keep(c) {
				continue
			}
			if enc.whole != nil {
				all = append(all, c)
				continue
			}
			q[k] = c
			k++
			if k == len(q) {
				k = 0
				if out, ok = enc.decode(out, q); !ok {
					break
				}
			}
		}
		if _, err := w.Write(out); err != nil {
			return &writeError{err}
		}
		if !ok {
			return errInvalid
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			return readErr(rerr)
		}
	}
	if enc.whole != nil {
		out, ok := enc.unwhole(all)
		if !ok {
			return errInvalid
		}
		if _, err := w.Write(out); err != nil {
			return &writeError{err}
		}
		return nil
	}
	if k == 0 {
		return nil
	}
	q = q[:k]
	if enc.pad && q[len(q)-1] != '=' {
		for len(q) < enc.quantum {
			q = append(q, '=')
		}
	}
	out, ok := enc.decode(out[:0], q)
	if _, err := w.Write(out); err != nil {
		return &writeError{err}
	}
	if !ok {
		return errInvalid
	}
	return nil
}
