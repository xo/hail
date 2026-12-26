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
	"github.com/go-git/go-git/v6/plumbing"
	"github.com/go-git/go-git/v6/plumbing/filemode"
	"github.com/go-git/go-git/v6/plumbing/format/gitignore"
	"github.com/xo/ox"
)

// excludes reads the list of ignored files of the user: core.excludesFile,
// or git/ignore in the folder of the configuration.
func (g *git) excludes(r *repo) error {
	p, ok := g.lookup(r, "core.excludesfile")
	home := g.inv.Env.Get("HOME")
	switch rest, isHome := strings.CutPrefix(p, "~/"); {
	case ok && isHome:
		p = home + "/" + rest
	case ok:
	case g.inv.Env.Get("XDG_CONFIG_HOME") != "":
		p = g.inv.Env.Get("XDG_CONFIG_HOME") + "/git/ignore"
	case home != "":
		p = home + "/.config/git/ignore"
	}
	if p == "" {
		return nil
	}
	f, err := g.inv.Open(under(r.top, p))
	if err != nil {
		// Git goes on without this file too
		return nil
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, maxConfig))
	if err != nil {
		return nil
	}
	for line := range strings.Lines(string(b)) {
		line = strings.TrimRight(line, "\r\n")
		if strings.TrimSpace(line) != "" && !strings.HasPrefix(line, "#") {
			r.tree.Excludes = append(r.tree.Excludes, gitignore.ParsePattern(line, nil))
		}
	}
	return nil
}

// change is one line of the status.
type change struct {
	// x is the state of the next commit, and y the state of the work tree.
	x, y byte
	name string
}

// changes returns the tracked files that changed, and the files that are
// not tracked, in order. A folder with no tracked file is one name, unless
// every is true.
func (g *git) changes(r *repo, list specs, every bool) (tracked []change, untracked []string, err error) {
	st, err := r.tree.Status()
	if err != nil {
		return nil, nil, err
	}
	idx, err := r.Storer.Index()
	if err != nil {
		return nil, nil, err
	}
	folders := map[string]bool{}
	for _, e := range idx.Entries {
		for d := path.Dir(e.Name); d != "." && !folders[d]; d = path.Dir(d) {
			folders[d] = true
		}
		if s := st[e.Name]; e.Mode == filemode.Submodule && (s == nil || s.Worktree == gogit.Unmodified) && list.match(e.Name) {
			// go-git compares the commit of a submodule, and not its files
			dirty, err := g.dirtyModule(r, e.Name)
			if err != nil {
				return nil, nil, err
			}
			if dirty {
				x := byte(' ')
				if s != nil {
					x = byte(s.Staging)
				}
				st[e.Name] = &gogit.FileStatus{Staging: gogit.StatusCode(x), Worktree: gogit.Modified}
			}
		}
	}
	seen := map[string]bool{}
	for name, s := range st {
		if !list.match(name) {
			continue
		}
		if s.Worktree == gogit.Untracked {
			if !every {
				for i := strings.IndexByte(name, '/'); i > 0; {
					if !folders[name[:i]] {
						name = name[:i+1]
						break
					}
					j := strings.IndexByte(name[i+1:], '/')
					if j < 0 {
						break
					}
					i += 1 + j
				}
			}
			if !seen[name] {
				seen[name] = true
				untracked = append(untracked, name)
			}
			continue
		}
		if s.Staging != gogit.Unmodified || s.Worktree != gogit.Unmodified {
			tracked = append(tracked, change{byte(s.Staging), byte(s.Worktree), name})
		}
	}
	slices.SortFunc(tracked, func(a, b change) int { return strings.Compare(a.name, b.name) })
	sort.Strings(untracked)
	return tracked, untracked, nil
}

// dirtyModule reports whether the submodule at the path p has changes that
// its last commit does not hold.
func (g *git) dirtyModule(r *repo, p string) (bool, error) {
	sub, err := g.openModule(r, module{path: p})
	if err != nil || sub == nil {
		return false, err
	}
	defer func() { _ = sub.Close() }()
	tracked, untracked, err := g.changes(sub, nil, false)
	return len(tracked) > 0 || len(untracked) > 0 && !g.skipNew, err
}

