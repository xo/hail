//go:build !tinygo && !js && !wasip1

package git

import (
	"errors"
	"fmt"
	"strconv"
	"strings"

	gogit "github.com/go-git/go-git/v6"
	"github.com/go-git/go-git/v6/plumbing"
	"github.com/go-git/go-git/v6/plumbing/filemode"
	"github.com/xo/ox"
)

// maxNesting is how deep a submodule can be in other submodules. A
// repository can name itself as its submodule.
const maxNesting = 10

// subOptions holds what an update of the submodules does.
type subOptions struct {
	init, recursive, force, quiet, progress, noFetch bool
	depth                                            int
}

// module is one submodule that the index has.
type module struct {
	*gogit.Submodule
	path string
	want plumbing.Hash
}

// modules returns the submodules that the paths name, in the order of the
// index. go-git also gives those of .gitmodules that the index does not
// have, which Git ignores.
func (g *git) modules(r *repo, args []string) ([]module, error) {
	subs, err := r.tree.Submodules()
	if err != nil {
		return nil, err
	}
	idx, err := r.Storer.Index()
	if err != nil {
		return nil, err
	}
	list, err := g.specs(r, args)
	if err != nil {
		return nil, err
	}
	var out []module
	seen := make([]bool, len(list))
	for _, e := range idx.Entries {
		if e.Mode != filemode.Submodule || !list.match(e.Name) {
			continue
		}
		for i := range list {
			seen[i] = seen[i] || list.one(i, e.Name)
		}
		found := false
		for _, s := range subs {
			if s.Config().Path == e.Name {
				m := module{s, e.Name, e.Hash}
				// go-git writes this URL into the settings, and Git writes
				// one that does not depend on the remote
				if s.Config().URL, err = g.moduleURL(r, m); err != nil {
					return nil, err
				}
				out, found = append(out, m), true
				break
			}
		}
		if !found {
			return nil, fatalf("No url found for submodule path '%s' in .gitmodules", e.Name)
		}
	}
	for i, ok := range seen {
		if !ok && !list[i].exclude && args[i] != "." {
			return nil, errorf("pathspec '%s' did not match any file(s) known to git", args[i])
		}
	}
	return out, nil
}

// openModule opens the repository of the submodule m of r. It is nil when
// the submodule was never checked out.
func (g *git) openModule(r *repo, m module) (*repo, error) {
	dir := strings.TrimRight(r.top, "/") + "/" + m.path
	if !g.exists(dir + "/.git") {
		return nil, nil
	}
	p, ok, err := g.repoAt(dir)
	if err != nil || !ok || p.top == "" {
		return nil, err
	}
	saved := g.workTree
	g.workTree = ""
	defer func() { g.workTree = saved }()
	return g.openAt(p)
}

// updateSubmodules gets the submodules that args name, and checks out the
// commit that the index names.
func (g *git) updateSubmodules(r *repo, o *subOptions, args []string, depth int) error {
	list, err := g.modules(r, args)
	if err != nil {
		return err
	}
	if len(list) > 0 && depth >= maxNesting {
		return fatalf("submodules are nested more than %d deep", maxNesting)
	}
	opts, err := g.clientOptions(r)
	if err != nil {
		return err
	}
	g.net.sub++
	defer func() { g.net.sub-- }()
	for _, m := range list {
		if err := g.updateModule(r, m, o, depth, &gogit.SubmoduleUpdateOptions{Init: o.init, ClientOptions: opts, Depth: o.depth, NoFetch: o.noFetch}); err != nil {
			return err
		}
	}
	return nil
}

