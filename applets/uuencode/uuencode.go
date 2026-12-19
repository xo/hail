// Package uuencode holds the applets uuencode and uudecode, which follow
// GNU sharutils (D47, D51). uuencode writes a file as lines of text, in the
// form of uuencode or in base64, after a header that names the file and its
// mode. uudecode reads such text and makes the file again.
package uuencode

import (
	"context"
	"encoding/base64"
	"fmt"
	"io"

	"github.com/xo/hail/applet"
)

// Uuencode is the applet uuencode.
var Uuencode = &applet.Command{Name: "uuencode", Run: runEncode}

// encoder is the command line of uuencode.
var encoder = &program{
	name:     "uuencode",
	title:    "uuencode (GNU sharutils) - encode a file into email friendly text",
	synopsis: "Usage:  uuencode [ -<flag> | --<name> ]... [<in-file>] <output-name>",
	helpText: "encode a file as text, after a header with the name and the mode of the file",
	operands: "[IN-FILE] OUTPUT-NAME",
	opts: []option{
		{short: 'm', long: "base64", desc: "encode in base64"},
		{short: 'e', long: "encode-file-name", desc: "encode OUTPUT-NAME in base64"},
	},
}

// lineBytes is the number of bytes of data on each full line, in both
// forms.
const lineBytes = 45

// runEncode runs uuencode.
func runEncode(ctx context.Context, inv *applet.Invocation) applet.Result {
	opts, args, res, ok := encoder.parse(inv)
	if !ok {
		return res
	}
	if len(args) < 1 || len(args) > 2 {
		return encoder.usage(inv, 64)
	}
	_, b64 := opts["base64"]
	_, encName := opts["encode-file-name"]
	in := inv.Stdin
	mode := 0o666 &^ inv.Umask.Perm()
	inName := ""
	if len(args) == 2 {
		inName = args[0]
		f, err := inv.Open(inName)
		if err != nil {
			return fatal(inv, "uuencode", err, "freopen of stdin", inName)
		}
		defer f.Close()
		st, err := f.Stat()
		if err != nil {
			return fatal(inv, "uuencode", err, "fstat", inName)
		}
		mode = st.Mode().Perm()
		in = f
	}
	name := args[len(args)-1]
	header := "begin"
	if b64 {
		header += "-base64"
	}
	if encName {
		header += "-encoded"
		name = base64.StdEncoding.EncodeToString([]byte(name))
	}
	out := &errWriter{w: inv.Stdout}
	fmt.Fprintf(out, "%s %o %s\n", header, mode, name)
	buf := make([]byte, lineBytes)
	for out.err == nil {
		if err := ctx.Err(); err != nil {
			return applet.Canceled(ctx)
		}
		n, err := io.ReadFull(in, buf)
		if n > 0 {
			if b64 {
				out.WriteString(base64.StdEncoding.EncodeToString(buf[:n]) + "\n")
			} else {
				out.WriteString(uuLine(buf[:n]))
			}
		}
		if err == io.EOF || err == io.ErrUnexpectedEOF {
			break
		}
		if err != nil {
			if inName == "" {
				inName = "standard input"
			}
			return fatal(inv, "uuencode", err, "fread", inName)
		}
	}
	if b64 {
		out.WriteString("====\n")
	} else {
		out.WriteString("`\nend\n")
	}
	if out.err != nil {
		return inv.WriteError(out.err)
	}
	return applet.Exit(0)
}

// uuChar returns the character of uuencode for the six bits c. Zero is a
// grave accent, so that no line ends in a space.
func uuChar(c byte) byte {
	c &= 0x3f
	if c == 0 {
		return '`'
	}
	return c + ' '
}

// uuLine returns the line of uuencode for the bytes b, at most 45 of them:
// their number, then four characters for each three bytes, with zeros to
// fill the last group.
func uuLine(b []byte) string {
	line := make([]byte, 0, 2+(len(b)+2)/3*4)
	line = append(line, uuChar(byte(len(b))))
	for i := 0; i < len(b); i += 3 {
		var g [3]byte
		copy(g[:], b[i:])
		line = append(line,
			uuChar(g[0]>>2),
			uuChar(g[0]<<4|g[1]>>4),
			uuChar(g[1]<<2|g[2]>>6),
			uuChar(g[2]))
	}
	return string(append(line, '\n'))
}

// errWriter keeps the first error of its writes, and writes nothing after
// it.
type errWriter struct {
	w   io.Writer
	err error
}

func (e *errWriter) Write(p []byte) (int, error) {
	if e.err != nil {
		return 0, e.err
	}
	n, err := e.w.Write(p)
	e.err = err
	return n, err
}

func (e *errWriter) WriteString(s string) {
	_, _ = e.Write([]byte(s))
}

// linuxErrno holds the numbers that Linux gives the errors whose text
// glibc gives. The messages of sharutils hold the number, and the
// reference is GNU on Linux (D51).
var linuxErrno = map[string]int{
	"Operation not permitted":           1,
	"No such file or directory":         2,
	"Input/output error":                5,
	"Permission denied":                 13,
	"File exists":                       17,
	"Not a directory":                   20,
	"Is a directory":                    21,
	"Invalid argument":                  22,
	"File too large":                    27,
	"No space left on device":           28,
	"Read-only file system":             30,
	"File name too long":                36,
	"Too many levels of symbolic links": 40,
}

// fatal writes a fatal error of a system call, as sharutils writes it,
// and returns the status of the program prog: 1 for uuencode, and 8 for
// uudecode.
func fatal(inv *applet.Invocation, prog string, err error, op, name string) applet.Result {
	text := applet.ErrorText(err)
	fmt.Fprintf(inv.Stderr, "%s fatal error:\nfserr %d (%s) performing '%s' on %s\n", prog, linuxErrno[text], text, op, name)
	if prog == "uuencode" {
		return applet.Exit(1)
	}
	return applet.Exit(exitFileError)
}
