package parallel

import (
	"bufio"
	"bytes"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"regexp"
	"slices"
	"strings"

	"github.com/xo/hail/applet"
)

// maxRecord is the longest argument that parallel reads. No system takes one
// that is as long.
const maxRecord = 64 << 20

// source is one source of arguments: a list of the command line or a file.
type source struct {
	// file is the name of the file, or "-" for the standard input. It is ""
	// for a list.
	file string
	list []string
	// linked is true for a source that goes with the source before it.
	linked bool

	// next returns the next value, as columns.
	next func() (columns []string, ok bool, err error)
	// values holds every value after load.
	values [][]string
	loaded bool
}

// load reads every value of s.
func (s *source) load() error {
	for !s.loaded {
		v, ok, err := s.next()
		if err != nil {
			return err
		}
		if !ok {
			s.loaded = true
			break
		}
		s.values = append(s.values, v)
	}
	return nil
}

// splitSources splits the operands of parallel into the command and its
// sources.
func splitSources(o *options, operands []string) (command []string, sources []*source) {
	for _, f := range o.argFiles {
		name, linked := strings.CutPrefix(f, "+")
		sources = append(sources, &source{file: name, linked: linked})
	}
	n := 0
	for n < len(operands) && !separator(o, operands[n]) {
		n++
	}
	command = operands[:n]
	for operands = operands[n:]; len(operands) > 0; {
		sep := operands[0]
		operands = operands[1:]
		n := 0
		for n < len(operands) && !separator(o, operands[n]) {
			n++
		}
		values := operands[:n]
		operands = operands[n:]
		base, linked := strings.CutSuffix(sep, "+")
		if sep == o.argSep || sep == o.argFileSep {
			base, linked = sep, false
		}
		if base == o.argSep {
			sources = append(sources, &source{list: values, linked: linked})
			continue
		}
		for _, f := range values {
			name, plus := strings.CutPrefix(f, "+")
			sources = append(sources, &source{file: name, linked: linked || plus})
		}
	}
	return command, sources
}

// separator reports whether arg starts a source.
func separator(o *options, arg string) bool {
	return arg == o.argSep || arg == o.argFileSep || arg == o.argSep+"+" || arg == o.argFileSep+"+"
}

// item is what the sources give for one job: its arguments, or a barrier that
// waits for every job before it.
type item struct {
	args    []string
	barrier bool
}

// feed gives the arguments of the jobs, from the sources.
type feed struct {
	inv  *applet.Invocation
	o    *options
	warn func(format string, args ...any)

	sources []*source
	// groups holds the sources that go together: one, and those that
	// follow it with a +.
	groups [][]*source
	files  []io.Closer
	colsep *regexp.Regexp
	// names holds the names of the arguments that --header gives.
	names []string
	// at holds the number of the value of each group. The first group gives
	// its values from its file, and head holds the current one.
	at   []int
	head [][]string
	// ready is true when head holds a value.
	ready, done bool
	queue       []item
	warnedNUL   bool
}

// newFeed opens the sources.
func newFeed(inv *applet.Invocation, o *options, sources []*source, warn func(string, ...any)) (*feed, error) {
	f := &feed{inv: inv, o: o, warn: warn, sources: sources}
	sep := o.colsep
	if !o.colsepSet && o.headerSet && o.header != "0" {
		sep = "\t"
	}
	if sep != "" && !o.csv {
		re, err := userRegexp(sep)
		if err != nil {
			return f, err
		}
		f.colsep = re
	}
	for i, s := range sources {
		if err := f.open(s, i == 0); err != nil {
			return f, err
		}
	}
	if err := f.header(); err != nil {
		return f, err
	}
	for i, s := range sources {
		if i == 0 || !s.linked && !o.link {
			f.groups = append(f.groups, nil)
		}
		g := len(f.groups) - 1
		f.groups[g] = append(f.groups[g], s)
	}
	f.at = make([]int, len(f.groups))
	f.done = len(f.groups) == 0
	return f, nil
}

// close closes the files.
func (f *feed) close() {
	for _, c := range f.files {
		_ = c.Close()
	}
}

