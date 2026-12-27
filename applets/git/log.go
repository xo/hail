//go:build !tinygo && !js && !wasip1

package git

import (
	"container/heap"
	"errors"
	"fmt"
	"io"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/go-git/go-git/v6/plumbing"
	"github.com/go-git/go-git/v6/plumbing/filemode"
	"github.com/go-git/go-git/v6/plumbing/object"
	"github.com/xo/ox"

	"github.com/xo/hail/applets/internal/date"
)

// walk goes over the commits that some commits have as ancestors, the
// newest first. It stops at the boundary of a shallow repository, which the
// walk of go-git does not know.
type walk struct {
	g     *git
	r     *repo
	queue commitQueue
	// seen holds the commits that were in the queue, or that the walk
	// leaves out.
	seen map[plumbing.Hash]bool
	// cut holds the commits whose parents a shallow repository does not
	// have.
	cut map[plumbing.Hash]bool
	// hitCut is true after the walk came to one of them.
	hitCut bool
	// firstParent makes the walk follow only the first parent.
	firstParent bool
	// stay is true when the walk does not go to the parents.
	stay bool
	// paths limits the walk to the commits that change them.
	paths specs
}

// commitQueue holds commits in the order of their dates.
type commitQueue []queued

type queued struct {
	*object.Commit
	n int
}

func (q commitQueue) Len() int { return len(q) }
func (q commitQueue) Less(i, j int) bool {
	a, b := q[i].Committer.When, q[j].Committer.When
	if a.Equal(b) {
		return q[i].n < q[j].n
	}
	return a.After(b)
}
func (q commitQueue) Swap(i, j int) { q[i], q[j] = q[j], q[i] }
func (q *commitQueue) Push(x any)   { *q = append(*q, x.(queued)) }
func (q *commitQueue) Pop() any {
	old := *q
	x := old[len(old)-1]
	*q = old[:len(old)-1]
	return x
}

// newWalk starts a walk at the commits from, without the commits not and
// their ancestors.
func (g *git) newWalk(r *repo, from, not []plumbing.Hash) (*walk, error) {
	cut, err := r.Storer.Shallow()
	if err != nil {
		return nil, err
	}
	w := &walk{g: g, r: r, seen: map[plumbing.Hash]bool{}, cut: map[plumbing.Hash]bool{}}
	for _, h := range cut {
		w.cut[h] = true
	}
	if len(not) > 0 {
		for _, h := range not {
			if err := w.push(h); err != nil {
				return nil, err
			}
		}
		for {
			c, err := w.next()
			if err != nil {
				return nil, err
			}
			if c == nil {
				break
			}
		}
		w.hitCut = false
	}
	for _, h := range from {
		if err := w.push(h); err != nil {
			return nil, err
		}
	}
	return w, nil
}

// push puts the commit h in the queue, once.
func (w *walk) push(h plumbing.Hash) error {
	if w.seen[h] {
		return nil
	}
	w.seen[h] = true
	c, err := w.r.peel(h)
	if errors.Is(err, plumbing.ErrObjectNotFound) {
		return fatalf("the repository does not have the commit %s", h)
	}
	if err != nil {
		return err
	}
	if c.Hash != h {
		// h is a tag
		if w.seen[c.Hash] {
			return nil
		}
		w.seen[c.Hash] = true
	}
	heap.Push(&w.queue, queued{c, len(w.seen)})
	return nil
}

// parents returns the parents of c that the repository has.
func (w *walk) parents(c *object.Commit) []plumbing.Hash {
	if w.stay {
		return nil
	}
	if w.cut[c.Hash] {
		w.hitCut = w.hitCut || len(c.ParentHashes) > 0
		return nil
	}
	if w.firstParent && len(c.ParentHashes) > 1 {
		return c.ParentHashes[:1]
	}
	return c.ParentHashes
}

// next returns the next commit, or nil at the end.
func (w *walk) next() (*object.Commit, error) {
	for w.queue.Len() > 0 {
		if err := w.g.ctx.Err(); err != nil {
			return nil, err
		}
		c := heap.Pop(&w.queue).(queued).Commit
		parents := w.parents(c)
		show := true
		if len(w.paths) > 0 {
			var err error
			if show, parents, err = w.changes(c, parents); err != nil {
				return nil, err
			}
		}
		for _, p := range parents {
			if err := w.push(p); err != nil {
				return nil, err
			}
		}
		if show {
			return c, nil
		}
	}
	return nil, nil
}

// changes reports whether the commit c changes one of the paths. When a
// parent has the same files, the walk follows only that parent, as Git does.
func (w *walk) changes(c *object.Commit, parents []plumbing.Hash) (bool, []plumbing.Hash, error) {
	mine, err := w.stateOf(c)
	if err != nil {
		return false, nil, err
	}
	if len(parents) == 0 {
		return strings.Trim(mine, "-\n") != "", nil, nil
	}
	for _, h := range parents {
		p, err := w.r.CommitObject(h)
		if err != nil {
			return false, nil, err
		}
		theirs, err := w.stateOf(p)
		if err != nil {
			return false, nil, err
		}
		if theirs == mine {
			return false, []plumbing.Hash{h}, nil
		}
	}
	return true, parents, nil
}

