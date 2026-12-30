// Package diff3 is the applet diff3, which follows diff3 of GNU diffutils
// 3.12 (D47, D51, W327). It compares three files line by line. It shows
// what differs, writes a script for ed, or merges the changes from OLDFILE to
// YOURFILE into MYFILE.
//
// GNU diff3 starts diff two times as a child and reads its normal format.
// The applet runs the applet diff in the same way, in its own process, so
// that both share one engine. --diff-program names another program, which
// the applet starts through inv.Runner.
//
// The applet differs from GNU diff3 in two ways:
//
//   - With -m, MYFILE can be the standard input. GNU diff3 fails there,
//     because it opens MYFILE a second time.
//   - With -E, the lines that the command s of the script names are the lines
//     that the script adds. GNU diff3 also counts lines of OLDFILE, which the
//     script of -E does not have, so that its command can change other lines.
package diff3

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/diff"
	"github.com/xo/hail/applets/internal/quotestyle"
	"github.com/xo/ox"
)

// Diff3 is the applet diff3.
var Diff3 = &applet.Command{Name: "diff3", Run: run}

// diffName is the name of the program that compares the files, when
// --diff-program does not name another.
const diffName = "diff"

// The files of the command line, as indexes.
const (
	mine = iota
	old
	yours
)

// longOptions is the table of long options of GNU diff3, in its order, for
// the list of an ambiguous abbreviation.
var longOptions = []string{
	"diff-program", "easy-only", "ed", "help", "initial-tab", "label", "merge",
	"overlap-only", "show-all", "show-overlap", "strip-trailing-cr", "text", "version",
}

// options holds what the flags of diff3 ask for.
type options struct {
	// style is the letter of the flag that chooses the changes: A, e, E, 3,
	// x or X, or 0. styles counts such flags.
	style  byte
	styles int

	merge, finish            bool
	text, stripCR, tab, help bool
	labels                   []string
	program                  string
	programSet               bool
}

// script reports whether the output is a script for ed.
func (o *options) script() bool {
	return o.style != 0 && !o.merge
}

// takes reports whether the change c of YOURFILE goes into MYFILE as it is.
func (o *options) takes(c *change) bool {
	switch o.style {
	case 'A', 'E', '3':
		return c.odd == yours
	case 'x', 'X':
		return c.odd == all
	}
	return c.odd == yours || c.odd == all
}

// brackets reports whether the output shows the change c between lines of
// marks.
func (o *options) brackets(c *change) bool {
	switch o.style {
	case 'A':
		return c.odd == all || c.odd == old
	case 'E':
		return c.odd == all
	}
	return false
}

// fault is an error that ends diff3 with a message and the status 2. An empty
// message says that the message is written already.
type fault struct{ msg string }

func (f *fault) Error() string { return f.msg }

// tryWriter writes the line that points to --help as diffutils writes it,
// after the name of the program.
type tryWriter struct {
	w      io.Writer
	prefix string
}

func (t *tryWriter) Write(p []byte) (int, error) {
	if bytes.HasPrefix(p, []byte("Try '")) {
		if _, err := io.WriteString(t.w, t.prefix); err != nil {
			return 0, err
		}
	}
	return t.w.Write(p)
}

