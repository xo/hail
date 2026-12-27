//go:build !tinygo && !js && !wasip1

package git

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path"
	"strconv"
	"strings"

	gogit "github.com/go-git/go-git/v6"
	"github.com/go-git/go-git/v6/config"
	"github.com/go-git/go-git/v6/plumbing"
	"github.com/go-git/go-git/v6/plumbing/transport"
	"github.com/xo/ox"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/vfs"
)

// parseDepth reads the value of --depth.
func parseDepth(s string) (int, error) {
	if s == "" {
		return 0, nil
	}
	n, err := strconv.Atoi(s)
	if err != nil || n < 1 || n > 1<<31-1 {
		return 0, fatalf("depth %s is not a positive number", s)
	}
	return n, nil
}

// cloneOptions holds the options of clone.
type cloneOptions struct {
	branch, origin, depth, jobs, filter      string
	single, notSingle, noTags, recurse, bare bool
	shallowSub, quiet, progress, noCheckout  bool
	verbose, mirror, local                   bool
	config                                   []string
	settings                                 []setting
}

// clone is the command clone.
func (g *git) clone(args []string) error {
	var o cloneOptions
	ops, after, _, err := g.options("clone", "copy a repository into a new folder", "REPOSITORY [DIR]", args, ox.Flags().
		String("branch", "check out the branch or the tag NAME", ox.Spec("NAME"), ox.Short("b"), ox.Bind(&o.branch)).
		String("depth", "get only the last N commits", ox.Spec("N"), ox.Bind(&o.depth)).
		Bool("single-branch", "get only one branch", ox.Bind(&o.single)).
		Bool("no-single-branch", "get every branch, also with --depth", ox.Bind(&o.notSingle)).
		Bool("no-tags", "get no tags", ox.Bind(&o.noTags)).
		Bool("recurse-submodules", "get the submodules too", ox.Bind(&o.recurse), ox.Aliases("recursive")).
		Bool("shallow-submodules", "get only the last commit of each submodule", ox.Bind(&o.shallowSub)).
		String("origin", "name the remote NAME and not origin", ox.Spec("NAME"), ox.Short("o"), ox.Bind(&o.origin)).
		Bool("quiet", "write only errors", ox.Short("q"), ox.Bind(&o.quiet)).
		Bool("progress", "show the progress, also when it does not go to a terminal", ox.Bind(&o.progress)).
		Bool("verbose", "accepted, and does nothing", ox.Short("v"), ox.Bind(&o.verbose)).
		Bool("no-checkout", "do not check out the files", ox.Short("n"), ox.Bind(&o.noCheckout)).
		Bool("bare", "make a repository without a work tree", ox.Bind(&o.bare)).
		Bool("mirror", "make a bare repository with every reference", ox.Bind(&o.mirror)).
		Array("config", "set NAME=VALUE in the new repository", ox.Spec("NAME=VALUE"), ox.Short("c"), ox.Bind(&o.config)).
		String("filter", "accepted: the applet gets every object", ox.Spec("FILTER"), ox.Bind(&o.filter)).
		Bool("no-local", "accepted: the applet always copies the objects", ox.Aliases("no-hardlinks"), ox.Bind(&o.local)).
		String("template", "accepted: the applet copies no template", ox.Spec("DIR"), ox.Bind(new(string))).
		String("jobs", "accepted: the applet gets one submodule at a time", ox.Spec("N"), ox.Short("j"), ox.Bind(&o.jobs)))
	if err != nil {
		return err
	}
	if o.mirror {
		o.bare = true
	}
	for _, v := range o.config {
		s, err := parseParam(v)
		if err != nil {
			return err
		}
		o.settings = append(o.settings, s)
		g.params = append(g.params, s)
	}
	ops = append(ops, after...)
	switch {
	case len(ops) == 0:
		return fatalf("You must specify a repository to clone.")
	case len(ops) > 2:
		return fatalf("Too many arguments.")
	case o.bare && o.recurse:
		return fatalf("a bare repository has no submodules")
	}
	depth, err := parseDepth(o.depth)
	if err != nil {
		return err
	}
	if o.origin == "" {
		o.origin = gogit.DefaultRemoteName
	}
	if !validName("refs/remotes/" + o.origin + "/x") {
		return fatalf("'%s' is not a valid remote name", o.origin)
	}
	keep, use, err := g.remoteURL(nil, ops[0])
	if err != nil {
		return err
	}
	dir := ""
	if len(ops) == 2 {
		dir = ops[1]
	} else if dir, err = folderOf(ops[0], o.bare); err != nil {
		return err
	}
	made, err := g.newDir(dir)
	if err != nil {
		return err
	}
	g.made.Store(made)
	if !o.quiet {
		if o.bare {
			g.notef("Cloning into bare repository '%s'...", dir)
		} else {
			g.notef("Cloning into '%s'...", dir)
		}
	}
	err = g.cloneInto(g.clean(dir), keep, use, depth, &o)
	if err == nil {
		err = g.ctx.Err()
	}
	if err != nil {
		g.cleaning.Store(true)
		if m := g.made.Swap(nil); m != nil {
			m.undo(g.inv)
		}
		return err
	}
	g.made.Store(nil)
	return nil
}