// stateOf returns the objects of the paths in the commit c.
func (w *walk) stateOf(c *object.Commit) (string, error) {
	t, err := c.Tree()
	if err != nil {
		return "", err
	}
	var b strings.Builder
	if !w.paths.plain() {
		// a pattern can name files in every folder
		tw := object.NewTreeWalker(t, true, nil)
		defer tw.Close()
		for {
			name, e, err := tw.Next()
			if err == io.EOF {
				return b.String(), nil
			}
			if err != nil {
				return "", err
			}
			if e.Mode != filemode.Dir && w.paths.match(name) {
				fmt.Fprintf(&b, "%o %s %s\n", uint32(e.Mode), e.Hash, name)
			}
		}
	}
	for i := range w.paths {
		p := w.paths[i].path
		if p == "" {
			b.WriteString(t.Hash.String() + "\n")
			continue
		}
		if e, err := t.FindEntry(p); err == nil {
			fmt.Fprintf(&b, "%o %s\n", uint32(e.Mode), e.Hash)
			continue
		}
		b.WriteString("-\n")
	}
	return b.String(), nil
}

// isAncestor reports whether the commit old is the commit of or one of its
// ancestors. cut is true when a shallow repository ended the search.
func (r *repo) isAncestor(old, of plumbing.Hash) (yes, cut bool, err error) {
	w, err := r.g.newWalk(r, []plumbing.Hash{of}, nil)
	if err != nil {
		return false, false, err
	}
	for {
		c, err := w.next()
		if err != nil || c == nil {
			return false, w.hitCut, err
		}
		if c.Hash == old {
			return true, false, nil
		}
	}
}

// subject returns the first paragraph of the message on one line.
func subject(msg string) string {
	first, _ := splitMessage(msg)
	return first
}

// splitMessage returns the first paragraph of the message on one line, and
// the rest.
func splitMessage(msg string) (subject, body string) {
	msg = strings.TrimLeft(msg, "\n")
	var lines []string
	for len(msg) > 0 {
		line, rest, _ := strings.Cut(msg, "\n")
		msg = rest
		if strings.TrimSpace(line) == "" {
			break
		}
		lines = append(lines, strings.TrimRight(line, " \t\r"))
	}
	return strings.Join(lines, " "), strings.TrimLeft(msg, "\n")
}

// showDate returns the time t in the form of --date.
func (g *git) showDate(t time.Time, form string) (string, error) {
	// "-local" after the name of a form asks for the zone of the user
	name, more, hasMore := strings.Cut(form, ":")
	if form == "local" {
		return t.In(g.inv.Zone()).Format("Mon Jan 2 15:04:05 2006"), nil
	}
	if base, ok := strings.CutSuffix(name, "-local"); ok {
		t, form = t.In(g.inv.Zone()), base
		if hasMore {
			form += ":" + more
		}
	}
	switch form {
	case "", "default", "normal":
		return t.Format("Mon Jan 2 15:04:05 2006 -0700"), nil
	case "iso", "iso8601":
		return t.Format("2006-01-02 15:04:05 -0700"), nil
	case "iso-strict", "iso8601-strict":
		return t.Format(time.RFC3339), nil
	case "short":
		return t.Format(time.DateOnly), nil
	case "rfc", "rfc2822":
		return t.Format("Mon, 2 Jan 2006 15:04:05 -0700"), nil
	case "unix":
		return strconv.FormatInt(t.Unix(), 10), nil
	case "raw":
		return strconv.FormatInt(t.Unix(), 10) + t.Format(" -0700"), nil
	}
	if f, ok := strings.CutPrefix(form, "format:"); ok {
		s, err := date.String(t, f)
		if err != nil {
			return "", fatalf("cannot read the date format '%s'", f)
		}
		return s, nil
	}
	return "", fatalf("git of hail has no date format '%s'", form)
}

// style is how a command writes a commit.
type style struct {
	// name is the name of a form, such as medium, or "" for a format.
	name, format string
	// last is true when a newline ends each commit, and false when one is
	// between two commits.
	last         bool
	date         string
	abbrevCommit bool
	digits       int
	names        map[plumbing.Hash][]string
	// decorate shows the names of a commit after its hash.
	decorate bool
	// from names the parent that a merge is compared with.
	from string
	// people is the mailmap, or nil before a format needs it.
	people *mailmap
}

// styleFlags are the options of a style.
type styleFlags struct {
	oneline, abbrevCommit, noAbbrev, noDecorate, noSig, noColor bool
	format, pretty, date, decorate, abbrev, color               string
}

