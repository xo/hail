//go:build !tinygo && !js && !wasip1

package git

import (
	"fmt"
	"slices"
	"strings"

	"github.com/go-git/go-git/v6/plumbing"
	"github.com/go-git/go-git/v6/plumbing/filemode"
	"github.com/go-git/go-git/v6/plumbing/object"
	"github.com/xo/ox"
)

// plainOutput chooses the raw form when no option asks for another one, as
// the commands diff-index, diff-files and diff-tree do.
func (f *diffFlags) plainOutput() {
	f.raw = f.raw || !(f.nameOnly || f.nameStatus || f.stat || f.shortstat || f.numstat || f.noPatch || f.patch || f.unified != "")
	f.noRenames = f.noRenames || !f.renames
}

// changed ends a command that asks if something changed.
func changed(pairs []pair, ask bool) error {
	if ask && len(pairs) > 0 {
		return &stop{status: 1}
	}
	return nil
}

// diffIndex is the command diff-index. A script asks with it if the files
// are those of a commit.
func (g *git) diffIndex(args []string) error {
	var f diffFlags
	var cached, exit, quiet, missing bool
	ops, after, _, err := g.options("diff-index", "compare a commit with the files, or with the next commit", "COMMIT [-- FILE...]", args, f.add(ox.Flags()).
		Bool("cached", "compare the next commit, and not the files", ox.Bind(&cached)).
		Bool("match-missing", "not supported", ox.Short("m"), ox.ShortOnly(), ox.Bind(&missing)).
		Bool("exit-code", "end with the status 1 when something changed", ox.Bind(&exit)).
		Bool("quiet", "write nothing, and end with the status 1 when something changed", ox.Bind(&quiet)))
	if err != nil {
		return err
	}
	if missing {
		return fatalf("git of hail has no diff-index -m")
	}
	if len(ops) == 0 {
		return usagef("diff-index needs a commit")
	}
	f.plainOutput()
	open := g.openTree
	if cached {
		open = g.open
	}
	r, err := open()
	if err != nil {
		return err
	}
	defer func() { _ = r.Close() }()
	list, err := g.specs(r, append(ops[1:], after...))
	if err != nil {
		return err
	}
	th, err := r.peelTo(ops[0], "tree", ops[0])
	if err != nil {
		return err
	}
	t, err := r.TreeObject(th)
	if err != nil {
		return err
	}
	var pairs []pair
	if cached {
		pairs, err = g.indexPairs(r, t, list)
	} else {
		pairs, err = g.workPairs(r, t, list)
	}
	if err != nil {
		return err
	}
	if pairs, err = g.choose(r, pairs, &f); err != nil {
		return err
	}
	if !quiet {
		if err := g.writePairs(r, pairs, &f); err != nil {
			return err
		}
	}
	return changed(pairs, quiet || exit)
}

// diffFiles is the command diff-files.
func (g *git) diffFiles(args []string) error {
	var f diffFlags
	var exit, quiet bool
	ops, after, _, err := g.options("diff-files", "compare the next commit with the files", "[FILE]...", args, f.add(ox.Flags()).
		Bool("exit-code", "end with the status 1 when something changed", ox.Bind(&exit)).
		Bool("quiet", "write nothing, and end with the status 1 when something changed", ox.Bind(&quiet)))
	if err != nil {
		return err
	}
	f.plainOutput()
	r, err := g.openTree()
	if err != nil {
		return err
	}
	defer func() { _ = r.Close() }()
	list, err := g.specs(r, append(ops, after...))
	if err != nil {
		return err
	}
	pairs, err := g.workPairs(r, nil, list)
	if err != nil {
		return err
	}
	if pairs, err = g.choose(r, pairs, &f); err != nil {
		return err
	}
	if !quiet {
		if err := g.writePairs(r, pairs, &f); err != nil {
			return err
		}
	}
	return changed(pairs, quiet || exit)
}

