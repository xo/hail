//go:build !tinygo && !js && !wasip1

package git

import (
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	gogit "github.com/go-git/go-git/v6"
	"github.com/go-git/go-git/v6/config"
	"github.com/go-git/go-git/v6/plumbing"
	"github.com/go-git/go-git/v6/plumbing/object"
	"github.com/xo/ox"
)

// newBranch returns the settings of the branch name.
func newBranch(name string) *config.Branch { return &config.Branch{Name: name} }

// branch is the command branch.
func (g *git) branch(args []string) error {
	var all, remotes, verbose, current, list, del, delForce, move, moveForce, force, quiet, noTrack bool
	var upstream, contains, format, sorted string
	ops, after, _, err := g.options("branch", "list, make or delete branches", "[NAME [REVISION]]", args, ox.Flags().
		Bool("all", "list the branches of the remotes too", ox.Short("a"), ox.Bind(&all)).
		Bool("remotes", "list the branches of the remotes only", ox.Short("r"), ox.Bind(&remotes)).
		Bool("verbose", "show the last commit of each branch", ox.Short("v"), ox.Bind(&verbose)).
		Bool("show-current", "write the name of the current branch", ox.Bind(&current)).
		Bool("list", "list the branches that match a pattern", ox.Short("l"), ox.Bind(&list)).
		Bool("delete", "delete a branch that HEAD contains", ox.Short("d"), ox.Bind(&del)).
		Bool("delete-force", "delete a branch", ox.Short("D"), ox.ShortOnly(), ox.Bind(&delForce)).
		Bool("move", "rename a branch", ox.Short("m"), ox.Bind(&move)).
		Bool("move-force", "rename a branch, and replace another one", ox.Short("M"), ox.ShortOnly(), ox.Bind(&moveForce)).
		Bool("force", "move a branch that is there", ox.Short("f"), ox.Bind(&force)).
		Bool("quiet", "write only errors", ox.Short("q"), ox.Bind(&quiet)).
		Bool("no-track", "do not follow the branch of the remote", ox.Bind(&noTrack)).
		String("set-upstream-to", "follow the branch UPSTREAM", ox.Spec("UPSTREAM"), ox.Short("u"), ox.Bind(&upstream)).
		String("contains", "not supported", ox.Spec("REVISION"), ox.Bind(&contains)).
		String("format", "not supported", ox.Spec("FORMAT"), ox.Bind(&format)).
		String("sort", "not supported", ox.Spec("KEY"), ox.Bind(&sorted)))
	if err != nil {
		return err
	}
	ops = append(ops, after...)
	if contains != "" || format != "" || sorted != "" {
		return fatalf("git of hail has no branch with --contains, --format or --sort")
	}
	r, err := g.open()
	if err != nil {
		return err
	}
	defer func() { _ = r.Close() }()
	head, err := r.Reference(plumbing.HEAD, false)
	if err != nil {
		return err
	}
	switch {
	case current:
		if head.Type() == plumbing.SymbolicReference {
			fmt.Fprintln(g.out, head.Target().Short())
		}
		return nil
	case del || delForce:
		return g.deleteBranches(r, head, ops, delForce || force, remotes, quiet)
	case move || moveForce:
		return g.renameBranch(r, head, ops, moveForce || force)
	case upstream != "":
		if len(ops) > 1 {
			return fatalf("too many arguments to set new upstream")
		}
		name := ""
		if len(ops) == 1 {
			name = ops[0]
		} else if head.Type() == plumbing.SymbolicReference {
			name = head.Target().Short()
		}
		if _, err := r.Reference(plumbing.NewBranchReferenceName(name), true); err != nil {
			return fatalf("branch '%s' does not exist", name)
		}
		w, err := g.newBranchAt(r, name, upstream, true, false)
		if err != nil {
			return err
		}
		if w.remote == "" {
			return fatalf("the requested upstream branch '%s' does not exist", upstream)
		}
		if err := g.follow(r, name, w.remote, w.merge); err != nil {
			return err
		}
		if !quiet {
			fmt.Fprintf(g.out, "branch '%s' set up to track '%s'.\n", name, upstream)
		}
		return nil
	case len(ops) > 0 && !list && !all && !remotes:
		if len(ops) > 2 {
			return usagef("too many arguments")
		}
		w, err := g.newBranchAt(r, ops[0], strings.Join(ops[1:], ""), force, noTrack)
		if err != nil {
			return err
		}
		if head.Type() == plumbing.SymbolicReference && head.Target() == w.branch {
			return fatalf("cannot force update the branch '%s' used by worktree at '%s'", ops[0], hostTop(r.top))
		}
		if err := r.Storer.SetReference(plumbing.NewHashReference(w.branch, w.commit.Hash)); err != nil {
			return err
		}
		if w.remote == "" {
			return nil
		}
		return g.follow(r, ops[0], w.remote, w.merge)
	}
	return g.listBranches(r, head, ops, all || !remotes, all || remotes, verbose)
}

