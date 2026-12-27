//go:build !tinygo && !js && !wasip1

package git

import (
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"

	gogit "github.com/go-git/go-git/v6"
	"github.com/go-git/go-git/v6/config"
	"github.com/go-git/go-git/v6/plumbing"
	"github.com/go-git/go-git/v6/storage"
	"github.com/go-git/go-git/v6/storage/memory"
	"github.com/xo/ox"

	"github.com/xo/hail/vfs"
)

// fetchHead is the file that holds what the last fetch got.
const fetchHead = "FETCH_HEAD"

// unshallow is the depth that asks for every commit.
const unshallow = 1<<31 - 1

// nullStorage returns a storage for a question that keeps nothing.
func nullStorage() storage.Storer { return memory.NewStorage() }

// fetchOptions holds the options of fetch, and those of pull that a fetch
// takes.
type fetchOptions struct {
	depth                         string
	unshallow, tags, noTags       bool
	prune, force, quiet, progress bool
	all, verbose, recurse, append bool
	noRecurse                     bool
	jobs, filter                  string
	refmap                        []string
}

// flags returns the flags that fetch and pull share.
func (o *fetchOptions) flags() *ox.FlagSet {
	return ox.Flags().
		String("depth", "get only the last N commits", ox.Spec("N"), ox.Bind(&o.depth)).
		Bool("unshallow", "get every commit that the repository does not have", ox.Bind(&o.unshallow)).
		Bool("tags", "get every tag", ox.Short("t"), ox.Bind(&o.tags)).
		Bool("no-tags", "get no tags", ox.Bind(&o.noTags)).
		Bool("prune", "remove the remote branches that are gone", ox.Short("p"), ox.Bind(&o.prune)).
		Bool("force", "update a branch also when the new commit does not follow the old one", ox.Short("f"), ox.Bind(&o.force)).
		Bool("quiet", "write only errors", ox.Short("q"), ox.Bind(&o.quiet)).
		Bool("progress", "show the progress, also when it does not go to a terminal", ox.Bind(&o.progress)).
		Bool("verbose", "accepted, and does nothing", ox.Short("v"), ox.Bind(&o.verbose)).
		Array("refmap", "put a branch that has no place where REFSPEC says", ox.Spec("REFSPEC"), ox.Bind(&o.refmap)).
		String("filter", "accepted: the applet gets every object", ox.Spec("FILTER"), ox.Bind(&o.filter)).
		Bool("update-head-ok", "accepted, and does nothing", ox.Short("u"), ox.Bind(new(bool))).
		Bool("no-auto-gc", "accepted, and does nothing", ox.Aliases("no-auto-maintenance"), ox.Bind(new(bool))).
		Bool("no-recurse-submodules", "accepted: a fetch does not touch the submodules", ox.Bind(&o.noRecurse)).
		String("jobs", "accepted: the applet gets one thing at a time", ox.Spec("N"), ox.Short("j"), ox.Bind(&o.jobs))
}

// got is one reference that a fetch got.
type got struct {
	hash plumbing.Hash
	// name is the reference of the other repository, or "" for a commit.
	name plumbing.ReferenceName
	// merge is true when a pull goes to it.
	merge bool
}

// fetch is the command fetch.
func (g *git) fetch(args []string) error {
	var o fetchOptions
	ops, after, _, err := g.options("fetch", "get commits from another repository", "[REMOTE [REF]...]", args, o.flags().
		Bool("all", "fetch from every remote", ox.Bind(&o.all)))
	if err != nil {
		return err
	}
	ops = append(ops, after...)
	r, err := g.open()
	if err != nil {
		return err
	}
	if o.all {
		if len(ops) > 0 {
			return fatalf("fetch --all does not take a repository argument")
		}
		cfg, err := r.Config()
		if err != nil {
			return err
		}
		for _, name := range sortedKeys(cfg.Remotes) {
			if _, err := g.fetchFrom(r, name, nil, &o); err != nil {
				return err
			}
		}
		return nil
	}
	remote := ""
	if len(ops) > 0 {
		remote, ops = ops[0], ops[1:]
	}
	_, err = g.fetchFrom(r, remote, ops, &o)
	return err
}

