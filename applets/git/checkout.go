//go:build !tinygo && !js && !wasip1

package git

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path"
	"slices"
	"sort"
	"strings"

	gogit "github.com/go-git/go-git/v6"
	"github.com/go-git/go-git/v6/config"
	"github.com/go-git/go-git/v6/plumbing"
	"github.com/go-git/go-git/v6/plumbing/filemode"
	"github.com/go-git/go-git/v6/plumbing/format/index"
	"github.com/go-git/go-git/v6/plumbing/object"
	"github.com/xo/ox"

	"github.com/xo/hail/vfs"
)

// maxNamed is the most files that a message names.
const maxNamed = 20

// nameList lists the files for a message, each on a line of its own.
func (g *git) nameList(r *repo, files []string) string {
	sort.Strings(files)
	var b strings.Builder
	for i, f := range files {
		if i == maxNamed {
			fmt.Fprintf(&b, "\n\tand %d more", len(files)-i)
			break
		}
		b.WriteString("\n\t" + g.quotePath(r, f))
	}
	return b.String()
}

// gitlinks returns the paths of the submodules in the index.
func (r *repo) gitlinks() (map[string]bool, error) {
	idx, err := r.Storer.Index()
	if err != nil {
		return nil, err
	}
	m := map[string]bool{}
	for _, e := range idx.Entries {
		if e.Mode == filemode.Submodule {
			m[e.Name] = true
		}
	}
	return m, nil
}

// isFresh reports whether the repository r has no index yet, as after a
// clone with --no-checkout. No file counts as removed then.
func (g *git) isFresh(r *repo) bool {
	_, err := g.inv.Lstat(r.git + "/index")
	return errors.Is(err, fs.ErrNotExist)
}

// guard returns an error when the files of the commit to would replace work
// that no commit holds. go-git itself does not check that: it drops a
// staged change, and writes over a file that is not tracked.
func (g *git) guard(r *repo, to *object.Commit) error {
	st, err := r.tree.Status()
	if err != nil {
		return err
	}
	tree, err := to.Tree()
	if err != nil {
		return err
	}
	links, err := r.gitlinks()
	if err != nil {
		return err
	}
	fresh := g.isFresh(r)
	var changed, lost []string
	for name, s := range st {
		switch {
		case s.Worktree == gogit.Untracked:
			if inTheWay(tree, name) {
				lost = append(lost, name)
			}
		case fresh:
		case links[name] && s.Staging == gogit.Unmodified:
			// a checkout does not touch a submodule
		case s.Worktree != gogit.Unmodified || s.Staging != gogit.Unmodified:
			changed = append(changed, name)
		}
	}
	switch {
	case len(changed) > 0:
		return errorf("these files have changes that are in no commit:%s\n"+
			"Git of hail goes to another commit only from a clean work tree. Commit the changes, or drop them with 'git reset --hard'.", g.nameList(r, changed))
	case len(lost) > 0:
		return errorf("The following untracked working tree files would be overwritten by checkout:%s\n"+
			"Please move or remove them before you switch branches.", g.nameList(r, lost))
	}
	return nil
}

// inTheWay reports whether the tree has something at the path name, or a
// file where name needs a folder.
func inTheWay(tree *object.Tree, name string) bool {
	if _, err := tree.FindEntry(name); err == nil {
		return true
	}
	for dir := path.Dir(name); dir != "."; dir = path.Dir(dir) {
		if e, err := tree.FindEntry(dir); err == nil {
			return e.Mode != filemode.Dir
		}
	}
	return false
}

// write makes the index and the work tree those of the commit c, which HEAD
// names already or then does. The caller checked with guard that this loses
// nothing.
func (g *git) write(r *repo, c *object.Commit) error {
	if err := g.checkAttributes(r, c); err != nil {
		return err
	}
	err := g.checkoutModules(r, c, func() error {
		return r.tree.Reset(&gogit.ResetOptions{Commit: c.Hash, Mode: gogit.HardReset})
	})
	if err != nil {
		return err
	}
	return g.fixModes(r, c)
}

