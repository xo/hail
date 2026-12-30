package zip

import (
	"archive/zip"
	"bufio"
	"bytes"
	"context"
	"errors"
	"io"
	"strings"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/grep"
	"github.com/xo/hail/applets/internal/quotestyle"
	"github.com/xo/ox"
)

// Zipgrep is the applet zipgrep, which follows zipgrep of Info-ZIP UnZip 6.0.
// It runs the applet grep, with extended regular expressions, on each member
// of a zip archive. Info-ZIP has a script of the shell, and the applet starts
// no shell and no other program. It differs from the script in four ways:
//
//   - A | in the pattern separates two patterns, as in every pattern of egrep.
//     The script puts a backslash before it.
//   - It takes a flag with a value in the next word, such as -A 3, more than
//     one -e, and the long flags of grep. The script does not.
//   - It searches the member itself. The script gives the name back to unzip,
//     which reads it as a pattern, so it does not find
//     a member with the name a\b, and takes a.txt for [a].txt.
//   - It ends with 2 and one message for an archive that it cannot read. The
//     script also writes errors of the shell.
var Zipgrep = &applet.Command{Name: "zipgrep", Run: runZipgrep}

// statusTrouble follows an error, as for grep.
const statusTrouble = 2

// The letters of the short flags of grep that take a value.
const grepValues = "ABCDdefm"

// zipgrepOptions holds the command line.
type zipgrepOptions struct {
	// flags holds the flags for grep.
	flags []string
	// pattern is true when flags hold a pattern.
	pattern bool
	// list is -l, and noName is -h.
	list, noName bool
	// rest holds the archive and the names of members.
	rest []string
}

// parseZipgrep reads the arguments: the flags and the pattern, and then the
// archive and the names.
func parseZipgrep(args []string) (*zipgrepOptions, error) {
	o := &zipgrepOptions{}
	for len(args) > 0 {
		a := args[0]
		args = args[1:]
		switch {
		case len(a) < 2 || a[0] != '-':
			if o.pattern {
				o.rest = append([]string{a}, args...)
				return o, nil
			}
			o.flags, o.pattern = append(o.flags, "-e", a), true
			continue
		case a == "--":
			if !o.pattern && len(args) > 0 {
				o.flags, o.pattern = append(o.flags, "-e", args[0]), true
				args = args[1:]
			}
			o.rest = args
			return o, nil
		case strings.HasPrefix(a, "--"):
			switch name, _, _ := strings.Cut(a, "="); name {
			case "--files-with-matches":
				o.list = true
				continue
			case "--no-filename":
				o.noName = true
			case "--regexp", "--file":
				if o.pattern = true; name != a {
					break
				}
				if len(args) == 0 {
					return nil, errors.New("option '" + a + "' requires an argument")
				}
				a, args = a+"="+args[0], args[1:]
			}
			if a == "--file=-" {
				return nil, errPatternInput
			}
			o.flags = append(o.flags, a)
			continue
		}
		// A group of short flags. A letter that takes a value ends it.
		keep := "-"
		for i := 1; i < len(a); i++ {
			switch c := a[i]; {
			case c == 'l':
				o.list = true
				continue
			case c == 'h':
				o.noName = true
			case strings.IndexByte(grepValues, c) >= 0:
				value := a[i+1:]
				if value == "" {
					if len(args) == 0 {
						return nil, errors.New("option requires an argument -- '" + string(c) + "'")
					}
					value, args = args[0], args[1:]
				}
				if c == 'f' && value == "-" {
					return nil, errPatternInput
				}
				o.pattern = o.pattern || c == 'e' || c == 'f'
				if keep != "-" {
					o.flags = append(o.flags, keep)
				}
				o.flags = append(o.flags, "-"+string(c), value)
				keep, i = "-", len(a)
				continue
			}
			keep += a[i : i+1]
		}
		if keep != "-" {
			o.flags = append(o.flags, keep)
		}
	}
	return o, nil
}

// errPatternInput is the error of -f -, because grep reads each member on its
// standard input.
var errPatternInput = errors.New("the patterns cannot come from the standard input")

// zipgrepSpec returns the flags for the help.
func zipgrepSpec() applet.Spec {
	return applet.Spec{
		Usage:    "search the members of a zip archive with grep -E",
		Operands: "[FLAG OF GREP]... PATTERN FILE[.zip] [NAME]... [-x NAME...]",
		Status:   statusTrouble,
		Flags: ox.Flags().
			Bool("list", "write only the names of the members that match", ox.Short("l"), ox.ShortOnly()).
			Bool("no-name", "write no names of members before the lines", ox.Short("h"), ox.ShortOnly()).
			String("regexp", "search for PATTERN", ox.Short("e"), ox.ShortOnly(), ox.Spec("PATTERN")).
			String("file", "search for the patterns in the lines of FILE", ox.Short("f"), ox.ShortOnly(), ox.Spec("FILE")),
	}
}