// run runs diff3.
func run(ctx context.Context, inv *applet.Invocation) applet.Result {
	o := &options{program: diffName}
	sub := *inv
	sub.Stderr = &tryWriter{w: inv.Stderr, prefix: inv.ShortName() + ": "}
	style := func(c byte) func(*ox.Context) {
		return func(*ox.Context) {
			if o.style != c {
				o.styles++
			}
			o.style = c
		}
	}
	files, res, ok := sub.Parse(applet.Spec{
		Usage:        "compare three files line by line, or merge the changes of two of them",
		Operands:     "MYFILE OLDFILE YOURFILE",
		Status:       2,
		LongOptions:  longOptions,
		VersionShort: "v",
		Flags: ox.Flags().
			Hook("show-all", "write every change as a script for ed, with marks around conflicts", style('A'), ox.Short("A")).
			Hook("ed", "write a script for ed that puts the changes from OLDFILE to YOURFILE into MYFILE", style('e'), ox.Short("e")).
			Hook("show-overlap", "like -e, with marks around conflicts", style('E'), ox.Short("E")).
			Hook("easy-only", "like -e, with only the changes that are not conflicts", style('3'), ox.Short("3")).
			Hook("overlap-only", "like -e, with only the conflicts", style('x'), ox.Short("x")).
			Hook("X", "the same as -x", style('X'), ox.Short("X"), ox.ShortOnly()).
			Bool("i", "end the script for ed with the commands w and q", ox.Short("i"), ox.ShortOnly(), ox.Bind(&o.finish)).
			Bool("merge", "write the merged file, as -A chooses the changes without another flag", ox.Short("m"), ox.Bind(&o.merge)).
			Bool("text", "take every file as text", ox.Short("a"), ox.Bind(&o.text)).
			Bool("strip-trailing-cr", "remove a carriage return at the end of each line", ox.Bind(&o.stripCR)).
			Bool("initial-tab", "put a tab before each line in place of two spaces", ox.Short("T"), ox.Bind(&o.tab)).
			Var("diff-program", "compare the files with PROGRAM", ox.HookT, ox.Default(func(_ *ox.Context, s string) {
				o.program, o.programSet = s, true
			}), ox.Spec("PROGRAM")).
			Var("label", "write LABEL in place of the name of a file, at most three times", ox.HookT, ox.Default(func(_ *ox.Context, s string) error {
				if len(o.labels) == 3 {
					usage(&sub, "too many file label options")
					return &applet.Stop{Status: 2}
				}
				o.labels = append(o.labels, s)
				return nil
			}), ox.Short("L"), ox.Spec("LABEL")),
	})
	if !ok {
		return res
	}
	if o.merge && o.style == 0 {
		o.style = 'A'
	}
	switch marks := o.style == 'A' || o.style == 'E'; {
	case o.styles > 1, o.finish && o.merge, len(o.labels) > 0 && !marks:
		return usage(&sub, "incompatible options")
	case len(files) < 3:
		return usage(&sub, "missing operand after "+inv.Quote(inv.Args[len(inv.Args)-1]))
	case len(files) > 3:
		return usage(&sub, "extra operand "+inv.Quote(files[3]))
	}
	d := &differ{ctx: ctx, inv: inv, o: o, files: [3]string(files), out: bufio.NewWriter(inv.Stdout)}
	conflicts, err := d.run()
	if ferr := d.out.Flush(); ferr != nil && err == nil {
		err = &writeError{ferr}
	}
	var f *fault
	var we *writeError
	switch {
	case ctx.Err() != nil:
		return applet.Canceled(ctx)
	case errors.As(err, &we):
		if res := inv.WriteError(we.err); res.Signal != 0 {
			return res
		}
		return applet.Exit(2)
	case errors.As(err, &f):
		if f.msg != "" {
			quotestyle.Errorf(inv, "%s", f.msg)
		}
		return applet.Exit(2)
	case err != nil:
		inv.Error(err)
		return applet.Exit(2)
	case conflicts:
		return applet.Exit(1)
	}
	return applet.Exit(0)
}

// writeError is an error of a write to the standard output.
type writeError struct{ err error }

func (e *writeError) Error() string { return "writing the output: " + e.err.Error() }

func (e *writeError) Unwrap() error { return e.err }

// usage writes a usage error, and returns the status 2.
func usage(inv *applet.Invocation, msg string) applet.Result {
	inv.Errorf("%s", msg)
	_, _ = fmt.Fprintf(inv.Stderr, "Try '%s --help' for more information.\n", inv.Name())
	return applet.Exit(2)
}

// differ compares the three files of one command line.
type differ struct {
	ctx   context.Context
	inv   *applet.Invocation
	o     *options
	files [3]string
	out   *bufio.Writer
	// stdin holds the standard input, when a file is "-", and given is
	// true after a run of diff got it.
	stdin []byte
	given bool
}