// checkoutModules calls f, which goes to the commit c, so that go-git leaves
// each submodule alone, as Git does. go-git v6.0.0-beta.2 looks for the
// submodule that changes with its path in place of its name, and stops in
// the middle of the checkout when the two differ. During f it reads a file
// .gitmodules where each name is the path.
func (g *git) checkoutModules(r *repo, c *object.Commit, f func() error) error {
	links, err := r.gitlinks()
	if err != nil {
		return err
	}
	t, err := c.Tree()
	if err != nil {
		return err
	}
	if _, err := t.FindEntry(modulesFile); err != nil && len(links) == 0 {
		return f()
	}
	w := object.NewTreeWalker(t, true, nil)
	defer w.Close()
	for {
		name, e, err := w.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
		if e.Mode == filemode.Submodule {
			links[name] = true
		}
	}
	m := config.NewModules()
	for name := range links {
		m.Submodules[name] = &config.Submodule{Name: name, Path: name, URL: "https://example.invalid/"}
	}
	text, err := m.Marshal()
	if err != nil {
		return err
	}
	view := vfs.NewMem()
	file, err := vfs.OpenFile(view, modulesFile, vfs.O_WRONLY|vfs.O_CREATE, 0o600)
	if err != nil {
		return err
	}
	if _, err := file.Write(text); err != nil {
		return err
	}
	if err := file.Close(); err != nil {
		return err
	}
	r.work.view = view
	defer func() { r.work.view = nil }()
	return f()
}

// fixModes gives the index the modes of the commit c on a system whose
// files have no bit that lets them run. go-git takes the modes from the
// files there.
func (g *git) fixModes(r *repo, c *object.Commit) error {
	if hasExecutableBit {
		return nil
	}
	tree, err := c.Tree()
	if err != nil {
		return err
	}
	idx, err := r.Storer.Index()
	if err != nil {
		return err
	}
	changed := false
	for _, e := range idx.Entries {
		if t, err := tree.FindEntry(e.Name); err == nil && t.Hash == e.Hash && t.Mode != e.Mode {
			e.Mode, changed = t.Mode, true
		}
	}
	if !changed {
		return nil
	}
	return r.Storer.SetIndex(idx)
}

// where is a place to go to: a branch, or a commit without a branch.
type where struct {
	branch plumbing.ReferenceName
	commit *object.Commit
	// create is true for a branch that does not exist yet, and reset for
	// one that moves to the commit.
	create, reset bool
	// remote is the remote that has the branch, for a new branch that
	// follows it.
	remote string
	merge  plumbing.ReferenceName
}

// goTo goes to the place w.
func (g *git) goTo(r *repo, w *where, force, quiet bool) error {
	head, headErr := r.Head()
	if headErr != nil && !errors.Is(headErr, plumbing.ErrReferenceNotFound) {
		return headErr
	}
	same := false
	if headErr == nil {
		if c, err := r.CommitObject(head.Hash()); err == nil {
			same = c.TreeHash == w.commit.TreeHash && !g.isFresh(r)
		}
	}
	switch {
	case force:
	case same:
		// the files stay as they are, with their changes
	default:
		if err := g.guard(r, w.commit); err != nil {
			return err
		}
	}
	if force || !same {
		if err := g.checkAttributes(r, w.commit); err != nil {
			return err
		}
		// a checkout by the name of the commit first writes the files, and
		// then moves HEAD away from its branch
		err := g.checkoutModules(r, w.commit, func() error {
			return r.tree.Checkout(&gogit.CheckoutOptions{Hash: w.commit.Hash, Force: true})
		})
		if err != nil {
			return err
		}
		if err := g.fixModes(r, w.commit); err != nil {
			return err
		}
	}
	ref := plumbing.NewHashReference(plumbing.HEAD, w.commit.Hash)
	if w.branch != "" {
		if w.create || w.reset {
			if err := r.Storer.SetReference(plumbing.NewHashReference(w.branch, w.commit.Hash)); err != nil {
				return err
			}
		}
		ref = plumbing.NewSymbolicReference(plumbing.HEAD, w.branch)
	}
	if err := r.Storer.SetReference(ref); err != nil {
		return err
	}
	if w.remote != "" {
		if err := g.follow(r, w.branch.Short(), w.remote, w.merge); err != nil {
			return err
		}
		if !quiet {
			fmt.Fprintf(g.out, "branch '%s' set up to track '%s/%s'.\n", w.branch.Short(), w.remote, w.merge.Short())
		}
	}
	switch {
	case quiet:
	case w.branch == "":
		g.notef("HEAD is now at %s %s", r.short(w.commit.Hash, g.abbrev(r)), subject(w.commit.Message))
	case w.create:
		g.notef("Switched to a new branch '%s'", w.branch.Short())
	case headErr == nil && head.Name() == w.branch:
		g.notef("Already on '%s'", w.branch.Short())
	default:
		g.notef("Switched to branch '%s'", w.branch.Short())
	}
	return nil
}