// open prepares the source s.
func (f *feed) open(s *source, first bool) error {
	end := f.o.delimiter
	if end == "" {
		end = "\n"
	}
	var in io.Reader = f.inv.Stdin
	switch s.file {
	case "-":
		if in == nil {
			in = strings.NewReader("")
		}
	case "":
		// A list is a file with a record for each argument, so an argument
		// that holds the delimiter gives several values, as in GNU parallel.
		in = strings.NewReader("")
		if len(s.list) > 0 {
			in = strings.NewReader(strings.Join(s.list, end) + end)
		}
	default:
		file, err := f.inv.Open(s.file)
		if err != nil {
			return cannotOpen(s.file, err)
		}
		f.files = append(f.files, file)
		in = file
	}
	if f.o.csv {
		return f.openCSV(s, in, first)
	}
	r := &recordReader{in: bufio.NewReaderSize(in, 64*1024), end: []byte(end)}
	records := func() (string, bool, error) {
		v, ok, err := r.next()
		if err != nil {
			return "", false, fmt.Errorf("reading %q: %w", s.file, err)
		}
		if strings.IndexByte(v, 0) >= 0 {
			v = strings.ReplaceAll(v, "\x00", `\0`)
			if !f.warnedNUL {
				f.warnedNUL = true
				f.warn("An argument has a NUL byte, which no program takes. It becomes \\0. The option -0 ends each argument with a NUL byte.")
			}
		}
		return v, ok, nil
	}
	if f.o.skipFirst && first {
		if _, _, err := records(); err != nil {
			return err
		}
	}
	if f.o.maxLinesSet {
		records = joinLines(records)
	}
	ended := false
	s.next = func() ([]string, bool, error) {
		for !ended {
			v, ok, err := records()
			if err != nil || !ok || f.o.eofSet && v == f.o.eof {
				ended = true
				return nil, false, err
			}
			cols := f.columns(v)
			if f.o.skipEmpty && strings.Trim(v, blanks) == "" {
				continue
			}
			return cols, true, nil
		}
		return nil, false, nil
	}
	return nil
}

// cannotOpen returns the error of a file that does not open.
func cannotOpen(name string, err error) error {
	return fmt.Errorf("Cannot open `%s': %w", name, plainError{err})
}

// plainError is an error whose text is the reason alone.
type plainError struct {
	err error
}

// Error satisfies error.
func (e plainError) Error() string {
	return applet.ErrorText(e.err)
}

// Unwrap returns the error inside e.
func (e plainError) Unwrap() error {
	return e.err
}

// openCSV prepares the source s of --csv.
func (f *feed) openCSV(s *source, in io.Reader, first bool) error {
	r := csv.NewReader(bufio.NewReaderSize(in, 64*1024))
	r.FieldsPerRecord, r.LazyQuotes = -1, true
	if f.o.colsepSet {
		sep := []rune(unescape(f.o.colsep))
		if len(sep) != 1 || sep[0] == '"' || sep[0] == '\n' || sep[0] == '\r' {
			return errors.New("--csv needs one character as the value of --colsep")
		}
		r.Comma = sep[0]
	}
	if f.o.skipFirst && first {
		if _, err := r.Read(); err != nil && !errors.Is(err, io.EOF) {
			return fmt.Errorf("reading the CSV file %q: %w", s.file, err)
		}
	}
	s.next = func() ([]string, bool, error) {
		v, err := r.Read()
		if errors.Is(err, io.EOF) {
			return nil, false, nil
		}
		if err != nil {
			return nil, false, fmt.Errorf("reading the CSV file %q: %w", s.file, err)
		}
		for i := range v {
			v[i] = f.trim(strings.ReplaceAll(v[i], "\x00", `\0`))
		}
		return v, true, nil
	}
	return nil
}

// recordReader reads records that end with the text end.
type recordReader struct {
	in  *bufio.Reader
	end []byte
}

// next returns the next record, without its end. The last record can lack its
// end.
func (r *recordReader) next() (string, bool, error) {
	var buf []byte
	last := r.end[len(r.end)-1]
	for {
		part, err := r.in.ReadSlice(last)
		if buf == nil && err == nil && len(r.end) == 1 {
			return string(part[:len(part)-1]), true, nil
		}
		buf = append(buf, part...)
		switch {
		case len(buf) > maxRecord:
			return "", false, fmt.Errorf("an argument is longer than %d bytes", maxRecord)
		case errors.Is(err, bufio.ErrBufferFull):
		case errors.Is(err, io.EOF):
			return string(buf), len(buf) > 0, nil
		case err != nil:
			return "", false, plainError{err}
		case bytes.HasSuffix(buf, r.end):
			return string(buf[:len(buf)-len(r.end)]), true, nil
		}
	}
}

// joinLines returns the records of -L: blank lines are left out, and a line
// with a blank at its end goes on in the next line.
func joinLines(records func() (string, bool, error)) func() (string, bool, error) {
	return func() (string, bool, error) {
		line, any := "", false
		for {
			v, ok, err := records()
			if err != nil {
				return "", false, err
			}
			if !ok {
				return line, any, nil
			}
			line, any = line+v, true
			if line == "" || !strings.ContainsAny(line[len(line)-1:], " \t") {
				return line, true, nil
			}
		}
	}
}

// columns splits the value v at --colsep.
func (f *feed) columns(v string) []string {
	if f.o.csv {
		cols, err := csv.NewReader(strings.NewReader(v)).Read()
		if err != nil {
			return []string{v}
		}
		return cols
	}
	if f.colsep == nil {
		return []string{f.trim(v)}
	}
	cols := splitPerl(f.colsep, v)
	for i := range cols {
		cols[i] = f.trim(cols[i])
	}
	return cols
}