func (f *styleFlags) add(flags *ox.FlagSet) *ox.FlagSet {
	return flags.
		Bool("oneline", "write one line for each commit", ox.Bind(&f.oneline)).
		String("format", "write each commit as FORMAT says", ox.Spec("FORMAT"), ox.Bind(&f.format)).
		String("pretty", "write each commit as FORMAT says", ox.Spec("FORMAT"), ox.NoArg(true, "medium"), ox.OptionalValue("FORMAT"), ox.Bind(&f.pretty)).
		String("date", "write each date as FORMAT says: iso, iso-strict, short, rfc, unix, raw, local or format:FORMAT", ox.Spec("FORMAT"), ox.Bind(&f.date)).
		Bool("abbrev-commit", "write the short name of each commit", ox.Bind(&f.abbrevCommit)).
		Bool("no-abbrev-commit", "write the whole name of each commit", ox.Bind(&f.noAbbrev)).
		String("abbrev", "write at least N digits of a short name", ox.Spec("N"), ox.NoArg(true, ""), ox.OptionalValue("N"), ox.Bind(&f.abbrev)).
		String("decorate", "show the names of each commit: short, no, or auto, which is no for a script", ox.Spec("WHEN"), ox.NoArg(true, "short"), ox.OptionalValue("WHEN"), ox.Bind(&f.decorate)).
		Bool("no-decorate", "accepted, and does nothing", ox.Bind(&f.noDecorate)).
		Bool("no-show-signature", "accepted, and does nothing", ox.Bind(&f.noSig)).
		String("color", "accepted: the applet writes no colors", ox.Spec("WHEN"), ox.NoArg(true, "always"), ox.OptionalValue("WHEN"), ox.Bind(&f.color)).
		Bool("no-color", "accepted, and does nothing", ox.Bind(&f.noColor))
}

// style returns the style of the options.
func (g *git) style(r *repo, f *styleFlags) (*style, error) {
	s := &style{name: "medium", date: f.date, last: true, abbrevCommit: f.abbrevCommit, digits: g.abbrev(r)}
	if s.date == "" {
		s.date, _ = g.lookup(r, "log.date")
	}
	if f.abbrev != "" {
		n, err := strconv.Atoi(f.abbrev)
		if err != nil {
			return nil, fatalf("'%s' is not a number of digits", f.abbrev)
		}
		s.digits = max(4, n)
	}
	p := f.pretty
	if f.format != "" {
		p = f.format
	}
	if f.oneline {
		p, s.abbrevCommit = "oneline", true
	}
	if p == "" {
		p, _ = g.lookup(r, "format.pretty")
	}
	if f.noAbbrev {
		s.abbrevCommit = false
	}
	switch f.decorate {
	case "short", "1", "true", "yes", "on":
		s.decorate = !f.noDecorate
	case "", "auto", "no", "0", "false", "off":
	default:
		return nil, fatalf("git of hail has no --decorate=%s", f.decorate)
	}
	if s.decorate {
		var err error
		if s.names, err = r.names(); err != nil {
			return nil, err
		}
	}
	switch p {
	case "":
	case "oneline", "short", "medium", "full", "fuller", "raw":
		s.name = p
	default:
		s.name = ""
		switch {
		case strings.HasPrefix(p, "format:"):
			s.format, s.last = p[len("format:"):], false
		case strings.HasPrefix(p, "tformat:"):
			s.format = p[len("tformat:"):]
		case strings.Contains(p, "%"):
			s.format = p
		default:
			return nil, fatalf("invalid --pretty format: %s", p)
		}
		if strings.Contains(s.format, "%d") || strings.Contains(s.format, "%D") {
			var err error
			if s.names, err = r.names(); err != nil {
				return nil, err
			}
		}
	}
	return s, nil
}

// names returns the names of each commit as %D writes them.
func (r *repo) names() (map[plumbing.Hash][]string, error) {
	now, err := r.refsNow()
	if err != nil {
		return nil, err
	}
	m := map[plumbing.Hash][]string{}
	head, err := r.Reference(plumbing.HEAD, false)
	if err != nil {
		return nil, err
	}
	branch := ""
	if head.Type() == plumbing.SymbolicReference {
		branch = head.Target().String()
		if h, ok := now[branch]; ok {
			m[h] = append(m[h], "HEAD -> "+head.Target().Short())
		}
	} else {
		m[head.Hash()] = append(m[head.Hash()], "HEAD")
	}
	cfg, err := r.Config()
	if err != nil {
		return nil, err
	}
	for remote := range cfg.Remotes {
		name := plumbing.NewRemoteHEADReferenceName(remote)
		if ref, err := r.Reference(name, true); err == nil {
			now[name.String()] = ref.Hash()
		}
	}
	// Git lists the references from the last to the first
	names := sortedKeys(now)
	slices.Reverse(names)
	for _, name := range names {
		if name == branch {
			continue
		}
		c, err := r.peel(now[name])
		if err != nil {
			continue
		}
		short := plumbing.ReferenceName(name).Short()
		if strings.HasPrefix(name, "refs/tags/") {
			short = "tag: " + short
		} else if rest, ok := strings.CutPrefix(name, "refs/remotes/"); ok {
			short = rest
		}
		m[c.Hash] = append(m[c.Hash], short)
	}
	return m, nil
}