// sortedKeys returns the keys of m in order.
func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// follows returns the remote and the branch that the current branch
// follows, or "".
func (r *repo) follows(cfg *config.Config) (remote string, merge plumbing.ReferenceName) {
	head, err := r.Reference(plumbing.HEAD, false)
	if err != nil || head.Type() != plumbing.SymbolicReference {
		return "", ""
	}
	if b, ok := cfg.Branches[head.Target().Short()]; ok {
		return b.Remote, b.Merge
	}
	return "", ""
}

// refsNow returns every reference with its object.
func (r *repo) refsNow() (map[string]plumbing.Hash, error) {
	m := map[string]plumbing.Hash{}
	iter, err := r.References()
	if err != nil {
		return nil, err
	}
	return m, iter.ForEach(func(ref *plumbing.Reference) error {
		if ref.Type() == plumbing.HashReference && ref.Name() != plumbing.HEAD {
			m[ref.Name().String()] = ref.Hash()
		}
		return nil
	})
}

// fetchFrom fetches the references names from the remote, which is a name
// or a URL. Without names it fetches what the configuration says.
func (g *git) fetchFrom(r *repo, remote string, names []string, o *fetchOptions) ([]got, error) {
	cfg, err := r.Config()
	if err != nil {
		return nil, err
	}
	from, merge := r.follows(cfg)
	if remote == "" {
		if remote = from; remote == "" {
			remote = gogit.DefaultRemoteName
		}
	}
	if remote != from {
		merge = ""
	}
	rc, known := cfg.Remotes[remote]
	var use string
	if known && len(rc.URLs) > 0 {
		_, use, err = g.remoteURL(r, rc.URLs[0])
	} else if known || !strings.ContainsAny(remote, "/:\\.") {
		return nil, fatalf("'%s' does not appear to be a git repository", remote)
	} else {
		_, use, err = g.remoteURL(r, remote)
	}
	if err != nil {
		return nil, err
	}
	fo := &gogit.FetchOptions{RemoteURL: use, Force: o.force, Prune: o.prune, Tags: plumbing.TagFollowing}
	if known {
		fo.RemoteName = remote
	}
	if fo.Depth, err = parseDepth(o.depth); err != nil {
		return nil, err
	}
	switch {
	case o.unshallow && fo.Depth > 0:
		return nil, fatalf("options '--depth' and '--unshallow' cannot be used together")
	case o.unshallow:
		if list, _ := r.Storer.Shallow(); len(list) == 0 {
			return nil, fatalf("--unshallow on a complete repository does not make sense")
		}
		fo.Depth = unshallow
	}
	noTags := false
	if known {
		for _, s := range r.settings {
			noTags = noTags || strings.EqualFold(s.section, "remote") && s.sub == remote && strings.EqualFold(s.key, "tagopt") && s.value == "--no-tags"
		}
	}
	switch {
	case o.tags:
		fo.Tags = plumbing.AllTags
	case o.noTags, noTags:
		fo.Tags = plumbing.NoTags
	}

	refs, err := g.list(r, use, false)
	if err != nil {
		return nil, err
	}
	var results []got
	switch {
	case len(names) > 0:
		if len(o.refmap) > 0 {
			places := &config.RemoteConfig{}
			for _, s := range o.refmap {
				if s == "" {
					continue
				}
				spec := config.RefSpec(s)
				if spec.Validate() != nil {
					return nil, fatalf("invalid refspec '%s'", s)
				}
				places.Fetch = append(places.Fetch, spec)
			}
			rc = places
		}
		if fo.RefSpecs, results, err = g.namedSpecs(refs, rc, names); err != nil {
			return nil, err
		}
		if !o.tags && slices.ContainsFunc(names, func(n string) bool { return !strings.Contains(n, ":") }) {
			fo.Tags = plumbing.NoTags
		}
	case known && len(rc.Fetch) > 0:
		fo.RefSpecs = rc.Fetch
		for _, ref := range refs.list {
			if ref.Name() != plumbing.HEAD && config.MatchAny(rc.Fetch, ref.Name()) {
				results = append(results, got{ref.Hash(), ref.Name(), ref.Name() == merge})
			}
		}
	default:
		hash, ok := refs.hash(plumbing.HEAD)
		if !ok {
			return nil, fatalf("couldn't find remote ref HEAD")
		}
		fo.RefSpecs = []config.RefSpec{config.RefSpec("+" + hash.String() + ":" + hash.String())}
		results = []got{{hash, plumbing.HEAD, true}}
		fo.Tags = plumbing.NoTags
	}
	if len(refs.list) == 0 && len(results) == 0 {
		return nil, nil
	}
	before, err := r.refsNow()
	if err != nil {
		return nil, err
	}
	if fo.RemoteName == "" {
		// go-git needs a remote for its settings only
		err = g.fetchURL(r, fo, o)
	} else {
		err = g.fetchInto(r, fo, o.progress, o.quiet)
	}
	if err != nil {
		return nil, err
	}
	if err := g.writeFetchHead(r, results, use); err != nil {
		return nil, err
	}
	if o.quiet {
		return results, nil
	}
	now, err := r.refsNow()
	if err != nil {
		return nil, err
	}
	g.showRefs(r, use, before, now)
	return results, nil
}

