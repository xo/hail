//go:build !tinygo && !js && !wasip1

package git

import (
	"cmp"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/go-git/go-git/v6/config"
	"github.com/go-git/go-git/v6/plumbing"
	"github.com/xo/ox"
)

// refRow is one reference of for-each-ref.
type refRow struct {
	name string
	hash plumbing.Hash
	// target is the reference that a symbolic one names, or "".
	target string
	// label stands for the name of a HEAD that is on no branch, or is "".
	label string
	// object is the object of the reference, and inner the one that a tag
	// leads to. Each is nil until a field asks for it.
	object, inner *rawObject
}

// rawObject is what the fields of for-each-ref read of an object.
type rawObject struct {
	hash plumbing.Hash
	kind plumbing.ObjectType
	size int64
	// head holds the first line of each name before the message of a commit
	// or a tag.
	head    map[string]string
	parents []string
	message string
}

// refLister is one run of for-each-ref.
type refLister struct {
	g *git
	r *repo
	// digits is how many digits a short name has.
	digits int
	// branch is the reference that HEAD names, or "".
	branch string
	cfg    *config.Config
	cut    map[plumbing.Hash]bool
	// suffixes holds the setting versionsort.suffix.
	suffixes []string
}

// field is a field of a format or a key of --sort, as in %(*authordate:iso).
type field struct {
	// deref is true for "*", the object that a tag leads to.
	deref     bool
	name, arg string
	// reverse and version are for a key of --sort.
	reverse, version bool
}

// forEachRef is the command for-each-ref. go-git has none, and the maintainer
// accepted this one (D124). go build looks for the tags before a commit with
// it.
func (g *git) forEachRef(args []string) error {
	q := &refQuery{}
	ops, after, _, err := g.options("for-each-ref", "print a line for each reference, in a format", "[PATTERN]...", withCommit(args), q.add(ox.Flags().
		String("format", "write each reference as FORMAT says, as in %(refname:short)", ox.Spec("FORMAT"), ox.Default("%(objectname) %(objecttype)\t%(refname)"), ox.Bind(&q.format)).
		String("count", "stop after N references", ox.Spec("N"), ox.Bind(&q.limit)).
		Bool("shell", "write each field as a word of a shell", ox.Short("s"), ox.Bind(&q.shell)).
		Array("exclude", "leave out the references that match PATTERN", ox.Spec("PATTERN"), ox.Bind(&q.omit)), "references"))
	if err != nil {
		return err
	}
	if err := q.parse(g); err != nil {
		return err
	}
	r, err := g.open()
	if err != nil {
		return err
	}
	defer func() { _ = r.Close() }()
	l, err := g.newLister(r)
	if err != nil {
		return err
	}
	rows, err := l.rows(append(ops, after...), q.omit)
	if err != nil {
		return err
	}
	if rows, err = q.choose(l, rows); err != nil {
		return err
	}
	for _, row := range rows {
		if err := g.ctx.Err(); err != nil {
			return err
		}
		text, err := q.text(l, row)
		if err != nil {
			return err
		}
		if _, err := g.out.WriteString(text + "\n"); err != nil {
			return err
		}
	}
	return nil
}

// withCommit joins each option that takes a commit with the argument after
// it. Without an argument, the commit is HEAD.
func withCommit(args []string) []string {
	out := make([]string, 0, len(args))
	for i := 0; i < len(args); i++ {
		switch a := args[i]; a {
		case "--", "--end-of-options":
			return append(out, args[i:]...)
		case "--merged", "--no-merged", "--contains", "--no-contains", "--points-at":
			rev := "HEAD"
			if i++; i < len(args) {
				rev = args[i]
			}
			out = append(out, a+"="+rev)
		case "--format", "--sort", "--count", "--exclude":
			// the next argument is the value, also when it looks like one
			// of the options above
			out = append(out, args[i:min(i+2, len(args))]...)
			i++
		default:
			out = append(out, a)
		}
	}
	return out
}