// folderOf returns the folder that clone makes for the URL raw.
func folderOf(raw string, bare bool) (string, error) {
	s := strings.TrimRight(slash(raw), "/")
	if u, err := transport.ParseURL(raw); err == nil && u.Scheme != "file" {
		s = strings.TrimRight(u.Path, "/")
	}
	s = strings.TrimRight(strings.TrimSuffix(s, "/.git"), "/")
	name := strings.TrimSuffix(path.Base(s), ".git")
	if i := strings.LastIndexByte(name, ':'); i >= 0 {
		name = name[i+1:]
	}
	var b strings.Builder
	for _, c := range name {
		if c < ' ' || c == 0x7f {
			c = ' '
		}
		b.WriteRune(c)
	}
	name = strings.TrimSpace(b.String())
	if name == "" || name == "." || name == ".." || name == "/" || strings.HasPrefix(name, "-") {
		return "", fatalf("No directory name could be guessed. Please specify a directory on the command line")
	}
	if bare {
		name += ".git"
	}
	return name, nil
}

// madeDir is a folder that a clone fills, and how to put back what was
// there.
type madeDir struct {
	// top is the first folder that the clone made, or the folder that was
	// there and empty.
	top string
	// was is true when top was there.
	was bool
}

// newDir makes the folder dir and the folders before it. A folder that is
// there must be empty.
func (g *git) newDir(dir string) (*madeDir, error) {
	fsys, name, err := g.inv.Resolve(dir)
	if err != nil {
		return nil, fatalf("could not create the folder '%s': %s", dir, errText(err))
	}
	list, err := fs.ReadDir(fsys, name)
	switch {
	case err == nil && len(list) == 0:
		return &madeDir{g.inv.Abs(dir), true}, nil
	case err == nil, g.exists(dir):
		return nil, fatalf("destination path '%s' already exists and is not an empty directory.", dir)
	}
	m := &madeDir{}
	var make func(p string) error
	make = func(p string) error {
		if g.isDir(p) {
			return nil
		}
		up := path.Dir(p)
		if up == p {
			return fs.ErrNotExist
		}
		if err := make(up); err != nil {
			return err
		}
		fsys, name, err := g.inv.Resolve(p)
		if err != nil {
			return err
		}
		if err := vfs.Mkdir(fsys, name, 0o777&^g.inv.Umask); err != nil {
			return err
		}
		if m.top == "" {
			m.top = p
		}
		return nil
	}
	if err := make(path.Clean(g.inv.Abs(dir))); err != nil {
		if m.top != "" {
			m.undo(g.inv)
		}
		return nil, fatalf("could not create the folder '%s': %s", dir, errText(err))
	}
	return m, nil
}

// undo removes what the clone made. It runs after an interrupt too, so it
// does not look at the context.
func (m *madeDir) undo(inv *applet.Invocation) {
	fsys, name, err := inv.Resolve(m.top)
	if err != nil {
		return
	}
	// a goroutine of go-git can still end a file after the run stopped
	for range 5 {
		if removeAll(fsys, name, !m.was, 0) == nil {
			return
		}
	}
	inv.Errorf("could not remove all of '%s'", m.top)
}