// common returns the index of the file that both runs of diff compare the
// others with. It is OLDFILE for a script and a merge, and YOURFILE for the
// format of diff3. A common file must be there two times, so another file
// takes the place of the standard input.
func (d *differ) common() (int, error) {
	c, other := yours, old
	if d.o.style != 0 {
		c, other = old, yours
	}
	if d.files[c] != "-" {
		return c, nil
	}
	if d.files[mine] == "-" || d.files[other] == "-" {
		return 0, &fault{"'-' specified for more than one input file"}
	}
	return other, nil
}

// run compares the files and writes the output. It reports whether the
// output shows a conflict.
func (d *differ) run() (bool, error) {
	common, err := d.common()
	if err != nil {
		return false, err
	}
	for _, name := range d.files {
		if name == "-" {
			if d.stdin, err = readAll(d.ctx, d.inv.Stdin); err != nil {
				return false, &fs.PathError{Op: "read", Path: "-", Err: err}
			}
			break
		}
	}
	// GNU diff3 compares MYFILE last.
	other := old + yours - common
	theirs, err := d.compare(other, common)
	if err != nil {
		return false, err
	}
	ours, err := d.compare(mine, common)
	if err != nil {
		return false, err
	}
	changes, err := join(mine, other, common, ours, theirs)
	if err != nil {
		return false, err
	}
	switch {
	case d.o.merge:
		return d.writeMerged(changes)
	case d.o.style != 0:
		return d.writeScript(changes), nil
	}
	d.writeChanges(changes)
	return false, nil
}

// compare runs diff on the files a and b, and returns the hunks of its
// output.
func (d *differ) compare(a, b int) ([]hunk, error) {
	var args []string
	if d.o.text {
		args = append(args, "-a")
	}
	if d.o.stripCR {
		args = append(args, "--strip-trailing-cr")
	}
	args = append(args, "--horizon-lines=100", diff.NoDirectory, "--", d.files[a], d.files[b])
	var out bytes.Buffer
	sub := *d.inv
	sub.Stdout = &out
	if d.files[a] == "-" || d.files[b] == "-" {
		// The first run reads all of the standard input.
		in := d.stdin
		if d.given {
			in = nil
		}
		sub.Stdin, d.given = bytes.NewReader(in), true
	}
	var res applet.Result
	var err error
	if d.o.programSet {
		sub.Descriptors = nil
		if sub.Runner == nil {
			return nil, &fault{"this build cannot run a program"}
		}
		res, err = sub.Runner.Run(d.ctx, &sub, append([]string{d.o.program}, args...))
	} else {
		sub.Args, sub.Applet, sub.Direct = append([]string{diffName}, args...), diffName, true
		res = diff.Diff.Run(d.ctx, &sub)
	}
	if err := d.ctx.Err(); err != nil {
		return nil, err
	}
	name := d.inv.Quote(d.o.program)
	switch {
	case errors.Is(err, fs.ErrNotExist), err == nil && res.Signal == 0 && res.Status == 127:
		return nil, &fault{"subsidiary program " + name + " not found"}
	case err != nil, res.Signal == 0 && res.Status == 126:
		return nil, &fault{"subsidiary program " + name + " could not be invoked"}
	case res.Signal != 0:
		return nil, &fault{"subsidiary program " + name + " failed"}
	case res.Status > 1:
		return nil, &fault{fmt.Sprintf("subsidiary program %s failed (exit status %d)", name, res.Status)}
	}
	hunks, short, err := parseDiff(out.Bytes(), d.o.script())
	if err == nil && d.o.script() {
		for range short {
			d.inv.Errorf("No newline at end of file")
		}
	}
	return hunks, err
}

// readAll reads r to its end, or until ctx ends.
func readAll(ctx context.Context, r io.Reader) ([]byte, error) {
	var b bytes.Buffer
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		switch _, err := io.CopyN(&b, r, 64*1024); err {
		case nil:
		case io.EOF:
			return b.Bytes(), nil
		default:
			return nil, err
		}
	}
}