// status is the command status.
func (g *git) status(args []string) error {
	var short, branch, nul, long, showStash, noRenames bool
	var porcelain, untracked, ignored, modules string
	var isPorcelain, untrackedSet bool
	ops, after, _, err := g.options("status", "list the files that changed", "[PATH]...", args, ox.Flags().
		Bool("short", "write one line for each file", ox.Short("s"), ox.Bind(&short)).
		Bool("branch", "with --short, show the branch too", ox.Short("b"), ox.Bind(&branch)).
		String("porcelain", "write one line for each file, for a script", ox.Spec("VERSION"), ox.NoArg(true, "v1"), ox.OptionalValue("VERSION"), ox.BindSet(&porcelain, &isPorcelain)).
		Bool("long", "write the text for a person, as without an option", ox.Bind(&long)).
		Bool("null", "end each line with a NUL", ox.Short("z"), ox.ShortOnly(), ox.Bind(&nul)).
		String("untracked-files", "list the files that are not tracked: no, normal or all", ox.Spec("MODE"), ox.Short("u"), ox.NoArg(true, "all"), ox.OptionalValue("MODE"), ox.BindSet(&untracked, &untrackedSet)).
		String("ignore-submodules", "accepted, and does nothing", ox.Spec("WHEN"), ox.NoArg(true, "all"), ox.OptionalValue("WHEN"), ox.Bind(&modules)).
		Bool("no-renames", "accepted: the applet shows a rename as two files", ox.Bind(&noRenames)).
		Bool("show-stash", "accepted, and does nothing", ox.Bind(&showStash)).
		String("ignored", "not supported", ox.Spec("MODE"), ox.NoArg(true, "traditional"), ox.OptionalValue("MODE"), ox.Bind(&ignored)))
	if err != nil {
		return err
	}
	switch {
	case ignored != "" && ignored != "no":
		return fatalf("git of hail does not list the ignored files. 'git clean -ndX' does")
	case isPorcelain && porcelain != "v1" && porcelain != "1":
		return fatalf("unsupported porcelain version '%s'", porcelain)
	}
	r, err := g.openTree()
	if err != nil {
		return err
	}
	defer func() { _ = r.Close() }()
	if !untrackedSet {
		if v, ok := g.lookup(r, "status.showuntrackedfiles"); ok {
			untracked = v
		}
	}
	switch untracked {
	case "", "normal", "all", "true":
	case "no", "false":
		untracked = "no"
	default:
		return fatalf("Invalid untracked files mode '%s'", untracked)
	}
	list, err := g.specs(r, append(ops, after...))
	if err != nil {
		return err
	}
	tracked, others, err := g.changes(r, list, untracked == "all")
	if err != nil {
		return err
	}
	if untracked == "no" {
		others = nil
	}
	if !short && !isPorcelain && !nul {
		return g.longStatus(r, tracked, others)
	}
	end := "\n"
	name := func(p string) string {
		if !isPorcelain {
			p = r.relative(p)
		}
		if strings.Contains(p, " ") && g.quotePath(r, p) == p {
			// Git quotes a name with a space here, and not elsewhere
			return `"` + p + `"`
		}
		return g.quotePath(r, p)
	}
	if nul {
		end, name = "\x00", func(p string) string { return p }
	}
	if branch {
		line, err := g.branchLine(r)
		if err != nil {
			return err
		}
		fmt.Fprintf(g.out, "## %s%s", line, end)
	}
	for _, c := range tracked {
		fmt.Fprintf(g.out, "%c%c %s%s", c.x, c.y, name(c.name), end)
	}
	for _, p := range others {
		fmt.Fprintf(g.out, "?? %s%s", name(p), end)
	}
	return nil
}

// branchLine returns the text of status --branch.
func (g *git) branchLine(r *repo) (string, error) {
	ref, err := r.Reference(plumbing.HEAD, false)
	if err != nil {
		return "", err
	}
	if ref.Type() != plumbing.SymbolicReference {
		return "HEAD (no branch)", nil
	}
	name := ref.Target().Short()
	if _, err := r.Reference(ref.Target(), true); err != nil {
		return "No commits yet on " + name, nil
	}
	up, err := r.upstream(name)
	if err != nil {
		return name, nil
	}
	ahead, behind, err := g.distance(r, name, up)
	if err != nil {
		return "", err
	}
	line := name + "..." + up.Name().Short()
	switch {
	case ahead > 0 && behind > 0:
		line += fmt.Sprintf(" [ahead %d, behind %d]", ahead, behind)
	case ahead > 0:
		line += fmt.Sprintf(" [ahead %d]", ahead)
	case behind > 0:
		line += fmt.Sprintf(" [behind %d]", behind)
	}
	return line, nil
}

// distance returns how many commits the branch name has that up does not
// have, and the other way around.
func (g *git) distance(r *repo, name string, up *plumbing.Reference) (ahead, behind int, err error) {
	ref, err := r.Reference(plumbing.NewBranchReferenceName(name), true)
	if err != nil || ref.Hash() == up.Hash() {
		return 0, 0, err
	}
	count := func(from, not plumbing.Hash) (n int, err error) {
		w, err := g.newWalk(r, []plumbing.Hash{from}, []plumbing.Hash{not})
		if err != nil {
			return 0, err
		}
		for {
			c, err := w.next()
			if err != nil || c == nil {
				return n, err
			}
			n++
		}
	}
	if ahead, err = count(ref.Hash(), up.Hash()); err != nil {
		return 0, 0, err
	}
	behind, err = count(up.Hash(), ref.Hash())
	return ahead, behind, err
}

