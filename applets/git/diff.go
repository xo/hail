//go:build !tinygo && !js && !wasip1

package git

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"slices"
	"strconv"
	"strings"

	gogit "github.com/go-git/go-git/v6"
	"github.com/go-git/go-git/v6/plumbing"
	"github.com/go-git/go-git/v6/plumbing/filemode"
	"github.com/go-git/go-git/v6/plumbing/object"
	"github.com/go-git/go-git/v6/utils/diff"
	"github.com/go-git/go-git/v6/utils/merkletrie"
	"github.com/sergi/go-diff/diffmatchpatch"
	"github.com/xo/ox"
)

// maxDiff is the size of the largest file whose lines diff compares.
const maxDiff = 64 << 20

// side is one side of the change of a file. A side with the mode 0 is no
// file.
type side struct {
	name string
	mode filemode.FileMode
	hash plumbing.Hash
	// data is the content of a file of the work tree, and nil for an
	// object.
	data []byte
}

// pair is the change of one file.
type pair struct {
	from, to side
	// copied is true when the file from is still there under its name.
	copied bool
}

// moved reports whether the two sides have different names.
func (p *pair) moved() bool { return p.from.mode != 0 && p.to.mode != 0 && p.from.name != p.to.name }

// name returns the name that a list shows.
func (p *pair) name() string {
	if p.to.mode != 0 {
		return p.to.name
	}
	return p.from.name
}

// code returns the letter of the change.
func (p *pair) code() string {
	switch {
	case p.from.mode == 0:
		return "A"
	case p.to.mode == 0:
		return "D"
	case p.from.name != p.to.name:
		if p.copied {
			return "C"
		}
		return "R"
	case p.from.mode&0o170000 != p.to.mode&0o170000:
		return "T"
	}
	return "M"
}

// content returns the content of the side.
func (r *repo) content(s *side) ([]byte, error) {
	switch {
	case s.mode == 0:
		return nil, nil
	case s.mode == filemode.Submodule:
		return []byte("Subproject commit " + s.hash.String() + "\n"), nil
	case s.data != nil:
		return s.data, nil
	}
	b, err := r.BlobObject(s.hash)
	if err != nil {
		return nil, err
	}
	if b.Size > maxDiff {
		return nil, errLarge
	}
	var buf bytes.Buffer
	buf.Grow(int(b.Size))
	err = r.copyBlob(&buf, s.hash)
	return buf.Bytes(), err
}

// sizeOf returns the size of the side.
func (r *repo) sizeOf(s *side) (int64, error) {
	switch {
	case s.mode == 0:
		return 0, nil
	case s.data != nil:
		return int64(len(s.data)), nil
	}
	b, err := r.BlobObject(s.hash)
	if err != nil {
		return 0, err
	}
	return b.Size, nil
}

// errLarge is the error of a file that is too large for a list of its lines.
var errLarge = errors.New("the file is too large")

// treePairs returns the files that differ between two trees. A nil tree has
// no files. renames looks for a file that has a new name.
func (g *git) treePairs(a, b *object.Tree) ([]pair, error) {
	list, err := object.DiffTreeWithOptions(g.ctx, a, b, nil)
	if err != nil {
		return nil, err
	}
	pairs := make([]pair, 0, len(list))
	for _, ch := range list {
		var p pair
		act, err := ch.Action()
		if err != nil {
			return nil, err
		}
		if act != merkletrie.Insert {
			p.from = side{name: ch.From.Name, mode: ch.From.TreeEntry.Mode, hash: ch.From.TreeEntry.Hash}
		}
		if act != merkletrie.Delete {
			p.to = side{name: ch.To.Name, mode: ch.To.TreeEntry.Mode, hash: ch.To.TreeEntry.Hash}
		}
		pairs = append(pairs, p)
	}
	return pairs, nil
}

