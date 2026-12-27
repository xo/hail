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

	"github.com/go-git/go-git/v6/plumbing"
	"github.com/go-git/go-git/v6/plumbing/object"
	"github.com/xo/ox"
)

// maxCandidates is the most tags that describe compares, as the manual of
// Git says of --candidates.
const maxCandidates = 10

// label is the tag that describe uses for a commit.
type label struct {
	name string
	// annotated is true for a tag with a message, and when is its date.
	annotated bool
	when      time.Time
	// target is what the tag names: a commit, or another tag.
	target plumbing.Hash
}

// candidate is a tag that the walk of describe came to.
type candidate struct {
	label
	// count is the number of commits that the tag does not have.
	count int
	// bit marks the commits that the tag has.
	bit uint
}

// describe is the command describe. go-git has none, and the maintainer
// asked for this one (D124). It is written from the manual of Git.
func (g *git) describe(args []string) error {
	var tags, always, long, exact, first, broken bool
	var digits, mark string
	var dirty bool
	var match, exclude []string
	ops, after, _, err := g.options("describe", "name a commit by the nearest tag before it", "[COMMIT]", args, ox.Flags().
		Bool("tags", "use also the tags without a message", ox.Bind(&tags)).
		Bool("always", "write the short name of the commit when there is no tag", ox.Bind(&always)).
		String("abbrev", "write at least N digits of the commit, and only the tag for 0", ox.Spec("N"), ox.NoArg(true, ""), ox.OptionalValue("N"), ox.Bind(&digits)).
		String("dirty", "add MARK, or -dirty, when a tracked file changed", ox.Spec("MARK"), ox.NoArg(true, "-dirty"), ox.OptionalValue("MARK"), ox.BindSet(&mark, &dirty)).
		Bool("broken", "the same as --dirty, also when a submodule is damaged", ox.Bind(&broken)).
		Bool("first-parent", "follow only the first parent of a merge", ox.Bind(&first)).
		Bool("long", "write the count and the commit also for a tag of the commit itself", ox.Bind(&long)).
		Bool("exact-match", "use only a tag of the commit itself", ox.Bind(&exact)).
		Array("match", "use only the tags that match GLOB", ox.Spec("GLOB"), ox.Bind(&match)).
		Array("exclude", "leave out the tags that match GLOB", ox.Spec("GLOB"), ox.Bind(&exclude)))
	if err != nil {
		return err
	}
	ops = append(ops, after...)
	if broken && !dirty {
		dirty, mark = true, "-dirty"
	}
	n := -1
	if digits != "" {
		if n, err = strconv.Atoi(digits); err != nil || n < 0 {
			return usagef("option 'abbrev' expects a number, and not '%s'", digits)
		}
		if n > 0 {
			n = max(4, n)
		}
	}
	switch {
	case len(ops) > 1:
		return fatalf("describe of git of hail takes one commit")
	case long && n == 0:
		return fatalf("options '--long' and '--abbrev=0' cannot be used together")
	case dirty && len(ops) > 0:
		return fatalf("option '--dirty' and a commit cannot be used together")
	}
	open := g.open
	if dirty {
		open = g.openTree
	}
	r, err := open()
	if err != nil {
		return err
	}
	defer func() { _ = r.Close() }()
	rev := "HEAD"
	if len(ops) == 1 {
		rev = ops[0]
	}
	c, err := r.commitOf(rev)
	if err != nil {
		return err
	}
	if n < 0 {
		n = g.abbrev(r)
	}
	name, err := g.describeCommit(r, c, &describeOptions{tags, always, long, exact, first, n, match, exclude})
	if err != nil {
		return err
	}
	if dirty {
		// a new file in a submodule does not count here, as it does in status
		g.skipNew = true
		tracked, _, err := g.changes(r, nil, false)
		if err != nil {
			return err
		}
		if len(tracked) > 0 {
			name += mark
		}
	}
	fmt.Fprintln(g.out, name)
	return nil
}

// describeOptions say which tags describe a commit, and in which form. n is
// how many digits of the commit there are, and 0 is for the tag alone.
type describeOptions struct {
	tags, always, long, exact, first bool
	n                                int
	match, exclude                   []string
}

// describeCommit returns the name of the commit c by the nearest tag.
func (g *git) describeCommit(r *repo, c *object.Commit, o *describeOptions) (string, error) {
	tags, always, long, exact, n := o.tags, o.always, o.long, o.exact, o.n
	labels, err := r.labels(o.match, o.exclude)
	if err != nil {
		return "", err
	}
	best, ok, at := candidate{}, false, c.Hash
	if l, here := labels[c.Hash]; here && (tags || l.annotated) {
		// for a tag of a tag, Git writes the name of the inner tag
		best, ok, at = candidate{label: l}, true, l.target
	} else if !exact && len(labels) > 0 {
		if best, ok, err = g.nearest(r, c.Hash, labels, tags, o.first); err != nil {
			return "", err
		}
	}
	switch {
	case ok && (n == 0 || best.count == 0 && !long):
		return best.name, nil
	case ok:
		return fmt.Sprintf("%s-%d-g%s", best.name, best.count, r.short(at, n)), nil
	case exact:
		return "", fatalf("no tag exactly matches '%s'", c.Hash)
	case always:
		if n == 0 {
			n = len(c.Hash.String())
		}
		return r.short(c.Hash, n), nil
	case len(labels) > 0 && !tags:
		return "", fatalf("no tag with a message describes '%s'. Try --tags, which uses the others too", c.Hash)
	default:
		return "", fatalf("no tag describes '%s'. Try --always, or 'git fetch --tags' after a clone with --depth", c.Hash)
	}
}

