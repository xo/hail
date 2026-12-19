package uuencode

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"strings"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/vfs"
)

// Uudecode is the applet uudecode.
var Uudecode = &applet.Command{Name: "uudecode", Run: runDecode}

// decoder is the command line of uudecode.
var decoder = &program{
	name:     "uudecode",
	title:    "uudecode (GNU sharutils) - decode an encoded file",
	synopsis: "Usage:  uudecode [ -<flag> [<val>] | --<name>[{=| }<val>] ]... [<file>...]",
	helpText: "decode the files that uuencode wrote, or the standard input",
	operands: "[FILE]...",
	opts: []option{
		{short: 'o', long: "output-file", arg: "FILE", desc: "write to FILE, and not to the file of the header"},
		{short: 'c', long: "ignore-chmod", desc: "go on when the mode of the file cannot be set"},
	},
}

// The statuses of uudecode, which it joins with a bitwise or.
const (
	// exitInvalid is the status of input that is not valid.
	exitInvalid = 2
	// exitNoInput is the status of an input file that cannot be opened.
	exitNoInput = 4
	// exitFileError is the status of an output file that cannot be
	// written.
	exitFileError = 8
)

// errFatal ends uudecode after a fatal error, which it already wrote.
type errFatal struct {
	status int
}

func (e *errFatal) Error() string {
	return fmt.Sprintf("fatal error, status %d", e.status)
}

// runDecode runs uudecode.
func runDecode(ctx context.Context, inv *applet.Invocation) applet.Result {
	opts, args, res, ok := decoder.parse(inv)
	if !ok {
		return res
	}
	output, hasOutput := opts["output-file"]
	_, ignoreChmod := opts["ignore-chmod"]
	d := &decoding{inv: inv, ctx: ctx, output: output, hasOutput: hasOutput, ignoreChmod: ignoreChmod}
	if len(args) == 0 {
		if err := d.decode(inv.Stdin, "standard input"); err != nil {
			return d.end(err)
		}
		return applet.Exit(0)
	}
	status := 0
	for _, name := range args {
		f, err := inv.Open(name)
		if err != nil {
			fmt.Fprintf(inv.Stderr, "%s: %s: %s\n", inv.Name(), name, applet.ErrorText(err))
			status |= exitNoInput
			continue
		}
		err = d.decode(f, name)
		f.Close()
		if err != nil {
			return d.end(err)
		}
	}
	return applet.Exit(status)
}

// decoding holds the state of one run of uudecode.
type decoding struct {
	inv         *applet.Invocation
	ctx         context.Context
	output      string
	hasOutput   bool
	ignoreChmod bool
}

// end returns the result of the error err that ended the run.
func (d *decoding) end(err error) applet.Result {
	if d.ctx.Err() != nil {
		return applet.Canceled(d.ctx)
	}
	var fe *errFatal
	if errors.As(err, &fe) {
		return applet.Exit(fe.status)
	}
	return d.inv.WriteError(err)
}

// fail writes the fatal error msg about the input name, as sharutils
// writes it, with no newline at its end for the errors of the data.
func (d *decoding) fail(name, msg string, newline bool) error {
	end := ""
	if newline {
		end = "\n"
	}
	fmt.Fprintf(d.inv.Stderr, "uudecode fatal error:\n%s: %s%s", name, msg, end)
	return &errFatal{status: exitInvalid}
}

// header is the line that starts the encoded data.
type header struct {
	base64, encoded bool
	mode            fs.FileMode
	name            string
}

// parseHeader reads the line line as the line "begin MODE NAME", or one of
// its forms "begin-base64", "begin-encoded" and "begin-base64-encoded".
func parseHeader(line string) (header, bool) {
	var h header
	rest, ok := strings.CutPrefix(line, "begin")
	if !ok {
		return h, false
	}
	rest, h.base64 = strings.CutPrefix(rest, "-base64")
	rest, h.encoded = strings.CutPrefix(rest, "-encoded")
	if rest == "" || rest[0] != ' ' {
		return h, false
	}
	rest = strings.TrimLeft(rest, " ")
	i := 0
	for i < len(rest) && rest[i] >= '0' && rest[i] <= '7' {
		h.mode = h.mode<<3 | fs.FileMode(rest[i]-'0')
		i++
	}
	if i == 0 {
		return h, false
	}
	h.name = strings.TrimLeft(rest[i:], " ")
	if h.name == "" {
		return h, false
	}
	if h.encoded {
		name, err := base64.StdEncoding.DecodeString(h.name)
		if err != nil {
			return h, false
		}
		h.name = string(name)
	}
	return h, true
}

// readLine returns the next line of r without its newline and a carriage
// return before it. It returns io.EOF when r has no more lines.
func readLine(r *bufio.Reader) (string, error) {
	line, err := r.ReadString('\n')
	if line == "" && err != nil {
		return "", err
	}
	line = strings.TrimSuffix(line, "\n")
	return strings.TrimSuffix(line, "\r"), nil
}