// workSide returns the side of the file name in the work tree. old is the
// tracked form, whose mode counts where a file has no bit that lets it run.
func (g *git) workSide(r *repo, name string, old side) (side, error) {
	fi, err := r.work.Lstat(name)
	if errors.Is(err, fs.ErrNotExist) || err != nil && !errors.Is(err, fs.ErrPermission) && strings.Contains(err.Error(), "not a directory") {
		return side{}, nil
	}
	if err != nil {
		return side{}, err
	}
	s := side{name: name, mode: filemode.Regular}
	switch {
	case fi.Mode()&fs.ModeSymlink != 0:
		s.mode = filemode.Symlink
		target, err := r.work.Readlink(name)
		if err != nil {
			return side{}, err
		}
		s.data = []byte(target)
	case fi.IsDir():
		if old.mode != filemode.Submodule {
			return side{}, nil
		}
		s.mode, s.hash = filemode.Submodule, old.hash
		sub, err := g.openModule(r, module{path: name})
		if err != nil || sub == nil {
			return s, err
		}
		defer func() { _ = sub.Close() }()
		if head, err := sub.Head(); err == nil {
			s.hash = head.Hash()
		}
		return s, nil
	default:
		if hasExecutableBit && g.isTrue(r, "core.filemode", true) {
			if fi.Mode()&0o100 != 0 {
				s.mode = filemode.Executable
			}
		} else if old.mode == filemode.Executable {
			s.mode = old.mode
		}
		if fi.Size() > maxDiff {
			return side{}, fatalf("the file '%s' is too large for diff", name)
		}
		f, err := r.work.Open(name)
		if err != nil {
			return side{}, err
		}
		s.data, err = io.ReadAll(io.LimitReader(f, maxDiff+1))
		if err := errors.Join(err, f.Close()); err != nil {
			return side{}, err
		}
		if v := g.autoCRLF(r); (v == "true" || v == "input") && !isBinary(s.data) {
			s.data = bytes.ReplaceAll(s.data, []byte("\r\n"), []byte("\n"))
		}
	}
	if s.data == nil {
		s.data = []byte{}
	}
	s.hash = hashBlob(r, s.data)
	return s, nil
}

// hashBlob returns the name that the content b has as an object.
func hashBlob(r *repo, b []byte) plumbing.Hash {
	o := r.Storer.NewEncodedObject()
	o.SetType(plumbing.BlobObject)
	w, err := o.Writer()
	if err != nil {
		return plumbing.ZeroHash
	}
	_, _ = w.Write(b)
	_ = w.Close()
	return o.Hash()
}

// indexPairs returns the changes between the tree t and the index.
func (g *git) indexPairs(r *repo, t *object.Tree, list specs) ([]pair, error) {
	idx, err := r.Storer.Index()
	if err != nil {
		return nil, err
	}
	old := map[string]side{}
	if t != nil {
		w := object.NewTreeWalker(t, true, nil)
		defer w.Close()
		for {
			name, e, err := w.Next()
			if err == io.EOF {
				break
			}
			if err != nil {
				return nil, err
			}
			if e.Mode != filemode.Dir {
				old[name] = side{name: name, mode: e.Mode, hash: e.Hash}
			}
		}
	}
	var pairs []pair
	for _, e := range idx.Entries {
		to := side{name: e.Name, mode: e.Mode, hash: e.Hash}
		from := old[e.Name]
		delete(old, e.Name)
		if !sameFile(from, to) {
			pairs = append(pairs, pair{from: from, to: to})
		}
	}
	for _, from := range old {
		pairs = append(pairs, pair{from: from})
	}
	return keep(pairs, list), nil
}

// sameFile reports whether two sides are the same file.
func sameFile(a, b side) bool { return a.name == b.name && a.mode == b.mode && a.hash == b.hash }

// keep returns the changes that the paths name, in order.
func keep(pairs []pair, list specs) []pair {
	pairs = slices.DeleteFunc(pairs, func(p pair) bool { return !list.match(p.name()) && !(p.from.mode != 0 && list.match(p.from.name)) })
	slices.SortFunc(pairs, func(a, b pair) int { return strings.Compare(a.name(), b.name()) })
	return pairs
}

// workPairs returns the changes between the tree t, or the index when t is
// nil, and the work tree.
func (g *git) workPairs(r *repo, t *object.Tree, list specs) ([]pair, error) {
	st, err := r.tree.Status()
	if err != nil {
		return nil, err
	}
	names, gone := map[string]bool{}, map[string]bool{}
	for name, s := range st {
		if s.Worktree != gogit.Untracked && (t != nil || s.Worktree != gogit.Unmodified) {
			names[name] = true
		}
	}
	old := map[string]side{}
	if t == nil {
		idx, err := r.Storer.Index()
		if err != nil {
			return nil, err
		}
		for _, e := range idx.Entries {
			if names[e.Name] {
				old[e.Name] = side{name: e.Name, mode: e.Mode, hash: e.Hash}
			}
		}
	} else {
		staged, err := g.indexPairs(r, t, nil)
		if err != nil {
			return nil, err
		}
		for _, p := range staged {
			// a file that is only in the tree is gone, also when an
			// untracked file has its name
			names[p.name()], gone[p.name()] = true, p.to.mode == 0
		}
		for name := range names {
			if e, err := t.FindEntry(name); err == nil && e.Mode != filemode.Dir {
				old[name] = side{name: name, mode: e.Mode, hash: e.Hash}
			}
		}
	}
	var pairs []pair
	for name := range names {
		if !list.match(name) {
			continue
		}
		var to side
		if !gone[name] {
			if to, err = g.workSide(r, name, old[name]); err != nil {
				return nil, err
			}
		}
		if from := old[name]; !sameFile(from, to) {
			pairs = append(pairs, pair{from: from, to: to})
		}
	}
	return keep(pairs, nil), nil
}