// fetchURL fetches from a URL that no remote of the repository names.
func (g *git) fetchURL(r *repo, fo *gogit.FetchOptions, o *fetchOptions) error {
	opts, err := g.clientOptions(r)
	if err != nil {
		return err
	}
	fo.ClientOptions = opts
	if w := g.showProgress(o.progress, o.quiet); w != nil {
		fo.Progress = w
	}
	rem, err := r.CreateRemoteAnonymous(&config.RemoteConfig{Name: "anonymous", URLs: []string{fo.RemoteURL}})
	if err != nil {
		return err
	}
	fo.RemoteName = "anonymous"
	err = rem.FetchContext(g.ctx, fo)
	g.net.progress.end()
	g.net.progress = nil
	if err != nil && !errors.Is(err, gogit.NoErrAlreadyUpToDate) {
		return g.accessError(fo.RemoteURL, err)
	}
	return nil
}

// namedSpecs returns the refspecs for the names of a command line. rc is the
// configuration of the remote, or nil for a URL.
func (g *git) namedSpecs(refs *refList, rc *config.RemoteConfig, names []string) ([]config.RefSpec, []got, error) {
	var specs []config.RefSpec
	var results []got
	for i := 0; i < len(names); i++ {
		name := names[i]
		if name == "tag" && i+1 < len(names) {
			i++
			name = "refs/tags/" + names[i] + ":refs/tags/" + names[i]
		}
		plus := ""
		if rest, ok := strings.CutPrefix(name, "+"); ok {
			plus, name = "+", rest
		}
		src, dst, hasDst := strings.Cut(name, ":")
		if strings.Contains(src, "*") {
			if !hasDst {
				return nil, nil, fatalf("invalid refspec '%s'", names[i])
			}
			spec := config.RefSpec(plus + name)
			if spec.Validate() != nil {
				return nil, nil, fatalf("invalid refspec '%s'", names[i])
			}
			specs = append(specs, spec)
			for _, ref := range refs.list {
				if spec.Match(ref.Name()) {
					results = append(results, got{ref.Hash(), ref.Name(), false})
				}
			}
			continue
		}
		if plumbing.IsHash(src) {
			if dst == "" {
				dst = src
			}
			specs = append(specs, config.RefSpec("+"+src+":"+dst))
			results = append(results, got{plumbing.NewHash(src), "", true})
			continue
		}
		full, hash, ok := refs.expand(src)
		if !ok {
			return nil, nil, fatalf("couldn't find remote ref %s", src)
		}
		results = append(results, got{hash, full, true})
		switch {
		case dst != "":
			if !strings.HasPrefix(dst, "refs/") {
				if full.IsTag() {
					dst = "refs/tags/" + dst
				} else {
					dst = "refs/heads/" + dst
				}
			}
		case full.IsTag():
			dst = full.String()
		default:
			// a branch that the configuration follows goes to its place
			dst, plus = hash.String(), "+"
			if rc != nil {
				for _, s := range rc.Fetch {
					if s.Match(full) {
						dst = s.Dst(full).String()
					}
				}
			}
		}
		from := full.String()
		if plumbing.IsHash(dst) {
			from = dst
		}
		specs = append(specs, config.RefSpec(plus+from+":"+dst))
	}
	return specs, results, nil
}