// parseField reads the name of a field, as in "refname:short".
func (g *git) parseField(s string) (field, error) {
	f := field{}
	rest, deref := strings.CutPrefix(s, "*")
	f.deref = deref
	f.name, f.arg, _ = strings.Cut(rest, ":")
	number := func(names ...string) bool {
		name, n, ok := strings.Cut(f.arg, "=")
		_, err := strconv.Atoi(n)
		return ok && err == nil && slices.Contains(names, name)
	}
	ok := f.arg == ""
	switch f.name {
	case "refname", "symref":
		ok = ok || f.arg == "short" || number("lstrip", "strip", "rstrip")
	case "upstream":
		ok = ok || number("lstrip", "strip", "rstrip")
		switch f.arg {
		case "short", "track", "track,nobracket", "nobracket,track", "trackshort", "remotename", "remoteref":
			ok = true
		}
	case "objectname", "tree", "parent":
		ok = ok || f.arg == "short" || number("short") && !strings.Contains(f.arg, "=-") && f.arg != "short=0"
	case "objecttype", "objectsize", "HEAD", "type", "object", "tag", "numparent", "body",
		"author", "authorname", "committer", "committername", "tagger", "taggername", "creator":
	case "authoremail", "committeremail", "taggeremail":
		ok = ok || f.arg == "trim" || f.arg == "localpart"
	case "authordate", "committerdate", "taggerdate", "creatordate":
		if _, err := g.showDate(time.Unix(0, 0), f.arg); err != nil {
			return f, err
		}
		ok = true
	case "subject":
	case "contents":
		ok = ok || f.arg == "subject" || f.arg == "body" || f.arg == "signature" || f.arg == "size"
	case "color":
		// the applet writes no colors
		ok = true
	default:
		return f, fatalf("git of hail has no field '%%(%s)'", s)
	}
	if !ok {
		return f, fatalf("git of hail has no field '%%(%s)' with '%s'", f.name, f.arg)
	}
	return f, nil
}

// start reads what the fields need of the repository.
func (l *refLister) start() error {
	if head, err := l.r.Reference(plumbing.HEAD, false); err == nil && head.Type() == plumbing.SymbolicReference {
		l.branch = head.Target().String()
	}
	var err error
	if l.cfg, err = l.r.Config(); err != nil {
		return err
	}
	cut, err := l.r.Storer.Shallow()
	for _, h := range cut {
		l.cut[h] = true
	}
	return err
}

// rows returns the references that match a pattern, in the order of their
// names.
func (l *refLister) rows(patterns, exclude []string) ([]*refRow, error) {
	iter, err := l.r.References()
	if err != nil {
		return nil, err
	}
	matches := func(list []string, name string) bool {
		return slices.ContainsFunc(list, func(p string) bool { return refMatch(p, name) })
	}
	var rows []*refRow
	err = iter.ForEach(func(ref *plumbing.Reference) error {
		name := ref.Name().String()
		if !strings.HasPrefix(name, "refs/") || len(patterns) > 0 && !matches(patterns, name) || matches(exclude, name) {
			return nil
		}
		row := &refRow{name: name, hash: ref.Hash()}
		if ref.Type() == plumbing.SymbolicReference {
			end, err := l.r.Reference(ref.Name(), true)
			if err != nil {
				// it names a branch that does not exist
				return nil
			}
			row.hash, row.target = end.Hash(), end.Name().String()
		}
		rows = append(rows, row)
		return nil
	})
	slices.SortFunc(rows, func(a, b *refRow) int { return strings.Compare(a.name, b.name) })
	return rows, err
}

// refMatch reports whether the pattern p matches the reference name: as the
// whole name, as the folders before it, or as a glob where a * matches no
// slash and a ** matches each folder.
func refMatch(p, name string) bool {
	if rest, ok := strings.CutPrefix(name, p); ok && p != "" && (rest == "" || rest[0] == '/' || strings.HasSuffix(p, "/")) {
		return true
	}
	return globParts(strings.Split(p, "/"), strings.Split(name, "/"))
}

// globParts matches the parts of a path with the parts of a pattern. It goes
// through the pairs once, so a pattern with many ** takes no longer.
func globParts(pat, name []string) bool {
	// at[i] is true when the pattern so far matches name[:i]
	at := make([]bool, len(name)+1)
	at[0] = true
	for n, p := range pat {
		next := make([]bool, len(name)+1)
		for i := range at {
			switch {
			case p == "**":
				next[i] = at[i] && n < len(pat)-1 || i > 0 && (next[i-1] || at[i-1])
			case i > 0 && at[i-1]:
				next[i] = glob(p, name[i-1])
			}
		}
		at = next
	}
	return at[len(name)]
}

