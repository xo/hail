//go:build !tinygo && !js && !wasip1

package git

import (
	"bytes"
	"cmp"
	"errors"
	"path"
	"slices"

	"github.com/go-git/go-git/v6/plumbing/filemode"
	"github.com/go-git/go-git/v6/plumbing/object"
)

const (
	// leastAlike is how much of a file must stay in a rename, in percent.
	leastAlike = 50
	// leastSameName is the same for a file that keeps its last name.
	leastSameName = 75
	// maxRenames is the most pairs of files to compare, and maxRenameBytes
	// the most bytes to read for that. Beyond them only a file that did not
	// change counts as renamed.
	maxRenames     = 1000 * 1000
	maxRenameBytes = 256 << 20
	// chunk is the longest part of a line that counts as one.
	chunk = 64
)

// choose joins a removed file and a new one that is like it to a rename, and
// then takes the changes that --diff-filter names. The paths of the command
// line apply before it.
func (g *git) choose(r *repo, pairs []pair, f *diffFlags) ([]pair, error) {
	if !f.noRenames {
		var err error
		if pairs, err = g.renames(r, pairs); err != nil {
			return nil, err
		}
	}
	return f.choose(pairs), nil
}

// parts counts the bytes of each line of a file.
type parts struct {
	size int
	has  map[string]int
}

func partsOf(b []byte) parts {
	p := parts{len(b), map[string]int{}}
	for len(b) > 0 {
		n := min(len(b), chunk)
		if i := bytes.IndexByte(b[:n], '\n'); i >= 0 {
			n = i + 1
		}
		p.has[string(b[:n])] += n
		b = b[n:]
	}
	return p
}

// alike returns how much two files have in common, in percent. The order of
// the lines does not count.
func (p parts) alike(q parts) int {
	small, large := p, q
	if len(small.has) > len(large.has) {
		small, large = q, p
	}
	same := 0
	for k, n := range small.has {
		same += min(n, large.has[k])
	}
	return same * 100 / max(p.size, q.size, 1)
}

// likeness returns how much of a file stayed after a rename, in percent.
func (g *git) likeness(r *repo, p *pair) (int, error) {
	if p.from.hash == p.to.hash {
		return 100, nil
	}
	a, err := r.content(&p.from)
	if err != nil {
		return 0, err
	}
	b, err := r.content(&p.to)
	if err != nil {
		return 0, err
	}
	return partsOf(a).alike(partsOf(b)), nil
}

// renames joins the removed files with the new ones that are like them.
func (g *git) renames(r *repo, pairs []pair) ([]pair, error) {
	var from, to []int
	for i := range pairs {
		switch p := &pairs[i]; {
		case p.to.mode == 0 && p.from.mode != filemode.Submodule:
			from = append(from, i)
		case p.from.mode == 0 && p.to.mode != filemode.Submodule:
			to = append(to, i)
		}
	}
	if len(from) == 0 || len(to) == 0 {
		return pairs, nil
	}
	gone := map[int]bool{}
	join := func(f, t int) {
		pairs[t].from = pairs[f].from
		gone[f] = true
	}
	rest := func() []pair {
		var out []pair
		for i, p := range pairs {
			if !gone[i] {
				out = append(out, p)
			}
		}
		return out
	}
	open := func(list []int) []int {
		return slices.DeleteFunc(slices.Clone(list), func(i int) bool { return gone[i] || pairs[i].from.mode != 0 && pairs[i].to.mode != 0 })
	}
	kind := func(s side) filemode.FileMode { return s.mode & 0o170000 }
	sameBase := func(f, t int) bool { return path.Base(pairs[f].from.name) == path.Base(pairs[t].to.name) }
	// a file that did not change
	for _, t := range to {
		best := -1
		for _, f := range from {
			if gone[f] || pairs[f].from.hash != pairs[t].to.hash || kind(pairs[f].from) != kind(pairs[t].to) {
				continue
			}
			if best < 0 || sameBase(f, t) && !sameBase(best, t) {
				best = f
			}
		}
		if best >= 0 {
			join(best, t)
		}
	}
	if from, to = open(from), open(to); len(from)*len(to) == 0 || len(from)*len(to) > maxRenames {
		return rest(), nil
	}
	files, total := map[int]parts{}, 0
	for _, i := range slices.Concat(from, to) {
		s := &pairs[i].from
		if s.mode == 0 {
			s = &pairs[i].to
		}
		b, err := r.content(s)
		if errors.Is(err, errLarge) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if total += len(b); total > maxRenameBytes {
			clear(files)
			break
		}
		if kind(*s) == filemode.Regular&0o170000 && len(b) > 0 {
			files[i] = partsOf(b)
		}
	}
	// a file that kept its last name, when no other one has that name
	bases := func(list []int, name func(int) string) map[string]int {
		m := map[string]int{}
		for _, i := range list {
			b := path.Base(name(i))
			if _, twice := m[b]; twice {
				m[b] = -1
				continue
			}
			m[b] = i
		}
		return m
	}
	news := bases(to, func(i int) string { return pairs[i].to.name })
	for base, f := range bases(from, func(i int) string { return pairs[i].from.name }) {
		t, ok := news[base]
		if !ok || t < 0 || f < 0 || files[f].size == 0 || files[t].size == 0 {
			continue
		}
		if files[f].alike(files[t]) >= leastSameName {
			join(f, t)
		}
	}
	type match struct {
		f, t, like int
		base       bool
	}
	var list []match
	for _, t := range open(to) {
		if err := g.ctx.Err(); err != nil {
			return nil, err
		}
		for _, f := range open(from) {
			if files[f].size == 0 || files[t].size == 0 {
				continue
			}
			if like := files[f].alike(files[t]); like >= leastAlike {
				list = append(list, match{f, t, like, sameBase(f, t)})
			}
		}
	}
	slices.SortStableFunc(list, func(a, b match) int {
		if a.like == b.like && a.base != b.base {
			if a.base {
				return -1
			}
			return 1
		}
		return cmp.Compare(b.like, a.like)
	})
	for _, m := range list {
		if !gone[m.f] && pairs[m.t].from.mode == 0 {
			join(m.f, m.t)
		}
	}
	return rest(), nil
}

// origin joins the new file name of the commit c with the file that it comes
// from: one that the commit removes, or else any one of the parent. pairs are
// the changes of the commit.
func (g *git) origin(r *repo, c *object.Commit, pairs []pair, name string) ([]pair, error) {
	pairs, err := g.renames(r, pairs)
	if err != nil {
		return nil, err
	}
	i := slices.IndexFunc(pairs, func(p pair) bool { return p.to.name == name })
	if i < 0 || pairs[i].moved() {
		return pairs, nil
	}
	old, err := r.parentTree(c)
	if err != nil || old == nil {
		return pairs, err
	}
	// each file of the parent counts as removed for the search
	files, err := g.treePairs(old, nil)
	if err != nil {
		return nil, err
	}
	files, err = g.renames(r, append(files, pairs[i]))
	if err != nil {
		return nil, err
	}
	for _, p := range files {
		if p.moved() {
			p.copied = true
			pairs[i] = p
		}
	}
	return pairs, nil
}
