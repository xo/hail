//go:build !tinygo && !js && !wasip1

package git

import (
	"cmp"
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
	"github.com/go-git/go-git/v6/plumbing/object"
	"github.com/xo/ox"
)

// excludes reads the list of ignored files of the user: core.excludesFile,
// or git/ignore in the folder of the configuration.
func (g *git) excludes(r *repo) error {
	p, ok := g.lookup(r, "core.excludesfile")
	home := g.inv.Env.Get("HOME")
	switch {
	case ok:
		p = g.homePath(p)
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
	// from is the old name of a file that has a new one, or "".
	from string
}

// joinRenames makes one change of a file that the next commit removes and
// one like it that the commit adds.
func (g *git) joinRenames(r *repo, tracked []change) ([]change, error) {
	has := func(x byte) bool { return slices.ContainsFunc(tracked, func(c change) bool { return c.x == x }) }
	if !has('A') || !has('D') {
		return tracked, nil
	}
	c, err := r.commitOf("HEAD")
	if err != nil {
		return nil, err
	}
	t, err := c.Tree()
	if err != nil {
		return nil, err
	}
	idx, err := r.Storer.Index()
	if err != nil {
		return nil, err
	}
	var pairs []pair
	for _, c := range tracked {
		switch c.x {
		case 'A':
			if e, err := idx.Entry(c.name); err == nil {
				pairs = append(pairs, pair{to: side{name: c.name, mode: e.Mode, hash: e.Hash}})
			}
		case 'D':
			if e, err := t.FindEntry(c.name); err == nil {
				pairs = append(pairs, pair{from: side{name: c.name, mode: e.Mode, hash: e.Hash}})
			}
		}
	}
	if pairs, err = g.renames(r, pairs); err != nil {
		return nil, err
	}
	now, gone := map[string]string{}, map[string]bool{}
	for _, p := range pairs {
		if p.code() == "R" {
			now[p.to.name], gone[p.from.name] = p.from.name, true
		}
	}
	var out []change
	for _, c := range tracked {
		if c.x == 'D' && gone[c.name] {
			continue
		}
		if from := now[c.name]; from != "" {
			c.x, c.from = 'R', from
		}
		out = append(out, c)
	}
	return out, nil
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
	var head *object.Tree
	if c, err := r.commitOf("HEAD"); err == nil {
		if head, err = c.Tree(); err != nil {
			return nil, nil, err
		}
	}
	seen := map[string]bool{}
	for name, s := range st {
		if !list.match(name) {
			continue
		}
		if s.Worktree == gogit.Untracked {
			if head != nil {
				// go-git says only that the file is not tracked, also when
				// the next commit removes it
				if e, err := head.FindEntry(name); err == nil && e.Mode != filemode.Dir {
					tracked = append(tracked, change{x: 'D', y: ' ', name: name})
				}
			}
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
			tracked = append(tracked, change{x: byte(s.Staging), y: byte(s.Worktree), name: name})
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
		Bool("no-renames", "show a rename as two files", ox.Bind(&noRenames)).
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
	if !noRenames {
		if tracked, err = g.joinRenames(r, tracked); err != nil {
			return err
		}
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
		switch {
		case c.from == "":
			fmt.Fprintf(g.out, "%c%c %s%s", c.x, c.y, name(c.name), end)
		case nul:
			fmt.Fprintf(g.out, "%c%c %s%s%s%s", c.x, c.y, c.name, end, c.from, end)
		default:
			fmt.Fprintf(g.out, "%c%c %s -> %s%s", c.x, c.y, name(c.from), name(c.name), end)
		}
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
var words = map[byte]string{'A': "new file", 'M': "modified", 'D': "deleted", 'R': "renamed"}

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
			was := ""
			if w == "renamed" {
				was = g.quotePath(r, r.relative(c.from)) + " -> "
			}
			fmt.Fprintf(g.out, "\t%-12s%s%s\n", w+":", was, g.quotePath(r, r.relative(c.name)))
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
	var cached, stage, modified, deleted, others, standard, nul, match, full, marks, folders, noEmpty, ignored, inside bool
	ops, after, _, err := g.options("ls-files", "list the tracked files", "[FILE]...", args, ox.Flags().
		Bool("cached", "list the tracked files, as without an option", ox.Short("c"), ox.Bind(&cached)).
		Bool("stage", "show the mode and the object too", ox.Short("s"), ox.Bind(&stage)).
		Bool("modified", "list the files that changed", ox.Short("m"), ox.Bind(&modified)).
		Bool("deleted", "list the files that are gone", ox.Short("d"), ox.Bind(&deleted)).
		Bool("others", "list the files that are not tracked", ox.Short("o"), ox.Bind(&others)).
		Bool("ignored", "with --others, list only the ignored files", ox.Short("i"), ox.Bind(&ignored)).
		Bool("exclude-standard", "with --others, leave out the ignored files", ox.Bind(&standard)).
		Bool("directory", "with --others, list a folder and not its files, when none is tracked", ox.Bind(&folders)).
		Bool("no-empty-directory", "accepted: the applet lists no empty folder", ox.Bind(&noEmpty)).
		Bool("recurse-submodules", "list the tracked files of the submodules too", ox.Bind(&inside)).
		Bool("tags", "write a letter for the state before each file", ox.Short("t"), ox.ShortOnly(), ox.Bind(&marks)).
		Bool("error-unmatch", "fail when a FILE is not tracked", ox.Bind(&match)).
		Bool("full-name", "write the names from the top of the work tree", ox.Bind(&full)).
		Bool("null", "end each line with a NUL", ox.Short("z"), ox.ShortOnly(), ox.Bind(&nul)))
	if err != nil {
		return err
	}
	switch {
	case ignored && !(others && standard):
		return fatalf("ls-files --ignored of git of hail needs --others and --exclude-standard")
	case folders && (!standard || ignored):
		return fatalf("ls-files --directory of git of hail needs --others and --exclude-standard, and no --ignored")
	case inside && (stage || others || modified || deleted):
		return fatalf("ls-files --recurse-submodules unsupported mode")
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
	list, err := g.specsHere(r, ops)
	if err != nil {
		return err
	}
	mark := func(letter byte) {
		if marks {
			fmt.Fprintf(g.out, "%c ", letter)
		}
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
	state := map[string]byte{}
	if modified || deleted || others {
		if r.tree == nil {
			return fatalf("this operation must be run in a work tree")
		}
		tracked, untracked, err := g.changes(r, list, !folders)
		if err != nil {
			return err
		}
		if others && (!standard || ignored) {
			if untracked, err = g.notTracked(r, list, untracked, ignored); err != nil {
				return err
			}
		}
		if others {
			for _, p := range untracked {
				mark('?')
				show(p)
			}
		}
		for _, c := range tracked {
			state[c.name] = c.y
		}
		if !cached && !modified && !deleted {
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
		if inside && e.Mode == filemode.Submodule {
			if err := g.lsModule(r, e.Name, e.Name+"/", show, 1); err != nil {
				return err
			}
			continue
		}
		if cached || !modified && !deleted {
			mark('H')
			if stage {
				fmt.Fprintf(g.out, "%06o %s %d\t", uint32(e.Mode), e.Hash, e.Stage)
			}
			show(e.Name)
		}
		// a file has a line for each state that it is in
		is := state[e.Name]
		if deleted && is == 'D' {
			mark('R')
			show(e.Name)
		}
		if modified && (is == 'D' || is == 'M') {
			mark('C')
			show(e.Name)
		}
	}
	return nil
}

// lsModule shows the tracked files of the submodule p of r, with before in
// front of each name. A submodule that is not here has only its own name.
func (g *git) lsModule(r *repo, p, before string, show func(string), depth int) error {
	if depth > maxNesting {
		return fatalf("submodules are nested more than %d deep", maxNesting)
	}
	sub, err := g.openModule(r, module{path: p})
	if err != nil {
		return err
	}
	if sub == nil {
		show(strings.TrimSuffix(before, "/"))
		return nil
	}
	defer func() { _ = sub.Close() }()
	idx, err := sub.Storer.Index()
	if err != nil {
		return err
	}
	for _, e := range idx.Entries {
		if e.Mode == filemode.Submodule {
			if err := g.lsModule(sub, e.Name, before+e.Name+"/", show, depth+1); err != nil {
				return err
			}
			continue
		}
		show(before + e.Name)
	}
	return nil
}

// notTracked returns every file of the work tree that is not tracked, also
// the ignored ones. known are those that are not ignored, and with ignored
// they stay out. A repository in a folder has only the name of the folder.
func (g *git) notTracked(r *repo, list specs, known []string, ignored bool) ([]string, error) {
	idx, err := r.Storer.Index()
	if err != nil {
		return nil, err
	}
	skip := map[string]bool{}
	for _, e := range idx.Entries {
		skip[e.Name] = true
	}
	if ignored {
		for _, p := range known {
			skip[p] = true
		}
	}
	var out []string
	var walk func(dir string, depth int) error
	walk = func(dir string, depth int) error {
		if depth > maxFolders {
			return fatalf("the folders are nested more than %d deep", maxFolders)
		}
		if err := g.ctx.Err(); err != nil {
			return err
		}
		entries, err := r.work.ReadDir(cmp.Or(strings.TrimSuffix(dir, "/"), "."))
		if err != nil {
			return err
		}
		for _, e := range entries {
			p := dir + e.Name()
			switch {
			case strings.EqualFold(e.Name(), ".git") || skip[p]:
			case !e.IsDir():
				if list.match(p) {
					out = append(out, p)
				}
			default:
				if _, err := r.work.Lstat(p + "/.git"); err == nil {
					if list.match(p) {
						out = append(out, p+"/")
					}
					continue
				}
				if err := walk(p+"/", depth+1); err != nil {
					return err
				}
			}
		}
		return nil
	}
	if err := walk("", 0); err != nil {
		return nil, err
	}
	sort.Strings(out)
	return out, nil
}

// maxFolders is how deep the folders of a work tree can be.
const maxFolders = 1000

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
	for i := range list {
		p := list[i].path
		if p == "" || list[i].exclude || slices.ContainsFunc(names, func(n string) bool { return list.one(i, n) }) {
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
	if !update && slices.ContainsFunc(list, func(s pathSpec) bool { return s.path == "" }) || all && len(list) == 0 {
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