// pointingAt returns the rows whose reference names one of the objects revs,
// itself or through a tag.
func (l *refLister) pointingAt(rows []*refRow, revs []string) ([]*refRow, error) {
	if len(revs) == 0 {
		return rows, nil
	}
	want := map[plumbing.Hash]bool{}
	for _, rev := range revs {
		h, err := l.r.objectOf(rev)
		if err != nil {
			return nil, usagef("malformed object name '%s'", rev)
		}
		want[h] = true
	}
	var out []*refRow
	for _, row := range rows {
		h := row.hash
		for range 16 {
			if want[h] {
				out = append(out, row)
				break
			}
			if kind, err := l.r.typeOf(h); err != nil || kind != plumbing.TagObject {
				break
			}
			t, err := l.r.TagObject(h)
			if err != nil {
				return nil, err
			}
			h = t.Target
		}
	}
	return out, nil
}

// related returns the rows whose commits have the relation that the options
// ask for. A reference to another object than a commit has none.
func (l *refLister) related(rows []*refRow, merged, notMerged, contains, notContains []string) ([]*refRow, error) {
	if len(merged)+len(notMerged)+len(contains)+len(notContains) == 0 {
		return rows, nil
	}
	// a revision that names nothing has another status in Git for merged, and
	// one that names no commit does not
	commits := func(revs []string, status int) ([]plumbing.Hash, error) {
		var list []plumbing.Hash
		var s *stop
		for _, rev := range revs {
			h, err := l.r.resolve(rev)
			if errors.As(err, &s) {
				return nil, &stop{status, s.msg}
			}
			if err != nil {
				return nil, err
			}
			c, err := l.r.peel(h)
			if errors.As(err, &s) || errors.Is(err, plumbing.ErrObjectNotFound) {
				return nil, usagef("%s names no commit", rev)
			}
			if err != nil {
				return nil, err
			}
			list = append(list, c.Hash)
		}
		return list, nil
	}
	var from [4][]plumbing.Hash
	for i, revs := range [][]string{merged, notMerged, contains, notContains} {
		status := statusFatal
		if i > 1 {
			status = statusUsage
		}
		var err error
		if from[i], err = commits(revs, status); err != nil {
			return nil, err
		}
	}
	tips := map[*refRow]plumbing.Hash{}
	var with []*refRow
	for _, row := range rows {
		h, err := l.r.follow(row.hash, "", row.name)
		if err != nil {
			return nil, err
		}
		kind, err := l.r.typeOf(h)
		if errors.Is(err, plumbing.ErrObjectNotFound) {
			return nil, fatalf("missing object %s for %s", h, row.name)
		}
		if err != nil {
			return nil, err
		}
		if kind == plumbing.CommitObject {
			tips[row], with = h, append(with, row)
		}
	}
	keep := func(ok func(plumbing.Hash) (bool, error)) error {
		var out []*refRow
		for _, row := range with {
			yes, err := ok(tips[row])
			if err != nil {
				return err
			}
			if yes {
				out = append(out, row)
			}
		}
		with = out
		return nil
	}
	for i, list := range from[:2] {
		if len(list) == 0 {
			continue
		}
		left := map[plumbing.Hash]bool{}
		for _, row := range with {
			left[tips[row]] = true
		}
		seen, err := l.reach(list, left)
		if err != nil {
			return nil, err
		}
		if err := keep(func(h plumbing.Hash) (bool, error) { return seen[h] == (i == 0), nil }); err != nil {
			return nil, err
		}
	}
	for i, list := range from[2:] {
		if len(list) == 0 {
			continue
		}
		has := map[plumbing.Hash]bool{}
		for _, h := range list {
			has[h] = true
		}
		if err := keep(func(h plumbing.Hash) (bool, error) {
			yes, err := l.contains(h, has)
			return yes == (i == 0), err
		}); err != nil {
			return nil, err
		}
	}
	return with, nil
}