// expand returns the reference that the short name names in the list.
func (l *refList) expand(name string) (plumbing.ReferenceName, plumbing.Hash, bool) {
	for _, form := range []string{"%s", "refs/%s", "refs/tags/%s", "refs/heads/%s"} {
		full := plumbing.ReferenceName(fmt.Sprintf(form, name))
		if h, ok := l.hash(full); ok {
			return full, h, true
		}
	}
	return "", plumbing.ZeroHash, false
}

// writeFetchHead writes the file FETCH_HEAD, which a script then checks out.
func (g *git) writeFetchHead(r *repo, results []got, use string) error {
	var b strings.Builder
	for _, merge := range []bool{true, false} {
		for _, f := range results {
			if f.merge != merge {
				continue
			}
			note, what := "", ""
			if !f.merge {
				note = "not-for-merge"
			}
			switch {
			case f.name.IsBranch():
				what = "branch '" + f.name.Short() + "' of "
			case f.name.IsTag():
				what = "tag '" + f.name.Short() + "' of "
			case f.name != "" && f.name != plumbing.HEAD:
				what = "'" + f.name.String() + "' of "
			}
			fmt.Fprintf(&b, "%s\t%s\t%s%s\n", f.hash, note, what, redact(strings.TrimSuffix(use, ".git")))
		}
	}
	f, err := g.inv.OpenFile(r.git+"/"+fetchHead, vfs.O_WRONLY|vfs.O_CREATE|vfs.O_TRUNC, 0o666)
	if err != nil {
		return err
	}
	_, err = f.Write([]byte(b.String()))
	return errors.Join(err, f.Close())
}

// showRefs lists the references that changed.
func (g *git) showRefs(r *repo, use string, before, now map[string]plumbing.Hash) {
	var lines []string
	n := g.abbrev(r)
	for _, name := range sortedKeys(now) {
		old, ok := before[name]
		short := plumbing.ReferenceName(name).Short()
		switch {
		case !ok:
			lines = append(lines, fmt.Sprintf(" * [new]  %s", short))
		case old != now[name]:
			lines = append(lines, fmt.Sprintf("   %s..%s  %s", r.short(old, n), r.short(now[name], n), short))
		}
	}
	for _, name := range sortedKeys(before) {
		if _, ok := now[name]; !ok {
			lines = append(lines, fmt.Sprintf(" - [gone]  %s", plumbing.ReferenceName(name).Short()))
		}
	}
	if len(lines) > 0 {
		g.notef("From %s\n%s", use, strings.Join(lines, "\n"))
	}
}