// listBranches is branch without a name.
func (g *git) listBranches(r *repo, head *plumbing.Reference, patterns []string, local, remote, verbose bool) error {
	type row struct {
		mark, name, to string
		hash           plumbing.Hash
	}
	var rows []row
	now, err := r.refsNow()
	if err != nil {
		return err
	}
	match := func(name string) bool {
		return len(patterns) == 0 || slices.ContainsFunc(patterns, func(p string) bool { return glob(p, name) })
	}
	digits := g.abbrev(r)
	if local {
		if head.Type() == plumbing.HashReference && len(patterns) == 0 {
			rows = append(rows, row{"* ", "(HEAD detached at " + r.short(head.Hash(), digits) + ")", "", head.Hash()})
		}
		for _, name := range sortedKeys(now) {
			short, ok := strings.CutPrefix(name, "refs/heads/")
			if !ok || !match(short) {
				continue
			}
			mark := "  "
			if head.Type() == plumbing.SymbolicReference && head.Target().String() == name {
				mark = "* "
			}
			rows = append(rows, row{mark, short, "", now[name]})
		}
	}
	if remote {
		cfg, err := r.Config()
		if err != nil {
			return err
		}
		for _, rem := range sortedKeys(cfg.Remotes) {
			name := plumbing.NewRemoteHEADReferenceName(rem)
			if ref, err := r.Reference(name, false); err == nil && ref.Type() == plumbing.SymbolicReference {
				now[name.String()] = plumbing.ZeroHash
			}
		}
		for _, name := range sortedKeys(now) {
			short, ok := strings.CutPrefix(name, "refs/remotes/")
			if !ok || !match(short) {
				continue
			}
			to := ""
			if now[name].IsZero() {
				ref, err := r.Reference(plumbing.ReferenceName(name), false)
				if err != nil {
					return err
				}
				to = " -> " + ref.Target().Short()
			}
			if local {
				short = "remotes/" + short
			}
			rows = append(rows, row{"  ", short, to, now[name]})
		}
	}
	wide := 0
	for _, w := range rows {
		wide = max(wide, len([]rune(w.name)))
	}
	for _, w := range rows {
		if !verbose || w.to != "" {
			fmt.Fprintf(g.out, "%s%s%s\n", w.mark, w.name, w.to)
			continue
		}
		c, err := r.peel(w.hash)
		if err != nil {
			return err
		}
		fmt.Fprintf(g.out, "%s%-*s %s %s\n", w.mark, wide, w.name, r.short(c.Hash, digits), subject(c.Message))
	}
	return nil
}

// deleteBranches is branch -d and -D.
func (g *git) deleteBranches(r *repo, head *plumbing.Reference, names []string, force, remotes, quiet bool) error {
	if len(names) == 0 {
		return fatalf("branch name required")
	}
	failed := false
	for _, name := range names {
		full := plumbing.NewBranchReferenceName(name)
		if remotes {
			full = plumbing.ReferenceName("refs/remotes/" + name)
		}
		ref, err := r.Reference(full, true)
		if err != nil {
			g.notef("error: branch '%s' not found", name)
			failed = true
			continue
		}
		if head.Type() == plumbing.SymbolicReference && head.Target() == full {
			g.notef("error: cannot delete branch '%s' used by worktree at '%s'", name, hostTop(r.top))
			failed = true
			continue
		}
		if !force && !remotes {
			against := plumbing.ZeroHash
			if up, err := r.upstream(name); err == nil {
				against = up.Hash()
			} else if h, err := r.Head(); err == nil {
				against = h.Hash()
			}
			merged := false
			if !against.IsZero() {
				if merged, _, err = r.isAncestor(ref.Hash(), against); err != nil {
					return err
				}
			}
			if !merged {
				g.notef("error: the branch '%s' is not fully merged. 'git branch -D %s' deletes it", name, name)
				failed = true
				continue
			}
		}
		if err := r.Storer.RemoveReference(full); err != nil {
			return err
		}
		if err := r.DeleteBranch(name); err != nil && !errors.Is(err, gogit.ErrBranchNotFound) {
			return err
		}
		if !quiet {
			fmt.Fprintf(g.out, "Deleted branch %s (was %s).\n", name, r.short(ref.Hash(), g.abbrev(r)))
		}
	}
	if failed {
		return &stop{status: 1}
	}
	return nil
}

