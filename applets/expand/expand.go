// Package expand holds the applets expand and unexpand, which follow
// expand and unexpand of GNU coreutils (D47, D51). expand turns tabs into
// spaces, and unexpand turns blanks into tabs. In a locale of UTF-8 they
// count the columns of each character, as GNU 9.13 does.
package expand

import (
	"bufio"
	"context"
	"errors"
	"io"
	"io/fs"
	"syscall"
	"unicode/utf8"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/oldopt"
	"github.com/xo/hail/applets/internal/width"
	"github.com/xo/ox"
)

// Expand is the applet expand.
var Expand = &applet.Command{Name: "expand", Run: runExpand}

// Unexpand is the applet unexpand.
var Unexpand = &applet.Command{Name: "unexpand", Run: runUnexpand}

// converter turns the lines of a file.
type converter interface {
	// line converts one line, with its newline if it has one.
	line(ctx context.Context, p []byte) error
}

// base holds what expand and unexpand share.
type base struct {
	inv  *applet.Invocation
	tabs *tabs
	out  *bufio.Writer
	utf8 bool
	// rest holds the last line of a file that ends without a newline. The
	// next file goes on with it, as in GNU expand.
	rest []byte
}

// writeError is an error of a write to the standard output.
type writeError struct {
	err error
}

func (e *writeError) Error() string {
	return e.err.Error()
}

// parse reads the arguments of the applet with the flags flags, which add
// each list of -t to lists. It returns the operands.
func parse(inv *applet.Invocation, usage string, flags *ox.FlagSet, short string, lists *[]string) ([]string, applet.Result, bool) {
	f := oldopt.Flags{Short: short, ShortArg: "t", LongArg: []string{"tabs"}}
	_, f.Posix = inv.Env.Lookup("POSIXLY_CORRECT")
	sub := *inv
	sub.Args = append(inv.Args[:1:1], oldopt.Number(inv.Args[1:], f, 't')...)
	return sub.Parse(applet.Spec{
		Usage:    usage,
		Operands: "[FILE]...",
		Flags:    flags,
	})
}

// tabsFlag returns the hook of -t, which adds each list to lists.
func tabsFlag(lists *[]string) func(*ox.Context, string) {
	return func(_ *ox.Context, s string) {
		*lists = append(*lists, s)
	}
}

// files converts each file with c, and returns the result.
func (b *base) files(ctx context.Context, names []string, c converter) applet.Result {
	if len(names) == 0 {
		names = []string{"-"}
	}
	status := 0
	for _, name := range names {
		if ctx.Err() != nil {
			return applet.Canceled(ctx)
		}
		err := b.file(ctx, name, c)
		var we *writeError
		switch {
		case errors.As(err, &we):
			return b.inv.WriteError(we.err)
		case err != nil:
			b.inv.Error(err)
			status = 1
		}
	}
	if len(b.rest) > 0 {
		var we *writeError
		if err := c.line(ctx, b.rest); errors.As(err, &we) {
			return b.inv.WriteError(we.err)
		}
	}
	if err := b.out.Flush(); err != nil {
		return b.inv.WriteError(err)
	}
	if ctx.Err() != nil {
		return applet.Canceled(ctx)
	}
	return applet.Exit(status)
}

// file converts the file name, or the standard input for "-".
func (b *base) file(ctx context.Context, name string, c converter) error {
	var r io.Reader
	if name == "-" {
		r = b.inv.Stdin
	} else {
		f, err := b.inv.Open(name)
		if err != nil {
			return err
		}
		defer f.Close()
		if fi, err := f.Stat(); err == nil && fi.IsDir() {
			return &fs.PathError{Op: "read", Path: name, Err: syscall.EISDIR}
		}
		r = f
	}
	br := bufio.NewReaderSize(r, 64*1024)
	for {
		if ctx.Err() != nil {
			return nil
		}
		line, err := br.ReadBytes('\n')
		if len(b.rest) > 0 {
			line = append(b.rest, line...)
			b.rest = nil
		}
		if err != nil {
			b.rest = line
		} else if len(line) > 0 {
			if cerr := c.line(ctx, line); cerr != nil {
				return cerr
			}
		}
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return &fs.PathError{Op: "read", Path: name, Err: err}
		}
	}
}

// char returns the length of the character at the start of p, and the
// columns that it takes.
func (b *base) char(p []byte) (n int, cols uint64) {
	if !b.utf8 || p[0] < utf8.RuneSelf {
		return 1, 1
	}
	r, n := utf8.DecodeRune(p)
	if r == utf8.RuneError && n <= 1 {
		return 1, 1
	}
	w := width.Rune(r)
	if w < 0 {
		w = 1
	}
	return n, uint64(w)
}

// spaces writes n spaces.
func (b *base) spaces(ctx context.Context, n uint64) error {
	const blanks = "                                                                "
	for n > 0 {
		if ctx.Err() != nil {
			return nil
		}
		k := min(n, uint64(len(blanks)))
		if _, err := b.out.WriteString(blanks[:k]); err != nil {
			return &writeError{err}
		}
		n -= k
	}
	return nil
}

// write writes p.
func (b *base) write(p []byte) error {
	if _, err := b.out.Write(p); err != nil {
		return &writeError{err}
	}
	return nil
}

// tabsError writes the error of a list of tab stops.
func tabsError(inv *applet.Invocation, err error) applet.Result {
	inv.Errorf("%s", err.Error())
	return applet.Exit(1)
}