// pull is the command pull. It only goes forward.
func (g *git) pull(args []string) error {
	var o fetchOptions
	var ffOnly, noFF, noRebase bool
	var rebase string
	var rebaseSet bool
	ops, after, _, err := g.options("pull", "fetch, and go forward to the new commit", "[REMOTE [BRANCH]]", args, o.flags().
		Bool("ff-only", "accepted: a pull of hail never makes a merge", ox.Bind(&ffOnly)).
		Bool("no-ff", "not supported", ox.Bind(&noFF)).
		Bool("no-rebase", "accepted: a pull of hail never rebases", ox.Bind(&noRebase)).
		String("rebase", "only false is supported", ox.Short("r"), ox.Spec("WHEN"), ox.NoArg(true, "true"), ox.OptionalValue("WHEN"), ox.BindSet(&rebase, &rebaseSet)).
		Bool("recurse-submodules", "update the submodules too", ox.Bind(&o.recurse)))
	if err != nil {
		return err
	}
	ops = append(ops, after...)
	switch {
	case noFF:
		return fatalf("the library go-git cannot merge, so pull has no --no-ff")
	case rebaseSet && rebase != "false":
		return fatalf("the library go-git cannot rebase, so pull has no --rebase")
	case len(ops) > 2:
		return fatalf("pull takes one branch")
	}
	r, err := g.openTree()
	if err != nil {
		return err
	}
	remote := ""
	if len(ops) > 0 {
		remote = ops[0]
	}
	results, err := g.fetchFrom(r, remote, ops[min(1, len(ops)):], &o)
	if err != nil {
		return err
	}
	i := slices.IndexFunc(results, func(f got) bool { return f.merge })
	if i < 0 {
		return fatalf("the current branch follows no branch of the remote. Name one, as in 'git pull origin main'")
	}
	to, err := r.peel(results[i].hash)
	if err != nil {
		return err
	}
	head, err := r.Head()
	if errors.Is(err, plumbing.ErrReferenceNotFound) {
		// the branch has no commit yet
		if err := g.guard(r, to); err != nil {
			return err
		}
		ref, err := r.Reference(plumbing.HEAD, false)
		if err != nil {
			return err
		}
		if err := r.Storer.SetReference(plumbing.NewHashReference(ref.Target(), to.Hash)); err != nil {
			return err
		}
		return g.write(r, to)
	}
	if err != nil {
		return err
	}
	switch old, cut, err := r.isAncestor(to.Hash, head.Hash()); {
	case err != nil:
		return err
	case old:
		if !o.quiet {
			fmt.Fprintln(g.out, "Already up to date.")
		}
		return nil
	default:
		forward, cut2, err := r.isAncestor(head.Hash(), to.Hash)
		if err != nil {
			return err
		}
		if !forward && (cut || cut2) {
			return fatalf("Not possible to fast-forward: the history of this shallow repository does not show that the new commit follows HEAD. 'git reset --hard %s' goes there without this check", to.Hash)
		}
		if !forward {
			return fatalf("Not possible to fast-forward, aborting. Git of hail cannot merge or rebase")
		}
	}
	if err := g.guard(r, to); err != nil {
		return err
	}
	if !o.quiet {
		n := g.abbrev(r)
		fmt.Fprintf(g.out, "Updating %s..%s\nFast-forward\n", r.short(head.Hash(), n), r.short(to.Hash, n))
	}
	if err := g.write(r, to); err != nil {
		return err
	}
	if o.recurse {
		return g.updateSubmodules(r, &subOptions{init: true, recursive: true, quiet: o.quiet, progress: o.progress}, nil, 0)
	}
	return nil
}