// isBinary reports whether Git takes the content for a binary file.
func isBinary(b []byte) bool { return bytes.IndexByte(b[:min(len(b), 8000)], 0) >= 0 }

// line is one line of a comparison: ' ', '-' or '+' and the text.
type line struct {
	op   byte
	text string
}

// compare returns the lines of two texts. A line keeps its newline, and the
// last one can have none.
func compare(a, b []byte) []line {
	var out []line
	for _, d := range diff.Do(string(a), string(b)) {
		op := byte(' ')
		switch d.Type {
		case diffmatchpatch.DiffDelete:
			op = '-'
		case diffmatchpatch.DiffInsert:
			op = '+'
		}
		for l := range strings.Lines(d.Text) {
			out = append(out, line{op, l})
		}
	}
	return out
}

// diffFlags are the options that say how a change is written.
type diffFlags struct {
	nameOnly, nameStatus, stat, shortstat, numstat, quiet, noPatch, patch, nul bool
	noColor, noExt, noRenames, noPrefix, renames, raw, whole                   bool
	// digits is how long the names of the objects are with raw, or 0 for
	// all of them.
	digits                          int
	unified, color, modules, filter string
}

func (f *diffFlags) add(flags *ox.FlagSet) *ox.FlagSet {
	return flags.
		Bool("name-only", "write only the names of the files", ox.Bind(&f.nameOnly)).
		Bool("name-status", "write the names of the files and a letter for the change", ox.Bind(&f.nameStatus)).
		Bool("stat", "write how many lines changed", ox.Bind(&f.stat)).
		Bool("shortstat", "write only the sum of --stat", ox.Bind(&f.shortstat)).
		Bool("numstat", "write how many lines changed, for a script", ox.Bind(&f.numstat)).
		Bool("no-patch", "do not write the lines", ox.Short("s"), ox.Bind(&f.noPatch)).
		Bool("patch", "write the lines, as without an option", ox.Short("p"), ox.Bind(&f.patch)).
		String("unified", "write N lines around a change", ox.Spec("N"), ox.Short("U"), ox.Bind(&f.unified)).
		Bool("null", "end each name with a NUL", ox.Short("z"), ox.ShortOnly(), ox.Bind(&f.nul)).
		Bool("no-renames", "write a rename as two files", ox.Bind(&f.noRenames)).
		Bool("find-renames", "accepted: the applet looks for a rename between two commits", ox.Short("M"), ox.Bind(&f.renames)).
		Bool("no-abbrev", "with --raw, write all digits of an object", ox.Bind(&f.whole)).
		Bool("raw", "write the modes and the objects of each file", ox.Bind(&f.raw)).
		String("diff-filter", "show only added, changed, removed or renamed files, as in AMDR, and leave out a small letter", ox.Spec("LETTERS"), ox.Bind(&f.filter)).
		Bool("no-ext-diff", "accepted: the applet runs no program", ox.Bind(&f.noExt)).
		String("ignore-submodules", "accepted, and does nothing", ox.Spec("WHEN"), ox.NoArg(true, "all"), ox.OptionalValue("WHEN"), ox.Bind(&f.modules))
}