// follow makes the branch name follow the branch merge of the remote.
func (g *git) follow(r *repo, name, remote string, merge plumbing.ReferenceName) error {
	cfg, err := r.Config()
	if err != nil {
		return err
	}
	b := cfg.Branches[name]
	if b == nil {
		b = newBranch(name)
		cfg.Branches[name] = b
	}
	b.Remote, b.Merge = remote, merge
	return r.SetConfig(cfg)
}

// newBranchAt returns the place of a new branch at the revision start, or
// at HEAD when start is "". A branch of a remote is what the new one
// follows, unless noTrack is true.
func (g *git) newBranchAt(r *repo, name, start string, reset, noTrack bool) (*where, error) {
	if plumbing.ValidateBranchName(name) != nil {
		return nil, fatalf("'%s' is not a valid branch name", name)
	}
	w := &where{branch: plumbing.NewBranchReferenceName(name), create: true}
	if _, err := r.Reference(w.branch, true); err == nil {
		if !reset {
			return nil, fatalf("a branch named '%s' already exists", name)
		}
		w.create, w.reset = false, true
	}
	if start == "" {
		start = "HEAD"
	}
	var err error
	if w.commit, err = r.commitOf(start); err != nil {
		return nil, err
	}
	if ref, err := r.Reference(plumbing.ReferenceName("refs/remotes/"+start), true); err == nil && !noTrack {
		cfg, err := r.Config()
		if err != nil {
			return nil, err
		}
		for _, remote := range sortedKeys(cfg.Remotes) {
			if rest, ok := strings.CutPrefix(ref.Name().String(), "refs/remotes/"+remote+"/"); ok {
				w.remote, w.merge = remote, plumbing.NewBranchReferenceName(rest)
			}
		}
	}
	return w, nil
}

// placeOf returns the place that the name names: a branch, or a branch that
// one remote has, or with detach any commit. found is false when it names
// nothing.
func (g *git) placeOf(r *repo, name string, detach, guess bool) (w *where, found bool, err error) {
	if name == "-" {
		return nil, true, fatalf("git of hail does not keep the last branch, so '-' names none")
	}
	branch := plumbing.NewBranchReferenceName(name)
	if ref, err := r.Reference(branch, true); err == nil {
		c, err := r.peel(ref.Hash())
		if err != nil {
			return nil, true, err
		}
		return &where{branch: branch, commit: c}, true, nil
	}
	if c, err := r.commitOf(name); err == nil {
		if !detach {
			return nil, true, fatalf("a branch is expected, got '%s'. The option --detach goes to a commit", name)
		}
		return &where{commit: c}, true, nil
	} else if s := (*stop)(nil); !errors.As(err, &s) {
		return nil, true, err
	}
	if !guess {
		return nil, false, nil
	}
	cfg, err := r.Config()
	if err != nil {
		return nil, true, err
	}
	var from []string
	for _, remote := range sortedKeys(cfg.Remotes) {
		if _, err := r.Reference(plumbing.NewRemoteReferenceName(remote, name), true); err == nil {
			from = append(from, remote)
		}
	}
	switch len(from) {
	case 0:
		return nil, false, nil
	case 1:
		w, err := g.newBranchAt(r, name, from[0]+"/"+name, false, false)
		return w, true, err
	}
	return nil, true, fatalf("'%s' matched multiple (%d) remote tracking branches", name, len(from))
}