// remote is the command remote.
func (g *git) remote(args []string) error {
	var verbose, push, all, more, tags, noTags, fetch, prune bool
	var track []string
	sub := ""
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		sub, args = args[0], args[1:]
	}
	flags := ox.Flags()
	switch sub {
	case "get-url":
		flags = flags.Bool("push", "show the URL of a push", ox.Bind(&push)).Bool("all", "show every URL", ox.Bind(&all))
	case "set-url":
		flags = flags.Bool("push", "set the URL of a push", ox.Bind(&push)).Bool("add", "keep the URLs that are there", ox.Bind(&more))
	case "add":
		flags = flags.
			Bool("fetch", "fetch from the new remote", ox.Short("f"), ox.ShortOnly(), ox.Bind(&fetch)).
			Bool("tags", "get every tag in each fetch", ox.Bind(&tags)).
			Bool("no-tags", "get no tags in a fetch", ox.Bind(&noTags)).
			Array("track", "fetch only BRANCH", ox.Spec("BRANCH"), ox.Short("t"), ox.ShortOnly(), ox.Bind(&track))
	case "update":
		flags = flags.Bool("prune", "remove the remote branches that are gone", ox.Short("p"), ox.Bind(&prune))
	case "rename":
		flags = flags.Bool("progress", "accepted, and does nothing", ox.Bind(new(bool))).Bool("no-progress", "accepted, and does nothing", ox.Bind(new(bool)))
	default:
		flags = flags.Bool("verbose", "show the URLs", ox.Short("v"), ox.Bind(&verbose))
	}
	ops, after, _, err := g.options("remote", "list or change the remote repositories", "[get-url|set-url|add|remove|rename|update] [NAME [URL]]", args, flags)
	if err != nil {
		return err
	}
	ops = append(ops, after...)
	r, err := g.open()
	if err != nil {
		return err
	}
	cfg, err := r.Config()
	if err != nil {
		return err
	}
	want := map[string]int{"": 0, "show": 0, "get-url": 1, "set-url": 2, "add": 2, "remove": 1, "rm": 1, "rename": 2, "update": 0}
	n, ok := want[sub]
	if !ok {
		return usagef("git of hail has no 'git remote %s'", sub)
	}
	if len(ops) != n {
		return usagef("wrong number of arguments of 'git remote %s'", sub)
	}
	if n > 0 && sub != "add" && cfg.Remotes[ops[0]] == nil {
		return &stop{2, "error: No such remote '" + ops[0] + "'"}
	}
	switch sub {
	case "", "show":
		for _, name := range sortedKeys(cfg.Remotes) {
			if !verbose {
				fmt.Fprintln(g.out, name)
				continue
			}
			for _, u := range cfg.Remotes[name].URLs {
				u = redact(g.rewrite(r, u))
				fmt.Fprintf(g.out, "%s\t%s (fetch)\n%s\t%s (push)\n", name, u, name, u)
			}
		}
		return nil
	case "update":
		for _, name := range sortedKeys(cfg.Remotes) {
			if _, err := g.fetchFrom(r, name, nil, &fetchOptions{prune: prune}); err != nil {
				return err
			}
		}
		return nil
	case "rename":
		return g.renameRemote(r, cfg, ops[0], ops[1])
	case "get-url":
		urls := cfg.Remotes[ops[0]].URLs
		if push {
			var to []string
			for _, s := range r.settings {
				if s.name() == inSection("remote", ops[0], "pushurl").full {
					to = append(to, s.value)
				}
			}
			if len(to) > 0 {
				urls = to
			}
		}
		if !all {
			urls = urls[:min(1, len(urls))]
		}
		for _, u := range urls {
			fmt.Fprintln(g.out, redact(g.rewrite(r, u)))
		}
		return nil
	case "set-url":
		// go-git keeps the old URL when a setting url.*.insteadOf holds for it
		key := "url"
		if push {
			key = "pushurl"
		}
		err := g.changeConfig(r, (&configChange{settingName: inSection("remote", ops[0], key), value: storedURL(ops[1]), add: more}).apply)
		if s := (*stop)(nil); errors.As(err, &s) && s.status == statusNoMatch {
			return fatalf("could not set 'remote.%s.%s', because it has more than one value. 'git config --replace-all' sets it", ops[0], key)
		}
		return err
	case "add":
		if cfg.Remotes[ops[0]] != nil {
			return &stop{3, "error: remote " + ops[0] + " already exists."}
		}
		if !validName("refs/remotes/" + ops[0] + "/x") {
			return fatalf("'%s' is not a valid remote name", ops[0])
		}
		rc := &config.RemoteConfig{Name: ops[0], URLs: []string{storedURL(ops[1])}}
		if len(track) == 0 {
			track = []string{"*"}
		}
		for _, b := range track {
			rc.Fetch = append(rc.Fetch, config.RefSpec("+refs/heads/"+b+":refs/remotes/"+ops[0]+"/"+b))
		}
		cfg.Remotes[ops[0]] = rc
		if err := r.SetConfig(cfg); err != nil {
			return err
		}
		if tags != noTags {
			value := "--tags"
			if noTags {
				value = "--no-tags"
			}
			if err := g.changeConfig(r, setTo(inSection("remote", ops[0], "tagOpt"), value)); err != nil {
				return err
			}
		}
		if !fetch {
			return nil
		}
		if r, err = g.open(); err != nil {
			return err
		}
		_, err := g.fetchFrom(r, ops[0], nil, &fetchOptions{})
		return err
	case "remove", "rm":
		return g.dropRemote(r, ops[0])
	}
	return r.SetConfig(cfg)
}