// person returns a name and an address as a line shows them.
func person(s object.Signature) string { return s.Name + " <" + s.Email + ">" }

// writeCommit writes the commit c in the style s, without a newline at the
// end for a format.
func (g *git) writeCommit(r *repo, c *object.Commit, s *style) error {
	name := c.Hash.String()
	if s.abbrevCommit {
		name = r.short(c.Hash, s.digits)
	}
	name += s.from
	if s.decorate && len(s.names[c.Hash]) > 0 {
		name += " (" + strings.Join(s.names[c.Hash], ", ") + ")"
	}
	switch s.name {
	case "":
		text, err := g.expand(r, c, s)
		if err != nil {
			return err
		}
		_, err = g.out.WriteString(text)
		return err
	case "oneline":
		_, err := fmt.Fprintf(g.out, "%s %s", name, subject(c.Message))
		return err
	}
	fmt.Fprintf(g.out, "commit %s\n", name)
	if s.name == "raw" {
		return g.writeRawCommit(r, c)
	}
	if len(c.ParentHashes) > 1 {
		g.out.WriteString("Merge:")
		for _, p := range c.ParentHashes {
			g.out.WriteString(" " + r.short(p, s.digits))
		}
		g.out.WriteString("\n")
	}
	when, err := g.showDate(c.Author.When, s.date)
	if err != nil {
		return err
	}
	committed, err := g.showDate(c.Committer.When, s.date)
	if err != nil {
		return err
	}
	switch s.name {
	case "short":
		fmt.Fprintf(g.out, "Author: %s\n", person(c.Author))
	case "medium":
		fmt.Fprintf(g.out, "Author: %s\nDate:   %s\n", person(c.Author), when)
	case "full":
		fmt.Fprintf(g.out, "Author: %s\nCommit: %s\n", person(c.Author), person(c.Committer))
	case "fuller":
		fmt.Fprintf(g.out, "Author:     %s\nAuthorDate: %s\nCommit:     %s\nCommitDate: %s\n", person(c.Author), when, person(c.Committer), committed)
	}
	g.out.WriteString("\n")
	msg := strings.TrimRight(c.Message, "\n")
	if s.name == "short" {
		msg = subject(c.Message)
	}
	g.writeMessage(msg)
	return nil
}

// writeMessage writes a message with four spaces before each line.
func (g *git) writeMessage(msg string) {
	for line := range strings.SplitSeq(msg, "\n") {
		g.out.WriteString("    " + strings.TrimRight(line, "\r") + "\n")
	}
}

// writeRawCommit writes the lines of the commit c as the repository holds
// them, and then its message.
func (g *git) writeRawCommit(r *repo, c *object.Commit) error {
	o, err := r.Storer.EncodedObject(plumbing.CommitObject, c.Hash)
	if err != nil {
		return err
	}
	f, err := o.Reader()
	if err != nil {
		return err
	}
	b, err := io.ReadAll(io.LimitReader(f, maxConfig))
	if err := errors.Join(err, f.Close()); err != nil {
		return err
	}
	head, _, _ := strings.Cut(string(b), "\n\n")
	g.out.WriteString(strings.TrimRight(head, "\n") + "\n\n")
	g.writeMessage(strings.TrimRight(c.Message, "\n"))
	return nil
}

// color matches a color of a format, which the applet leaves out.
var color = regexp.MustCompile(`^(C\([^)]*\)|Cred|Cgreen|Cblue|Creset)`)

// expand returns the format of s for the commit c.
func (g *git) expand(r *repo, c *object.Commit, s *style) (string, error) {
	var b strings.Builder
	f := s.format
	for {
		i := strings.IndexByte(f, '%')
		if i < 0 || i == len(f)-1 {
			b.WriteString(f)
			return b.String(), nil
		}
		b.WriteString(f[:i])
		f = f[i+1:]
		if m := color.FindString(f); m != "" {
			f = f[len(m):]
			continue
		}
		if f[0] == 'x' && len(f) >= 3 {
			n, err := strconv.ParseUint(f[1:3], 16, 8)
			if err != nil {
				return "", fatalf("cannot read '%%%s' in the format", f[:3])
			}
			b.WriteByte(byte(n))
			f = f[3:]
			continue
		}
		n := 1
		if strings.IndexByte("acg", f[0]) >= 0 && len(f) > 1 {
			n = 2
		}
		if rest, ok := strings.CutPrefix(f, "(describe"); ok {
			opts, after, ok := strings.Cut(rest, ")")
			if !ok {
				return "", fatalf("cannot read '%%%s' in the format", f)
			}
			text, err := g.describeField(r, c, opts)
			if err != nil {
				return "", err
			}
			b.WriteString(text)
			f = after
			continue
		}
		text, err := g.field(r, c, s, f[:n])
		if err != nil {
			return "", err
		}
		b.WriteString(text)
		f = f[n:]
	}
}

