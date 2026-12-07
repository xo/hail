// Package rev is the applet rev, which follows rev of util-linux (D47,
// D51). It reverses the characters of each line. A byte that is not a
// character of the locale, any byte past ASCII in the C locale, stops rev
// with an error, as fgetwc stops rev of util-linux.
package rev

import (
	"bufio"
	"context"
	"io"
	"slices"
	"strings"
	"syscall"
	"unicode/utf8"

	"github.com/xo/hail/applet"
	"github.com/xo/ox"
)

// Rev is the applet rev.
var Rev = &applet.Command{Name: "rev", Run: run}

// run runs rev.
func run(ctx context.Context, inv *applet.Invocation) applet.Result {
	eol := byte('\n')
	sub := *inv
	sub.Args = append(inv.Args[:1:1], shorts(inv.Args[1:])...)
	files, res, ok := sub.Parse(applet.Spec{
		Usage:       "reverse the characters of each line",
		Operands:    "[FILE]...",
		LongOptions: []string{"version", "help", "zero"},
		Flags: ox.Flags().
			Hook("zero", "end lines with NUL, not newline", func(*ox.Context) { eol = 0 }, ox.Short("0")),
	})
	if !ok {
		return res
	}
	out := bufio.NewWriterSize(inv.Stdout, 64*1024)
	r := &reverser{eol: eol, utf8: inv.UTF8(), out: out}
	status := 0
	read := func(rd io.Reader) bool {
		err := r.copy(ctx, rd)
		if err == nil {
			return true
		}
		if r.werr != nil {
			return false
		}
		out.Flush()
		inv.Errorf("fgetwc() failed: %s", applet.ErrorText(err))
		return false
	}
	if len(files) == 0 {
		if !read(inv.Stdin) {
			return r.result(inv, 1)
		}
	}
	for _, name := range files {
		if ctx.Err() != nil {
			return applet.Canceled(ctx)
		}
		f, err := inv.Open(name)
		if err != nil {
			inv.Errorf("cannot open %s: %s", name, applet.ErrorText(err))
			status = 1
			continue
		}
		var rd io.Reader = f
		if fi, err := f.Stat(); err == nil && fi.IsDir() {
			rd = dirReader{}
		}
		ok := read(rd)
		f.Close()
		if !ok {
			return r.result(inv, 1)
		}
	}
	return r.result(inv, status)
}

// shorts turns -h and -V into --help and --version, which the framework
// gives, as util-linux takes them.
func shorts(args []string) []string {
	out := make([]string, 0, len(args))
	for i, a := range args {
		if a == "--" {
			return append(out, args[i:]...)
		}
		if len(a) < 2 || a[0] != '-' || a[1] == '-' {
			out = append(out, a)
			continue
		}
		rest := a[1:]
		for j := 0; j < len(rest); j++ {
			switch rest[j] {
			case 'h':
				if j > 0 {
					out = append(out, "-"+rest[:j])
				}
				out = append(out, "--help")
				rest, j = rest[j+1:], -1
			case 'V':
				if j > 0 {
					out = append(out, "-"+rest[:j])
				}
				out = append(out, "--version")
				rest, j = rest[j+1:], -1
			}
		}
		if rest != "" {
			out = append(out, "-"+rest)
		}
	}
	return out
}

// dirReader is a directory, which fails to read as read(2) fails on it.
type dirReader struct{}

func (dirReader) Read([]byte) (int, error) {
	return 0, syscall.EISDIR
}

// reverser reverses lines.
type reverser struct {
	eol  byte
	utf8 bool
	out  *bufio.Writer
	werr error
}

// result returns the result of rev with the status status.
func (r *reverser) result(inv *applet.Invocation, status int) applet.Result {
	if r.werr == nil {
		r.werr = r.out.Flush()
	}
	if r.werr != nil {
		return inv.WriteError(r.werr)
	}
	return applet.Exit(status)
}

// copy reverses each line of rd. It fails at a byte that is not a
// character.
func (r *reverser) copy(ctx context.Context, rd io.Reader) error {
	br := bufio.NewReaderSize(rd, 64*1024)
	var chars []string
	for {
		if ctx.Err() != nil {
			return nil
		}
		line, err := br.ReadString(r.eol)
		if len(line) > 0 {
			end := strings.HasSuffix(line, string(r.eol))
			body := strings.TrimSuffix(line, string(r.eol))
			chars = chars[:0]
			for i := 0; i < len(body); {
				c := body[i]
				n := 1
				if c >= utf8.RuneSelf {
					if !r.utf8 {
						return syscall.EILSEQ
					}
					var ch rune
					ch, n = utf8.DecodeRuneInString(body[i:])
					if ch == utf8.RuneError && n <= 1 {
						return syscall.EILSEQ
					}
				}
				chars = append(chars, body[i:i+n])
				i += n
			}
			slices.Reverse(chars)
			for _, c := range chars {
				r.write(c)
			}
			if end {
				r.write(string(r.eol))
			}
		}
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
	}
}

// write writes s.
func (r *reverser) write(s string) {
	if r.werr == nil {
		_, r.werr = r.out.WriteString(s)
	}
}