// updateModule updates the submodule m, and with recursive those in it.
func (g *git) updateModule(r *repo, m module, o *subOptions, depth int, uo *gogit.SubmoduleUpdateOptions) error {
	if g.ctx.Err() != nil {
		return g.ctx.Err()
	}
	cfg, err := r.Config()
	if err != nil {
		return err
	}
	if _, ok := cfg.Submodules[m.Config().Name]; !ok {
		if !o.init {
			return nil
		}
		if !o.quiet {
			g.notef("Submodule '%s' (%s) registered for path '%s'", m.Config().Name, m.Config().URL, m.path)
		}
	}
	sub, err := g.openModule(r, m)
	if err != nil {
		return err
	}
	fresh := true
	if sub != nil {
		if _, err := sub.Head(); err == nil {
			fresh = false
			err = g.moveModule(sub, m, o)
			if err != nil {
				return errors.Join(err, sub.Close())
			}
		} else if err := sub.Close(); err != nil {
			return err
		}
	}
	if fresh {
		// go-git makes the work tree of the submodule from the one of r
		plain, noExec := r.work.plainLinks, r.work.noExec
		defer func() { r.work.plainLinks, r.work.noExec = plain, noExec }()
		if err := g.prepareModule(r, m); err != nil {
			return g.moduleError(m, err)
		}
		if err := m.UpdateContext(g.ctx, uo); err != nil {
			return g.moduleError(m, err)
		}
		if !o.quiet {
			fmt.Fprintf(g.out, "Submodule path '%s': checked out '%s'\n", m.path, m.want)
		}
	} else if err := sub.Close(); err != nil {
		return err
	}
	if sub, err = g.openModule(r, m); err != nil || sub == nil {
		return err
	}
	defer func() { _ = sub.Close() }()
	if fresh {
		c, err := sub.CommitObject(m.want)
		if err != nil {
			return err
		}
		if err := g.checkAttributes(sub, c); err != nil {
			return err
		}
		if err := g.fixModes(sub, c); err != nil {
			return err
		}
	}
	if o.recursive {
		return g.updateSubmodules(sub, o, nil, depth+1)
	}
	return nil
}

// prepareModule makes the empty repository of the submodule m of r, with the
// settings that say what the files of this computer can do. go-git writes
// none of them. The work tree of r takes the form that the one of the
// submodule has.
func (g *git) prepareModule(r *repo, m module) error {
	if err := m.Init(); err != nil && !errors.Is(err, gogit.ErrSubmoduleAlreadyInitialized) {
		return err
	}
	made, err := m.Repository()
	if err != nil {
		return err
	}
	if err := made.Close(); err != nil {
		return err
	}
	sub, err := g.openModule(r, m)
	if err != nil || sub == nil {
		return err
	}
	if err := g.describeHost(sub.Repository, sub.place); err != nil {
		return errors.Join(err, sub.Close())
	}
	if err := sub.Close(); err != nil {
		return err
	}
	if sub, err = g.openModule(r, m); err != nil || sub == nil {
		return err
	}
	r.work.plainLinks, r.work.noExec = sub.work.plainLinks, sub.work.noExec
	return sub.Close()
}

// moveModule brings the submodule m, whose repository is sub, to the commit
// that the index names. go-git would drop the changes of its files.
func (g *git) moveModule(sub *repo, m module, o *subOptions) error {
	head, err := sub.commitOf("HEAD")
	if err != nil {
		return err
	}
	idx, err := sub.Storer.Index()
	if err != nil {
		return err
	}
	if head.Hash == m.want && len(idx.Entries) > 0 && !o.force {
		return nil
	}
	to, err := sub.CommitObject(m.want)
	if err != nil && !o.noFetch {
		fo := &fetchOptions{quiet: true, progress: o.progress, force: true}
		if o.depth > 0 {
			fo.depth = strconv.Itoa(o.depth)
		}
		if _, err := g.fetchFrom(sub, "", nil, fo); err != nil {
			return g.moduleError(m, err)
		}
		if to, err = sub.CommitObject(m.want); err != nil {
			// no branch has the commit, so ask for it by its name
			if _, err := g.fetchFrom(sub, "", []string{m.want.String()}, fo); err != nil {
				return g.moduleError(m, err)
			}
			to, err = sub.CommitObject(m.want)
		}
	}
	if err != nil {
		return g.moduleError(m, err)
	}
	if err := g.goTo(sub, &where{commit: to}, o.force, true); err != nil {
		return err
	}
	if !o.quiet {
		fmt.Fprintf(g.out, "Submodule path '%s': checked out '%s'\n", m.path, m.want)
	}
	return nil
}

// moduleError says which submodule the error err is about.
func (g *git) moduleError(m module, err error) error {
	if g.ctx.Err() != nil {
		return err
	}
	var s *stop
	msg := explain(err)
	switch {
	case errors.As(err, &s):
		msg = strings.TrimPrefix(s.msg, "fatal: ")
	case errors.Is(err, plumbing.ErrObjectNotFound):
		msg = "the server does not have the commit " + m.want.String()
	}
	return fatalf("submodule '%s' from '%s': %s", m.path, m.Config().URL, msg)
}