// field returns the value of the field name of a format.
func (g *git) field(r *repo, c *object.Commit, s *style, name string) (string, error) {
	parents := func(short bool) string {
		var list []string
		for _, p := range c.ParentHashes {
			if short {
				list = append(list, r.short(p, s.digits))
			} else {
				list = append(list, p.String())
			}
		}
		return strings.Join(list, " ")
	}
	head, body := splitMessage(c.Message)
	switch name {
	case "%":
		return "%", nil
	case "n":
		return "\n", nil
	case "H":
		return c.Hash.String(), nil
	case "h":
		return r.short(c.Hash, s.digits), nil
	case "T":
		return c.TreeHash.String(), nil
	case "t":
		return r.short(c.TreeHash, s.digits), nil
	case "P":
		return parents(false), nil
	case "p":
		return parents(true), nil
	case "s":
		return head, nil
	case "b":
		return body, nil
	case "B":
		return c.Message, nil
	case "D":
		return strings.Join(s.names[c.Hash], ", "), nil
	case "d":
		if len(s.names[c.Hash]) == 0 {
			return "", nil
		}
		return " (" + strings.Join(s.names[c.Hash], ", ") + ")", nil
	}
	switch name {
	case "gD", "gd", "gs", "gn", "ge", "gN", "gE":
		// these are for a walk over the log of the references
		return "", nil
	}
	if len(name) == 2 && name[0] != 'g' {
		who := c.Author
		if name[0] == 'c' {
			who = c.Committer
		}
		form := ""
		switch name[1] {
		case 'N', 'E', 'L':
			if s.people == nil {
				var err error
				if s.people, err = g.mailmap(r); err != nil {
					return "", err
				}
			}
			switch w := s.people.of(who); name[1] {
			case 'N':
				return w.name, nil
			case 'E':
				return w.mail, nil
			default:
				user, _, _ := strings.Cut(w.mail, "@")
				return user, nil
			}
		case 'n':
			return who.Name, nil
		case 'e':
			return who.Email, nil
		case 'l':
			user, _, _ := strings.Cut(who.Email, "@")
			return user, nil
		case 'd':
			form = s.date
		case 'D':
			form = "rfc"
		case 'i':
			form = "iso"
		case 'I':
			form = "iso-strict"
		case 's':
			form = "short"
		case 't':
			form = "unix"
		default:
			return "", fatalf("git of hail has no '%%%s' in a format", name)
		}
		return g.showDate(who.When, form)
	}
	return "", fatalf("git of hail has no '%%%s' in a format", name)
}

// number matches an option such as -5.
var number = regexp.MustCompile(`^-[0-9]+$`)

// countArgs changes each option -N before "--" to -nN.
func countArgs(args []string) []string {
	out := make([]string, 0, len(args))
	for i, a := range args {
		if a == "--" || a == "--end-of-options" {
			return append(out, args[i:]...)
		}
		if number.MatchString(a) {
			a = "-n" + a[1:]
		}
		out = append(out, a)
	}
	return out
}

// walkFlags are the options that choose commits.
type walkFlags struct {
	// noShort is true for shortlog, where -n is not --max-count.
	noShort                       bool
	max, skip, least, most        string
	tagsOf, branchesOf, remotesOf string
	noWalk                        bool
	firstParent, noMerges, merges bool
	all, rev, order               bool
	// explicit is true for a command that does not start at HEAD by itself.
	explicit bool
	// want leaves out a commit after the walk came to it.
	want func(*walk, *object.Commit) (bool, error)
}

func (f *walkFlags) some() bool { return f.tagsOf != "" || f.branchesOf != "" || f.remotesOf != "" }

// starts reports whether the walk starts at the reference name.
func (f *walkFlags) starts(name string) bool {
	if f.all {
		return true
	}
	for _, k := range []struct{ folder, pattern string }{{"refs/tags/", f.tagsOf}, {"refs/heads/", f.branchesOf}, {"refs/remotes/", f.remotesOf}} {
		if rest, ok := strings.CutPrefix(name, k.folder); ok && k.pattern != "" {
			return glob(k.pattern, rest) || strings.HasPrefix(rest, strings.TrimSuffix(k.pattern, "/")+"/")
		}
	}
	return false
}