// writePairs writes the changes.
func (g *git) writePairs(r *repo, pairs []pair, f *diffFlags) error {
	end := "\n"
	name := func(p string) string { return g.quotePath(r, p) }
	if f.nul {
		end, name = "\x00", func(p string) string { return p }
	}
	context := 3
	if f.unified != "" {
		n, err := strconv.Atoi(f.unified)
		if err != nil || n < 0 {
			return usagef("the option --unified needs a number")
		}
		context = n
	}
	type count struct {
		name     string
		add, del int
		binary   bool
		// old and now are the sizes of a binary file
		old, now int64
	}
	var counts []count
	tracked := map[string]plumbing.Hash{}
	if f.raw {
		idx, err := r.Storer.Index()
		if err != nil {
			return err
		}
		for _, e := range idx.Entries {
			tracked[e.Name] = e.Hash
		}
	}
	for i := range pairs {
		if err := g.ctx.Err(); err != nil {
			return err
		}
		p := &pairs[i]
		switch {
		case f.nameOnly:
			fmt.Fprintf(g.out, "%s%s", name(p.name()), end)
			continue
		case f.nameStatus:
			sep := "\t"
			if f.nul {
				sep = "\x00"
			}
			if code := p.code(); p.moved() {
				like := 100
				if p.from.hash != p.to.hash {
					var err error
					if like, err = g.likeness(r, p); err != nil {
						return err
					}
				}
				fmt.Fprintf(g.out, "%s%03d%s%s%s%s%s", code, like, sep, name(p.from.name), sep, name(p.to.name), end)
			} else {
				fmt.Fprintf(g.out, "%s%s%s%s", code, sep, name(p.name()), end)
			}
			continue
		case f.raw:
			if err := g.writeRaw(r, p, tracked, f); err != nil {
				return err
			}
			continue
		case f.noPatch:
			continue
		case !f.stat && !f.shortstat && !f.numstat:
			if err := g.writePatch(r, p, context); err != nil {
				return err
			}
			continue
		}
		c := count{name: name(p.name())}
		if p.moved() {
			c.name = moved(p.from.name, p.to.name, name)
		}
		a, err := r.content(&p.from)
		var b []byte
		if err == nil {
			b, err = r.content(&p.to)
		}
		if err != nil && !errors.Is(err, errLarge) {
			return err
		}
		if err != nil || isBinary(a) || isBinary(b) {
			c.binary = true
			if c.old, err = r.sizeOf(&p.from); err != nil {
				return err
			}
			if c.now, err = r.sizeOf(&p.to); err != nil {
				return err
			}
		} else {
			for _, l := range compare(a, b) {
				switch l.op {
				case '+':
					c.add++
				case '-':
					c.del++
				}
			}
		}
		counts = append(counts, c)
	}
	if len(counts) == 0 {
		return nil
	}
	files, add, del, wide, most, digits := len(counts), 0, 0, 0, 0, 1
	for _, c := range counts {
		if c.binary {
			// the word Bin has the place of a number
			digits = 3
		}
		add, del = add+c.add, del+c.del
		wide, most = max(wide, len([]rune(c.name))), max(most, c.add+c.del)
	}
	digits = max(digits, len(strconv.Itoa(most)))
	// a line has 80 columns. A long name leaves at least 3/8 of them for the
	// number and the bar
	const columns, around = 80, 6
	room := most
	if wide+digits+around+room > columns {
		room = min(room, max(6, columns*3/8-digits-around))
		if left := columns - digits - around - room; wide > left {
			wide = left
		} else {
			room = columns - digits - around - wide
		}
	}
	for i, c := range counts {
		if f.stat {
			counts[i].name = cutName(c.name, wide)
		}
	}
	for _, c := range counts {
		switch {
		case f.numstat && c.binary:
			fmt.Fprintf(g.out, "-\t-\t%s\n", c.name)
		case f.numstat:
			fmt.Fprintf(g.out, "%d\t%d\t%s\n", c.add, c.del, c.name)
		case f.stat && c.binary:
			fmt.Fprintf(g.out, " %-*s | Bin", wide, c.name)
			if c.old != c.now {
				fmt.Fprintf(g.out, " %d -> %d bytes", c.old, c.now)
			}
			g.out.WriteString("\n")
		case f.stat:
			plus, minus := c.add, c.del
			if most > room {
				scale := func(n int) int {
					if n == 0 {
						return 0
					}
					return 1 + n*(room-1)/most
				}
				// the larger part gets what the smaller one leaves
				total := scale(plus + minus)
				if plus > 0 && minus > 0 {
					total = max(total, 2)
				}
				if plus < minus {
					plus = scale(plus)
					minus = total - plus
				} else {
					minus = scale(minus)
					plus = total - minus
				}
			}
			bar := strings.Repeat("+", plus) + strings.Repeat("-", minus)
			fmt.Fprintf(g.out, "%s\n", strings.TrimRight(fmt.Sprintf(" %-*s | %*d %s", wide, c.name, digits, c.add+c.del, bar), " "))
		}
	}
	if f.stat || f.shortstat {
		fmt.Fprintf(g.out, " %d %s changed", files, plural(files, "file"))
		if add > 0 || del == 0 {
			fmt.Fprintf(g.out, ", %d %s(+)", add, plural(add, "insertion"))
		}
		if del > 0 || add == 0 {
			fmt.Fprintf(g.out, ", %d %s(-)", del, plural(del, "deletion"))
		}
		g.out.WriteString("\n")
	}
	return nil
}