// words holds the word of each state of a file.
var words = map[byte]string{'A': "new file", 'M': "modified", 'D': "deleted"}

// longStatus writes the status for a person.
func (g *git) longStatus(r *repo, tracked []change, others []string) error {
	head, err := r.Reference(plumbing.HEAD, false)
	if err != nil {
		return err
	}
	none, tracks := false, false
	if head.Type() == plumbing.SymbolicReference {
		name := head.Target().Short()
		fmt.Fprintf(g.out, "On branch %s\n", name)
		if _, err := r.Reference(head.Target(), true); err != nil {
			none = true
			fmt.Fprintf(g.out, "\nNo commits yet\n")
		} else if up, err := r.upstream(name); err == nil {
			tracks = true
			ahead, behind, err := g.distance(r, name, up)
			if err != nil {
				return err
			}
			switch what := up.Name().Short(); {
			case ahead == 0 && behind == 0:
				fmt.Fprintf(g.out, "Your branch is up to date with '%s'.\n", what)
			case behind == 0:
				fmt.Fprintf(g.out, "Your branch is ahead of '%s' by %d %s.\n", what, ahead, plural(ahead, "commit"))
			case ahead == 0:
				fmt.Fprintf(g.out, "Your branch is behind '%s' by %d %s.\n", what, behind, plural(behind, "commit"))
			default:
				fmt.Fprintf(g.out, "Your branch and '%s' have diverged, with %d and %d different commits.\n", what, ahead, behind)
			}
		}
	} else {
		fmt.Fprintf(g.out, "HEAD detached at %s\n", r.short(head.Hash(), g.abbrev(r)))
	}
	section := func(title string, code func(c change) byte) (n int) {
		for _, c := range tracked {
			w := words[code(c)]
			if w == "" {
				continue
			}
			if n == 0 {
				fmt.Fprintf(g.out, "\n%s:\n", title)
			}
			n++
			fmt.Fprintf(g.out, "\t%-12s%s\n", w+":", g.quotePath(r, r.relative(c.name)))
		}
		return n
	}
	staged := section("Changes to be committed", func(c change) byte { return c.x })
	section("Changes not staged for commit", func(c change) byte { return c.y })
	if len(others) > 0 {
		fmt.Fprintf(g.out, "\nUntracked files:\n")
		for _, p := range others {
			fmt.Fprintf(g.out, "\t%s\n", g.quotePath(r, r.relative(p)))
		}
	}
	switch {
	case staged > 0:
	case len(tracked) > 0:
		fmt.Fprintf(g.out, "\nno changes added to commit\n")
	case len(others) > 0:
		fmt.Fprintf(g.out, "\nnothing added to commit but untracked files present\n")
	case none:
		fmt.Fprintf(g.out, "\nnothing to commit\n")
	default:
		if tracks {
			g.out.WriteString("\n")
		}
		fmt.Fprintf(g.out, "nothing to commit, working tree clean\n")
	}
	return nil
}

// lsFiles is the command ls-files.
func (g *git) lsFiles(args []string) error {
	var cached, stage, modified, deleted, others, standard, nul, match, full bool
	ops, after, _, err := g.options("ls-files", "list the tracked files", "[FILE]...", args, ox.Flags().
		Bool("cached", "list the tracked files, as without an option", ox.Short("c"), ox.Bind(&cached)).
		Bool("stage", "show the mode and the object too", ox.Short("s"), ox.Bind(&stage)).
		Bool("modified", "list the files that changed", ox.Short("m"), ox.Bind(&modified)).
		Bool("deleted", "list the files that are gone", ox.Short("d"), ox.Bind(&deleted)).
		Bool("others", "list the files that are not tracked", ox.Short("o"), ox.Bind(&others)).
		Bool("exclude-standard", "with --others, leave out the ignored files", ox.Bind(&standard)).
		Bool("error-unmatch", "fail when a FILE is not tracked", ox.Bind(&match)).
		Bool("full-name", "write the names from the top of the work tree", ox.Bind(&full)).
		Bool("null", "end each line with a NUL", ox.Short("z"), ox.ShortOnly(), ox.Bind(&nul)))
	if err != nil {
		return err
	}
	if others && !standard {
		return fatalf("ls-files --others needs --exclude-standard here, because go-git does not list the ignored files")
	}
	r, err := g.open()
	if err != nil {
		return err
	}
	defer func() { _ = r.Close() }()
	ops = append(ops, after...)
	if match {
		if _, err := g.tracked(r, ops); err != nil {
			return err
		}
	}
	if len(ops) == 0 && r.prefix != "" {
		ops = []string{"."}
	}
	list, err := g.specs(r, ops)
	if err != nil {
		return err
	}
	show := func(p string) {
		if !full {
			p = r.relative(p)
		}
		if nul {
			fmt.Fprintf(g.out, "%s\x00", p)
			return
		}
		fmt.Fprintln(g.out, g.quotePath(r, p))
	}
	if modified || deleted || others {
		if r.tree == nil {
			return fatalf("this operation must be run in a work tree")
		}
		tracked, untracked, err := g.changes(r, list, true)
		if err != nil {
			return err
		}
		if others {
			for _, p := range untracked {
				show(p)
			}
		}
		for _, c := range tracked {
			if (modified || deleted) && c.y == 'D' || modified && c.y == 'M' {
				show(c.name)
			}
		}
		if !cached {
			return nil
		}
	}
	idx, err := r.Storer.Index()
	if err != nil {
		return err
	}
	for _, e := range idx.Entries {
		if !list.match(e.Name) {
			continue
		}
		if stage {
			fmt.Fprintf(g.out, "%06o %s %d\t", uint32(e.Mode), e.Hash, e.Stage)
		}
		show(e.Name)
	}
	return nil
}