// walkArgs reads --not, which turns the revisions after it around.
func walkArgs(args []string) []string {
	out := make([]string, 0, len(args))
	not := false
	for i, a := range args {
		switch {
		case a == "--":
			return append(out, args[i:]...)
		case a == "--not":
			not = !not
			continue
		case not && !strings.HasPrefix(a, "-"):
			if rest, ok := strings.CutPrefix(a, "^"); ok {
				a = rest
			} else {
				a = "^" + a
			}
		}
		out = append(out, a)
	}
	return out
}

func (f *walkFlags) add(flags *ox.FlagSet) *ox.FlagSet {
	most := []ox.FlagOption{ox.Spec("N"), ox.Bind(&f.max)}
	if !f.noShort {
		most = append(most, ox.Short("n"))
	}
	return flags.
		String("max-count", "stop after N commits", most...).
		String("skip", "leave out the first N commits", ox.Spec("N"), ox.Bind(&f.skip)).
		Bool("first-parent", "follow only the first parent of a merge", ox.Bind(&f.firstParent)).
		Bool("no-merges", "leave out the merges", ox.Bind(&f.noMerges)).
		Bool("merges", "list only the merges", ox.Bind(&f.merges)).
		Bool("all", "start at every reference", ox.Bind(&f.all)).
		String("tags", "start at the tags that match PATTERN, or at every tag", ox.Spec("PATTERN"), ox.NoArg(true, "*"), ox.OptionalValue("PATTERN"), ox.Bind(&f.tagsOf)).
		String("branches", "start at the branches that match PATTERN, or at every branch", ox.Spec("PATTERN"), ox.NoArg(true, "*"), ox.OptionalValue("PATTERN"), ox.Bind(&f.branchesOf)).
		String("remotes", "start at the remote branches that match PATTERN, or at every one", ox.Spec("PATTERN"), ox.NoArg(true, "*"), ox.OptionalValue("PATTERN"), ox.Bind(&f.remotesOf)).
		String("min-parents", "leave out the commits with fewer than N parents", ox.Spec("N"), ox.Bind(&f.least)).
		String("max-parents", "leave out the commits with more than N parents", ox.Spec("N"), ox.Bind(&f.most)).
		Bool("no-walk", "use only the commits of the command line, and not those before them", ox.Bind(&f.noWalk)).
		Bool("date-order", "accepted, and does nothing", ox.Bind(&f.order)).
		Bool("reverse", "write the oldest commit first", ox.Bind(&f.rev))
}

// count reads a number of an option, or returns def for "".
func count(s, what string, def int) (int, error) {
	if s == "" {
		return def, nil
	}
	n, err := strconv.Atoi(s)
	if err != nil {
		return 0, fatalf("'%s': not an integer in the option %s", s, what)
	}
	if n < 0 {
		return def, nil
	}
	return n, nil
}

// commits calls each for the commits that the revisions and the paths of a
// command line choose. Without -- a word that is no revision is a path.
func (g *git) commits(r *repo, f *walkFlags, ops, after []string, dashes bool, each func(*object.Commit) error) error {
	limit, err := count(f.max, "-n", -1)
	if err != nil {
		return err
	}
	skip, err := count(f.skip, "--skip", 0)
	if err != nil {
		return err
	}
	least, err := count(f.least, "--min-parents", 0)
	if err != nil {
		return err
	}
	most, err := count(f.most, "--max-parents", math.MaxInt)
	if err != nil {
		return err
	}
	var from, not []plumbing.Hash
	paths := after
	for i, op := range ops {
		a, b, isRange := strings.Cut(op, "..")
		switch {
		case strings.HasPrefix(b, ".") && isRange:
			ca, cb, err := r.both(a, b[1:])
			if err != nil {
				return err
			}
			bases, err := g.common(r, ca.Hash, []plumbing.Hash{cb.Hash})
			if err != nil {
				return err
			}
			for _, c := range bases {
				not = append(not, c.Hash)
			}
			from = append(from, ca.Hash, cb.Hash)
			continue
		case isRange:
			if a == "" {
				a = "HEAD"
			}
			if b == "" {
				b = "HEAD"
			}
			ca, err := r.commitOf(a)
			if err != nil {
				return err
			}
			cb, err := r.commitOf(b)
			if err != nil {
				return err
			}
			not, from = append(not, ca.Hash), append(from, cb.Hash)
			continue
		case strings.HasPrefix(op, "^"):
			c, err := r.commitOf(op[1:])
			if err != nil {
				return err
			}
			not = append(not, c.Hash)
			continue
		}
		c, err := r.commitOf(op)
		if err != nil {
			if !dashes && r.work != nil {
				if list, serr := g.specs(r, ops[i:i+1]); serr == nil && len(list) == 1 {
					if _, lerr := r.work.Lstat(list[0].path); lerr == nil {
						paths = ops[i:]
						break
					}
				}
			}
			return err
		}
		from = append(from, c.Hash)
	}
	if f.all || f.some() {
		now, err := r.refsNow()
		if err != nil {
			return err
		}
		for _, name := range sortedKeys(now) {
			if !f.starts(name) {
				continue
			}
			if c, err := r.peel(now[name]); err == nil {
				from = append(from, c.Hash)
			}
		}
	}
	if len(from) == 0 && (len(not) == 0 || !f.explicit) {
		if f.some() || f.all {
			// there is no such reference
			return nil
		}
		head, err := r.Head()
		if errors.Is(err, plumbing.ErrReferenceNotFound) {
			return fatalf("your current branch does not have any commits yet")
		}
		if err != nil {
			return err
		}
		from = append(from, head.Hash())
	}
	w, err := g.newWalk(r, from, not)
	if err != nil {
		return err
	}
	w.firstParent, w.stay = f.firstParent, f.noWalk
	if w.paths, err = g.specs(r, paths); err != nil {
		return err
	}
	var all []*object.Commit
	for limit != 0 {
		c, err := w.next()
		if err != nil {
			return err
		}
		if c == nil {
			break
		}
		if n := len(c.ParentHashes); f.noMerges && n > 1 || f.merges && n < 2 || n < least || n > most {
			continue
		}
		if f.want != nil {
			if ok, err := f.want(w, c); err != nil {
				return err
			} else if !ok {
				continue
			}
		}
		if skip > 0 {
			skip--
			continue
		}
		limit--
		if f.rev {
			all = append(all, c)
			continue
		}
		if err := each(c); err != nil {
			return err
		}
	}
	for i := len(all) - 1; i >= 0; i-- {
		if err := each(all[i]); err != nil {
			return err
		}
	}
	return nil
}