// reach returns the commits of want that the commits from have as ancestors,
// or that they are. It stops when it has all.
func (l *refLister) reach(from []plumbing.Hash, want map[plumbing.Hash]bool) (map[plumbing.Hash]bool, error) {
	w, err := l.g.newWalk(l.r, from, nil)
	if err != nil {
		return nil, err
	}
	found := map[plumbing.Hash]bool{}
	for len(found) < len(want) {
		c, err := w.next()
		if err != nil {
			return nil, err
		}
		if c == nil {
			break
		}
		if want[c.Hash] {
			found[c.Hash] = true
		}
	}
	return found, nil
}

// contains reports whether the commit h is one of the commits that has holds
// as true, or has one as an ancestor. It notes in has what it learns, so that
// it looks at each commit once for all references.
func (l *refLister) contains(h plumbing.Hash, has map[plumbing.Hash]bool) (bool, error) {
	type step struct {
		hash    plumbing.Hash
		parents []plumbing.Hash
	}
	if yes, ok := has[h]; ok {
		return yes, nil
	}
	open := func(h plumbing.Hash) (step, error) {
		c, err := l.r.CommitObject(h)
		if errors.Is(err, plumbing.ErrObjectNotFound) {
			return step{}, fatalf("the repository does not have the commit %s", h)
		}
		if err != nil || l.cut[h] {
			return step{hash: h}, err
		}
		return step{h, slices.Clone(c.ParentHashes)}, nil
	}
	first, err := open(h)
	if err != nil {
		return false, err
	}
	for stack := []step{first}; len(stack) > 0; {
		if err := l.g.ctx.Err(); err != nil {
			return false, err
		}
		top := &stack[len(stack)-1]
		if len(top.parents) == 0 {
			// no parent has one
			has[top.hash] = false
			stack = stack[:len(stack)-1]
			continue
		}
		p := top.parents[0]
		top.parents = top.parents[1:]
		yes, known := has[p]
		switch {
		case yes:
			// each commit on the way to p has it too
			for _, s := range stack {
				has[s.hash] = true
			}
			return true, nil
		case known:
			continue
		}
		s, err := open(p)
		if err != nil {
			return false, err
		}
		stack = append(stack, s)
	}
	return false, nil
}

// sort sorts the rows. The last key counts first, and the name of the
// reference comes after every key.
func (l *refLister) sort(rows []*refRow, keys []field) error {
	type cell struct {
		text string
		num  int64
	}
	cells := map[*refRow][]cell{}
	for _, row := range rows {
		for _, k := range keys {
			text, num, err := l.value(row, k)
			if err != nil {
				return err
			}
			cells[row] = append(cells[row], cell{text, num})
		}
	}
	slices.SortStableFunc(rows, func(a, b *refRow) int {
		// a HEAD that is on no branch comes first
		if a.label != b.label {
			return strings.Compare(b.label, a.label)
		}
		for i, k := range slices.Backward(keys) {
			x, y := cells[a][i], cells[b][i]
			c := 0
			switch {
			case k.version:
				c = l.compareVersions(x.text, y.text)
			case k.isNumber():
				c = cmp.Compare(x.num, y.num)
			default:
				c = strings.Compare(x.text, y.text)
			}
			if c != 0 && k.reverse {
				c = -c
			}
			if c != 0 {
				return c
			}
		}
		return strings.Compare(a.name, b.name)
	})
	return nil
}

// compareVersions compares two versions. A suffix of the setting
// versionsort.suffix that starts where the names are not the same, or
// before that and reaches it, puts a name before the one without it.
func (l *refLister) compareVersions(a, b string) int {
	i := 0
	for i < min(len(a), len(b)) && a[i] == b[i] {
		i++
	}
	none := len(l.suffixes)
	x, y := l.suffixAt(a, i), l.suffixAt(b, i)
	if x == none && y == none || x == y {
		return compareVersions(a, b)
	}
	return cmp.Compare(x, y)
}

// suffixAt returns the number of the suffix of the setting that is in s at
// the place i, or how many there are. The one that starts first counts, and
// then the longest.
func (l *refLister) suffixAt(s string, i int) int {
	best, start, size := len(l.suffixes), len(s)+1, 0
	for n, suffix := range l.suffixes {
		for from := max(0, i-len(suffix)); from <= i && from <= len(s); from++ {
			if !strings.HasPrefix(s[from:], suffix) {
				continue
			}
			if from < start || from == start && len(suffix) > size {
				best, start, size = n, from, len(suffix)
			}
			break
		}
	}
	return best
}

