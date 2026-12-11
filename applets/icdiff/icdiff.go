// Package icdiff is the applet icdiff, which shows two files side by side
// in color, as icdiff 2.0.10 of Jeff Kaufman shows them under Python 3.14,
// and the applet git-icdiff, which shows the changes of git with it
// (W133). The applet is written from the behavior of icdiff, and not from
// its code.
package icdiff

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"path"
	"regexp"
	"slices"
	"strings"

	"github.com/xo/hail/applet"
)

// Icdiff is the applet icdiff.
var Icdiff = &applet.Command{Name: "icdiff", Run: run}

// errCrash ends the applet with the status 2 and one line on the standard
// error, where icdiff ends with a traceback of Python or loops without
// end (W133).
type errCrash struct {
	msg string
}

func (e *errCrash) Error() string {
	return e.msg
}

// crash returns an *errCrash with the message that format gives.
func crash(format string, args ...any) error {
	return &errCrash{msg: fmt.Sprintf(format, args...)}
}

// errStop ends the applet with the status 2 after a message on the
// standard output, as icdiff ends after a missing file or a bad color.
var errStop = errors.New("stop")

// output holds the two streams of the standard output of icdiff. The
// messages that two files are the same wait in held, and the rest goes out
// at once. held goes out after the first row of the next pair of files
// that differ, when it grows past a block, and at the end (W133).
type output struct {
	w    io.Writer
	held bytes.Buffer
	err  error
}

// write writes s at once.
func (o *output) write(s string) {
	if o.err == nil {
		_, o.err = io.WriteString(o.w, s)
	}
}

// hold writes s to the held stream.
func (o *output) hold(s string) {
	o.held.WriteString(s)
	if o.held.Len() > chunkSize {
		o.flush()
	}
}

// flush writes the held stream.
func (o *output) flush() {
	if o.held.Len() > 0 {
		o.write(o.held.String())
		o.held.Reset()
	}
}

// state holds one run of icdiff.
type state struct {
	inv    *applet.Invocation
	opts   *options
	out    *output
	colors palette
	// status is the exit status so far.
	status int
	// excludes holds the patterns of -x.
	excludes [][]token
}

// run runs icdiff.
func run(ctx context.Context, inv *applet.Invocation) applet.Result {
	opts, operands, err := parseOptions(inv.Args[1:])
	var oe *optError
	if errors.As(err, &oe) {
		prog := inv.ShortName()
		_, _ = fmt.Fprintf(inv.Stderr, "%s\n%s: error: %s\n", strings.Replace(usageLine, "icdiff", prog, 1), prog, oe.msg)
		return applet.Exit(2)
	}
	switch {
	case opts.help:
		return writeHelp(inv, 0)
	case opts.version:
		inv.WriteVersion()
		return applet.Exit(0)
	case len(operands) != 2:
		return writeHelp(inv, 1)
	}
	s := &state{
		inv:    inv,
		opts:   opts,
		out:    &output{w: inv.Stdout},
		colors: defaultPalette(false),
	}
	for _, p := range opts.excludeFiles {
		s.excludes = append(s.excludes, parseGlob(p))
	}
	err = s.dispatch(ctx, operands[0], operands[1])
	s.out.flush()
	if s.out.err != nil {
		return inv.WriteError(s.out.err)
	}
	var ce *errCrash
	switch {
	case errors.As(err, &ce):
		inv.Errorf("%s", ce.msg)
		return applet.Exit(2)
	case errors.Is(err, errStop):
		return applet.Exit(2)
	case err != nil:
		inv.Errorf("%s", applet.ErrorText(err))
		return applet.Exit(2)
	}
	return applet.Exit(s.status)
}

// writeHelp writes the help and returns the status status.
func writeHelp(inv *applet.Invocation, status int) applet.Result {
	text := helpText(helpColumns(inv))
	text = strings.Replace(text, "icdiff", inv.ShortName(), 1)
	if _, err := io.WriteString(inv.Stdout, text); err != nil {
		return inv.WriteError(err)
	}
	return applet.Exit(status)
}

// meta writes a message in the color of meta.
func (s *state) meta(msg string) {
	s.out.write(paint(s.colors["meta"], msg) + "\n")
}

// dispatch compares the files a and b, which can be directories.
func (s *state) dispatch(ctx context.Context, a, b string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	da, db := isDir(s.inv, a), isDir(s.inv, b)
	switch {
	case da && db:
		return s.dirs(ctx, a, b)
	case da:
		s.meta(fmt.Sprintf("File %s is a directory while %s is a file", a, b))
		s.status = 1
		return nil
	case db:
		s.meta(fmt.Sprintf("File %s is a file while %s is a directory", a, b))
		s.status = 1
		return nil
	}
	return s.files(a, b)
}