// renameBranch is branch -m and -M.
func (g *git) renameBranch(r *repo, head *plumbing.Reference, names []string, force bool) error {
	var from, to string
	switch len(names) {
	case 1:
		if head.Type() != plumbing.SymbolicReference {
			return fatalf("cannot rename the current branch while not on any")
		}
		from, to = head.Target().Short(), names[0]
	case 2:
		from, to = names[0], names[1]
	default:
		return fatalf("branch name required")
	}
	if plumbing.ValidateBranchName(to) != nil {
		return fatalf("'%s' is not a valid branch name", to)
	}
	if from == to {
		return nil
	}
	old, now := plumbing.NewBranchReferenceName(from), plumbing.NewBranchReferenceName(to)
	if _, err := r.Reference(now, true); err == nil && !force {
		return fatalf("a branch named '%s' already exists", to)
	}
	current := head.Type() == plumbing.SymbolicReference && head.Target() == old
	ref, err := r.Reference(old, true)
	switch {
	case err == nil:
		// the new name comes first, so that no commit is without a name
		if strings.HasPrefix(to, from+"/") || strings.HasPrefix(from, to+"/") {
			return fatalf("git of hail cannot rename '%s' to '%s', because one name is a folder of the other", from, to)
		}
		if err := r.Storer.SetReference(plumbing.NewHashReference(now, ref.Hash())); err != nil {
			return err
		}
	case !current:
		return fatalf("no branch named '%s'", from)
	}
	if current {
		if err := r.Storer.SetReference(plumbing.NewSymbolicReference(plumbing.HEAD, now)); err != nil {
			return err
		}
	}
	if ref != nil {
		if err := r.Storer.RemoveReference(old); err != nil {
			return err
		}
	}
	cfg, err := r.Config()
	if err != nil {
		return err
	}
	if b := cfg.Branches[from]; b != nil {
		n := newBranch(to)
		n.Remote, n.Merge, n.Rebase = b.Remote, b.Merge, b.Rebase
		delete(cfg.Branches, from)
		cfg.Branches[to] = n
		return r.SetConfig(cfg)
	}
	return nil
}