// checkout is the command checkout.
func (g *git) checkout(args []string) error {
	var create, reset, orphan string
	var detach, force, quiet, progress, noTrack, track, ours, theirs, recurse, noGuess bool
	ops, after, dashes, err := g.options("checkout", "go to a branch, a tag or a commit, or restore files", "[REVISION] [-- FILE...]", args, ox.Flags().
		Bool("ignore-other-worktrees", "accepted: the applet works in one work tree", ox.Bind(new(bool))).
		String("branch", "make the new branch NAME", ox.Spec("NAME"), ox.Short("b"), ox.ShortOnly(), ox.Bind(&create)).
		String("reset-branch", "make the branch NAME, or move it", ox.Spec("NAME"), ox.Short("B"), ox.ShortOnly(), ox.Bind(&reset)).
		Bool("detach", "go to the commit and not to the branch", ox.Short("d"), ox.Bind(&detach)).
		Bool("force", "drop the changes of the files", ox.Short("f"), ox.Bind(&force)).
		Bool("quiet", "write only errors", ox.Short("q"), ox.Bind(&quiet)).
		Bool("progress", "accepted, and does nothing", ox.Bind(&progress)).
		Bool("track", "follow the branch of the remote", ox.Short("t"), ox.Bind(&track)).
		Bool("no-track", "do not follow the branch of the remote", ox.Bind(&noTrack)).
		Bool("no-guess", "do not take the branch of a remote", ox.Bind(&noGuess)).
		Bool("recurse-submodules", "update the submodules too", ox.Bind(&recurse)).
		Bool("ours", "not supported", ox.Bind(&ours)).
		Bool("theirs", "not supported", ox.Bind(&theirs)).
		String("orphan", "not supported", ox.Spec("NAME"), ox.Bind(&orphan)))
	if err != nil {
		return err
	}
	if ours || theirs || orphan != "" {
		return fatalf("git of hail has no checkout with --ours, --theirs or --orphan")
	}
	r, err := g.openTree()
	if err != nil {
		return err
	}
	defer func() { _ = r.Close() }()
	if create != "" && reset != "" {
		return fatalf("options '-b' and '-B' cannot be used together")
	}
	if detach && len(ops)+len(after) == 0 {
		ops = []string{"HEAD"}
	}
	var w *where
	switch {
	case create != "" || reset != "":
		start := ""
		if len(ops) > 0 {
			start, ops = ops[0], ops[1:]
		}
		if len(ops)+len(after) > 0 {
			return fatalf("a new branch takes no files")
		}
		w, err = g.newBranchAt(r, create+reset, start, reset != "", noTrack)
	case len(after) > 0 && len(ops) > 0:
		return g.restoreFrom(r, ops[0], append(ops[1:], after...), gogit.HardReset)
	case len(after) > 0:
		return g.restoreFiles(r, after, quiet)
	case len(ops) == 0:
		if !force {
			return nil
		}
		// checkout -f drops the changes of the files
		var c *object.Commit
		if c, err = r.commitOf("HEAD"); err != nil {
			return err
		}
		return g.write(r, c)
	default:
		var found bool
		if track {
			_, short, ok := strings.Cut(ops[0], "/")
			if !ok {
				return fatalf("missing branch name. Try -b")
			}
			w, err = g.newBranchAt(r, short, ops[0], false, false)
			break
		}
		w, found, err = g.placeOf(r, ops[0], true, !noGuess && !dashes)
		if err != nil {
			return err
		}
		if !found {
			if dashes {
				return fatalf("invalid reference: %s", ops[0])
			}
			return g.restoreFiles(r, ops, quiet)
		}
		if len(ops) > 1 {
			return g.restoreFrom(r, ops[0], ops[1:], gogit.HardReset)
		}
		if detach {
			w = &where{commit: w.commit}
		}
	}
	if err != nil {
		return err
	}
	if err := g.goTo(r, w, force, quiet); err != nil {
		return err
	}
	if recurse {
		return g.updateSubmodules(r, &subOptions{init: true, recursive: true, quiet: quiet, force: force}, nil, 0)
	}
	return nil
}