// excluded reports whether -x leaves out the name name.
func (s *state) excluded(name string) bool {
	for _, t := range s.excludes {
		if matchGlob(t, name) {
			return true
		}
	}
	return false
}

// dirs compares the directories a and b. Without -r, it only names the
// files that one of them holds.
func (s *state) dirs(ctx context.Context, a, b string) error {
	na, err := listDir(s.inv, a)
	if err != nil {
		return err
	}
	nb, err := listDir(s.inv, b)
	if err != nil {
		return err
	}
	var names []string
	for _, n := range append(slices.Clone(na), nb...) {
		if !s.excluded(n) {
			names = append(names, n)
		}
	}
	slices.Sort(names)
	names = slices.Compact(names)
	for _, n := range names {
		inA, inB := slices.Contains(na, n), slices.Contains(nb, n)
		switch {
		case !inB:
			s.meta(fmt.Sprintf("Only in %s: %s", a, n))
		case !inA:
			s.meta(fmt.Sprintf("Only in %s: %s", b, n))
		case s.opts.recursive:
			if err := s.dispatch(ctx, join(a, n), join(b, n)); err != nil {
				return err
			}
		}
	}
	return nil
}

// files compares the files a and b.
func (s *state) files(a, b string) error {
	o := s.opts
	for _, p := range []string{a, b} {
		if !exists(s.inv, p) {
			s.out.write(paint(s.colors["meta"], fmt.Sprintf("error: file '%s' was not found", p)) + "\n")
			return errStop
		}
	}
	dataA, err := readFile(s.inv, a)
	if err != nil {
		return err
	}
	dataB, err := readFile(s.inv, b)
	if err != nil {
		return err
	}
	var modeA, modeB string
	if o.perms {
		fa, err := s.inv.Lstat(a)
		if err != nil {
			return err
		}
		fb, err := s.inv.Lstat(b)
		if err != nil {
			return err
		}
		modeA, modeB = fileMode(fa), fileMode(fb)
	}
	if bytes.Equal(dataA, dataB) && modeA == modeB {
		if o.reportSame {
			s.out.hold(fmt.Sprintf("Files %s and %s are identical.\n", a, b))
		}
		return nil
	}
	labelA, labelB, err := s.labels(a, b)
	if err != nil {
		return err
	}
	head, err := intOption("--head", o.head)
	if err != nil {
		return err
	}
	var text [2]string
	for k, p := range []string{a, b} {
		data := dataA
		if k == 1 {
			data = dataB
		}
		t, derr := decode(data)
		if derr != nil {
			s.out.write(fmt.Sprintf("error: file '%s' not valid with encoding 'utf-8': <%s> at %d-%d.\n", p, derr.reason, derr.start, derr.end))
			return nil
		}
		text[k] = t
	}
	var re *regexp.Regexp
	if o.exclude != "" {
		if re, err = compilePattern(o.exclude); err != nil {
			return crash("-E: the pattern %q is not one that this applet reads", o.exclude)
		}
	}
	colors := defaultPalette(o.noBold)
	msg, err := colors.applyMap(o.colorMap)
	if err != nil {
		return crash("%s", err.Error())
	}
	if msg != "" {
		s.out.write(msg + "\n")
		return errStop
	}
	s.colors = colors
	cols := 0
	if o.cols == "" {
		cols = s.terminalColumns()
	} else if cols, err = intOption("--cols", o.cols); err != nil {
		return err
	}
	tabsize, err := intOption("--tabsize", o.tabsize)
	if err != nil {
		return err
	}
	context, err := intOption("-U", o.context)
	if err != nil {
		return err
	}
	if context < 0 && !o.whole {
		return crash("-U: the number of context lines %d is below 0", context)
	}
	// A width or a tab stop past a million columns would fill the memory
	// with spaces, so the applet stops there.
	cols = max(min(cols, 1<<20), -(1 << 20))
	tabsize = min(tabsize, 1<<20)
	width := floorDiv(cols-4, 2)
	wrap := width
	if o.numbers {
		wrap -= 8
	}
	r := &renderer{
		colors:    colors,
		width:     width,
		wrap:      wrap,
		truncate:  o.truncate,
		numbers:   o.numbers,
		highlight: o.highlight,
		allSpaces: o.allSpaces && !o.noSpaces,
		noSpaces:  o.noSpaces,
	}
	var lines [2][]string
	for k := range lines {
		lines[k] = s.prepare(text[k], head, re)
	}
	if !slices.Equal(lines[0], lines[1]) || modeA != modeB {
		s.status = 1
	}
	rowsA, rowsB := s.clean(lines[0], lines[1], tabsize)
	rows := pairRows(delta(rowsA, rowsB))
	if !o.whole {
		rows = hunks(rows, context)
	}
	if wrap < 0 && !o.truncate && len(rows) > 0 {
		return crash("--cols: the columns %d leave no room for the text", cols)
	}
	var sb strings.Builder
	if !o.noHeaders {
		sb.WriteString(r.header(labelA, labelB))
	}
	if modeA != modeB {
		pa, pb := paint(colors["permissions"], modeA), paint(colors["permissions"], modeB)
		sb.WriteString(r.pad(pa, len(modeA)) + " " + r.pad(pb, len(modeB)) + "\n")
	}
	r.write(&sb, rows)
	out := sb.String()
	if first, rest, ok := strings.Cut(out, "\n"); ok {
		s.out.write(first + "\n")
		s.out.flush()
		s.out.write(rest)
	}
	return nil
}