// tag is the command tag.
func (g *git) tag(args []string) error {
	var list, del, annotate, force, sign, noSign bool
	var points, sorted, contains, format string
	var messages []string
	ops, after, _, err := g.options("tag", "list, make or delete tags", "[NAME [REVISION]]", args, ox.Flags().
		Bool("list", "list the tags that match a pattern", ox.Short("l"), ox.Bind(&list)).
		Bool("delete", "delete tags", ox.Short("d"), ox.Bind(&del)).
		Bool("annotate", "make a tag with a message", ox.Short("a"), ox.Bind(&annotate)).
		Slice("message", "the message of the tag", ox.Spec("TEXT"), ox.Short("m"), ox.Bind(&messages)).
		Bool("force", "replace a tag", ox.Short("f"), ox.Bind(&force)).
		String("points-at", "list the tags of one commit", ox.Spec("REVISION"), ox.Bind(&points)).
		Bool("sign", "not supported", ox.Short("s"), ox.Bind(&sign)).
		Bool("no-sign", "make a tag without a signature", ox.Bind(&noSign)).
		String("sort", "only refname is supported", ox.Spec("KEY"), ox.Bind(&sorted)).
		String("contains", "not supported", ox.Spec("REVISION"), ox.Bind(&contains)).
		String("format", "not supported", ox.Spec("FORMAT"), ox.Bind(&format)))
	if err != nil {
		return err
	}
	ops = append(ops, after...)
	reverse := sorted == "-refname"
	switch {
	case contains != "" || format != "" || sorted != "" && sorted != "refname" && !reverse:
		return fatalf("git of hail has no tag with --contains, --format or --sort=%s", sorted)
	case sign:
		return fatalf("git of hail signs no tags")
	}
	r, err := g.open()
	if err != nil {
		return err
	}
	defer func() { _ = r.Close() }()
	now, err := r.refsNow()
	if err != nil {
		return err
	}
	switch {
	case del:
		failed := false
		for _, name := range ops {
			h, ok := now["refs/tags/"+name]
			if !ok {
				g.notef("error: tag '%s' not found.", name)
				failed = true
				continue
			}
			if err := r.Storer.RemoveReference(plumbing.NewTagReferenceName(name)); err != nil {
				return err
			}
			fmt.Fprintf(g.out, "Deleted tag '%s' (was %s)\n", name, r.short(h, g.abbrev(r)))
		}
		if failed {
			return &stop{status: 1}
		}
		return nil
	case len(ops) == 0 || list || points != "":
		var at plumbing.Hash
		if points != "" {
			if at, err = r.resolve(points); err != nil {
				return err
			}
			if at, err = r.peelTo(at.String(), "", points); err != nil {
				return err
			}
		}
		names := sortedKeys(now)
		if reverse {
			slices.Reverse(names)
		}
		for _, name := range names {
			short, ok := strings.CutPrefix(name, "refs/tags/")
			if !ok || len(ops) > 0 && !slices.ContainsFunc(ops, func(p string) bool { return glob(p, short) }) {
				continue
			}
			if points != "" {
				if h, err := r.peelTo(now[name].String(), "", name); err != nil || h != at {
					continue
				}
			}
			fmt.Fprintln(g.out, short)
		}
		return nil
	case len(ops) > 2:
		return fatalf("too many arguments")
	}
	name, rev := ops[0], "HEAD"
	if len(ops) == 2 {
		rev = ops[1]
	}
	if !validName("refs/tags/"+name) || strings.HasPrefix(name, "-") {
		return fatalf("'%s' is not a valid tag name.", name)
	}
	h, err := r.resolve(rev)
	if err != nil {
		return err
	}
	if _, ok := now["refs/tags/"+name]; ok && !force {
		return fatalf("tag '%s' already exists", name)
	}
	if !annotate && len(messages) == 0 {
		if g.isTrue(r, "tag.gpgsign", false) && !noSign {
			return fatalf("tag.gpgSign is on, and git of hail signs no tags. The option --no-sign makes one without a signature")
		}
		return r.Storer.SetReference(plumbing.NewHashReference(plumbing.NewTagReferenceName(name), h))
	}
	if len(messages) == 0 {
		return fatalf("git of hail starts no editor. Give the message with -m")
	}
	if (g.isTrue(r, "tag.gpgsign", false) || g.isTrue(r, "tag.forcesignannotated", false)) && !noSign {
		return fatalf("the configuration asks for a signature, and git of hail signs no tags. The option --no-sign makes one without a signature")
	}
	who, err := g.signature(r, "COMMITTER")
	if err != nil {
		return err
	}
	o, err := r.Object(plumbing.AnyObject, h)
	if err != nil {
		return err
	}
	t := &object.Tag{Name: name, Tagger: *who, Message: tidy(strings.Join(messages, "\n\n")), TargetType: o.Type(), Target: h}
	obj := r.Storer.NewEncodedObject()
	if err := t.Encode(obj); err != nil {
		return err
	}
	th, err := r.Storer.SetEncodedObject(obj)
	if err != nil {
		return err
	}
	return r.Storer.SetReference(plumbing.NewHashReference(plumbing.NewTagReferenceName(name), th))
}