// runZipgrep runs zipgrep.
func runZipgrep(ctx context.Context, inv *applet.Invocation) applet.Result {
	if len(inv.Args) == 2 {
		switch inv.Args[1] {
		case "--help":
			help(inv, inv.Stdout, zipgrepSpec())
			return applet.Exit(0)
		case "--version":
			inv.WriteVersion()
			return applet.Exit(0)
		}
	}
	o, err := parseZipgrep(inv.Args[1:])
	switch {
	case err != nil:
		quotestyle.Errorf(inv, "%s", err.Error())
		return applet.Exit(statusTrouble)
	case len(o.rest) == 0:
		return inv.Usage(1, "a pattern and an archive are necessary")
	}
	u := &unzipper{ctx: ctx, inv: inv, o: &unzipOptions{mode: 'p', archive: o.rest[0]}, out: bufio.NewWriter(inv.Stdout), loc: time.UTC}
	names := &u.o.include
	for _, a := range o.rest[1:] {
		if a == "-x" {
			names = &u.o.exclude
			continue
		}
		*names = append(*names, a)
	}
	_, closeIt, ok := u.open()
	if !ok {
		return applet.Exit(statusTrouble)
	}
	defer closeIt()
	sel := u.selected()
	if len(sel) == 0 {
		return applet.Exit(statusTrouble)
	}
	status := 1
	for _, i := range sel {
		if ctx.Err() != nil {
			return applet.Canceled(ctx)
		}
		f := u.files[i]
		if !u.readable(f, caret(f.Name)) {
			continue
		}
		res, err := u.grep(o, f)
		switch {
		case err != nil:
			return inv.WriteError(err)
		case res.Signal != 0 || res.Status > 1:
			return res
		case res.Status == 0:
			status = 0
		}
	}
	if u.status != 0 && status != 0 {
		return applet.Exit(statusTrouble)
	}
	return applet.Exit(status)
}

// grep runs grep on the member f, and writes the lines with the name of f. The
// error is that of a write.
func (u *unzipper) grep(o *zipgrepOptions, f *zip.File) (applet.Result, error) {
	sub := *u.inv
	sub.Args = append(append([]string{"grep", "-E"}, o.flags...), "--", "-")
	sub.Applet, sub.Direct = grep.Grep.Name, true
	in := &memberReader{f: f}
	defer in.close()
	sub.Stdin = in
	name := quotestyle.Terminal(u.inv, 1, f.Name)
	var lines *prefixWriter
	switch {
	case o.list:
		sub.Stdout = io.Discard
	case !o.noName:
		lines = &prefixWriter{w: bufio.NewWriter(u.inv.Stdout), prefix: name + ":", start: true}
		sub.Stdout = lines
	}
	res := grep.Grep.Run(u.ctx, &sub)
	if in.err != nil {
		u.warn("%s  error:  %s\n", padded(caret(f.Name)), applet.ErrorText(in.err))
		u.raise(statusError)
	}
	if lines != nil {
		return res, lines.w.Flush()
	}
	if o.list && res.Status == 0 && res.Signal == 0 {
		_, err := io.WriteString(u.inv.Stdout, name+"\n")
		return res, err
	}
	return res, nil
}

// memberReader reads the data of a member. An error of the data ends it as the
// end of the file does, and stays in err.
type memberReader struct {
	f   *zip.File
	r   io.ReadCloser
	err error
	end bool
}

func (m *memberReader) Read(p []byte) (int, error) {
	if m.end {
		return 0, io.EOF
	}
	if m.r == nil {
		if m.r, m.err = m.f.Open(); m.err != nil {
			m.end = true
			return 0, io.EOF
		}
	}
	n, err := m.r.Read(p)
	if err != nil {
		if m.end = true; err != io.EOF {
			m.err = err
		}
		err = io.EOF
	}
	return n, err
}

// close closes the data.
func (m *memberReader) close() {
	if m.r != nil {
		_ = m.r.Close()
	}
}

// prefixWriter writes prefix before each line.
type prefixWriter struct {
	w      *bufio.Writer
	prefix string
	// start is true at the start of a line.
	start bool
}

func (p *prefixWriter) Write(b []byte) (int, error) {
	n := 0
	for n < len(b) {
		if p.start {
			if _, err := p.w.WriteString(p.prefix); err != nil {
				return n, err
			}
			p.start = false
		}
		line := b[n:]
		if i := bytes.IndexByte(line, '\n'); i >= 0 {
			line, p.start = line[:i+1], true
		}
		m, err := p.w.Write(line)
		if n += m; err != nil {
			return n, err
		}
	}
	return n, nil
}