// floorDiv returns a/b rounded down.
func floorDiv(a, b int) int {
	q := a / b
	if a%b != 0 && (a < 0) != (b < 0) {
		q--
	}
	return q
}

// terminalColumns returns the width of the terminal on the standard
// input, output or error, or 80.
func (s *state) terminalColumns() int {
	for fd := range 3 {
		if ws, err := s.inv.TerminalSize(fd); err == nil && ws.Cols > 0 {
			return int(ws.Cols)
		}
	}
	return 80
}

// intOption reads the value v of the option name as a number.
func intOption(name, v string) (int, error) {
	n, err := parseInt(v)
	if err != nil {
		return 0, crash("%s: invalid literal for int(): %q", name, v)
	}
	return n, nil
}

// labels returns the labels of the files a and b.
func (s *state) labels(a, b string) (string, string, error) {
	o := s.opts
	formats := []string{"{path}", "{path}"}
	name := "--label"
	switch {
	case o.gitDiff:
		base, ok := s.inv.Env.Lookup("BASE")
		if !ok {
			return "", "", crash("--is-git-diff needs the variable BASE")
		}
		formats = []string{base, base}
		name = "BASE"
	case len(o.labels) == 0:
	case len(o.labels) == 2:
		formats = o.labels
	default:
		s.out.write("error: to use arbitrary file labels, specify -L twice.\n")
		return "", "", errStop
	}
	var labels [2]string
	for k, p := range []string{a, b} {
		l, err := formatLabel(formats[k], map[string]string{"path": p, "basename": path.Base(p)})
		if err != nil {
			return "", "", crash("%s: %q: %s", name, formats[k], err.Error())
		}
		labels[k] = l
	}
	return labels[0], labels[1], nil
}

// prepare returns the lines of the text t that icdiff compares: the first
// lines of --head, without the lines that the pattern re of -E finds.
// Each line keeps its end.
func (s *state) prepare(t string, head int, re *regexp.Regexp) []string {
	lines := splitLines(t)
	switch {
	case head > 0:
		lines = lines[:min(head, len(lines))]
	case head < 0:
		lines = lines[:max(len(lines)+head, 0)]
	}
	if re == nil {
		return lines
	}
	var kept []string
	for _, l := range lines {
		if !re.MatchString(l) {
			kept = append(kept, l)
		}
	}
	return kept
}

// clean returns the lines of each file as icdiff shows them: without the
// newline, without the carriage return of a file of DOS where both files
// are, and with the tabs expanded.
func (s *state) clean(a, b []string, tabsize int) ([][]rune, [][]rune) {
	trim := func(lines []string) []string {
		out := make([]string, len(lines))
		for k, l := range lines {
			out[k] = strings.TrimSuffix(l, "\n")
		}
		return out
	}
	ta, tb := trim(a), trim(b)
	allCR := true
	for _, l := range append(slices.Clone(ta), tb...) {
		if !strings.HasSuffix(l, "\r") {
			allCR = false
			break
		}
	}
	expand := func(lines []string) [][]rune {
		out := make([][]rune, len(lines))
		for k, l := range lines {
			if allCR || s.opts.stripCR {
				l = strings.TrimSuffix(l, "\r")
			}
			out[k] = expandTabs(l, tabsize)
		}
		return out
	}
	return expand(ta), expand(tb)
}