// cutName returns the end of a name that has more than wide runes.
func cutName(name string, wide int) string {
	r := []rune(name)
	if len(r) <= wide {
		return name
	}
	end := string(r[len(r)-max(0, wide-3):])
	if i := strings.IndexByte(end, '/'); i >= 0 {
		end = end[i:]
	}
	return "..." + end
}

// moved writes a rename, with the folders that both names have only once, as
// in "a/{b => c}/d". quote gives the form of a name that needs quotes, and
// such a name has the long form.
func moved(from, to string, quote func(string) string) string {
	if quote(from) != from || quote(to) != to {
		return quote(from) + " => " + quote(to)
	}
	start := 0
	for i := 0; i < min(len(from), len(to)) && from[i] == to[i]; i++ {
		if from[i] == '/' {
			start = i + 1
		}
	}
	end := 0
	// the "/" before the braces can also be the one after them
	least := max(0, start-1)
	for i := 1; len(from)-i >= least && len(to)-i >= least && from[len(from)-i] == to[len(to)-i]; i++ {
		if from[len(from)-i] == '/' {
			end = i
		}
	}
	if start == 0 && end == 0 {
		return from + " => " + to
	}
	return from[:start] + "{" + from[start:max(start, len(from)-end)] + " => " + to[start:max(start, len(to)-end)] + "}" + from[len(from)-end:]
}

// writePatch writes the change of one file as a patch.
func (g *git) writePatch(r *repo, p *pair, context int) error {
	if p.from.mode != 0 && p.to.mode != 0 && p.from.mode&0o170000 != p.to.mode&0o170000 {
		// a file that becomes a link goes, and the link comes
		if err := g.writePatch(r, &pair{from: p.from}, context); err != nil {
			return err
		}
		return g.writePatch(r, &pair{to: p.to}, context)
	}
	a, errA := r.content(&p.from)
	b, errB := r.content(&p.to)
	large := errors.Is(errA, errLarge) || errors.Is(errB, errLarge)
	if err := errors.Join(errA, errB); err != nil && !large {
		return err
	}
	from, to := p.from.name, p.to.name
	if from == "" {
		from = to
	}
	if to == "" {
		to = from
	}
	old, now := g.quotePath(r, "a/"+from), g.quotePath(r, "b/"+to)
	fmt.Fprintf(g.out, "diff --git %s %s\n", old, now)
	switch {
	case p.from.mode == 0:
		fmt.Fprintf(g.out, "new file mode %06o\n", uint32(p.to.mode))
	case p.to.mode == 0:
		fmt.Fprintf(g.out, "deleted file mode %06o\n", uint32(p.from.mode))
	case p.from.mode != p.to.mode:
		fmt.Fprintf(g.out, "old mode %06o\nnew mode %06o\n", uint32(p.from.mode), uint32(p.to.mode))
	}
	if from != to {
		like, err := g.likeness(r, p)
		if err != nil && !large {
			return err
		}
		what := "rename"
		if p.copied {
			what = "copy"
		}
		fmt.Fprintf(g.out, "similarity index %d%%\n%s from %s\n%s to %s\n", like, what, g.quotePath(r, from), what, g.quotePath(r, to))
	}
	if p.from.hash == p.to.hash {
		return nil
	}
	n := g.abbrev(r)
	short := func(s side) string {
		switch {
		case s.mode == 0:
			return strings.Repeat("0", n)
		case s.data != nil:
			return s.hash.String()[:min(n, s.hash.Size()*2)]
		}
		return r.short(s.hash, n)
	}
	fmt.Fprintf(g.out, "index %s..%s", short(p.from), short(p.to))
	if p.from.mode == p.to.mode {
		fmt.Fprintf(g.out, " %06o", uint32(p.from.mode))
	}
	g.out.WriteString("\n")
	if p.from.mode == 0 {
		old = "/dev/null"
	}
	if p.to.mode == 0 {
		now = "/dev/null"
	}
	if large || isBinary(a) || isBinary(b) {
		fmt.Fprintf(g.out, "Binary files %s and %s differ\n", old, now)
		return nil
	}
	lines := compare(a, b)
	if len(lines) == 0 {
		return nil
	}
	// a name with a space ends in a tab, so that patch finds its end
	tab := func(s string) string {
		if strings.Contains(s, " ") && !strings.HasPrefix(s, `"`) {
			return s + "\t"
		}
		return s
	}
	fmt.Fprintf(g.out, "--- %s\n+++ %s\n", tab(old), tab(now))
	writeHunks(g.out, lines, context)
	return nil
}