// log is the command log.
func (g *git) log(args []string) error {
	var sf styleFlags
	var wf walkFlags
	var df diffFlags
	follow, merges, full := false, false, false
	flags := df.add(wf.add(sf.add(ox.Flags()))).
		Bool("diff-merges", "show the changes of a merge from each parent", ox.Short("m"), ox.ShortOnly(), ox.Bind(&merges)).
		Bool("full-history", "accepted without a FILE, where it changes nothing", ox.Bind(&full)).
		Bool("follow", "follow one FILE also before a rename", ox.Bind(&follow))
	ops, after, dashes, err := g.options("log", "list the commits", "[REVISION]... [-- FILE...]", walkArgs(countArgs(args)), flags)
	if err != nil {
		return err
	}
	r, err := g.open()
	if err != nil {
		return err
	}
	defer func() { _ = r.Close() }()
	s, err := g.style(r, &sf)
	if err != nil {
		return err
	}
	var pairs []pair
	// with an option for the changes, each commit has them after it
	shows := df.patch || df.nameOnly || df.nameStatus || df.stat || df.shortstat || df.numstat || df.raw || df.unified != ""
	df.noPatch = df.noPatch && !shows
	if full && len(after) > 0 {
		return fatalf("git of hail has no log --full-history with a file")
	}
	limits, err := g.specs(r, after)
	if err != nil {
		return err
	}
	if follow {
		if len(after) == 0 && len(ops) > 0 {
			// the file can come without "--" before it
			ops, after = ops[:len(ops)-1], ops[len(ops)-1:]
			if limits, err = g.specs(r, after); err != nil {
				return err
			}
			dashes = true
		}
		if len(limits) != 1 || !limits.plain() {
			return fatalf("--follow requires exactly one pathspec")
		}
	}
	if shows || follow || df.filter != "" {
		wf.want = func(w *walk, c *object.Commit) (bool, error) {
			pairs = nil
			if len(c.ParentHashes) > 1 {
				// a merge has no list of changes
				return df.filter == "", nil
			}
			limits = w.paths
			all, err := g.commitPairs(r, c)
			if err != nil {
				return false, err
			}
			if follow && slices.ContainsFunc(all, func(p pair) bool { return p.code() == "A" && p.to.name == limits[0].path }) {
				// the file is new here, or it comes from another file
				if all, err = g.origin(r, c, keep(all, nil), limits[0].path); err != nil {
					return false, err
				}
				for _, p := range all {
					if p.moved() && p.to.name == limits[0].path {
						w.paths = specs{{path: p.from.name, literal: true}}
					}
				}
				limits = specs{{path: limits[0].path, literal: true}}
				all = slices.DeleteFunc(all, func(p pair) bool { return p.name() != limits[0].path })
			}
			if pairs, err = g.choose(r, keep(all, limits), &df); err != nil {
				return false, err
			}
			return df.filter == "" || len(pairs) > 0, nil
		}
	}
	end := "\n"
	if df.nul {
		end = "\x00"
	}
	if !df.whole {
		df.digits = s.digits
	}
	first := true
	write := func(c *object.Commit) error {
		if !first && (s.name != "" && s.name != "oneline" || !s.last) {
			g.out.WriteString(end)
		}
		first = false
		if err := g.writeCommit(r, c, s); err != nil {
			return err
		}
		if s.last && (s.name == "" && s.format != "" || s.name == "oneline") {
			g.out.WriteString(end)
		}
		if shows && len(pairs) > 0 {
			if s.name != "oneline" {
				// a format without a newline at its end gets it here
				g.out.WriteString("\n")
			}
			if err := g.writePairs(r, pairs, &df); err != nil {
				return err
			}
		}
		return g.out.Flush()
	}
	return g.commits(r, &wf, ops, after, dashes, func(c *object.Commit) error {
		if !merges || !shows || len(c.ParentHashes) < 2 {
			return write(c)
		}
		// a merge comes once for each parent that it differs from
		defer func() { s.from = "" }()
		now, err := c.Tree()
		if err != nil {
			return err
		}
		seen := false
		for _, h := range c.ParentHashes {
			th, err := r.follow(h, "tree", h.String())
			if err != nil {
				return err
			}
			old, err := r.TreeObject(th)
			if err != nil {
				return err
			}
			all, err := g.treePairs(old, now)
			if err != nil {
				return err
			}
			if pairs, err = g.choose(r, keep(all, limits), &df); err != nil {
				return err
			}
			if len(pairs) == 0 {
				continue
			}
			s.from, seen = " (from "+h.String()+")", true
			if err := write(c); err != nil {
				return err
			}
		}
		if seen {
			return nil
		}
		return write(c)
	})
}