// switchTo is the command switch.
func (g *git) switchTo(args []string) error {
	var create, reset string
	var detach, force, quiet, noTrack, noGuess, recurse bool
	ops, after, _, err := g.options("switch", "go to a branch", "[BRANCH]", args, ox.Flags().
		String("create", "make the new branch NAME", ox.Spec("NAME"), ox.Short("c"), ox.Bind(&create)).
		String("force-create", "make the branch NAME, or move it", ox.Spec("NAME"), ox.Short("C"), ox.Bind(&reset)).
		Bool("detach", "go to a commit, which has no branch", ox.Short("d"), ox.Bind(&detach)).
		Bool("discard-changes", "drop the changes of the files", ox.Short("f"), ox.Aliases("force"), ox.Bind(&force)).
		Bool("quiet", "write only errors", ox.Short("q"), ox.Bind(&quiet)).
		Bool("no-track", "do not follow the branch of the remote", ox.Bind(&noTrack)).
		Bool("no-guess", "do not take the branch of a remote", ox.Bind(&noGuess)).
		Bool("recurse-submodules", "update the submodules too", ox.Bind(&recurse)))
	if err != nil {
		return err
	}
	ops = append(ops, after...)
	r, err := g.openTree()
	if err != nil {
		return err
	}
	defer func() { _ = r.Close() }()
	var w *where
	switch {
	case create != "" && reset != "":
		return fatalf("options '-c' and '-C' cannot be used together")
	case len(ops) > 1:
		return fatalf("only one reference expected")
	case create != "" || reset != "":
		w, err = g.newBranchAt(r, create+reset, strings.Join(ops, ""), reset != "", noTrack)
	case len(ops) == 0:
		return fatalf("missing branch or commit argument")
	default:
		var found bool
		w, found, err = g.placeOf(r, ops[0], detach, !noGuess)
		if err == nil && !found {
			return fatalf("invalid reference: %s", ops[0])
		}
		if err == nil && detach {
			w = &where{commit: w.commit}
		}
	}
	if err != nil {
		return err
	}
	if err := g.goTo(r, w, force, quiet); err != nil {
		return err
	}
	if recurse {
		return g.updateSubmodules(r, &subOptions{init: true, recursive: true, quiet: quiet, force: force}, nil, 0)
	}
	return nil
}

// tracked returns the entries of the index that the paths name. A path that
// names none is an error.
func (g *git) tracked(r *repo, args []string) ([]*index.Entry, error) {
	list, err := g.specsHere(r, args)
	if err != nil {
		return nil, err
	}
	idx, err := r.Storer.Index()
	if err != nil {
		return nil, err
	}
	var out []*index.Entry
	seen := make([]bool, len(list))
	for _, e := range idx.Entries {
		ok := false
		for i := range list {
			if list.one(i, e.Name) {
				seen[i], ok = true, true
			}
		}
		if ok && list.match(e.Name) {
			out = append(out, e)
		}
	}
	if i := list.missed(seen); i >= 0 {
		return nil, errorf("pathspec '%s' did not match any file(s) known to git", args[i])
	}
	return out, nil
}

// restoreFiles writes the files args of the work tree again, from the
// index. go-git restores a file from HEAD only, so a file with a staged
// change is an error.
func (g *git) restoreFiles(r *repo, args []string, quiet bool) error {
	entries, err := g.tracked(r, args)
	if err != nil {
		return err
	}
	st, err := r.tree.Status()
	if err != nil {
		return err
	}
	var files, staged []string
	for _, e := range entries {
		s, ok := st[e.Name]
		if !ok || e.Mode == filemode.Submodule {
			continue
		}
		switch {
		case s.Staging != gogit.Unmodified:
			staged = append(staged, e.Name)
		case s.Worktree != gogit.Unmodified:
			files = append(files, e.Name)
		}
	}
	if len(staged) > 0 {
		return errorf("these files have staged changes, and the library go-git restores a file only from the last commit:%s\n"+
			"'git restore --staged FILE' takes a file out of the next commit first.", g.nameList(r, staged))
	}
	if len(files) > 0 {
		head, err := r.commitOf("HEAD")
		if err != nil {
			return err
		}
		if err := r.tree.Reset(&gogit.ResetOptions{Commit: head.Hash, Mode: gogit.HardReset, Files: files}); err != nil {
			return err
		}
		if err := g.fixModes(r, head); err != nil {
			return err
		}
	}
	if !quiet && len(entries) > 0 {
		g.notef("Updated %d %s from the index", len(files), plural(len(files), "path"))
	}
	return nil
}