// writeHunks writes the lines that changed, with context lines around them.
func writeHunks(w io.Writer, lines []line, context int) {
	oldAt, newAt := 0, 0
	fn := ""
	for i := 0; i < len(lines); {
		// next is the next line that changed
		next := i
		for next < len(lines) && lines[next].op == ' ' {
			next++
		}
		if next == len(lines) {
			return
		}
		start := max(i, next-context)
		for ; i < start; i++ {
			if isFunc(lines[i].text) {
				fn = lines[i].text
			}
			oldAt++
			newAt++
		}
		// the hunk ends where more than two contexts stay the same
		end, same := next, 0
		for j := next; j < len(lines) && same <= 2*context; j++ {
			if lines[j].op == ' ' {
				same++
				continue
			}
			end, same = j+1, 0
		}
		end = min(len(lines), end+context)
		olds, news := 0, 0
		for _, l := range lines[start:end] {
			if l.op != '+' {
				olds++
			}
			if l.op != '-' {
				news++
			}
		}
		fmt.Fprintf(w, "@@ -%s +%s @@", span(oldAt, olds), span(newAt, news))
		if fn != "" {
			f := strings.TrimRight(fn, " \t\r\n")
			fmt.Fprintf(w, " %s", strings.ToValidUTF8(f[:min(len(f), 80)], ""))
		}
		fmt.Fprintln(w)
		for ; i < end; i++ {
			l := lines[i]
			fmt.Fprintf(w, "%c%s", l.op, l.text)
			if !strings.HasSuffix(l.text, "\n") {
				fmt.Fprint(w, "\n\\ No newline at end of file\n")
			}
			if l.op != '+' {
				oldAt++
				if isFunc(l.text) {
					fn = l.text
				}
			}
			if l.op != '-' {
				newAt++
			}
		}
	}
}

// span returns the place of a hunk: its first line and its length.
func span(before, n int) string {
	switch n {
	case 0:
		return strconv.Itoa(before) + ",0"
	case 1:
		return strconv.Itoa(before + 1)
	}
	return strconv.Itoa(before+1) + "," + strconv.Itoa(n)
}

// isFunc reports whether a line can name a function, so that the head of a
// hunk shows it.
func isFunc(s string) bool {
	return s != "" && (s[0] >= 'a' && s[0] <= 'z' || s[0] >= 'A' && s[0] <= 'Z' || s[0] == '_' || s[0] == '$')
}