// diffTree is the command diff-tree.
func (g *git) diffTree(args []string) error {
	var f diffFlags
	var deep, trees, root, noID, exit, quiet, merges, stdin, always bool
	ops, after, _, err := g.options("diff-tree", "show the files that a commit changed, or that differ between two commits", "COMMIT [COMMIT] [FILE]...", args, f.add(ox.Flags()).
		Bool("recursive", "show the files in the folders", ox.Short("r"), ox.ShortOnly(), ox.Bind(&deep)).
		Bool("trees", "not supported", ox.Short("t"), ox.ShortOnly(), ox.Bind(&trees)).
		Bool("root", "show also the files of a first commit", ox.Bind(&root)).
		Bool("no-commit-id", "do not write the name of the commit", ox.Bind(&noID)).
		Bool("always", "accepted: a commit that changed nothing has no output", ox.Bind(&always)).
		Bool("merges", "not supported", ox.Short("m"), ox.ShortOnly(), ox.Bind(&merges)).
		Bool("stdin", "not supported", ox.Bind(&stdin)).
		Bool("exit-code", "end with the status 1 when something changed", ox.Bind(&exit)).
		Bool("quiet", "write nothing, and end with the status 1 when something changed", ox.Bind(&quiet)))
	if err != nil {
		return err
	}
	if trees || merges || stdin {
		return fatalf("git of hail has no diff-tree with -t, -m or --stdin")
	}
	if len(ops) == 0 {
		return usagef("diff-tree needs a commit")
	}
	f.plainOutput()
	deep = deep || f.patch || f.stat || f.shortstat || f.numstat
	r, err := g.open()
	if err != nil {
		return err
	}
	defer func() { _ = r.Close() }()
	treeOf := func(h plumbing.Hash, rev string) (*object.Tree, error) {
		th, err := r.follow(h, "tree", rev)
		if err != nil {
			return nil, err
		}
		return r.TreeObject(th)
	}
	first, err := r.objectOf(ops[0])
	if err != nil {
		return err
	}
	var old, now *object.Tree
	paths, id := ops[1:], ""
	second := plumbing.ZeroHash
	if len(paths) > 0 {
		if h, err := r.objectOf(paths[0]); err == nil {
			second, paths = h, paths[1:]
		}
	}
	if !second.IsZero() {
		if old, err = treeOf(first, ops[0]); err != nil {
			return err
		}
		if now, err = treeOf(second, ops[1]); err != nil {
			return err
		}
	} else {
		c, err := r.peel(first)
		if err != nil {
			return fatalf("diff-tree needs two trees, or a commit")
		}
		cut, err := r.Storer.Shallow()
		if err != nil {
			return err
		}
		hasNone := len(c.ParentHashes) == 0 || slices.Contains(cut, c.Hash)
		if hasNone && !root || len(c.ParentHashes) > 1 {
			// Git shows no first commit and no merge here
			return nil
		}
		if !hasNone {
			if old, err = treeOf(c.ParentHashes[0], ops[0]); err != nil {
				return err
			}
		}
		if now, err = c.Tree(); err != nil {
			return err
		}
		if !noID {
			id = c.Hash.String()
		}
	}
	list, err := g.specs(r, append(paths, after...))
	if err != nil {
		return err
	}
	var pairs []pair
	if deep {
		if pairs, err = g.treePairs(old, now); err != nil {
			return err
		}
	} else {
		pairs = topPairs(old, now)
	}
	if pairs, err = g.choose(r, keep(pairs, list), &f); err != nil {
		return err
	}
	if !quiet && len(pairs) > 0 {
		if id != "" {
			end := "\n"
			if f.nul {
				end = "\x00"
			}
			g.out.WriteString(id + end)
		}
		if err := g.writePairs(r, pairs, &f); err != nil {
			return err
		}
	}
	return changed(pairs, quiet || exit)
}