// runExpand runs expand.
func runExpand(ctx context.Context, inv *applet.Invocation) applet.Result {
	var lists []string
	var initial bool
	names, res, ok := parse(inv, "turn the tabs of each file into spaces", ox.Flags().
		Bool("initial", "turn only the tabs before the first character that is not a blank", ox.Short("i"), ox.Bind(&initial)).
		Var("tabs", "put the tab stops every N columns, or at the columns of LIST", ox.HookT,
			ox.Default(tabsFlag(&lists)), ox.Short("t"), ox.Spec("LIST")), "it", &lists)
	if !ok {
		return res
	}
	t, err := parseTabs(inv, lists)
	if err != nil {
		return tabsError(inv, err)
	}
	e := &expander{base: base{inv: inv, tabs: t, out: bufio.NewWriterSize(inv.Stdout, 64*1024), utf8: inv.UTF8()}, initial: initial}
	return e.files(ctx, names, e)
}

// expander turns tabs into spaces.
type expander struct {
	base
	initial bool
}

// line expands one line.
func (e *expander) line(ctx context.Context, p []byte) error {
	var col uint64
	leading := true
	for i := 0; i < len(p); {
		c := p[i]
		switch {
		case c == '\t' && (leading || !e.initial):
			next, ok := e.tabs.next(col)
			if !ok {
				next = col + 1
			}
			if err := e.spaces(ctx, next-col); err != nil {
				return err
			}
			col = next
			i++
			continue
		case c == '\b':
			if col > 0 {
				col--
			}
			leading = false
		case c == '\t', c == '\n':
		case c == ' ':
			col++
		default:
			leading = false
			n, w := e.char(p[i:])
			if err := e.write(p[i : i+n]); err != nil {
				return err
			}
			col += w
			i += n
			continue
		}
		if err := e.write(p[i : i+1]); err != nil {
			return err
		}
		i++
	}
	return nil
}

// runUnexpand runs unexpand.
func runUnexpand(ctx context.Context, inv *applet.Invocation) applet.Result {
	var lists []string
	var all, first bool
	names, res, ok := parse(inv, "turn the blanks of each file into tabs", ox.Flags().
		Bool("all", "turn all blanks, not only the blanks at the start of a line", ox.Short("a"), ox.Bind(&all)).
		Bool("first-only", "turn only the blanks at the start of a line, even with -t", ox.Bind(&first)).
		Var("tabs", "put the tab stops every N columns, or at the columns of LIST, and turn all blanks", ox.HookT,
			ox.Default(tabsFlag(&lists)), ox.Short("t"), ox.Spec("LIST")), "at", &lists)
	if !ok {
		return res
	}
	t, err := parseTabs(inv, lists)
	if err != nil {
		return tabsError(inv, err)
	}
	if len(lists) > 0 {
		all = true
	}
	if first {
		all = false
	}
	u := &unexpander{base: base{inv: inv, tabs: t, out: bufio.NewWriterSize(inv.Stdout, 64*1024), utf8: inv.UTF8()}, all: all}
	return u.files(ctx, names, u)
}

// unexpander turns blanks into tabs.
type unexpander struct {
	base
	all bool
}

// line unexpands one line.
func (u *unexpander) line(_ context.Context, p []byte) error {
	var col uint64
	convert := true
	// pending holds the blanks that wait for a tab stop.
	var pending []byte
	// held is true when one space reached a tab stop, and the next
	// character says whether it becomes a tab.
	held := false
	flush := func() error {
		if held {
			held = false
			if err := u.write([]byte{' '}); err != nil {
				return err
			}
		}
		err := u.write(pending)
		pending = pending[:0]
		return err
	}
	for i := 0; i < len(p); {
		c := p[i]
		if convert && (c == ' ' || c == '\t') {
			if held {
				held = false
				if err := u.write([]byte{'\t'}); err != nil {
					return err
				}
			}
			next := col + 1
			if c == '\t' {
				var ok bool
				if next, ok = u.tabs.next(col); !ok {
					// Past the last stop, a blank stays as it is.
					if err := flush(); err != nil {
						return err
					}
					if err := u.write(p[i : i+1]); err != nil {
						return err
					}
					col++
					i++
					continue
				}
			} else if _, ok := u.tabs.next(col); !ok {
				if err := flush(); err != nil {
					return err
				}
				if err := u.write(p[i : i+1]); err != nil {
					return err
				}
				col++
				i++
				continue
			}
			pending = append(pending, c)
			col = next
			if u.tabs.isStop(col) {
				// The start of a line counts as a blank before it.
				after := i == 0 || p[i-1] == ' ' || p[i-1] == '\t'
				if len(pending) == 1 && pending[0] == ' ' && !after {
					held = true
				} else if err := u.write([]byte{'\t'}); err != nil {
					return err
				}
				pending = pending[:0]
			}
			i++
			continue
		}
		if err := flush(); err != nil {
			return err
		}
		n, w := 1, uint64(1)
		switch c {
		case '\b':
			if col > 0 {
				col--
			}
			w = 0
		case '\n':
			w = 0
		default:
			n, w = u.char(p[i:])
		}
		if err := u.write(p[i : i+n]); err != nil {
			return err
		}
		col += w
		if !u.all {
			convert = false
		}
		i += n
	}
	return flush()
}