// revParse is the command rev-parse. Its options and revisions mix, and each
// one writes a line, so it reads them itself.
func (g *git) revParse(args []string) error {
	var verify, quiet, abbrevRef, symbolic, plain bool
	short := 0
	var r *repo
	var at place
	var perr error
	at, perr = g.find()
	open := func() (*repo, error) {
		if perr != nil {
			return nil, perr
		}
		if r == nil {
			var err error
			if r, err = g.openAt(at); err != nil {
				return nil, err
			}
		}
		return r, nil
	}
	dot := func() string {
		if g.gitDir != "" {
			return g.gitDir
		}
		cwd := g.clean(g.inv.Dir)
		switch {
		case at.git == cwd:
			return "."
		case at.git == strings.TrimRight(cwd, "/")+"/.git":
			return ".git"
		}
		return hostTop(at.git)
	}
	seen := 0
	for _, a := range args {
		name, value, _ := strings.Cut(a, "=")
		if plain {
			// a revision, also when it has the form of an option
			name = ""
		}
		switch name {
		case "--end-of-options":
			plain = true
			continue
		case "--verify":
			verify = true
			continue
		case "-q", "--quiet":
			quiet = true
			continue
		case "--short":
			short = -1
			if value != "" {
				n, err := strconv.Atoi(value)
				if err != nil {
					return fatalf("'%s' is not a number of digits", value)
				}
				short = max(4, n)
			}
			verify = true
			continue
		case "--abbrev-ref":
			abbrevRef = true
			continue
		case "--symbolic-full-name", "--symbolic":
			symbolic = true
			continue
		case "--revs-only", "--default", "--path-format", "--sq", "--not", "--flags", "--no-revs", "--branches", "--tags", "--remotes", "--all", "--parseopt", "--sq-quote", "--local-env-vars":
			return usagef("git of hail has no rev-parse %s", name)
		case "--help", "-h":
			fmt.Fprint(g.out, "Usage: git rev-parse [--short[=N]] [--abbrev-ref] [--verify] [-q] [REVISION]...\n"+
				"   or: git rev-parse --show-toplevel | --show-prefix | --show-cdup | --git-dir\n"+
				"                     | --absolute-git-dir | --git-common-dir | --is-inside-work-tree\n"+
				"                     | --is-inside-git-dir | --is-bare-repository | --is-shallow-repository\n"+
				"                     | --show-superproject-working-tree | --show-object-format\n")
			return nil
		}
		if name == "--" {
			return usagef("git of hail has no rev-parse with '--'")
		}
		if strings.HasPrefix(a, "--") && !plain {
			if perr != nil {
				return perr
			}
			if err := g.fact(name, at, dot, open); err != nil {
				return err
			}
			continue
		}
		seen++
		if verify && seen > 1 {
			return fatalf("Needed a single revision")
		}
		r, err := open()
		if err != nil {
			return err
		}
		if err := g.parseOne(r, a, abbrevRef, symbolic, short); err != nil {
			var s *stop
			if quiet && errors.As(err, &s) {
				return &stop{status: 1}
			}
			if verify && errors.As(err, &s) {
				return fatalf("Needed a single revision")
			}
			return err
		}
	}
	if verify && seen == 0 {
		if quiet {
			return &stop{status: 1}
		}
		return fatalf("Needed a single revision")
	}
	if perr != nil {
		return perr
	}
	return nil
}

// parseOne writes what the revision a names.
func (g *git) parseOne(r *repo, a string, abbrevRef, symbolic bool, short int) error {
	if abbrevRef || symbolic {
		full, err := r.fullName(a)
		if err != nil {
			return err
		}
		switch {
		case full == "" && symbolic && !abbrevRef:
			return nil
		case full == "":
		case abbrevRef:
			fmt.Fprintln(g.out, full.Short())
			return nil
		default:
			fmt.Fprintln(g.out, full)
			return nil
		}
	}
	if rest, ok := strings.CutPrefix(a, "^"); ok {
		h, err := r.resolve(rest)
		if err != nil {
			return err
		}
		fmt.Fprintf(g.out, "^%s\n", h)
		return nil
	}
	if b, c, ok := strings.Cut(a, ".."); ok && !strings.HasPrefix(c, ".") {
		if b == "" {
			b = "HEAD"
		}
		if c == "" {
			c = "HEAD"
		}
		from, err := r.resolve(b)
		if err != nil {
			return err
		}
		to, err := r.resolve(c)
		if err != nil {
			return err
		}
		fmt.Fprintf(g.out, "%s\n^%s\n", to, from)
		return nil
	}
	h, err := r.objectOf(a)
	if err != nil {
		return err
	}
	switch {
	case short < 0:
		fmt.Fprintln(g.out, r.short(h, g.abbrev(r)))
	case short > 0:
		fmt.Fprintln(g.out, r.short(h, short))
	default:
		fmt.Fprintln(g.out, h)
	}
	return nil
}