// submodule is the command submodule.
func (g *git) submodule(args []string) error {
	sub := "status"
	quiet := false
	for len(args) > 0 && (args[0] == "--quiet" || args[0] == "-q") {
		quiet, args = true, args[1:]
	}
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		sub, args = args[0], args[1:]
	}
	if sub == "foreach" {
		// the rest is the command, with its own options
		return g.forEachModule(args, quiet)
	}
	var o subOptions
	var depth, jobs string
	var single, cached, remote, merge, rebase, checkout bool
	flags := ox.Flags().Bool("quiet", "write only errors", ox.Short("q"), ox.Bind(&quiet))
	switch sub {
	case "update":
		flags = flags.
			Bool("init", "get also a submodule that is not here yet", ox.Bind(&o.init)).
			Bool("recursive", "get the submodules of the submodules too", ox.Bind(&o.recursive)).
			Bool("force", "drop the changes of the files", ox.Short("f"), ox.Bind(&o.force)).
			Bool("no-fetch", "use only what is here", ox.Short("N"), ox.Bind(&o.noFetch)).
			Bool("checkout", "accepted: the applet does nothing else", ox.Bind(&checkout)).
			Bool("progress", "show the progress, also when it does not go to a terminal", ox.Bind(&o.progress)).
			String("depth", "get only the last N commits", ox.Spec("N"), ox.Bind(&depth)).
			Bool("single-branch", "accepted, and does nothing", ox.Bind(&single)).
			String("jobs", "accepted: the applet gets one submodule at a time", ox.Spec("N"), ox.Short("j"), ox.Bind(&jobs)).
			Bool("remote", "not supported", ox.Bind(&remote)).
			Bool("merge", "not supported", ox.Bind(&merge)).
			Bool("rebase", "not supported", ox.Bind(&rebase))
	case "status":
		flags = flags.
			Bool("recursive", "list the submodules of the submodules too", ox.Bind(&o.recursive)).
			Bool("cached", "accepted, and does nothing", ox.Bind(&cached))
	case "init":
	case "sync":
		flags = flags.Bool("recursive", "do the same in the submodules of the submodules", ox.Bind(&o.recursive))
	default:
		return usagef("git of hail has 'git submodule' with update, status, init, sync and foreach only, and not with '%s'", sub)
	}
	ops, after, _, err := g.options("submodule "+sub, "get the submodules, or list them", "[PATH]...", args, flags)
	if err != nil {
		return err
	}
	if remote || merge || rebase {
		return fatalf("git of hail has no submodule update with --remote, --merge or --rebase")
	}
	o.quiet = quiet
	if o.depth, err = parseDepth(depth); err != nil {
		return err
	}
	ops = append(ops, after...)
	r, err := g.openTree()
	if err != nil {
		return err
	}
	defer func() { _ = r.Close() }()
	switch sub {
	case "update":
		return g.updateSubmodules(r, &o, ops, 0)
	case "sync":
		return g.syncModules(r, ops, "", o.recursive, quiet, 0)
	case "init":
		list, err := g.modules(r, ops)
		if err != nil {
			return err
		}
		for _, m := range list {
			err := m.Init()
			if errors.Is(err, gogit.ErrSubmoduleAlreadyInitialized) {
				continue
			}
			if err != nil {
				return err
			}
			if !quiet {
				g.notef("Submodule '%s' (%s) registered for path '%s'", m.Config().Name, m.Config().URL, m.path)
			}
		}
		return nil
	}
	return g.submoduleStatus(r, ops, "", o.recursive, 0)
}

// submoduleStatus lists the submodules of r. before is the path of r in the
// repository above it.
func (g *git) submoduleStatus(r *repo, args []string, before string, recursive bool, depth int) error {
	list, err := g.modules(r, args)
	if err != nil {
		return err
	}
	if len(list) > 0 && depth >= maxNesting {
		return fatalf("submodules are nested more than %d deep", maxNesting)
	}
	for _, m := range list {
		name := g.quotePath(r, before+m.path)
		sub, err := g.openModule(r, m)
		if err != nil {
			return err
		}
		if sub == nil {
			fmt.Fprintf(g.out, "-%s %s\n", m.want, name)
			continue
		}
		head, err := sub.commitOf("HEAD")
		if err != nil {
			return err
		}
		mark := " "
		if head.Hash != m.want {
			mark = "+"
		}
		fmt.Fprintf(g.out, "%s%s %s (%s)\n", mark, head.Hash, name, sub.short(head.Hash, g.abbrev(sub)))
		if recursive {
			if err := g.submoduleStatus(sub, nil, before+m.path+"/", true, depth+1); err != nil {
				return err
			}
		}
		_ = sub.Close()
	}
	return nil
}