// plural returns the word with an s when n is not 1.
func plural(n int, word string) string {
	if n == 1 {
		return word
	}
	return word + "s"
}

// restore is the command restore.
func (g *git) restore(args []string) error {
	var staged, worktree, quiet bool
	var source string
	ops, after, _, err := g.options("restore", "restore files of the work tree", "FILE...", args, ox.Flags().
		Bool("staged", "take the changes of the files out of the next commit", ox.Short("S"), ox.Bind(&staged)).
		Bool("worktree", "restore the files of the work tree, as without an option", ox.Short("W"), ox.Bind(&worktree)).
		String("source", "only HEAD is supported", ox.Spec("REVISION"), ox.Short("s"), ox.Bind(&source)).
		Bool("quiet", "write only errors", ox.Short("q"), ox.Bind(&quiet)))
	if err != nil {
		return err
	}
	ops = append(ops, after...)
	if len(ops) == 0 {
		return fatalf("you must specify path(s) to restore")
	}
	r, err := g.openTree()
	if err != nil {
		return err
	}
	defer func() { _ = r.Close() }()
	switch {
	case !staged && source == "":
		return g.restoreFiles(r, ops, true)
	case !staged:
		// go-git restores both the file and the next commit
		list, err := g.specsHere(r, ops)
		if err != nil {
			return err
		}
		tracked, _, err := g.changes(r, list, false)
		if err != nil {
			return err
		}
		for _, c := range tracked {
			if c.x != ' ' {
				return errorf("'%s' has a staged change, which the library go-git would drop too. The option --staged does that", c.name)
			}
		}
		worktree = true
	}
	if source == "" {
		source = "HEAD"
	}
	mode := gogit.MixedReset
	if worktree {
		mode = gogit.HardReset
	}
	return g.restoreFrom(r, source, ops, mode)
}

// restoreFrom restores the files args from the commit rev, which must be the
// one of HEAD: go-git moves the branch to any other commit.
func (g *git) restoreFrom(r *repo, rev string, args []string, mode gogit.ResetMode) error {
	head, err := r.commitOf("HEAD")
	if err != nil {
		return err
	}
	c, err := r.commitOf(rev)
	if err != nil {
		return err
	}
	if c.Hash != head.Hash {
		return fatalf("the library go-git cannot restore files from another commit. 'git show %s:FILE' prints one", rev)
	}
	// a file that is in HEAD only, because its removal is staged, counts
	names, err := g.namesOf(r, head, args)
	if err != nil || len(names) == 0 {
		return err
	}
	if err := r.tree.Reset(&gogit.ResetOptions{Commit: head.Hash, Mode: mode, Files: names}); err != nil {
		return err
	}
	return g.fixModes(r, head)
}

// namesOf returns the files with a staged or an unstaged change that the
// paths args name, in the index or in the commit head.
func (g *git) namesOf(r *repo, head *object.Commit, args []string) ([]string, error) {
	list, err := g.specsHere(r, args)
	if err != nil {
		return nil, err
	}
	st, err := r.tree.Status()
	if err != nil {
		return nil, err
	}
	var names []string
	for name, s := range st {
		if s.Worktree != gogit.Untracked && list.match(name) {
			names = append(names, name)
		}
	}
	tree, err := head.Tree()
	if err != nil {
		return nil, err
	}
	for i := range list {
		p := list[i].path
		if p == "" || list[i].exclude || slices.ContainsFunc(names, func(n string) bool { return list.one(i, n) }) {
			continue
		}
		if _, err := tree.FindEntry(p); err == nil {
			continue
		}
		if _, err := g.tracked(r, args[i:i+1]); err != nil {
			return nil, err
		}
	}
	sort.Strings(names)
	return names, nil
}