// renameRemote gives the remote old a new name, with its branches and the
// settings that name it.
func (g *git) renameRemote(r *repo, cfg *config.Config, old, name string) error {
	if old == name {
		return nil
	}
	if cfg.Remotes[name] != nil {
		return &stop{3, "error: remote " + name + " already exists."}
	}
	if !validName("refs/remotes/" + name + "/x") {
		return fatalf("'%s' is not a valid remote name", name)
	}
	before, now := "refs/remotes/"+old+"/", "refs/remotes/"+name+"/"
	var edits []configEdit
	var fetch []string
	for _, spec := range cfg.Remotes[old].Fetch {
		fetch = append(fetch, strings.Replace(spec.String(), ":"+before, ":"+now, 1))
	}
	if len(fetch) > 0 {
		edits = append(edits, setTo(inSection("remote", old, "fetch"), fetch...))
	}
	edits = append(edits, renameSection("remote."+old, inSection("remote", name, "x")))
	for _, s := range r.settings {
		key := strings.ToLower(s.key)
		if s.value != old {
			continue
		}
		if strings.EqualFold(s.section, "branch") && s.sub != "" && (key == "remote" || key == "pushremote") || s.name() == "remote.pushdefault" {
			edits = append(edits, setTo(inSection(s.section, s.sub, s.key), name))
		}
	}
	if err := g.changeConfig(r, edits...); err != nil {
		return err
	}
	list, err := r.refsNow()
	if err != nil {
		return err
	}
	head := plumbing.ReferenceName(before + "HEAD")
	link, err := r.Reference(head, false)
	if err == nil && link.Type() == plumbing.SymbolicReference {
		if err := r.Storer.RemoveReference(head); err != nil {
			return err
		}
	}
	for _, ref := range sortedKeys(list) {
		rest, ok := strings.CutPrefix(ref, before)
		if !ok || ref == head.String() {
			continue
		}
		if err := r.Storer.SetReference(plumbing.NewHashReference(plumbing.ReferenceName(now+rest), list[ref])); err != nil {
			return err
		}
		if err := r.Storer.RemoveReference(plumbing.ReferenceName(ref)); err != nil {
			return err
		}
	}
	if err != nil || link.Type() != plumbing.SymbolicReference {
		return nil
	}
	to := strings.Replace(link.Target().String(), before, now, 1)
	return r.Storer.SetReference(plumbing.NewSymbolicReference(plumbing.ReferenceName(now+"HEAD"), plumbing.ReferenceName(to)))
}

// dropRemote removes the remote name, its branches, and what follows them.
func (g *git) dropRemote(r *repo, name string) error {
	if err := g.changeConfig(r, forgetRemote(name), dropSection("remote."+name)); err != nil {
		return err
	}
	now, err := r.refsNow()
	if err != nil {
		return err
	}
	list := sortedKeys(now)
	for _, ref := range append(list, "refs/remotes/"+name+"/HEAD") {
		if strings.HasPrefix(ref, "refs/remotes/"+name+"/") {
			if err := r.Storer.RemoveReference(plumbing.ReferenceName(ref)); err != nil {
				return err
			}
		}
	}
	return nil
}

// forgetRemote removes the settings that name the remote: those of the
// branches that follow it, and remote.pushDefault.
func forgetRemote(name string) configEdit {
	return func(b []byte, list []setting) ([]byte, []setting, error) {
		last := map[string]settingName{}
		value := map[string]string{}
		for _, s := range list {
			n := inSection(s.section, s.sub, s.key)
			last[n.full], value[n.full] = n, s.value
		}
		var edits []configEdit
		for _, full := range sortedKeys(last) {
			n := last[full]
			if value[full] != name {
				continue
			}
			switch section, key := strings.ToLower(n.section), strings.ToLower(n.key); {
			case section == "branch" && n.sub != "" && key == "remote":
				edits = append(edits, setTo(n), setTo(inSection(n.section, n.sub, "merge")))
			case section == "branch" && n.sub != "" && key == "pushremote", full == "remote.pushdefault":
				edits = append(edits, setTo(n))
			}
		}
		return inOrder(edits...)(b, list)
	}
}