// isNumber reports whether the field sorts as a number. A date with a form
// sorts as a text.
func (f field) isNumber() bool {
	return f.name == "objectsize" || f.name == "numparent" || f.name == "contents" && f.arg == "size" ||
		strings.HasSuffix(f.name, "date") && f.arg == ""
}

// compareVersions compares two names so that v1.9 comes before v1.10, as
// strverscmp of glibc does by its manual. A run of digits that starts with a
// zero is the part of a number after its point, so 1.01 comes before 1.1.
func compareVersions(a, b string) int {
	at := func(s string, i int) int {
		if i < len(s) {
			return int(s[i])
		}
		return 0
	}
	digit := func(c int) bool { return c >= '0' && c <= '9' }
	i := 0
	for i < len(a) && i < len(b) && a[i] == b[i] {
		i++
	}
	x, y := at(a, i), at(b, i)
	if x == y {
		return 0
	}
	start := i
	for start > 0 && digit(int(a[start-1])) {
		start--
	}
	run := a[start:i]
	switch {
	case !digit(x) && !digit(y) || run == "" && !(digit(x) && digit(y)):
		// no number is here
	case run == "" && (x == '0' || y == '0'):
	case run != "" && strings.Trim(run, "0") == "":
		// after zeros only, the longer run is the smaller number
		if !digit(x) {
			return 1
		}
		if !digit(y) {
			return -1
		}
	case run != "" && run[0] == '0':
	default:
		// the longer number is the larger one
		n, m := i, i
		for digit(at(a, n)) {
			n++
		}
		for digit(at(b, m)) {
			m++
		}
		if n != m {
			return cmp.Compare(n, m)
		}
	}
	return cmp.Compare(x, y)
}

// load reads the object h of the reference row.
func (l *refLister) load(row *refRow, h plumbing.Hash) (*rawObject, error) {
	o := &rawObject{hash: h}
	var err error
	if o.kind, err = l.r.typeOf(h); err == nil {
		o.size, err = l.r.Storer.EncodedObjectSize(h)
	}
	if errors.Is(err, plumbing.ErrObjectNotFound) {
		return nil, fatalf("missing object %s for %s", h, row.name)
	}
	if err != nil || o.kind != plumbing.CommitObject && o.kind != plumbing.TagObject {
		return o, err
	}
	if o.size > largeObject {
		return nil, fatalf("the object %s of %s is too large", h, row.name)
	}
	var b strings.Builder
	if err := l.r.copyObject(&b, h); err != nil {
		return nil, err
	}
	head, msg, _ := strings.Cut(b.String(), "\n\n")
	o.head, o.message = map[string]string{}, strings.TrimLeft(msg, "\n")
	for line := range strings.SplitSeq(head, "\n") {
		name, value, _ := strings.Cut(line, " ")
		if name == "parent" {
			o.parents = append(o.parents, value)
		}
		if _, ok := o.head[name]; !ok && name != "" {
			o.head[name] = value
		}
	}
	if l.cut[h] {
		o.parents = nil
	}
	return o, nil
}

// value returns the text of the field f for the reference row, and its
// number when the field sorts as one.
func (l *refLister) value(row *refRow, f field) (text string, num int64, err error) {
	switch f.name {
	case "refname":
		if row.label != "" {
			return row.label, 0, nil
		}
		text = l.refForm(row.name, f.arg)
		if f.deref {
			text += "^{}"
		}
		return text, 0, nil
	case "symref":
		return l.refForm(row.target, f.arg), 0, nil
	case "upstream":
		text, err = l.upstream(row, f.arg)
		return text, 0, err
	case "HEAD":
		if row.label != "" || row.name == l.branch {
			return "*", 0, nil
		}
		return " ", 0, nil
	case "color":
		return "", 0, nil
	case "objectname":
		if !f.deref {
			return l.hashForm(row.hash.String(), f.arg), 0, nil
		}
	}
	if row.object == nil {
		if row.object, err = l.load(row, row.hash); err != nil {
			return "", 0, err
		}
	}
	o := row.object
	if f.deref {
		if o.kind != plumbing.TagObject {
			return "", 0, nil
		}
		if row.inner == nil {
			h, err := l.r.follow(row.hash, "", row.name)
			if err != nil {
				return "", 0, err
			}
			if row.inner, err = l.load(row, h); err != nil {
				return "", 0, err
			}
		}
		o = row.inner
	}
	return l.fact(o, f)
}