// diff is the command diff.
func (g *git) diff(args []string) error {
	var f diffFlags
	var cached, exit, quiet, noIndex bool
	ops, after, dashes, err := g.options("diff", "show what changed", "[REVISION [REVISION]] [-- FILE...]", args, f.add(ox.Flags()).
		Bool("cached", "compare the next commit, and not the files", ox.Aliases("staged"), ox.Bind(&cached)).
		Bool("exit-code", "end with the status 1 when something changed", ox.Bind(&exit)).
		Bool("quiet", "write nothing, and end with the status 1 when something changed", ox.Short("q"), ox.Bind(&quiet)).
		String("color", "accepted: the applet writes no colors", ox.Spec("WHEN"), ox.NoArg(true, "always"), ox.OptionalValue("WHEN"), ox.Bind(&f.color)).
		Bool("no-color", "accepted, and does nothing", ox.Bind(&f.noColor)).
		Bool("no-index", "not supported", ox.Bind(&noIndex)))
	if err != nil {
		return err
	}
	if noIndex {
		return fatalf("git of hail compares files of a repository only. Use diff")
	}
	r, err := g.open()
	if err != nil {
		return err
	}
	defer func() { _ = r.Close() }()
	var revs []*object.Commit
	paths := after
	for i, op := range ops {
		if a, b, ok := strings.Cut(op, "..."); ok {
			ca, cb, err := r.both(a, b)
			if err != nil {
				return err
			}
			if cut, _ := r.Storer.Shallow(); len(cut) > 0 {
				return fatalf("a shallow repository does not show where two branches start: %s", op)
			}
			base, err := ca.MergeBase(cb)
			if err != nil {
				return err
			}
			if len(base) == 0 {
				return fatalf("%s: no merge base", op)
			}
			revs = append(revs, base[0], cb)
			continue
		}
		if a, b, ok := strings.Cut(op, ".."); ok && !strings.HasPrefix(op, "../") && op != ".." {
			ca, cb, err := r.both(a, b)
			if err != nil {
				return err
			}
			revs = append(revs, ca, cb)
			continue
		}
		c, err := r.commitOf(op)
		if err == nil {
			revs = append(revs, c)
			continue
		}
		if !dashes && r.work != nil {
			if _, serr := g.specs(r, ops[i:]); serr == nil && (g.exists(op) || strings.ContainsAny(op, "*?[")) {
				paths = ops[i:]
				break
			}
		}
		return err
	}
	list, err := g.specs(r, paths)
	if err != nil {
		return err
	}
	var pairs []pair
	switch {
	case len(revs) > 2 || cached && len(revs) > 1:
		return usagef("too many revisions")
	case len(revs) == 2:
		var a, b *object.Tree
		if a, err = revs[0].Tree(); err != nil {
			return err
		}
		if b, err = revs[1].Tree(); err != nil {
			return err
		}
		pairs, err = g.treePairs(a, b)
		pairs = keep(pairs, list)
	case r.tree == nil:
		return fatalf("this operation must be run in a work tree")
	case cached:
		var t *object.Tree
		if len(revs) == 0 {
			if c, herr := r.commitOf("HEAD"); herr == nil {
				revs = append(revs, c)
			}
		}
		if len(revs) == 1 {
			if t, err = revs[0].Tree(); err != nil {
				return err
			}
		}
		pairs, err = g.indexPairs(r, t, list)
	case len(revs) == 1:
		t, terr := revs[0].Tree()
		if terr != nil {
			return terr
		}
		pairs, err = g.workPairs(r, t, list)
	default:
		pairs, err = g.workPairs(r, nil, list)
	}
	if err != nil {
		return err
	}
	if pairs, err = g.choose(r, pairs, &f); err != nil {
		return err
	}
	if f.raw && !f.whole {
		f.digits = g.abbrev(r)
	}
	if !quiet {
		if err := g.writePairs(r, pairs, &f); err != nil {
			return err
		}
	}
	return changed(pairs, quiet || exit)
}

// both returns the commits of the two ends of a range. An empty end is HEAD.
func (r *repo) both(a, b string) (ca, cb *object.Commit, err error) {
	if a == "" {
		a = "HEAD"
	}
	if b == "" {
		b = "HEAD"
	}
	if ca, err = r.commitOf(a); err == nil {
		cb, err = r.commitOf(b)
	}
	return ca, cb, err
}

// show is the command show.
func (g *git) show(args []string) error {
	var sf styleFlags
	var df diffFlags
	var quiet bool
	ops, after, _, err := g.options("show", "show a commit, a tag, a tree or a file", "[OBJECT]... [-- FILE...]", args, df.add(sf.add(ox.Flags())).
		Bool("quiet", "do not write the lines", ox.Short("q"), ox.Bind(&quiet)))
	if err != nil {
		return err
	}
	df.noPatch = df.noPatch || quiet
	r, err := g.open()
	if err != nil {
		return err
	}
	defer func() { _ = r.Close() }()
	s, err := g.style(r, &sf)
	if err != nil {
		return err
	}
	list, err := g.specs(r, after)
	if err != nil {
		return err
	}
	if len(ops) == 0 {
		ops = []string{"HEAD"}
	}
	for i, op := range ops {
		if i > 0 && !strings.Contains(op, ":") {
			g.out.WriteString("\n")
		}
		if err := g.showOne(r, op, s, &df, list); err != nil {
			return err
		}
	}
	return nil
}