// reset is the command reset.
func (g *git) reset(args []string) error {
	var hard, soft, mixed, merge, keep, quiet, recurse bool
	ops, after, _, err := g.options("reset", "move the branch, or take files out of the next commit", "[REVISION] [-- FILE...]", args, ox.Flags().
		Bool("hard", "change the files too, and drop their changes", ox.Bind(&hard)).
		Bool("soft", "keep the files and the next commit", ox.Bind(&soft)).
		Bool("mixed", "keep the files, as without an option", ox.Bind(&mixed)).
		Bool("merge", "not supported", ox.Bind(&merge)).
		Bool("keep", "not supported", ox.Bind(&keep)).
		Bool("recurse-submodules", "with --hard, update the submodules too", ox.Bind(&recurse)).
		Bool("quiet", "write only errors", ox.Short("q"), ox.Bind(&quiet)))
	if err != nil {
		return err
	}
	switch {
	case merge || keep:
		return fatalf("git of hail has reset with --hard, --soft and --mixed only")
	case hard && soft || hard && mixed || soft && mixed:
		return fatalf("--hard, --soft and --mixed cannot be used together")
	}
	r, err := g.openTree()
	if err != nil {
		return err
	}
	defer func() { _ = r.Close() }()
	rev := "HEAD"
	var c *object.Commit
	if len(ops) > 0 {
		if c, err = r.commitOf(ops[0]); err == nil {
			rev, ops = ops[0], ops[1:]
		} else if _, serr := g.tracked(r, ops[:1]); serr != nil {
			return err
		}
	}
	if files := append(ops, after...); len(files) > 0 {
		if hard || soft || mixed {
			return fatalf("Cannot do a reset with --hard, --soft or --mixed and paths.")
		}
		return g.restoreFrom(r, rev, files, gogit.MixedReset)
	}
	if c == nil {
		if c, err = r.commitOf(rev); err != nil {
			return err
		}
	}
	if hard {
		if err := g.write(r, c); err != nil {
			return err
		}
		if !quiet {
			fmt.Fprintf(g.out, "HEAD is now at %s %s\n", r.short(c.Hash, g.abbrev(r)), subject(c.Message))
		}
		if recurse {
			return g.updateSubmodules(r, &subOptions{init: true, recursive: true, quiet: quiet, force: true}, nil, 0)
		}
		return nil
	}
	mode := gogit.MixedReset
	if soft {
		mode = gogit.SoftReset
	}
	return r.tree.Reset(&gogit.ResetOptions{Commit: c.Hash, Mode: mode})
}

// cleanTree is the command clean. It lists the files itself, because go-git
// cannot say what it would remove and keeps the ignored files.
func (g *git) cleanTree(args []string) error {
	var dry, force, dirs, ignored, onlyIgnored, quiet, ask bool
	forced := 0
	ops, after, _, err := g.options("clean", "remove files that are not tracked", "[FILE]...", args, ox.Flags().
		Bool("dry-run", "only list the files", ox.Short("n"), ox.Bind(&dry)).
		Hook("force", "remove the files", func(*ox.Context) { forced++ }, ox.Short("f")).
		Bool("dirs", "remove folders too", ox.Short("d"), ox.ShortOnly(), ox.Bind(&dirs)).
		Bool("ignored", "remove ignored files too", ox.Short("x"), ox.ShortOnly(), ox.Bind(&ignored)).
		Bool("only-ignored", "remove only ignored files", ox.Short("X"), ox.ShortOnly(), ox.Bind(&onlyIgnored)).
		Bool("interactive", "not supported", ox.Short("i"), ox.Bind(&ask)).
		Bool("quiet", "write only errors", ox.Short("q"), ox.Bind(&quiet)))
	if err != nil {
		return err
	}
	force = forced > 0
	switch {
	case ask:
		return fatalf("git of hail has no clean with a menu")
	case ignored && onlyIgnored:
		return fatalf("options '-x' and '-X' cannot be used together")
	}
	r, err := g.openTree()
	if err != nil {
		return err
	}
	defer func() { _ = r.Close() }()
	if !force && !dry && g.isTrue(r, "clean.requireforce", true) {
		return fatalf("clean.requireForce is true and -f not given: refusing to clean")
	}
	args = append(ops, after...)
	if len(args) == 0 && r.prefix != "" {
		args = []string{"."}
	}
	list, err := g.specsHere(r, args)
	if err != nil {
		return err
	}
	c := &cleanRun{g: g, r: r, specs: list, dirs: dirs || len(args) > 0 && len(ops)+len(after) > 0, ignored: ignored || onlyIgnored, only: onlyIgnored,
		nested: forced > 1, dry: dry, quiet: quiet, files: map[string]bool{}, folders: map[string]bool{}}
	idx, err := r.Storer.Index()
	if err != nil {
		return err
	}
	for _, e := range idx.Entries {
		c.files[e.Name] = true
		for d := path.Dir(e.Name); d != "." && !c.folders[d]; d = path.Dir(d) {
			c.folders[d] = true
		}
	}
	st, err := r.tree.Status()
	if err != nil {
		return err
	}
	c.status = st
	_, err = c.walk("", 0)
	for _, l := range c.lines {
		fmt.Fprintln(g.out, l)
	}
	if err != nil {
		return err
	}
	if c.failed {
		return &stop{status: 1}
	}
	return nil
}