// fact returns the text and the number of a field of the object o.
func (l *refLister) fact(o *rawObject, f field) (text string, num int64, err error) {
	switch f.name {
	case "objectname":
		return l.hashForm(o.hash.String(), f.arg), 0, nil
	case "objecttype":
		return o.kind.String(), 0, nil
	case "objectsize":
		return strconv.FormatInt(o.size, 10), o.size, nil
	}
	isTag := o.kind == plumbing.TagObject
	if !isTag && o.kind != plumbing.CommitObject {
		return "", 0, nil
	}
	body, sig := cutSignature(o.message)
	switch f.name {
	case "tree":
		if !isTag {
			return l.hashForm(o.head["tree"], f.arg), 0, nil
		}
	case "parent":
		list := make([]string, len(o.parents))
		for i, p := range o.parents {
			list[i] = l.hashForm(p, f.arg)
		}
		return strings.Join(list, " "), 0, nil
	case "numparent":
		if !isTag {
			n := len(o.parents)
			return strconv.Itoa(n), int64(n), nil
		}
	case "object", "type", "tag":
		if isTag {
			return o.head[f.name], 0, nil
		}
	case "subject":
		text, _ = refMessage(body)
		return text, 0, nil
	case "body":
		_, text = refMessage(body)
		return text + sig, 0, nil
	case "contents":
		switch f.arg {
		case "":
			return o.message, 0, nil
		case "size":
			n := len(o.message)
			return strconv.Itoa(n), int64(n), nil
		case "signature":
			return sig, 0, nil
		}
		subject, rest := refMessage(body)
		if f.arg == "subject" {
			return subject, 0, nil
		}
		return rest, 0, nil
	}
	for _, who := range []string{"author", "committer", "tagger", "creator"} {
		part, ok := strings.CutPrefix(f.name, who)
		if !ok {
			continue
		}
		if who == "creator" {
			if who = "committer"; isTag {
				who = "tagger"
			}
		}
		return l.person(o.head[who], part, f.arg)
	}
	return "", 0, nil
}

// person returns a part of the line of a person: "" for all of it, or name,
// email or date.
func (l *refLister) person(line, part, arg string) (text string, num int64, err error) {
	name, rest, ok := strings.Cut(line, "<")
	mail, _, ok2 := strings.Cut(rest, ">")
	if part == "" || !ok || !ok2 {
		if part != "" {
			line = ""
		}
		return line, 0, nil
	}
	switch part {
	case "name":
		return strings.TrimSuffix(name, " "), 0, nil
	case "email":
		switch arg {
		case "trim":
			return mail, 0, nil
		case "localpart":
			user, _, _ := strings.Cut(mail, "@")
			return user, 0, nil
		}
		return "<" + mail + ">", 0, nil
	}
	secs, zone, _ := strings.Cut(strings.TrimSpace(line[strings.LastIndexByte(line, '>')+1:]), " ")
	n, err := strconv.ParseInt(secs, 10, 64)
	if err != nil {
		return "", 0, nil
	}
	at := time.Unix(n, 0).UTC()
	if z, err := time.Parse("-0700", zone); err == nil {
		_, off := z.Zone()
		at = at.In(time.FixedZone("", off))
	}
	text, err = l.g.showDate(at, arg)
	return text, n, err
}

// refMessage returns the first paragraph of a message on one line, and the
// text after it.
func refMessage(msg string) (subject, body string) {
	head, body, _ := strings.Cut(msg, "\n\n")
	return strings.ReplaceAll(strings.TrimRight(head, "\n"), "\n", " "), strings.TrimLeft(body, "\n")
}

