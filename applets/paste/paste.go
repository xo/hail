// Package paste is the applet paste, which follows paste of GNU coreutils
// (D47, D51). It joins the lines of files side by side, or the lines of
// each file into one line with -s. In a locale of UTF-8 a delimiter can be
// a character of more than one byte, as in GNU paste 9.12.
package paste

import (
	"bufio"
	"bytes"
	"context"
	"io"
	"io/fs"
	"syscall"
	"unicode/utf8"

	"github.com/xo/hail/applet"
	"github.com/xo/ox"
)

// Paste is the applet paste.
var Paste = &applet.Command{Name: "paste", Run: run}

// run runs paste.
func run(ctx context.Context, inv *applet.Invocation) applet.Result {
	list := "\t"
	var serial bool
	eol := byte('\n')
	files, res, ok := inv.Parse(applet.Spec{
		Usage:    "join the lines of files side by side",
		Operands: "[FILE]...",
		Flags: ox.Flags().
			String("delimiters", "use the characters of LIST in turn between the parts, not a tab", ox.Short("d"),
				ox.Spec("LIST"), ox.Bind(&list)).
			Bool("serial", "join the lines of each file into one line", ox.Short("s"), ox.Bind(&serial)).
			Hook("zero-terminated", "end lines with NUL, not newline", func(*ox.Context) { eol = 0 },
				ox.Short("z")),
	})
	if !ok {
		return res
	}
	delims, err := parseDelims(list, inv.UTF8())
	if err != nil {
		inv.Errorf("delimiter list ends with an unescaped backslash: %s", list)
		return applet.Exit(1)
	}
	if len(files) == 0 {
		files = []string{"-"}
	}
	p := &paster{inv: inv, delims: delims, eol: eol, out: bufio.NewWriterSize(inv.Stdout, 64*1024)}
	var status int
	if serial {
		status = p.serial(ctx, files)
	} else {
		status = p.parallel(ctx, files)
	}
	if p.werr != nil {
		return inv.WriteError(p.werr)
	}
	if err := p.out.Flush(); err != nil {
		return inv.WriteError(err)
	}
	if ctx.Err() != nil {
		return applet.Canceled(ctx)
	}
	return applet.Exit(status)
}

// errBackslash is a list of delimiters that ends with a backslash alone.
type errBackslash struct{}

func (errBackslash) Error() string {
	return "unescaped backslash"
}

// parseDelims reads the list of delimiters s, with its escapes. An empty
// delimiter, from \0, is "".
func parseDelims(s string, isUTF8 bool) ([]string, error) {
	var out []string
	if s == "" {
		return []string{""}, nil
	}
	for i := 0; i < len(s); {
		c := s[i]
		if c != '\\' {
			n := 1
			if isUTF8 && c >= utf8.RuneSelf {
				if _, size := utf8.DecodeRuneInString(s[i:]); size > 1 {
					n = size
				}
			}
			out = append(out, s[i:i+n])
			i += n
			continue
		}
		if i+1 >= len(s) {
			return nil, errBackslash{}
		}
		e := s[i+1]
		i += 2
		switch e {
		case '0':
			out = append(out, "")
		case 'b':
			out = append(out, "\b")
		case 'f':
			out = append(out, "\f")
		case 'n':
			out = append(out, "\n")
		case 'r':
			out = append(out, "\r")
		case 't':
			out = append(out, "\t")
		case 'v':
			out = append(out, "\v")
		default:
			out = append(out, string(e))
		}
	}
	return out, nil
}

// paster joins lines.
type paster struct {
	inv    *applet.Invocation
	delims []string
	eol    byte
	out    *bufio.Writer
	werr   error
}

// input is one file that paste reads.
type input struct {
	name string
	r    *bufio.Reader
	f    io.Closer
	eof  bool
}

// write writes s.
func (p *paster) write(s []byte) {
	if p.werr == nil {
		_, p.werr = p.out.Write(s)
	}
}

// open opens the file name, or gives the standard input for "-". stdin
// holds the one reader of the standard input, which every "-" shares.
func (p *paster) open(name string, stdin **bufio.Reader) (*input, error) {
	if name == "-" {
		if *stdin == nil {
			*stdin = bufio.NewReaderSize(p.inv.Stdin, 64*1024)
		}
		return &input{name: name, r: *stdin}, nil
	}
	f, err := p.inv.Open(name)
	if err != nil {
		return nil, err
	}
	var r io.Reader = f
	if fi, err := f.Stat(); err == nil && fi.IsDir() {
		r = dirReader{}
	}
	return &input{name: name, r: bufio.NewReaderSize(r, 64*1024), f: f}, nil
}

// dirReader is a directory, which fails to read as read(2) fails on it.
type dirReader struct{}

func (dirReader) Read([]byte) (int, error) {
	return 0, syscall.EISDIR
}

// line reads the next line of in, without its end. ok is false at the end
// of in. A read error ends in, and is written.
func (p *paster) line(in *input) (line []byte, ok bool, status int) {
	if in.eof {
		return nil, false, 0
	}
	b, err := in.r.ReadBytes(p.eol)
	if err != nil {
		in.eof = true
		if err != io.EOF {
			p.inv.Error(&fs.PathError{Op: "read", Path: in.name, Err: err})
			status = 1
		}
		if len(b) == 0 {
			return nil, false, status
		}
	}
	return bytes.TrimSuffix(b, []byte{p.eol}), true, status
}

// parallel joins the lines of the files side by side.
func (p *paster) parallel(ctx context.Context, names []string) int {
	var stdin *bufio.Reader
	ins := make([]*input, 0, len(names))
	for _, name := range names {
		in, err := p.open(name, &stdin)
		if err != nil {
			p.inv.Error(err)
			for _, in := range ins {
				if in.f != nil {
					in.f.Close()
				}
			}
			return 1
		}
		ins = append(ins, in)
	}
	defer func() {
		for _, in := range ins {
			if in.f != nil {
				in.f.Close()
			}
		}
	}()
	status := 0
	var row []byte
	for p.werr == nil && ctx.Err() == nil {
		row = row[:0]
		any := false
		for i, in := range ins {
			line, ok, st := p.line(in)
			status = max(status, st)
			if ok {
				any = true
				row = append(row, line...)
			}
			if i < len(ins)-1 {
				row = append(row, p.delims[i%len(p.delims)]...)
			}
		}
		if !any {
			break
		}
		row = append(row, p.eol)
		p.write(row)
	}
	return status
}

// serial joins the lines of each file into one line.
func (p *paster) serial(ctx context.Context, names []string) int {
	var stdin *bufio.Reader
	status := 0
	for _, name := range names {
		if p.werr != nil || ctx.Err() != nil {
			break
		}
		in, err := p.open(name, &stdin)
		if err != nil {
			p.inv.Error(err)
			status = 1
			continue
		}
		for i := 0; p.werr == nil && ctx.Err() == nil; i++ {
			line, ok, st := p.line(in)
			status = max(status, st)
			if !ok {
				break
			}
			if i > 0 {
				p.write([]byte(p.delims[(i-1)%len(p.delims)]))
			}
			p.write(line)
		}
		p.write([]byte{p.eol})
		if in.f != nil {
			in.f.Close()
		}
	}
	return status
}