// splitPerl splits s at re, as split of Perl does: the groups of re become
// columns too.
func splitPerl(re *regexp.Regexp, s string) []string {
	var out []string
	at := 0
	for _, m := range re.FindAllStringSubmatchIndex(s, -1) {
		if m[1] == 0 || m[0] == m[1] && m[0] == len(s) {
			continue // an empty match at the start or the end
		}
		out = append(out, s[at:m[0]])
		for i := 2; i < len(m); i += 2 {
			if m[i] < 0 {
				out = append(out, "")
				continue
			}
			out = append(out, s[m[i]:m[i+1]])
		}
		at = m[1]
	}
	return append(out, s[at:])
}

// trim removes the blanks of v, as --trim says. --colsep removes them too.
func (f *feed) trim(v string) string {
	how := f.o.trim
	if how == "" && f.o.colsepSet {
		how = "rl"
	}
	if strings.Contains(how, "l") {
		v = strings.TrimLeft(v, blanks)
	}
	if strings.Contains(how, "r") {
		v = strings.TrimRight(v, blanks)
	}
	return v
}

// header reads the names of --header.
func (f *feed) header() error {
	if !f.o.headerSet {
		return nil
	}
	for _, s := range f.sources {
		if f.o.header == "0" {
			f.names = append(f.names, s.file)
			continue
		}
		cols, _, err := s.next()
		if err != nil {
			return err
		}
		f.names = append(f.names, cols...)
	}
	return nil
}

// next returns the arguments of the next job.
func (f *feed) next() (item, bool, error) {
	if len(f.queue) > 0 {
		it := f.queue[0]
		f.queue = f.queue[1:]
		return it, true, nil
	}
	if f.o.shuf && !f.done {
		var all []item
		for {
			it, ok, err := f.combine()
			if err != nil {
				return item{}, false, err
			}
			if !ok {
				break
			}
			all = append(all, it)
		}
		rand.Shuffle(len(all), func(i, j int) { all[i], all[j] = all[j], all[i] })
		if f.queue = all; len(all) > 0 {
			return f.next()
		}
	}
	return f.combine()
}

// unread gives back items that no job took.
func (f *feed) unread(items []item) {
	f.queue = append(slices.Clone(items), f.queue...)
}

// combine returns the next combination of the values of the sources.
func (f *feed) combine() (item, bool, error) {
	for !f.done {
		if !f.ready {
			if err := f.advance(); err != nil || f.done {
				return item{}, false, err
			}
		}
		it := item{args: slices.Concat(f.head...)}
		barrier := f.o.milestoneSet && slices.Contains(it.args, f.o.milestone)
		last := -1 // the last group whose value is the milestone
		for g := 1; g < len(f.groups); g++ {
			for _, s := range f.groups[g] {
				var v []string
				if len(s.values) > 0 {
					v = s.values[f.at[g]%len(s.values)]
				} else {
					v = []string{""}
				}
				if f.o.milestoneSet && slices.Contains(v, f.o.milestone) {
					barrier, last = true, g
				}
				it.args = append(it.args, v...)
			}
		}
		// The last group counts fastest. After a barrier, the groups after
		// that of the milestone do not count.
		g := len(f.groups) - 1
		if barrier {
			g = max(last, 0)
			for i := g + 1; i < len(f.groups); i++ {
				f.at[i] = 0
			}
		}
		for ; g > 0; g-- {
			if f.at[g]++; f.at[g] < groupLen(f.groups[g]) {
				break
			}
			f.at[g] = 0
		}
		f.ready = g > 0
		if barrier {
			return item{barrier: true}, true, nil
		}
		return it, true, nil
	}
	return item{}, false, nil
}

// groupLen returns the number of values of the group g: that of its shortest
// source, and at least 1.
func groupLen(g []*source) int {
	n := maxInt
	for _, s := range g {
		n = min(n, len(s.values))
	}
	return max(n, 1)
}

// advance reads the next values of the first group.
func (f *feed) advance() error {
	first := f.at[0] == 0
	f.at[0]++
	if first {
		for _, g := range f.groups[1:] {
			for _, s := range g {
				if err := s.load(); err != nil {
					return err
				}
			}
		}
	}
	head := make([][]string, len(f.groups[0]))
	got := 0
	for i, s := range f.groups[0] {
		if f.o.link && s.loaded && len(s.values) > 0 {
			// A shorter source of --link starts again.
			head[i] = s.values[(f.at[0]-1)%len(s.values)]
			continue
		}
		v, ok, err := s.next()
		if err != nil {
			return err
		}
		if ok {
			got++
			head[i] = v
			if f.o.link && len(f.groups[0]) > 1 {
				s.values = append(s.values, v)
			}
			continue
		}
		s.loaded = true
		if f.o.link && len(s.values) > 0 {
			head[i] = s.values[(f.at[0]-1)%len(s.values)]
		}
	}
	switch {
	case f.o.link:
		f.done = got == 0
	case first && got == 0 && len(f.sources) > 1:
		// A source without values gives one empty value beside others.
	case got < len(head) && !first:
		f.done = true
	case got == 0:
		f.done = true
	}
	for i := range head {
		if head[i] == nil {
			head[i] = []string{""}
		}
	}
	f.head, f.ready = head, true
	return nil
}
