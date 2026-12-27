//go:build !tinygo && !js && !wasip1

package git

import (
	"cmp"
	"container/heap"
	"errors"
	"fmt"
	"slices"

	"github.com/go-git/go-git/v6/plumbing"
	"github.com/go-git/go-git/v6/plumbing/object"
	"github.com/xo/ox"
)

// mergeBase is the command merge-base. go asks with --is-ancestor if a branch
// has a commit.
func (g *git) mergeBase(args []string) error {
	var ancestor, all, octopus bool
	ops, after, _, err := g.options("merge-base", "print the newest commit that two commits have in common", "COMMIT COMMIT...", args, ox.Flags().
		Bool("is-ancestor", "end with the status 0 when the second commit has the first", ox.Bind(&ancestor)).
		Bool("all", "print each one, when there is more than one", ox.Short("a"), ox.Bind(&all)).
		Bool("octopus", "print the commit that all the commits have in common", ox.Bind(&octopus)))
	if err != nil {
		return err
	}
	ops = append(ops, after...)
	switch {
	case ancestor && (all || octopus):
		return usagef("options '--is-ancestor' and '--all' cannot be used together")
	case ancestor && len(ops) != 2:
		return usagef("--is-ancestor takes exactly two commits")
	case len(ops) < 2 && !octopus, len(ops) == 0:
		return usagef("merge-base takes two commits or more")
	}
	r, err := g.open()
	if err != nil {
		return err
	}
	defer func() { _ = r.Close() }()
	list := make([]plumbing.Hash, len(ops))
	for i, rev := range ops {
		h, err := r.resolve(rev)
		if err != nil {
			return fatalf("Not a valid object name %s", rev)
		}
		c, err := r.peel(h)
		if errors.Is(err, plumbing.ErrObjectNotFound) {
			return fatalf("Not a valid commit name %s", rev)
		}
		if err != nil {
			return err
		}
		list[i] = c.Hash
	}
	if ancestor {
		yes, _, err := r.isAncestor(list[0], list[1])
		if err == nil && !yes {
			return &stop{status: 1}
		}
		return err
	}
	var bases []*object.Commit
	if octopus {
		bases, err = g.commonOfAll(r, list)
	} else {
		bases, err = g.common(r, list[0], list[1:])
	}
	if err != nil {
		return err
	}
	if len(bases) == 0 {
		return &stop{status: 1}
	}
	if !all {
		bases = bases[:1]
	}
	for _, c := range bases {
		fmt.Fprintln(g.out, c.Hash)
	}
	return nil
}

// commonOfAll returns the best commits that all the commits of list have.
func (g *git) commonOfAll(r *repo, list []plumbing.Hash) ([]*object.Commit, error) {
	c, err := r.CommitObject(list[0])
	if err != nil {
		return nil, err
	}
	bases := []*object.Commit{c}
	for _, h := range list[1:] {
		var next []*object.Commit
		for _, b := range bases {
			more, err := g.common(r, b.Hash, []plumbing.Hash{h})
			if err != nil {
				return nil, err
			}
			next = append(next, more...)
		}
		if bases, err = g.best(r, next); err != nil {
			return nil, err
		}
	}
	return bases, nil
}

// The marks of a commit in common: which side has it, and if a commit that
// both sides have has it too.
const (
	sideOne = 1 << iota
	sideTwo
	passed
)

// common returns the commits that one has, and that some of the others have
// too, without those that another of them has. The newest comes first. It
// walks both sides at once, and stops when only commits are left that a
// common one has.
func (g *git) common(r *repo, one plumbing.Hash, others []plumbing.Hash) ([]*object.Commit, error) {
	w, err := g.newWalk(r, nil, nil)
	if err != nil {
		return nil, err
	}
	marks := map[plumbing.Hash]int{}
	add := func(h plumbing.Hash, m int) error {
		old := marks[h]
		if old|m == old {
			return nil
		}
		marks[h] = old | m
		c, err := r.CommitObject(h)
		if errors.Is(err, plumbing.ErrObjectNotFound) {
			return fatalf("the repository does not have the commit %s", h)
		}
		if err != nil {
			return err
		}
		w.seen[h] = true
		heap.Push(&w.queue, queued{c, len(w.seen)})
		return nil
	}
	if err := add(one, sideOne); err != nil {
		return nil, err
	}
	for _, h := range others {
		if err := add(h, sideTwo); err != nil {
			return nil, err
		}
	}
	var found []*object.Commit
	for len(w.queue) > 0 {
		if err := g.ctx.Err(); err != nil {
			return nil, err
		}
		if !slices.ContainsFunc(w.queue, func(q queued) bool { return marks[q.Hash]&passed == 0 }) {
			break
		}
		c := heap.Pop(&w.queue).(queued).Commit
		m := marks[c.Hash]
		if m == sideOne|sideTwo {
			if !slices.ContainsFunc(found, func(f *object.Commit) bool { return f.Hash == c.Hash }) {
				found = append(found, c)
			}
			m |= passed
		}
		for _, p := range w.parents(c) {
			if err := add(p, m); err != nil {
				return nil, err
			}
		}
	}
	found = slices.DeleteFunc(found, func(c *object.Commit) bool { return marks[c.Hash]&passed != 0 })
	return g.best(r, found)
}

// best returns the commits of list that no other one of them has, the newest
// first. The walk of common can miss that one has another when the clock of
// a commit was wrong.
func (g *git) best(r *repo, list []*object.Commit) ([]*object.Commit, error) {
	var out []*object.Commit
	for i, c := range list {
		keep := true
		for j, o := range list {
			if i == j || !keep {
				continue
			}
			if o.Hash == c.Hash {
				keep = i < j
				continue
			}
			yes, _, err := r.isAncestor(c.Hash, o.Hash)
			if err != nil {
				return nil, err
			}
			keep = !yes
		}
		if keep {
			out = append(out, c)
		}
	}
	slices.SortStableFunc(out, func(a, b *object.Commit) int {
		return cmp.Compare(b.Committer.When.Unix(), a.Committer.When.Unix())
	})
	return out, nil
}
