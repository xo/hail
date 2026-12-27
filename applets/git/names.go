//go:build !tinygo && !js && !wasip1

package git

import (
	"cmp"
	"errors"
	"fmt"
	"path"
	"strconv"
	"strings"

	"github.com/go-git/go-git/v6/config"
	"github.com/go-git/go-git/v6/plumbing"
	"github.com/go-git/go-git/v6/plumbing/filemode"
	"github.com/go-git/go-git/v6/plumbing/object"
	"github.com/xo/ox"
)

// newBranch returns the settings of the branch name.
func newBranch(name string) *config.Branch { return &config.Branch{Name: name} }

// branch is the command branch.
func (g *git) branch(args []string) error {
	var all, remotes, current, list, del, delForce, move, moveForce, force, quiet, noTrack, unset bool
	var track, upstream string
	var verbose int
	var digits string
	var whole bool
	q := &refQuery{}
	ops, after, _, err := g.options("branch", "list, make or delete branches", "[NAME [REVISION]]", withCommit(args), q.add(ox.Flags().
		Bool("all", "list the branches of the remotes too", ox.Short("a"), ox.Bind(&all)).
		Bool("remotes", "list the branches of the remotes only", ox.Short("r"), ox.Bind(&remotes)).
		Count("verbose", "show the last commit of each branch, and with -vv the branch that it follows", ox.Short("v"), ox.Bind(&verbose)).
		Bool("show-current", "write the name of the current branch", ox.Bind(&current)).
		Bool("list", "list the branches that match a pattern", ox.Short("l"), ox.Bind(&list)).
		Bool("delete", "delete a branch that HEAD contains", ox.Short("d"), ox.Bind(&del)).
		Bool("delete-force", "delete a branch", ox.Short("D"), ox.ShortOnly(), ox.Bind(&delForce)).
		Bool("move", "rename a branch", ox.Short("m"), ox.Bind(&move)).
		Bool("move-force", "rename a branch, and replace another one", ox.Short("M"), ox.ShortOnly(), ox.Bind(&moveForce)).
		Bool("force", "move a branch that is there", ox.Short("f"), ox.Bind(&force)).
		Bool("quiet", "write only errors", ox.Short("q"), ox.Bind(&quiet)).
		Bool("no-track", "do not follow the branch of the remote", ox.Bind(&noTrack)).
		String("track", "follow the branch REVISION", ox.Spec("direct"), ox.Short("t"), ox.NoArg(true, "direct"), ox.OptionalValue("direct"), ox.Bind(&track)).
		Bool("unset-upstream", "do not follow a branch any more", ox.Bind(&unset)).
		String("set-upstream-to", "follow the branch UPSTREAM", ox.Spec("UPSTREAM"), ox.Short("u"), ox.Bind(&upstream)).
		String("format", "write each branch as FORMAT says, as in %(refname:short)", ox.Spec("FORMAT"), ox.Bind(&q.format)).
		String("color", "accepted: the applet writes no colors", ox.Spec("WHEN"), ox.NoArg(true, "always"), ox.OptionalValue("WHEN"), ox.Bind(new(string))).
		Bool("no-color", "accepted, and does nothing", ox.Bind(new(bool))).
		String("abbrev", "with -v, write at least N digits of a commit", ox.Spec("N"), ox.Bind(&digits)).
		Bool("no-abbrev", "with -v, write all digits of a commit", ox.Bind(&whole)).
		Bool("no-column", "accepted, and does nothing", ox.Bind(new(bool))), "branches"))
	if err != nil {
		return err
	}
	ops = append(ops, after...)
	r, err := g.open()
	if err != nil {
		return err
	}
	defer func() { _ = r.Close() }()
	q.sortSetting(r, "branch.sort")
	if err := q.parse(g); err != nil {
		return err
	}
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
	case unset:
		if len(ops) > 1 {
			return fatalf("too many arguments to unset upstream")
		}
		name := strings.Join(ops, "")
		if name == "" && head.Type() == plumbing.SymbolicReference {
			name = head.Target().Short()
		}
		b, err := r.Branch(name)
		if err != nil || b.Remote == "" && b.Merge == "" {
			return fatalf("branch '%s' has no upstream information", name)
		}
		return g.changeConfig(r, setTo(inSection("branch", name, "remote")), setTo(inSection("branch", name, "merge")))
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
			r.followLocal(w, upstream)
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
	case len(ops) > 0 && !list && !all && !remotes && !q.chooses():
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
		if track != "" && track != "direct" {
			return usagef("git of hail has no --track=%s", track)
		}
		if w.remote == "" && track != "" {
			if r.followLocal(w, strings.Join(ops[1:], "")); w.remote == "" {
				return fatalf("cannot set up tracking information; starting point '%s' is not a branch", strings.Join(ops[1:], ""))
			}
		}
		if w.remote == "" {
			return nil
		}
		if err := g.follow(r, ops[0], w.remote, w.merge); err != nil {
			return err
		}
		if !quiet {
			from := w.merge.Short()
			if w.remote != "." {
				from = w.remote + "/" + from
			}
			fmt.Fprintf(g.out, "branch '%s' set up to track '%s'.\n", ops[0], from)
		}
		return nil
	}
	n := -1
	if whole {
		n = 0
	} else if n, err = count(digits, "--abbrev", -1); err != nil {
		return err
	}
	return g.listBranches(r, q, head, ops, all || !remotes, all || remotes, verbose, n)
}