// cleanRun is one run of clean.
type cleanRun struct {
	g     *git
	r     *repo
	specs specs
	// files holds the tracked files, and folders the folders above them.
	files, folders             map[string]bool
	status                     gogit.Status
	dirs, ignored, only        bool
	nested, dry, quiet, failed bool
	// lines is the list of what is removed. The line of a folder takes
	// the place of the lines of its files, as in Git.
	lines []string
}

// walk removes what it can in the folder dir, whose name is relative to
// the top. It reports whether the folder is then empty.
func (c *cleanRun) walk(dir string, depth int) (empty bool, err error) {
	if depth > 1000 {
		return false, fatalf("too many folders in '%s'", dir)
	}
	list, err := c.r.work.ReadDir(dir)
	if err != nil {
		return false, err
	}
	empty = true
	for _, e := range list {
		name := path.Join(dir, e.Name())
		if strings.EqualFold(e.Name(), ".git") {
			empty = false
			continue
		}
		if c.files[name] {
			empty = false
			continue
		}
		if e.IsDir() {
			gone, err := c.folder(name, depth)
			if err != nil {
				return false, err
			}
			empty = empty && gone
			continue
		}
		s, listed := c.status[name]
		untracked := listed && s.Worktree == gogit.Untracked
		take := untracked && !c.only || !untracked && c.ignored
		if !take || !c.specs.match(name) {
			empty = false
			continue
		}
		if !c.remove(name, false) {
			empty = false
		}
	}
	return empty, nil
}

// folder cleans the folder name, and removes it when nothing is left.
func (c *cleanRun) folder(name string, depth int) (gone bool, err error) {
	if _, err := c.r.work.Lstat(name + "/.git"); err == nil && !c.nested {
		// another repository, which Git removes only with -ff
		if !c.folders[name] && !c.quiet && c.dirs && c.specs.match(name) {
			c.lines = append(c.lines, "Skipping repository "+c.g.quotePath(c.r, c.r.relative(name)+"/"))
		}
		return false, nil
	}
	has := c.folders[name]
	if !has && !c.dirs {
		return false, nil
	}
	before := len(c.lines)
	empty, err := c.walk(name, depth+1)
	if err != nil || !empty || has || !c.specs.match(name) || c.only && !c.dirs {
		return false, err
	}
	inside := c.lines[before:]
	c.lines = c.lines[:before:before]
	if !c.remove(name, true) {
		c.lines = append(c.lines, inside...)
		return false, nil
	}
	return true, nil
}

// remove removes the file or the empty folder name, or only names it.
func (c *cleanRun) remove(name string, dir bool) bool {
	show := c.g.quotePath(c.r, c.r.relative(name))
	if dir {
		show += "/"
	}
	if c.dry {
		c.lines = append(c.lines, "Would remove "+show)
		return true
	}
	if err := c.r.work.Remove(name); err != nil && !errors.Is(err, fs.ErrNotExist) {
		c.g.notef("warning: failed to remove %s: %s", show, errText(err))
		c.failed = true
		return false
	}
	if !c.quiet {
		c.lines = append(c.lines, "Removing "+show)
	}
	return true
}

// copyBlob writes the content of the object h to w.
func (r *repo) copyBlob(w io.Writer, h plumbing.Hash) error {
	b, err := r.BlobObject(h)
	if err != nil {
		return err
	}
	rd, err := b.Reader()
	if err != nil {
		return err
	}
	_, err = io.Copy(w, rd)
	return errors.Join(err, rd.Close())
}