// showOne writes the object that the text rev names.
func (g *git) showOne(r *repo, rev string, s *style, f *diffFlags, list specs) error {
	if base, p, ok := strings.Cut(rev, ":"); ok {
		return g.showFile(r, rev, base, p)
	}
	h, err := r.resolve(rev)
	if err != nil {
		return err
	}
	for range 16 {
		o, err := r.Object(plumbing.AnyObject, h)
		if errors.Is(err, plumbing.ErrObjectNotFound) {
			return fatalf("bad object %s", rev)
		}
		if err != nil {
			return err
		}
		switch o := o.(type) {
		case *object.Tag:
			when, err := g.showDate(o.Tagger.When, s.date)
			if err != nil {
				return err
			}
			fmt.Fprintf(g.out, "tag %s\n", o.Name)
			if o.Tagger.Name != "" || o.Tagger.Email != "" {
				fmt.Fprintf(g.out, "Tagger: %s\nDate:   %s\n", person(o.Tagger), when)
			}
			fmt.Fprintf(g.out, "\n%s\n\n", strings.TrimRight(o.Message, "\n"))
			h = o.Target
			continue
		case *object.Tree:
			fmt.Fprintf(g.out, "tree %s\n\n", rev)
			return g.listTree(r, o)
		case *object.Blob:
			return r.copyBlob(g.out, o.Hash)
		case *object.Commit:
			return g.showCommit(r, o, s, f, list)
		}
	}
	return fatalf("too many tags before the commit")
}

// listTree writes the names in the tree t.
func (g *git) listTree(r *repo, t *object.Tree) error {
	for _, e := range t.Entries {
		name := g.quotePath(r, e.Name)
		if e.Mode == filemode.Dir {
			name += "/"
		}
		fmt.Fprintln(g.out, name)
	}
	return nil
}

// showFile writes the file p of the commit base, or of the index when base
// is "".
func (g *git) showFile(r *repo, rev, base, p string) error {
	if rest, ok := strings.CutPrefix(p, "./"); ok {
		p = r.prefix + rest
	}
	p = strings.TrimSuffix(p, "/")
	if base == "" {
		idx, err := r.Storer.Index()
		if err != nil {
			return err
		}
		e, err := idx.Entry(p)
		if err != nil {
			return fatalf("path '%s' does not exist in the index", p)
		}
		return r.copyBlob(g.out, e.Hash)
	}
	c, err := r.commitOf(base)
	if err != nil {
		return err
	}
	t, err := c.Tree()
	if err != nil {
		return err
	}
	if p != "" {
		e, err := t.FindEntry(p)
		if err != nil {
			return fatalf("path '%s' does not exist in '%s'", p, base)
		}
		if e.Mode != filemode.Dir {
			return r.copyBlob(g.out, e.Hash)
		}
		if t, err = r.TreeObject(e.Hash); err != nil {
			return err
		}
	}
	fmt.Fprintf(g.out, "tree %s\n\n", rev)
	return g.listTree(r, t)
}

// parentTree returns the files before the commit c, or nil for the first
// commit.
func (r *repo) parentTree(c *object.Commit) (*object.Tree, error) {
	cut, err := r.Storer.Shallow()
	if err != nil || len(c.ParentHashes) == 0 || slices.Contains(cut, c.Hash) {
		return nil, err
	}
	p, err := r.CommitObject(c.ParentHashes[0])
	if err != nil {
		return nil, err
	}
	return p.Tree()
}

// commitPairs returns what the commit c changed after its first parent.
func (g *git) commitPairs(r *repo, c *object.Commit) ([]pair, error) {
	old, err := r.parentTree(c)
	if err != nil {
		return nil, err
	}
	now, err := c.Tree()
	if err != nil {
		return nil, err
	}
	return g.treePairs(old, now)
}

// showCommit writes the commit c and what it changed. A merge has no list
// of changes, because Git shows only what a person changed in the merge.
func (g *git) showCommit(r *repo, c *object.Commit, s *style, f *diffFlags, list specs) error {
	if err := g.writeCommit(r, c, s); err != nil {
		return err
	}
	if s.name == "oneline" || s.name == "" && s.format != "" && s.last {
		g.out.WriteString("\n")
	}
	if f.noPatch || len(c.ParentHashes) > 1 {
		return nil
	}
	pairs, err := g.commitPairs(r, c)
	if err != nil {
		return err
	}
	if f.raw && !f.whole {
		f.digits = s.digits
	}
	if pairs, err = g.choose(r, keep(pairs, list), f); err != nil || len(pairs) == 0 {
		return err
	}
	if s.name != "oneline" {
		g.out.WriteString("\n")
	}
	return g.writePairs(r, pairs, f)
}