// objectOf returns the object that a names, also in the form REVISION:FILE.
func (r *repo) objectOf(a string) (plumbing.Hash, error) {
	base, p, ok := strings.Cut(a, ":")
	if !ok {
		return r.resolve(a)
	}
	if base == "" {
		idx, err := r.Storer.Index()
		if err != nil {
			return plumbing.ZeroHash, err
		}
		e, err := idx.Entry(p)
		if err != nil {
			return plumbing.ZeroHash, fatalf("path '%s' does not exist in the index", p)
		}
		return e.Hash, nil
	}
	c, err := r.commitOf(base)
	if err != nil {
		return plumbing.ZeroHash, err
	}
	if rest, ok := strings.CutPrefix(p, "./"); ok {
		p = r.prefix + rest
	}
	if p = strings.TrimSuffix(p, "/"); p == "" {
		return c.TreeHash, nil
	}
	t, err := c.Tree()
	if err != nil {
		return plumbing.ZeroHash, err
	}
	e, err := t.FindEntry(p)
	if err != nil {
		return plumbing.ZeroHash, fatalf("path '%s' does not exist in '%s'", p, base)
	}
	return e.Hash, nil
}

// fullName returns the reference that the revision a names, or "" when it
// names a commit in another way.
func (r *repo) fullName(a string) (plumbing.ReferenceName, error) {
	if base, up, ok := strings.Cut(a, "@{"); ok && (up == "u}" || up == "upstream}") {
		ref, err := r.upstream(base)
		if err != nil {
			return "", err
		}
		return ref.Name(), nil
	}
	if a == "@" {
		a = "HEAD"
	}
	for _, form := range []string{"%s", "refs/%s", "refs/tags/%s", "refs/heads/%s", "refs/remotes/%s", "refs/remotes/%s/HEAD"} {
		ref, err := r.Reference(plumbing.ReferenceName(fmt.Sprintf(form, a)), false)
		if err != nil {
			continue
		}
		if ref.Type() == plumbing.SymbolicReference {
			// a branch without a commit has no name yet
			if _, err := r.Reference(ref.Target(), true); err != nil {
				break
			}
			return ref.Target(), nil
		}
		return ref.Name(), nil
	}
	_, err := r.resolve(a)
	return "", err
}

// fact writes the fact of the repository that the option name asks for.
func (g *git) fact(name string, at place, dot func() string, open func() (*repo, error)) error {
	cwd := g.clean(g.inv.Dir)
	inside := func(dir string) bool {
		return dir != "" && strings.HasPrefix(strings.TrimRight(cwd, "/")+"/", strings.TrimRight(dir, "/")+"/")
	}
	needTop := func() error {
		if at.top == "" || inside(at.git) {
			return fatalf("this operation must be run in a work tree")
		}
		return nil
	}
	var text string
	switch name {
	case "--show-toplevel":
		if err := needTop(); err != nil {
			return err
		}
		r, err := open()
		if err != nil {
			return err
		}
		text = hostTop(r.top)
	case "--show-prefix", "--show-cdup":
		r, err := open()
		if err != nil {
			return err
		}
		text = r.prefix
		if name == "--show-cdup" {
			text = strings.Repeat("../", strings.Count(r.prefix, "/"))
		}
	case "--git-dir":
		text = dot()
	case "--absolute-git-dir":
		text = hostTop(at.git)
	case "--git-common-dir":
		if text = hostTop(at.common); at.common == at.git {
			text = dot()
		}
	case "--is-inside-work-tree":
		text = strconv.FormatBool(inside(at.top) && !inside(at.git))
	case "--is-inside-git-dir":
		text = strconv.FormatBool(inside(at.git))
	case "--is-bare-repository":
		r, err := open()
		if err != nil {
			return err
		}
		text = strconv.FormatBool(r.top == "" && g.isTrue(r, "core.bare", false))
	case "--is-shallow-repository":
		r, err := open()
		if err != nil {
			return err
		}
		cut, err := r.Storer.Shallow()
		if err != nil {
			return err
		}
		text = strconv.FormatBool(len(cut) > 0)
	case "--show-superproject-working-tree":
		// a submodule keeps its folder in .git/modules of the one above it
		i := strings.Index(at.git, "/.git/modules/")
		if i < 0 || at.top == "" || !strings.HasPrefix(at.top, at.git[:i]+"/") {
			return nil
		}
		text = hostTop(at.git[:i])
	case "--show-object-format":
		r, err := open()
		if err != nil {
			return err
		}
		text = "sha1"
		if v, ok := g.lookup(r, "extensions.objectformat"); ok {
			text = v
		}
	default:
		return usagef("git of hail has no rev-parse %s", name)
	}
	fmt.Fprintln(g.out, text)
	return nil
}