// lsRemote is the command ls-remote.
func (g *git) lsRemote(args []string) error {
	var heads, tags, refsOnly, symref, exit, quiet, onlyURL bool
	var sorted string
	ops, after, _, err := g.options("ls-remote", "list the references of a remote repository", "[REPOSITORY [PATTERN]...]", args, ox.Flags().
		Bool("heads", "list the branches", ox.Short("h"), ox.Aliases("branches", "b"), ox.Bind(&heads)).
		Bool("tags", "list the tags", ox.Short("t"), ox.Bind(&tags)).
		Bool("refs", "do not list HEAD and the commits of the tags", ox.Bind(&refsOnly)).
		Bool("get-url", "print the URL of the remote, and ask nobody", ox.Bind(&onlyURL)).
		String("sort", "sort by refname, or by version:refname", ox.Spec("KEY"), ox.Bind(&sorted)).
		Bool("symref", "show the branch of HEAD", ox.Bind(&symref)).
		Bool("exit-code", "end with the status 2 when nothing matches", ox.Bind(&exit)).
		Bool("quiet", "accepted, and does nothing", ox.Short("q"), ox.Bind(&quiet)))
	if err != nil {
		return err
	}
	ops = append(ops, after...)
	r, err := g.open()
	if err != nil && g.noRepository(err) {
		// go sets GIT_DIR before it makes that repository
		r, err = nil, nil
	}
	if err != nil {
		return err
	}
	where := gogit.DefaultRemoteName
	if len(ops) > 0 {
		where, ops = ops[0], ops[1:]
	}
	if r != nil {
		cfg, err := r.Config()
		if err != nil {
			return err
		}
		if rc := cfg.Remotes[where]; rc != nil && len(rc.URLs) > 0 {
			where = rc.URLs[0]
		}
	} else if where == gogit.DefaultRemoteName {
		return fatalf("No remote configured to list refs from.")
	}
	if onlyURL {
		fmt.Fprintln(g.out, redact(g.rewrite(r, where)))
		return nil
	}
	key, reverse := strings.CutPrefix(sorted, "-")
	order := strings.Compare
	switch key {
	case "", "refname":
	case "version:refname", "v:refname":
		order = (&refLister{suffixes: g.suffixes(r)}).compareVersions
	default:
		return fatalf("git of hail has no ls-remote --sort=%s", key)
	}
	_, use, err := g.remoteURL(r, where)
	if err != nil {
		return err
	}
	refs, err := g.list(r, use, !refsOnly)
	if err != nil {
		return err
	}
	list := slices.Clone(refs.list)
	sort.SliceStable(list, func(i, j int) bool {
		a, b := list[i].Name(), list[j].Name()
		if sorted != "" {
			c := order(a.String(), b.String())
			return c < 0 && !reverse || c > 0 && reverse
		}
		if (a == plumbing.HEAD) != (b == plumbing.HEAD) {
			return a == plumbing.HEAD
		}
		return a < b
	})
	found := false
	for _, ref := range list {
		name := ref.Name()
		if refsOnly && name == plumbing.HEAD || (heads || tags) && !(heads && name.IsBranch() || tags && name.IsTag()) {
			continue
		}
		if len(ops) > 0 && !slices.ContainsFunc(ops, func(p string) bool { return tailMatch(p, name.String()) }) {
			continue
		}
		hash, ok := refs.hash(name)
		if !ok {
			continue
		}
		found = true
		if symref && ref.Type() == plumbing.SymbolicReference {
			fmt.Fprintf(g.out, "ref: %s\t%s\n", ref.Target(), name)
		}
		fmt.Fprintf(g.out, "%s\t%s\n", hash, name)
	}
	if !found && exit {
		return &stop{status: 2}
	}
	return nil
}

// tailMatch reports whether the pattern matches the name, or the end of it
// after a slash.
func tailMatch(pattern, name string) bool {
	return glob("*/"+pattern, "/"+name)
}