// add is the command add.
func (g *git) add(args []string) error {
	var all, update, force, dry, verbose, patch bool
	ops, after, _, err := g.options("add", "take the content of files for the next commit", "[FILE]...", args, ox.Flags().
		Bool("all", "add, change and remove every file", ox.Short("A"), ox.Bind(&all)).
		Bool("update", "take only files that are tracked", ox.Short("u"), ox.Bind(&update)).
		Bool("force", "take an ignored file too", ox.Short("f"), ox.Bind(&force)).
		Bool("dry-run", "only list the files", ox.Short("n"), ox.Bind(&dry)).
		Bool("verbose", "list the files", ox.Short("v"), ox.Bind(&verbose)).
		Bool("patch", "not supported", ox.Short("p"), ox.Bind(&patch)))
	if err != nil {
		return err
	}
	ops = append(ops, after...)
	switch {
	case patch:
		return fatalf("git of hail takes whole files only")
	case all && update:
		return fatalf("options '-A' and '-u' cannot be used together")
	case len(ops) == 0 && !all && !update:
		return fatalf("nothing specified, nothing added. 'git add .' takes every file")
	}
	r, err := g.openTree()
	if err != nil {
		return err
	}
	defer func() { _ = r.Close() }()
	list, err := g.specs(r, ops)
	if err != nil {
		return err
	}
	tracked, untracked, err := g.changes(r, list, true)
	if err != nil {
		return err
	}
	var names []string
	for _, c := range tracked {
		if c.y != ' ' {
			names = append(names, c.name)
		}
	}
	if !update {
		names = append(names, untracked...)
	}
	forced := map[string]bool{}
	for i, p := range list {
		if p == "" || slices.ContainsFunc(names, func(n string) bool { return list.one(i, n) }) {
			continue
		}
		if _, err := g.tracked(r, ops[i:i+1]); err == nil {
			continue
		}
		fi, err := r.work.Lstat(p)
		switch {
		case errors.Is(err, fs.ErrNotExist):
			return fatalf("pathspec '%s' did not match any files", ops[i])
		case err != nil:
			return err
		case fi.IsDir():
			if force {
				return fatalf("git of hail adds an ignored file only by its name, and '%s' is a folder", ops[i])
			}
			continue
		case !force:
			return errorf("'%s' is ignored by one of your .gitignore files. Use -f if you really want to add it.", ops[i])
		}
		names = append(names, p)
		forced[p] = true
	}
	sort.Strings(names)
	if err := g.checkAdd(r, names); err != nil {
		return err
	}
	for _, name := range names {
		if dry || verbose {
			what := "add"
			if _, err := r.work.Lstat(name); errors.Is(err, fs.ErrNotExist) {
				what = "remove"
			}
			fmt.Fprintf(g.out, "%s '%s'\n", what, name)
		}
	}
	if dry || len(names) == 0 {
		return nil
	}
	modes, err := g.fileModes(r)
	if err != nil {
		return err
	}
	if !update && slices.Contains(list, "") || all && len(list) == 0 {
		if err := r.tree.AddWithOptions(&gogit.AddOptions{All: true}); err != nil {
			return err
		}
		return g.keepModes(r, modes)
	}
	for _, name := range names {
		if err := r.tree.AddWithOptions(&gogit.AddOptions{Path: name, SkipStatus: true}); err != nil {
			return err
		}
	}
	return g.keepModes(r, modes)
}