// revList is the command rev-list.
func (g *git) revList(args []string) error {
	var wf walkFlags
	var sf styleFlags
	var onlyCount, short, sides, stamp, noHeader bool
	wf.explicit = true
	ops, after, dashes, err := g.options("rev-list", "list the names of the commits, or count them", "REVISION... [-- FILE...]", walkArgs(countArgs(args)), wf.add(ox.Flags()).
		Bool("count", "write only how many commits there are", ox.Bind(&onlyCount)).
		Bool("left-right", "with --count and A...B, count the commits of each side", ox.Bind(&sides)).
		Bool("timestamp", "write the time before each commit", ox.Bind(&stamp)).
		String("format", "write each commit as FORMAT says", ox.Spec("FORMAT"), ox.Aliases("pretty"), ox.Bind(&sf.format)).
		String("abbrev", "write at least N digits of a short name", ox.Spec("N"), ox.Bind(&sf.abbrev)).
		Bool("no-commit-header", "with --format, do not write the name of each commit", ox.Bind(&noHeader)).
		Bool("abbrev-commit", "write the short name of each commit", ox.Bind(&short)))
	if err != nil {
		return err
	}
	if len(ops) == 0 && !wf.all && !wf.some() {
		return usagef("rev-list needs a revision, such as HEAD")
	}
	r, err := g.open()
	if err != nil {
		return err
	}
	defer func() { _ = r.Close() }()
	s, err := g.style(r, &sf)
	if err != nil {
		return err
	}
	if sf.format != "" && s.name != "" {
		return fatalf("git of hail has no rev-list with the format %s", s.name)
	}
	if sides {
		if !onlyCount {
			return fatalf("git of hail has rev-list --left-right only with --count")
		}
		return g.countSides(r, &wf, ops, after)
	}
	n, digits := 0, s.digits
	err = g.commits(r, &wf, ops, after, dashes, func(c *object.Commit) error {
		n++
		if onlyCount {
			return nil
		}
		name := c.Hash.String()
		if short {
			name = r.short(c.Hash, digits)
		}
		if stamp {
			name = fmt.Sprintf("%d %s", c.Committer.When.Unix(), name)
		}
		if sf.format == "" {
			fmt.Fprintln(g.out, name)
			return nil
		}
		if !noHeader {
			fmt.Fprintln(g.out, "commit "+name)
		}
		if err := g.writeCommit(r, c, s); err != nil {
			return err
		}
		return g.out.WriteByte('\n')
	})
	if err == nil && onlyCount {
		fmt.Fprintln(g.out, n)
	}
	return err
}

// countSides is rev-list --count --left-right. The range is A...B.
func (g *git) countSides(r *repo, f *walkFlags, ops, after []string) error {
	a, b, ok := strings.Cut(strings.Join(ops, " "), "...")
	if len(ops) != 1 || !ok {
		return fatalf("rev-list --left-right of git of hail needs one range A...B")
	}
	ca, cb, err := r.both(a, b)
	if err != nil {
		return err
	}
	var n [2]int
	for i, ends := range [2][2]string{{ca.Hash.String(), cb.Hash.String()}, {cb.Hash.String(), ca.Hash.String()}} {
		if err := g.commits(r, f, []string{ends[0], "^" + ends[1]}, after, true, func(*object.Commit) error {
			n[i]++
			return nil
		}); err != nil {
			return err
		}
	}
	fmt.Fprintf(g.out, "%d\t%d\n", n[0], n[1])
	return nil
}