// decode decodes the first encoded file in the input in, whose name in the
// messages is name. It ignores the lines before the header and after the
// end.
func (d *decoding) decode(in io.Reader, name string) error {
	r := bufio.NewReader(in)
	var h header
	for {
		if err := d.ctx.Err(); err != nil {
			return err
		}
		line, err := readLine(r)
		if err == io.EOF {
			return d.fail(name, "Invalid or missing 'begin' line", true)
		}
		if err != nil {
			return d.readError(name, err)
		}
		if hh, ok := parseHeader(line); ok {
			h = hh
			break
		}
	}
	target := h.name
	if d.hasOutput {
		target = d.output
	}
	var out io.Writer
	var file vfs.File
	if target == "/dev/stdout" || target == "-" {
		out = d.inv.Stdout
	} else {
		f, err := d.inv.OpenFile(target, vfs.O_WRONLY|vfs.O_CREATE|vfs.O_TRUNC, h.mode.Perm())
		if err != nil {
			fmt.Fprintf(d.inv.Stderr, "uudecode fatal error:\nfserr %d (%s) performing 'freopen' on %s\n", linuxErrno[applet.ErrorText(err)], applet.ErrorText(err), target)
			return &errFatal{status: exitFileError}
		}
		file = f
		out = f
		defer f.Close()
		// sharutils sets the mode of the header on the file, whatever
		// the umask, without the set-ID and sticky bits.
		if err := d.chmod(target, h.mode.Perm()); err != nil && !d.ignoreChmod {
			fmt.Fprintf(d.inv.Stderr, "uudecode fatal error:\nfserr %d (%s) performing 'fchmod' on %s\n", linuxErrno[applet.ErrorText(err)], applet.ErrorText(err), target)
			return &errFatal{status: exitFileError}
		}
	}
	w := bufio.NewWriter(out)
	var err error
	if h.base64 {
		err = d.decodeBase64(r, w, name)
	} else {
		err = d.decodeUU(r, w, name)
	}
	// sharutils writes what it decoded before an error of the data.
	if ferr := w.Flush(); ferr != nil && err == nil {
		err = ferr
	}
	if file != nil {
		if cerr := file.Close(); cerr != nil && err == nil {
			err = cerr
		}
	}
	return err
}

// chmod sets the mode of the file name to mode.
func (d *decoding) chmod(name string, mode fs.FileMode) error {
	fsys, p, err := d.inv.Resolve(name)
	if err != nil {
		return err
	}
	return vfs.Chmod(fsys, p, mode)
}

// readError writes an error of a read of the input name.
func (d *decoding) readError(name string, err error) error {
	fmt.Fprintf(d.inv.Stderr, "uudecode fatal error:\n%s: %s\n", name, applet.ErrorText(err))
	return &errFatal{status: exitInvalid}
}

// uuValue returns the six bits of the character c of uuencode.
func uuValue(c byte) byte {
	return (c - ' ') & 0x3f
}

// decodeUU decodes lines of uuencode from r to w, up to a line of length
// zero and the line "end" after it.
func (d *decoding) decodeUU(r *bufio.Reader, w *bufio.Writer, name string) error {
	var out []byte
	for {
		if err := d.ctx.Err(); err != nil {
			return err
		}
		line, err := readLine(r)
		if err == io.EOF || err == nil && line == "" {
			return d.fail(name, "Short file", false)
		}
		if err != nil {
			return d.readError(name, err)
		}
		n := int(uuValue(line[0]))
		if n == 0 {
			break
		}
		// A line shorter than its count gives zeros for the characters
		// that it lacks.
		chars := []byte(line[1:])
		for len(chars) < (n+2)/3*4 {
			chars = append(chars, ' ')
		}
		out = out[:0]
		for i := 0; len(out) < n; i += 4 {
			a, b, c, e := uuValue(chars[i]), uuValue(chars[i+1]), uuValue(chars[i+2]), uuValue(chars[i+3])
			out = append(out, a<<2|b>>4, b<<4|c>>2, c<<6|e)
		}
		if _, err := w.Write(out[:n]); err != nil {
			return err
		}
	}
	line, err := readLine(r)
	if err != nil || strings.TrimRight(line, " \t") != "end" {
		return d.fail(name, "No `end' line", false)
	}
	return nil
}

// decodeBase64 decodes lines of base64 from r to w, up to a line that
// starts with "====". It drops a last group of fewer than four
// characters.
func (d *decoding) decodeBase64(r *bufio.Reader, w *bufio.Writer, name string) error {
	var quad []byte
	for {
		if err := d.ctx.Err(); err != nil {
			return err
		}
		line, err := readLine(r)
		if err == io.EOF {
			fmt.Fprintf(d.inv.Stderr, "uudecode fatal error:\nfserr 2 (No such file or directory) performing '%%s: Short file' on %s\n", name)
			return &errFatal{status: exitInvalid}
		}
		if err != nil {
			return d.readError(name, err)
		}
		if strings.HasPrefix(line, "====") {
			return nil
		}
		// A character that is not of base64 fails the line before any
		// of the line is written.
		for i := 0; i < len(line); i++ {
			if !isBase64(line[i]) {
				return d.fail(name, "invalid input", false)
			}
		}
		for i := 0; i < len(line); i++ {
			quad = append(quad, line[i])
			if len(quad) < 4 {
				continue
			}
			b, err := base64.StdEncoding.DecodeString(string(quad))
			if err != nil {
				return d.fail(name, "invalid input", false)
			}
			if _, err := w.Write(b); err != nil {
				return err
			}
			quad = quad[:0]
		}
	}
}

// isBase64 reports whether c is a character of base64 or its padding.
func isBase64(c byte) bool {
	return bytes.IndexByte([]byte("ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/="), c) >= 0
}