// topPairs returns the entries that differ at the top of two trees.
func topPairs(old, now *object.Tree) []pair {
	was := map[string]side{}
	if old != nil {
		for _, e := range old.Entries {
			was[e.Name] = side{name: e.Name, mode: e.Mode, hash: e.Hash}
		}
	}
	var pairs []pair
	for _, e := range now.Entries {
		to := side{name: e.Name, mode: e.Mode, hash: e.Hash}
		from := was[e.Name]
		delete(was, e.Name)
		switch {
		case sameFile(from, to):
		case from.mode != 0 && (from.mode == filemode.Dir) != (to.mode == filemode.Dir):
			pairs = append(pairs, pair{from: from}, pair{to: to})
		default:
			pairs = append(pairs, pair{from: from, to: to})
		}
	}
	for _, from := range was {
		pairs = append(pairs, pair{from: from})
	}
	return pairs
}

// choose returns the changes that the option --diff-filter names. A small
// letter leaves its changes out.
func (f *diffFlags) choose(pairs []pair) []pair {
	if f.filter == "" {
		return pairs
	}
	only := strings.ToUpper(f.filter) != f.filter && strings.ToLower(f.filter) == f.filter
	return slices.DeleteFunc(pairs, func(p pair) bool {
		code := p.code()
		if strings.Contains(f.filter, strings.ToLower(code)) {
			return true
		}
		return !only && !strings.Contains(f.filter, code)
	})
}

// writeRaw writes a change in the raw form. A file of the work tree has no
// object, unless it is the one of the index.
func (g *git) writeRaw(r *repo, p *pair, tracked map[string]plumbing.Hash, f *diffFlags) error {
	hash := func(s side) string {
		if s.mode == 0 || s.data != nil && tracked[s.name] != s.hash {
			if f.digits > 0 {
				return strings.Repeat("0", f.digits)
			}
			return plumbing.ZeroHash.String()
		}
		if f.digits > 0 {
			return r.short(s.hash, f.digits)
		}
		return s.hash.String()
	}
	code := p.code()
	if p.moved() {
		like, err := g.likeness(r, p)
		if err != nil {
			return err
		}
		code = fmt.Sprintf("%s%03d", code, like)
	}
	fmt.Fprintf(g.out, ":%06o %06o %s %s %s", uint32(p.from.mode), uint32(p.to.mode), hash(p.from), hash(p.to), code)
	names := []string{p.name()}
	if p.moved() {
		names = []string{p.from.name, p.to.name}
	}
	for _, n := range names {
		if f.nul {
			g.out.WriteString("\x00" + n)
		} else {
			g.out.WriteString("\t" + g.quotePath(r, n))
		}
	}
	if f.nul {
		return g.out.WriteByte(0)
	}
	return g.out.WriteByte('\n')
}

// updateIndex is the command update-index. It knows only --refresh, which
// names the files that changed.
func (g *git) updateIndex(args []string) error {
	var refresh, really, quiet, ignore bool
	ops, after, _, err := g.options("update-index", "name the tracked files that changed", "--refresh", args, ox.Flags().
		Bool("refresh", "name the files that changed, and end with the status 1 for one", ox.Bind(&refresh)).
		Bool("really-refresh", "the same as --refresh", ox.Bind(&really)).
		Bool("ignore-submodules", "accepted, and does nothing", ox.Bind(&ignore)).
		Bool("quiet", "write nothing, and end with the status 0", ox.Short("q"), ox.ShortOnly(), ox.Bind(&quiet)))
	if err != nil {
		return err
	}
	if !refresh && !really || len(ops)+len(after) > 0 {
		return fatalf("git of hail has only update-index --refresh")
	}
	r, err := g.openTree()
	if err != nil {
		return err
	}
	defer func() { _ = r.Close() }()
	pairs, err := g.workPairs(r, nil, nil)
	if err != nil || quiet {
		return err
	}
	for i := range pairs {
		fmt.Fprintf(g.out, "%s: needs update\n", pairs[i].name())
	}
	return changed(pairs, true)
}