// followLocal makes the new branch w follow the branch name of this
// repository. An empty name is the branch of HEAD.
func (r *repo) followLocal(w *where, name string) {
	if name == "" || name == "HEAD" {
		if head, err := r.Reference(plumbing.HEAD, false); err == nil && head.Type() == plumbing.SymbolicReference {
			name = head.Target().Short()
		}
	}
	if name = strings.TrimPrefix(name, "refs/heads/"); name == "" {
		return
	}
	if ref, err := r.Reference(plumbing.NewBranchReferenceName(name), true); err == nil {
		w.remote, w.merge = ".", ref.Name()
	}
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
		if !remotes {
			if err := g.changeConfig(r, dropSection("branch."+name)); err != nil {
				return err
			}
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
	return g.changeConfig(r, renameSection("branch."+from, inSection("branch", to, "")))
}

// tag is the command tag.
func (g *git) tag(args []string) error {
	var list, del, annotate, force, sign, noSign bool
	var number string
	var messages []string
	q := &refQuery{}
	ops, after, _, err := g.options("tag", "list, make or delete tags", "[NAME [REVISION]]", withCommit(args), q.add(ox.Flags().
		Bool("list", "list the tags that match a pattern", ox.Short("l"), ox.Bind(&list)).
		Bool("delete", "delete tags", ox.Short("d"), ox.Bind(&del)).
		Bool("annotate", "make a tag with a message", ox.Short("a"), ox.Bind(&annotate)).
		Slice("message", "the message of the tag", ox.Spec("TEXT"), ox.Short("m"), ox.Bind(&messages)).
		Bool("force", "replace a tag", ox.Short("f"), ox.Bind(&force)).
		Bool("sign", "not supported", ox.Short("s"), ox.Bind(&sign)).
		Bool("no-sign", "make a tag without a signature", ox.Bind(&noSign)).
		String("lines", "show N lines of each message, or 1", ox.Spec("N"), ox.Short("n"), ox.ShortOnly(), ox.NoArg(true, "1"), ox.OptionalValue("N"), ox.Bind(&number)).
		String("format", "write each tag as FORMAT says, as in %(refname:short)", ox.Spec("FORMAT"), ox.Bind(&q.format)).
		Bool("no-column", "accepted, and does nothing", ox.Bind(new(bool))), "tags"))
	if err != nil {
		return err
	}
	ops = append(ops, after...)
	if sign {
		return fatalf("git of hail signs no tags")
	}
	lines := -1
	if number != "" {
		if lines, err = strconv.Atoi(number); err != nil || lines < 0 {
			return usagef("the option -n needs a number, not '%s'", number)
		}
	}
	r, err := g.open()
	if err != nil {
		return err
	}
	defer func() { _ = r.Close() }()
	q.sortSetting(r, "tag.sort")
	if err := q.parse(g); err != nil {
		return err
	}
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
	case len(ops) == 0 || list || lines >= 0 || q.chooses():
		return g.listTags(r, q, ops, lines)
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
	var verify, quiet, abbrevRef, symbolic, plain, onlyRevs, files bool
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
	for i := 0; i < len(args); i++ {
		a := args[i]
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
		case "--revs-only":
			onlyRevs = true
			continue
		case "--git-path", "--resolve-git-dir":
			if i++; i >= len(args) {
				return usagef("rev-parse %s needs an argument", name)
			}
			if err := g.gitPath(name, args[i], at, perr, dot); err != nil {
				return err
			}
			continue
		case "--branches", "--tags", "--remotes", "--all":
			r, err := open()
			if err != nil {
				return err
			}
			f := &walkFlags{all: name == "--all"}
			for option, to := range map[string]*string{"--branches": &f.branchesOf, "--tags": &f.tagsOf, "--remotes": &f.remotesOf} {
				if option == name {
					*to = cmp.Or(value, "*")
				}
			}
			if err := g.nameRefs(r, f, symbolic); err != nil {
				return err
			}
			continue
		case "--default", "--path-format", "--sq", "--not", "--flags", "--no-revs", "--parseopt", "--sq-quote", "--local-env-vars":
			return usagef("git of hail has no rev-parse %s", name)
		case "--help", "-h":
			fmt.Fprint(g.out, "Usage: git rev-parse [--short[=N]] [--abbrev-ref] [--verify] [-q] [REVISION]...\n"+
				"   or: git rev-parse --show-toplevel | --show-prefix | --show-cdup | --git-dir\n"+
				"                     | --absolute-git-dir | --git-common-dir | --is-inside-work-tree\n"+
				"                     | --is-inside-git-dir | --is-bare-repository | --is-shallow-repository\n"+
				"                     | --show-superproject-working-tree | --show-object-format\n")
			return nil
		}
		if files || name == "--" {
			// the rest are paths, which stay as they are
			files = true
			if !onlyRevs {
				fmt.Fprintln(g.out, a)
			}
			continue
		}
		if onlyRevs && strings.HasPrefix(a, "-") && !plain {
			continue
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
			if !verify && errors.As(err, &s) {
				if onlyRevs {
					continue
				}
				if _, serr := g.inv.Lstat(a); serr == nil && !plain && seen > 0 && !strings.HasPrefix(a, "-") {
					files = true
					fmt.Fprintln(g.out, a)
					continue
				}
			}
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

// gitPath writes the place of a file of the repository, or the folder of the
// repository that a file .git names.
func (g *git) gitPath(option, p string, at place, perr error, dot func() string) error {
	if option == "--resolve-git-dir" {
		dir := g.clean(p)
		if _, ok := g.isRepo(dir); ok {
			fmt.Fprintln(g.out, p)
			return nil
		}
		line, _ := g.firstLine(dir)
		if rest, ok := strings.CutPrefix(line, "gitdir: "); ok {
			to := g.clean(under(path.Dir(dir), rest))
			if _, ok := g.isRepo(to); ok {
				fmt.Fprintln(g.out, hostTop(to))
				return nil
			}
		}
		return fatalf("not a gitdir '%s'", p)
	}
	if perr != nil {
		return perr
	}
	base := dot()
	first, _, _ := strings.Cut(p, "/")
	if at.common != at.git && !strings.HasSuffix(first, "HEAD") && first != "index" && first != "logs" {
		base = hostTop(at.common)
	}
	if first == "hooks" {
		if r, err := g.openAt(at); err == nil {
			if v, ok := g.lookup(r, "core.hookspath"); ok && v != "" {
				base, p = g.homePath(v), strings.TrimPrefix(strings.TrimPrefix(p, "hooks"), "/")
			}
			_ = r.Close()
		}
	}
	if p != "" && base != "." {
		p = strings.TrimSuffix(base, "/") + "/" + p
	} else if p == "" {
		p = base
	}
	fmt.Fprintln(g.out, p)
	return nil
}

// nameRefs writes the objects of the references that f chooses, and with
// symbolic their names.
func (g *git) nameRefs(r *repo, f *walkFlags, symbolic bool) error {
	l, err := g.newLister(r)
	if err != nil {
		return err
	}
	rows, err := l.rows(nil, nil)
	if err != nil {
		return err
	}
	for _, row := range rows {
		switch {
		case !f.starts(row.name):
		case symbolic:
			fmt.Fprintln(g.out, row.name)
		default:
			fmt.Fprintln(g.out, row.hash)
		}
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
			fmt.Fprintln(g.out, r.shortName(full.String()))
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
	h, _, err := r.entryOf(a)
	return h, err
}

// entryOf returns the object that a names. The mode is the one of the file
// for the form REVISION:FILE, and 0 for another one.
func (r *repo) entryOf(a string) (plumbing.Hash, filemode.FileMode, error) {
	base, p, ok := strings.Cut(a, ":")
	if !ok {
		h, err := r.resolve(a)
		return h, 0, err
	}
	if base == "" {
		// :0:FILE is the same file, and the other stages belong to a merge
		p = strings.TrimPrefix(p, "0:")
	}
	if rest, ok := strings.CutPrefix(p, "./"); ok {
		p = r.prefix + rest
	}
	if base == "" {
		idx, err := r.Storer.Index()
		if err != nil {
			return plumbing.ZeroHash, 0, err
		}
		e, err := idx.Entry(p)
		if err != nil {
			return plumbing.ZeroHash, 0, fatalf("path '%s' does not exist in the index", p)
		}
		return e.Hash, e.Mode, nil
	}
	top, err := r.peelTo(base, "tree", base)
	if err != nil {
		return plumbing.ZeroHash, 0, err
	}
	p, isDir := strings.CutSuffix(p, "/")
	if p == "" {
		return top, filemode.Dir, nil
	}
	t, err := r.TreeObject(top)
	if err != nil {
		return plumbing.ZeroHash, 0, err
	}
	e, err := t.FindEntry(p)
	if err != nil || isDir && e.Mode != filemode.Dir {
		return plumbing.ZeroHash, 0, fatalf("path '%s' does not exist in '%s'", p, base)
	}
	return e.Hash, e.Mode, nil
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