// describeField is %(describe) of a format. A project writes it into a file
// that git archive fills in. The text is empty when no tag is there.
func (g *git) describeField(r *repo, c *object.Commit, opts string) (string, error) {
	o := &describeOptions{n: g.abbrev(r)}
	opts, ok := strings.CutPrefix(opts, ":")
	if !ok && opts != "" {
		return "", fatalf("git of hail has no '%%(describe%s)' in a format", opts)
	}
	for f := range strings.SplitSeq(opts, ",") {
		name, value, has := strings.Cut(f, "=")
		var err error
		switch name {
		case "":
		case "tags":
			o.tags = true
			if has {
				o.tags, err = parseBool(value)
			}
		case "abbrev":
			if o.n, err = strconv.Atoi(value); o.n > 0 {
				o.n = max(4, o.n)
			}
		case "match":
			o.match = append(o.match, value)
		case "exclude":
			o.exclude = append(o.exclude, value)
		default:
			err = errors.ErrUnsupported
		}
		if err != nil {
			return "", fatalf("git of hail has no '%s' in %%(describe) of a format", f)
		}
	}
	name, err := g.describeCommit(r, c, o)
	if s := (*stop)(nil); errors.As(err, &s) {
		return "", nil
	}
	return name, err
}

// labels returns the tag to use for each commit that has one. A tag with a
// message wins over one without, and then the newest one wins.
func (r *repo) labels(match, exclude []string) (map[plumbing.Hash]label, error) {
	now, err := r.refsNow()
	if err != nil {
		return nil, err
	}
	labels := map[plumbing.Hash]label{}
	for _, ref := range sortedKeys(now) {
		name, ok := strings.CutPrefix(ref, "refs/tags/")
		is := func(pat string) bool { return glob(strings.ReplaceAll(pat, "[!", "[^"), name) }
		if !ok || len(match) > 0 && !slices.ContainsFunc(match, is) || slices.ContainsFunc(exclude, is) {
			continue
		}
		at := now[ref]
		l := label{name: name, target: at}
		switch t, err := r.TagObject(at); {
		case err == nil:
			l.annotated, l.when, l.target = true, t.Tagger.When, t.Target
			if at, err = r.peelTo(at.String(), "", ref); err != nil {
				return nil, err
			}
		case !errors.Is(err, plumbing.ErrObjectNotFound):
			return nil, err
		}
		if old, ok := labels[at]; !ok || l.annotated && (!old.annotated || l.when.After(old.when)) {
			labels[at] = l
		}
	}
	return labels, nil
}

// nearest returns the tag that lacks the fewest of the commits that from
// has. all is false to use only the tags with a message, and first is true to follow
// only the first parent of a merge. It walks once, and
// gives each commit a bit for each tag that has it.
//
// Git compares the tags at the moment when it has maxCandidates of them, or
// all that there are, and then only completes the count of the best one. So
// it can miss a tag that is a little nearer, and this function does the same.
func (g *git) nearest(r *repo, from plumbing.Hash, labels map[plumbing.Hash]label, all, first bool) (best candidate, ok bool, err error) {
	w, err := g.newWalk(r, []plumbing.Hash{from}, nil)
	if err != nil {
		return best, false, err
	}
	w.firstParent = first
	var list []candidate
	in := map[plumbing.Hash]uint{}
	// want holds the bits of the tags whose count is still open
	seen, want, limit := 0, uint(0), min(maxCandidates, len(labels))
	for {
		c, err := w.next()
		if err != nil {
			return best, false, err
		}
		if c == nil {
			break
		}
		mask := in[c.Hash]
		delete(in, c.Hash)
		found := false
		if l, ok := labels[c.Hash]; ok && limit > 0 && (all || l.annotated) {
			found = true
			bit := uint(1) << len(list)
			mask |= bit
			want |= bit
			list = append(list, candidate{l, seen, bit})
		}
		seen++
		for i := range list {
			if mask&list[i].bit == 0 {
				list[i].count++
			}
		}
		for _, p := range w.parents(c) {
			in[p] |= mask
		}
		if found && len(list) == limit {
			list, limit = []candidate{lowest(list)}, 0
			want = list[0].bit
		}
		// a tag behind all the others lacks more commits than they do
		if len(list) > 0 && !slices.ContainsFunc(w.queue, func(q queued) bool { return in[q.Hash]&want != want }) {
			break
		}
	}
	if len(list) == 0 {
		return best, false, nil
	}
	return lowest(list), true, nil
}

// lowest returns the first tag with the lowest count.
func lowest(list []candidate) candidate {
	return slices.MinFunc(list, func(a, b candidate) int { return cmp.Compare(a.count, b.count) })
}