// cutSignature returns the message before the signature at its end, and the
// signature.
func cutSignature(msg string) (text, sig string) {
	for at := 0; at < len(msg); {
		for _, start := range []string{"-----BEGIN PGP SIGNATURE-----", "-----BEGIN PGP MESSAGE-----", "-----BEGIN SSH SIGNATURE-----", "-----BEGIN SIGNED MESSAGE-----"} {
			if strings.HasPrefix(msg[at:], start) {
				return msg[:at], msg[at:]
			}
		}
		n := strings.IndexByte(msg[at:], '\n')
		if n < 0 {
			break
		}
		at += n + 1
	}
	return msg, ""
}

// hashForm returns the name h of an object in the form arg: "", short or
// short=N.
func (l *refLister) hashForm(h, arg string) string {
	if arg == "" || !plumbing.IsHash(h) {
		return h
	}
	n := l.digits
	if _, s, ok := strings.Cut(arg, "="); ok {
		n, _ = strconv.Atoi(s)
	}
	return l.r.short(plumbing.NewHash(h), max(4, n))
}

// refForm returns the name of a reference in the form arg: "", short,
// lstrip=N or rstrip=N.
func (l *refLister) refForm(name, arg string) string {
	if name == "" || arg == "" {
		return name
	}
	if arg == "short" {
		return l.r.shortName(name)
	}
	how, s, _ := strings.Cut(arg, "=")
	n, _ := strconv.Atoi(s)
	parts := strings.Split(name, "/")
	if n < 0 {
		// a negative number is how many parts stay
		n = max(0, len(parts)+n)
	}
	n = min(n, len(parts))
	if how == "rstrip" {
		return strings.Join(parts[:len(parts)-n], "/")
	}
	return strings.Join(parts[n:], "/")
}

// upstream returns a fact of the branch that the branch row follows, or "".
func (l *refLister) upstream(row *refRow, arg string) (string, error) {
	name, ok := strings.CutPrefix(row.name, "refs/heads/")
	b := l.cfg.Branches[name]
	if !ok || b == nil || b.Merge == "" || b.Remote == "" {
		return "", nil
	}
	up := b.Merge
	if b.Remote != "." {
		up = ""
		if rc := l.cfg.Remotes[b.Remote]; rc != nil {
			for _, spec := range rc.Fetch {
				if spec.Match(b.Merge) && !strings.HasPrefix(spec.String(), "^") {
					up = spec.Dst(b.Merge)
					break
				}
			}
		}
	}
	if up == "" {
		return "", nil
	}
	switch arg {
	case "remotename":
		return b.Remote, nil
	case "remoteref":
		return b.Merge.String(), nil
	case "track", "track,nobracket", "nobracket,track", "trackshort":
	default:
		return l.refForm(up.String(), arg), nil
	}
	short := arg == "trackshort"
	ref, err := l.r.Reference(up, true)
	if err != nil {
		text := "gone"
		switch {
		case short:
			text = ""
		case arg == "track":
			text = "[gone]"
		}
		return text, nil
	}
	ahead, behind, err := l.g.distance(l.r, name, ref)
	if err != nil {
		return "", err
	}
	if short {
		switch {
		case ahead > 0 && behind > 0:
			return "<>", nil
		case ahead > 0:
			return ">", nil
		case behind > 0:
			return "<", nil
		}
		return "=", nil
	}
	var list []string
	if ahead > 0 {
		list = append(list, fmt.Sprintf("ahead %d", ahead))
	}
	if behind > 0 {
		list = append(list, fmt.Sprintf("behind %d", behind))
	}
	text := strings.Join(list, ", ")
	if text != "" && arg == "track" {
		text = "[" + text + "]"
	}
	return text, nil
}

// refRules are the places where Git looks for a short name, in their order.
var refRules = []string{"%s", "refs/%s", "refs/tags/%s", "refs/heads/%s", "refs/remotes/%s", "refs/remotes/%s/HEAD"}

// shortName returns the shortest name for the reference full that names no
// other one.
func (r *repo) shortName(full string) string {
	for i, rule := range slices.Backward(refRules[1:]) {
		before, after, _ := strings.Cut(rule, "%s")
		rest, ok := strings.CutPrefix(full, before)
		if !ok {
			continue
		}
		if rest, ok = strings.CutSuffix(rest, after); !ok || rest == "" {
			continue
		}
		other := false
		for j, o := range refRules {
			if j == i+1 {
				continue
			}
			if _, err := r.Reference(plumbing.ReferenceName(fmt.Sprintf(o, rest)), false); err == nil {
				other = true
				break
			}
		}
		if !other {
			return rest
		}
	}
	return full
}