// removeAll removes the folder name and what is in it, or with self false
// only what is in it. It follows no link.
func removeAll(fsys fs.FS, name string, self bool, depth int) error {
	list, err := fs.ReadDir(fsys, name)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	var first error
	for _, e := range list {
		p := path.Join(name, e.Name())
		if e.IsDir() && depth < 4096 {
			err = removeAll(fsys, p, true, depth+1)
		} else if err = vfs.Remove(fsys, p); errors.Is(err, fs.ErrPermission) {
			// Windows does not remove a file that is only for reading, as
			// a pack is
			_ = vfs.Chmod(fsys, p, 0o600)
			err = vfs.Remove(fsys, p)
		}
		if err != nil && !errors.Is(err, fs.ErrNotExist) && first == nil {
			first = err
		}
	}
	if first == nil && self {
		if err := vfs.Remove(fsys, name); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	return first
}

// validName reports whether name is a name that Git allows for a reference.
func validName(name string) bool { return plumbing.ReferenceName(name).Validate() == nil }

// create makes an empty repository in the folder dir, whose branch is
// branch.
func (g *git) create(dir string, bare bool, branch plumbing.ReferenceName) (*repo, error) {
	p := place{git: dir + "/.git", common: dir + "/.git", top: dir}
	if bare {
		p = place{git: dir, common: dir}
	}
	st, _, err := g.storage(p)
	if err != nil {
		return nil, err
	}
	opts := []gogit.InitOption{gogit.WithDefaultBranch(branch)}
	if !bare {
		work, err := newFolder(g.ctx, g.inv, dir, true)
		if err != nil {
			return nil, err
		}
		opts = append(opts, gogit.WithWorkTree(work))
	}
	r, err := gogit.Init(st, opts...)
	if err != nil {
		return nil, err
	}
	if err := g.describeHost(r, p); err != nil {
		return nil, err
	}
	_ = r.Close()
	return g.openAt(p)
}

// describeHost writes the settings of the new repository r at p that say
// what the files of this computer can do.
func (g *git) describeHost(r *gogit.Repository, p place) error {
	cfg, err := r.Config()
	if err != nil {
		return err
	}
	core := cfg.Raw.Section("core")
	core.SetOption("repositoryformatversion", "0")
	cfg.Core.FileMode = hasExecutableBit
	core.SetOption("filemode", strconv.FormatBool(hasExecutableBit))
	if p.top != "" {
		core.SetOption("logallrefupdates", "true")
	}
	if !g.wantsLinks(nil) || !g.canLink(p.git) {
		core.SetOption("symlinks", "false")
	}
	if noCase(g, p.git) {
		cfg.Core.IgnoreCase = config.NewOptBool(true)
		core.SetOption("ignorecase", "true")
	}
	return r.SetConfig(cfg)
}

// noCase reports whether the file system of the repository dir takes a name
// in another case for the same file.
func noCase(g *git, dir string) bool {
	return g.exists(dir+"/HEAD") && g.exists(dir+"/hEaD")
}

// branchName returns the branch of a new repository.
func (g *git) branchName(name string) (plumbing.ReferenceName, error) {
	if name == "" {
		name, _ = g.lookup(nil, "init.defaultbranch")
	}
	if name == "" {
		name = "master"
	}
	ref := plumbing.NewBranchReferenceName(name)
	if plumbing.ValidateBranchName(name) != nil {
		return "", fatalf("invalid initial branch name: '%s'", name)
	}
	return ref, nil
}

// init is the command init.
func (g *git) init(args []string) error {
	var bare, quiet bool
	var branch, format, hash, template string
	ops, after, _, err := g.options("init", "make an empty repository", "[DIR]", args, ox.Flags().
		Bool("bare", "make a repository without a work tree", ox.Bind(&bare)).
		Bool("quiet", "write only errors", ox.Short("q"), ox.Bind(&quiet)).
		String("initial-branch", "name the first branch NAME", ox.Spec("NAME"), ox.Short("b"), ox.Bind(&branch)).
		String("template", "accepted: the applet copies no template", ox.Spec("DIR"), ox.Bind(&template)).
		String("object-format", "name the objects with HASH, which can only be sha1", ox.Spec("HASH"), ox.Bind(&hash)).
		String("ref-format", "keep the references in the format FORMAT, which can only be files", ox.Spec("FORMAT"), ox.Bind(&format)))
	if err != nil {
		return err
	}
	ops = append(ops, after...)
	if len(ops) > 1 {
		return usagef("too many folders")
	}
	if hash != "" && hash != "sha1" {
		return fatalf("git of hail makes no repository with the object format '%s'", hash)
	}
	if format != "" && format != "files" {
		return fatalf("unsupported format of the references: '%s'", format)
	}
	ref, err := g.branchName(branch)
	if err != nil {
		return err
	}
	dir := "."
	if len(ops) == 1 {
		dir = ops[0]
	}
	if !g.isDir(dir) {
		if _, err := g.newDir(dir); err != nil {
			return err
		}
	}
	dir = g.clean(dir)
	if p, ok, err := g.repoAt(dir); err != nil {
		return err
	} else if ok {
		if !quiet {
			fmt.Fprintf(g.out, "Reinitialized existing Git repository in %s/\n", hostTop(p.git))
		}
		return nil
	}
	r, err := g.create(dir, bare, ref)
	if err != nil {
		return err
	}
	if !quiet {
		fmt.Fprintf(g.out, "Initialized empty Git repository in %s/\n", hostTop(r.git))
	}
	return nil
}

// refList holds the references of a remote repository.
type refList struct {
	list []*plumbing.Reference
	// head is the branch that its HEAD names, or "".
	head plumbing.ReferenceName
}

// hash returns the object that the reference name names.
func (l *refList) hash(name plumbing.ReferenceName) (plumbing.Hash, bool) {
	for _, ref := range l.list {
		if ref.Name() == name {
			if ref.Type() == plumbing.SymbolicReference {
				return l.hash(ref.Target())
			}
			return ref.Hash(), true
		}
	}
	return plumbing.ZeroHash, false
}

// list returns the references of the repository at the URL use.
func (g *git) list(r *repo, use string, peeled bool) (*refList, error) {
	opts, err := g.clientOptions(r)
	if err != nil {
		return nil, err
	}
	o := &gogit.ListOptions{ClientOptions: opts, PeelingOption: gogit.IgnorePeeled}
	if peeled {
		o.PeelingOption = gogit.AppendPeeled
	}
	rem := gogit.NewRemote(nullStorage(), &config.RemoteConfig{Name: gogit.DefaultRemoteName, URLs: []string{use}})
	refs, err := rem.ListContext(g.ctx, o)
	l := &refList{list: refs}
	if errors.Is(err, transport.ErrEmptyRemoteRepository) {
		return l, nil
	}
	if err != nil {
		return nil, g.accessError(use, err)
	}
	for _, ref := range refs {
		if ref.Name() == plumbing.HEAD && ref.Type() == plumbing.SymbolicReference {
			l.head = ref.Target()
		}
	}
	return l, nil
}

// accessError says which repository the error err is about.
func (g *git) accessError(use string, err error) error {
	var s *stop
	if g.ctx.Err() != nil {
		return err
	}
	if errors.As(err, &s) {
		return fatalf("unable to access '%s': %s", use, strings.TrimPrefix(s.msg, "fatal: "))
	}
	if errors.Is(err, errReftable) {
		return err
	}
	return fatalf("unable to access '%s': %s", use, explain(err))
}

// cloneInto fills the folder dir.
func (g *git) cloneInto(dir, keep, use string, depth int, o *cloneOptions) error {
	refs, err := g.list(nil, use, false)
	if err != nil {
		return err
	}
	// ref is the branch or the tag that the clone checks out
	ref := refs.head
	if o.branch != "" {
		ref = ""
		for _, name := range []plumbing.ReferenceName{plumbing.NewBranchReferenceName(o.branch), plumbing.NewTagReferenceName(o.branch)} {
			if _, ok := refs.hash(name); ok {
				ref = name
				break
			}
		}
		if ref == "" {
			return fatalf("Remote branch %s not found in upstream %s", o.branch, o.origin)
		}
	}
	first := ref
	if !first.IsBranch() {
		if first, err = g.branchName(""); err != nil {
			return err
		}
	}
	r, err := g.create(dir, o.bare, first)
	if err != nil {
		return err
	}
	defer func() { _ = r.Close() }()

	single := (o.single || depth > 0) && !o.notSingle && ref != ""
	remote := &config.RemoteConfig{Name: o.origin, URLs: []string{keep}}
	tracking := func(b string) string { return "refs/remotes/" + o.origin + "/" + b }
	var specs []config.RefSpec
	switch {
	case o.mirror:
		specs = append(specs, "+refs/*:refs/*")
		remote.Fetch, remote.Mirror = specs, true
	case o.bare && single && ref.IsBranch():
		specs = append(specs, config.RefSpec("+"+ref.String()+":"+ref.String()))
	case o.bare && !single:
		specs = append(specs, "+refs/heads/*:refs/heads/*")
	case single && ref.IsTag():
		specs = append(specs, config.RefSpec("+"+ref.String()+":"+ref.String()))
		remote.Fetch = specs
	case single:
		specs = append(specs, config.RefSpec("+"+ref.String()+":"+tracking(ref.Short())))
		remote.Fetch = specs
	default:
		specs = append(specs, config.RefSpec("+refs/heads/*:"+tracking("*")))
		remote.Fetch = specs
	}
	// a server with a HEAD that names no branch still has files to check out
	hash, found := refs.hash(plumbing.HEAD)
	if ref != "" {
		hash, found = refs.hash(ref)
	}
	if ref == "" && found {
		specs = append(specs, config.RefSpec("+"+hash.String()+":"+hash.String()))
	}
	cfg, err := r.Config()
	if err != nil {
		return err
	}
	cfg.Remotes[o.origin] = remote
	if ref.IsBranch() && !o.bare {
		cfg.Branches[ref.Short()] = &config.Branch{Name: ref.Short(), Remote: o.origin, Merge: ref}
	}
	if err := r.SetConfig(cfg); err != nil {
		return err
	}
	var edits []configEdit
	for _, s := range o.settings {
		edits = append(edits, (&configChange{settingName: inSection(s.section, s.sub, s.key), value: s.value, add: true}).apply)
	}
	if len(edits) > 0 {
		if err := g.changeConfig(r, edits...); err != nil {
			return err
		}
	}
	if o.noTags {
		// go-git has no field for this. It keeps an option that it read
		if cfg, err = r.Config(); err != nil {
			return err
		}
		cfg.Raw.Section("remote").Subsection(o.origin).SetOption("tagOpt", "--no-tags")
		if err := r.SetConfig(cfg); err != nil {
			return err
		}
	}
	if len(refs.list) == 0 {
		g.notef("warning: You appear to have cloned an empty repository.")
		return nil
	}

	tags := plumbing.AllTags
	switch {
	case o.noTags, o.mirror:
		tags = plumbing.NoTags
	case single:
		tags = plumbing.TagFollowing
	}
	if err := g.fetchInto(r, &gogit.FetchOptions{
		RemoteName: o.origin, RemoteURL: use, RefSpecs: specs, Depth: depth, Tags: tags,
	}, o.progress, o.quiet); err != nil {
		return err
	}

	if !o.bare && refs.head.IsBranch() {
		at := plumbing.ReferenceName(tracking(refs.head.Short()))
		if _, err := r.Reference(at, false); err == nil {
			if err := r.Storer.SetReference(plumbing.NewSymbolicReference(plumbing.ReferenceName(tracking("HEAD")), at)); err != nil {
				return err
			}
		}
	}
	if !found {
		g.notef("warning: remote HEAD refers to nonexistent ref, unable to checkout")
		return nil
	}
	c, err := r.peel(hash)
	if err != nil {
		return err
	}
	if ref.IsBranch() {
		err = r.Storer.SetReference(plumbing.NewHashReference(ref, c.Hash))
	} else {
		err = r.Storer.SetReference(plumbing.NewHashReference(plumbing.HEAD, c.Hash))
		if !o.quiet {
			g.notef("Note: HEAD is at %s, and not on a branch.", c.Hash.String()[:7])
		}
	}
	if err != nil || o.bare || o.noCheckout {
		return err
	}
	if err := g.write(r, c); err != nil {
		return err
	}
	if !o.recurse {
		return nil
	}
	sub := &subOptions{init: true, recursive: true, quiet: o.quiet, progress: o.progress}
	if o.shallowSub {
		sub.depth = 1
	}
	return g.updateSubmodules(r, sub, nil, 0)
}

// fetchInto fetches, and shows the progress. It is no error when nothing is
// new.
func (g *git) fetchInto(r *repo, o *gogit.FetchOptions, progress, quiet bool) error {
	opts, err := g.clientOptions(r)
	if err != nil {
		return err
	}
	o.ClientOptions = opts
	if w := g.showProgress(progress, quiet); w != nil {
		o.Progress = w
	}
	err = r.FetchContext(g.ctx, o)
	g.net.progress.end()
	g.net.progress = nil
	switch {
	case err == nil, errors.Is(err, gogit.NoErrAlreadyUpToDate), errors.Is(err, transport.ErrEmptyRemoteRepository):
		return nil
	case errors.Is(err, gogit.ErrForceNeeded):
		return errorf("some references were not updated, because the new commit does not follow the old one. The option --force updates them")
	case errors.Is(err, gogit.ErrExactSHA1NotSupported):
		return fatalf("the server does not send a commit by its name")
	}
	return g.accessError(o.RemoteURL, err)
}

var _ io.Writer = (*sideband)(nil)