// symbolicRef is the command symbolic-ref. go-git has none, and the
// maintainer accepted this one (D124).
func (g *git) symbolicRef(args []string) error {
	var quiet, short, del bool
	var reason string
	var hasReason bool
	ops, after, _, err := g.options("symbolic-ref", "print or set the branch that HEAD names", "NAME [REFERENCE]", args, ox.Flags().
		Bool("quiet", "write no error when NAME is not symbolic", ox.Short("q"), ox.Bind(&quiet)).
		Bool("short", "write a short name, such as main", ox.Bind(&short)).
		Bool("delete", "delete NAME", ox.Short("d"), ox.Bind(&del)).
		String("message", "accepted, and does nothing: the applet writes no log of a reference", ox.Spec("TEXT"), ox.Short("m"), ox.ShortOnly(), ox.BindSet(&reason, &hasReason)))
	if err != nil {
		return err
	}
	ops = append(ops, after...)
	switch {
	case len(ops) == 0 || len(ops) > 2 || del && len(ops) == 2:
		return usagef("wrong number of arguments. symbolic-ref takes NAME, or NAME and REFERENCE")
	case hasReason && reason == "":
		return fatalf("Refusing to perform update with empty message")
	}
	r, err := g.open()
	if err != nil {
		return err
	}
	defer func() { _ = r.Close() }()
	name := plumbing.ReferenceName(ops[0])
	if len(ops) == 2 {
		return r.setSymbolic(name, plumbing.ReferenceName(ops[1]))
	}
	ref, err := r.Reference(name, false)
	if err != nil || ref.Type() != plumbing.SymbolicReference {
		switch {
		case del:
			return fatalf("Cannot delete %s, not a symbolic ref", name)
		case quiet:
			return &stop{status: 1}
		}
		return fatalf("ref %s is not a symbolic ref", name)
	}
	if del {
		if name == plumbing.HEAD {
			return fatalf("deleting '%s' is not allowed", name)
		}
		return r.Storer.RemoveReference(name)
	}
	target := ref.Target()
	// a symbolic reference can name another one, so the count has a bound
	for range 5 {
		next, err := r.Reference(target, false)
		if err != nil || next.Type() != plumbing.SymbolicReference {
			break
		}
		target = next.Target()
	}
	if short {
		fmt.Fprintln(g.out, r.shortName(target.String()))
	} else {
		fmt.Fprintln(g.out, target)
	}
	return nil
}

// setSymbolic makes the reference name a symbolic one that names target.
func (r *repo) setSymbolic(name, target plumbing.ReferenceName) error {
	switch {
	case name == plumbing.HEAD && !strings.HasPrefix(target.String(), "refs/"):
		return fatalf("Refusing to point HEAD outside of refs/")
	case !validName(target.String()):
		return fatalf("Refusing to set '%s' to invalid ref '%s'", name, target)
	case strings.HasPrefix(name.String(), "refs/") && !validName(name.String()),
		!strings.HasPrefix(name.String(), "refs/") && name != plumbing.HEAD &&
			(!strings.HasSuffix(name.String(), "_HEAD") || strings.Trim(name.String(), "ABCDEFGHIJKLMNOPQRSTUVWXYZ_") != ""):
		return errorf("refusing to update ref with bad name '%s'", name)
	}
	if err := r.freeName(name); err != nil {
		return err
	}
	return r.Storer.SetReference(plumbing.NewSymbolicReference(name, target))
}

// freeName returns an error when the reference name cannot be made. A name
// cannot be a folder of another one, and a packed reference has no file that
// would stop it.
func (r *repo) freeName(name plumbing.ReferenceName) error {
	now, err := r.refsNow()
	if err != nil {
		return err
	}
	for other := range now {
		if strings.HasPrefix(other, name.String()+"/") || strings.HasPrefix(name.String(), other+"/") {
			return errorf("cannot lock ref '%s': '%s' exists", name, other)
		}
	}
	return nil
}
