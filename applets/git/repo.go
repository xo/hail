//go:build !tinygo && !js && !wasip1

package git

import (
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math/bits"
	"net/url"
	"path"
	"runtime"
	"strconv"
	"strings"

	"github.com/go-git/go-billy/v6"
	gogit "github.com/go-git/go-git/v6"
	"github.com/go-git/go-git/v6/plumbing"
	"github.com/go-git/go-git/v6/plumbing/cache"
	"github.com/go-git/go-git/v6/plumbing/object"
	"github.com/go-git/go-git/v6/plumbing/transport"
	"github.com/go-git/go-git/v6/storage"
	"github.com/go-git/go-git/v6/storage/filesystem"
	"github.com/go-git/go-git/v6/storage/filesystem/dotgit"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/vfs"
)

// largeObject is the size of the largest object that go-git keeps whole in
// memory. It reads a larger one as a stream where it can.
const largeObject = 32 << 20

var (
	errNoRepo = errors.New("not a git repository (or any of the parent directories): .git")

	errReftable = errors.New("this repository keeps its references in the format reftable, which the library go-git cannot read. " +
		"Another git changes the format with 'git refs migrate --ref-format=files'")
)

// ambiguousError is the error for digits that start the names of more than
// one object.
type ambiguousError struct{ *stop }

func (e ambiguousError) Unwrap() error { return e.stop }

// place holds the folders of a repository, as absolute paths of the shell.
type place struct {
	// git is the folder of the repository, and common is the folder that
	// holds its objects, which differ in a work tree of git worktree.
	git, common string
	// top is the top of the work tree, or "" for a bare repository.
	top string
}

// repo is an open repository.
type repo struct {
	g *git
	*gogit.Repository
	place
	// settings is the configuration in the repository itself.
	settings []setting
	// prefix is the working directory relative to top, with a "/" at its
	// end, or "".
	prefix string
	// tree is the work tree, or nil.
	tree *gogit.Worktree
	work *folder
}

// isDir reports whether p is a folder.
func (g *git) isDir(p string) bool {
	fi, err := g.inv.Stat(p)
	return err == nil && fi.IsDir()
}

// exists reports whether something has the name p.
func (g *git) exists(p string) bool {
	_, err := g.inv.Lstat(p)
	return err == nil
}

// firstLine returns the first line of the small file p.
func (g *git) firstLine(p string) (string, error) {
	f, err := g.inv.Open(p)
	if err != nil {
		return "", err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, 64<<10))
	line, _, _ := strings.Cut(string(b), "\n")
	return strings.TrimSuffix(line, "\r"), err
}

// under returns the path p, which can be relative to the folder dir. On
// Windows, go-git writes the paths of a submodule with the separator "\".
func under(dir, p string) string {
	p = slash(p)
	if vfs.IsAbs(p) {
		return p
	}
	return strings.TrimRight(dir, "/") + "/" + p
}

// clean returns the absolute path p with no link and no "..".
func (g *git) clean(p string) string {
	if q, err := g.inv.PhysicalPath(p, false); err == nil {
		return q
	}
	return p
}

// isRepo reports whether dir is the folder of a repository, and returns the
// folder with its objects.
func (g *git) isRepo(dir string) (common string, ok bool) {
	common = dir
	if line, err := g.firstLine(dir + "/commondir"); err == nil && line != "" {
		common = g.clean(under(dir, line))
	}
	return common, g.exists(dir+"/HEAD") && g.isDir(common+"/objects") && g.isDir(common+"/refs")
}

// repoAt returns the repository whose work tree is dir, or that is dir.
func (g *git) repoAt(dir string) (p place, ok bool, err error) {
	dot := strings.TrimRight(dir, "/") + "/.git"
	fi, serr := g.inv.Stat(dot)
	switch {
	case serr == nil && fi.IsDir():
		if common, ok := g.isRepo(dot); ok {
			return place{g.clean(dot), g.clean(common), dir}, true, nil
		}
	case serr == nil && fi.Mode().IsRegular():
		line, err := g.firstLine(dot)
		rest, isLink := strings.CutPrefix(line, "gitdir: ")
		if err != nil || !isLink {
			return place{}, false, fatalf("invalid gitfile format: %s", dot)
		}
		to := g.clean(under(dir, rest))
		common, ok := g.isRepo(to)
		if !ok {
			return place{}, false, fatalf("not a git repository: %s", to)
		}
		return place{to, common, dir}, true, nil
	}
	if common, ok := g.isRepo(dir); ok {
		return place{git: dir, common: common}, true, nil
	}
	return place{}, false, nil
}

// find returns the repository of the working directory.
func (g *git) find() (place, error) {
	cwd := g.clean(g.inv.Dir)
	if g.gitDir != "" {
		dir := g.clean(g.gitDir)
		p := place{git: dir}
		common, ok := g.isRepo(dir)
		if !ok {
			// --git-dir can name a file .git
			line, _ := g.firstLine(dir)
			if rest, isLink := strings.CutPrefix(line, "gitdir: "); isLink {
				p.git = g.clean(under(path.Dir(dir), rest))
				common, ok = g.isRepo(p.git)
			}
		}
		if !ok {
			return place{}, fatalf("not a git repository: '%s'", g.gitDir)
		}
		p.common, p.top = common, cwd
		if g.workTree != "" {
			p.top = g.clean(g.workTree)
		} else if list, err := g.readSettings(common + "/config"); err == nil {
			for _, s := range list {
				if s.name() == "core.bare" {
					if bare, _ := parseBool(s.value); bare || s.blank {
						p.top = ""
					}
				}
			}
		}
		return p, nil
	}
	for dir := cwd; ; dir = path.Dir(dir) {
		p, ok, err := g.repoAt(dir)
		if err != nil {
			return place{}, err
		}
		if ok {
			if g.workTree != "" {
				p.top = g.clean(g.workTree)
			}
			return p, nil
		}
		if up := path.Dir(dir); up == dir || dir == "." {
			return place{}, errNoRepo
		}
	}
}

// open opens the repository of the working directory.
func (g *git) open() (*repo, error) {
	p, err := g.find()
	if err != nil {
		return nil, err
	}
	return g.openAt(p)
}

// storage opens the storage of the repository p.
func (g *git) storage(p place) (*packStore, []setting, error) {
	settings, err := g.readSettings(p.common + "/config")
	if err != nil {
		return nil, nil, err
	}
	for _, s := range settings {
		if s.name() == "extensions.refstorage" && !strings.EqualFold(s.value, "files") {
			return nil, nil, errReftable
		}
	}
	dot, err := newFolder(g.ctx, g.inv, p.git, false)
	if err != nil {
		return nil, nil, err
	}
	var files billy.Filesystem = dot
	if p.common != p.git {
		common, err := newFolder(g.ctx, g.inv, p.common, false)
		if err != nil {
			return nil, nil, err
		}
		files = dotgit.NewRepositoryFilesystem(dot, common)
	}
	root, err := newFolder(g.ctx, g.inv, "/", false)
	if err != nil {
		return nil, nil, err
	}
	return &packStore{Storage: filesystem.NewStorageWithOptions(files, cache.NewObjectLRUDefault(), filesystem.Options{
		AlternatesFS:         root,
		LargeObjectThreshold: largeObject,
	}), ctx: g.ctx, g: g, file: p.common + "/config"}, settings, nil
}

// openAt opens the repository p.
func (g *git) openAt(p place) (*repo, error) {
	st, settings, err := g.storage(p)
	if err != nil {
		return nil, err
	}
	r := &repo{g: g, place: p, settings: settings}
	st.autocrlf, st.subCRLF = g.autoCRLF(r), g.autoCRLF(nil)
	for _, s := range settings {
		// a submodule keeps its folder in the repository above it, and
		// names its work tree
		if s.name() == "core.worktree" && g.workTree == "" && s.value != "" {
			r.top = g.clean(under(p.git, s.value))
		}
	}
	var files billy.Filesystem
	if r.top != "" {
		if r.work, err = newFolder(g.ctx, g.inv, r.top, true); err != nil {
			return nil, err
		}
		files = r.work
		r.work.plainLinks = !g.wantsLinks(r)
		for _, s := range settings {
			if s.name() == "core.filemode" && !s.blank {
				exec, err := parseBool(s.value)
				r.work.noExec = err == nil && !exec
			}
		}
		st.work = r.work
		cwd := g.clean(g.inv.Dir)
		if rest, ok := strings.CutPrefix(cwd+"/", strings.TrimRight(r.top, "/")+"/"); ok {
			r.prefix = rest
		}
	}
	if r.Repository, err = gogit.Open(st, files); err != nil {
		return nil, err
	}
	if files != nil {
		if r.tree, err = r.Worktree(); err != nil {
			return nil, err
		}
		if err := g.excludes(r); err != nil {
			return nil, err
		}
	}
	return r, nil
}

// openTree opens the repository of the working directory, which must have a
// work tree.
func (g *git) openTree() (*repo, error) {
	r, err := g.open()
	if err == nil && r.tree == nil {
		return nil, fatalf("this operation must be run in a work tree")
	}
	return r, err
}

// loader opens a repository at a local path or a URL file:, for the
// transport that serves it in this process.
type loader struct{ g *git }

func (l loader) Load(u *url.URL) (storage.Storer, error) {
	p, err := l.g.local(u.Path)
	if err != nil {
		return nil, err
	}
	st, _, err := l.g.storage(p)
	return st, err
}

// local returns the repository that the local path p names: p itself, the
// folder .git in it, or p with ".git" at its end.
func (g *git) local(p string) (place, error) {
	for _, dir := range []string{p, strings.TrimRight(p, "/") + ".git"} {
		if !g.isDir(dir) {
			continue
		}
		at, ok, err := g.repoAt(g.clean(dir))
		if err != nil {
			return place{}, err
		}
		if ok {
			return at, nil
		}
	}
	return place{}, transport.ErrRepositoryNotFound
}

// resolve returns the object that the revision rev names.
func (r *repo) resolve(rev string) (plumbing.Hash, error) {
	if rev == "@" || strings.HasPrefix(rev, "@^") || strings.HasPrefix(rev, "@~") {
		rev = "HEAD" + rev[1:]
	}
	if strings.HasPrefix(rev, "-") || rev == "" {
		return plumbing.ZeroHash, fatalf("bad revision '%s'", rev)
	}
	if base, kind, ok := strings.Cut(rev, "^{"); ok && strings.HasSuffix(kind, "}") {
		return r.peelTo(base, strings.TrimSuffix(kind, "}"), rev)
	}
	base, up, _ := strings.Cut(rev, "@{")
	if up == "u}" || up == "upstream}" {
		ref, err := r.upstream(base)
		if err != nil {
			return plumbing.ZeroHash, err
		}
		return ref.Hash(), nil
	}
	// FETCH_HEAD is a list and not a reference, and its first line counts
	if rest, ok := strings.CutPrefix(rev, fetchHead); ok && (rest == "" || strings.ContainsAny(rest[:1], "^~")) {
		h, err := r.fetched()
		if err != nil || rest == "" {
			return h, err
		}
		rev = h.String() + rest
	}
	// a whole name of an object wins over a reference of the same name, as in
	// Git
	if plumbing.IsHash(rev) {
		return plumbing.NewHash(rev), nil
	}
	// a name can mean an annotated tag itself, which ResolveRevision
	// follows to its commit
	if !strings.ContainsAny(rev, "^~:@") {
		for _, name := range []string{rev, "refs/" + rev, "refs/tags/" + rev, "refs/heads/" + rev, "refs/remotes/" + rev, "refs/remotes/" + rev + "/HEAD"} {
			if ref, err := r.Reference(plumbing.ReferenceName(name), true); err == nil {
				return ref.Hash(), nil
			}
		}
	}
	if h, ok, err := r.byPrefix(rev); ok || err != nil {
		return h, err
	}
	h, err := r.ResolveRevision(plumbing.Revision(rev))
	if err != nil {
		return plumbing.ZeroHash, fatalf("ambiguous argument '%s': unknown revision or path not in the working tree.", rev)
	}
	return *h, nil
}

// fetched returns the first commit of FETCH_HEAD, which the last fetch
// wrote.
func (r *repo) fetched() (plumbing.Hash, error) {
	f, err := r.g.inv.Open(r.git + "/" + fetchHead)
	if err != nil {
		return plumbing.ZeroHash, fatalf("ambiguous argument 'FETCH_HEAD': unknown revision or path not in the working tree.")
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, 256))
	if err != nil {
		return plumbing.ZeroHash, err
	}
	name, _, _ := strings.Cut(string(b), "\t")
	if !plumbing.IsHash(name) {
		return plumbing.ZeroHash, fatalf("the file FETCH_HEAD names no commit")
	}
	return plumbing.NewHash(name), nil
}

// peelTo returns the object of the type kind that the revision base names,
// as in v1.0^{commit}. "" is the first object that is not a tag, and
// "object" is every one. rev is the whole text.
func (r *repo) peelTo(base, kind, rev string) (plumbing.Hash, error) {
	h, err := r.resolve(base)
	if err != nil {
		return h, err
	}
	switch kind {
	case "object":
		return h, nil
	case "", "commit", "tree", "blob", "tag":
		return r.follow(h, kind, rev)
	}
	return plumbing.ZeroHash, fatalf("cannot read the revision '%s'", rev)
}

// follow returns the object of the type kind that the object h leads to: a
// tag to what it names, and a commit to its tree. rev is the text to name in
// an error.
func (r *repo) follow(h plumbing.Hash, kind, rev string) (plumbing.Hash, error) {
	// a tag can name a tag, so the count has a bound
	for range 16 {
		t, err := r.typeOf(h)
		switch {
		case kind == "" && (err != nil || t != plumbing.TagObject):
			return h, nil
		case err != nil:
			return plumbing.ZeroHash, err
		case t.String() == kind:
			return h, nil
		case t == plumbing.TagObject:
			o, err := r.TagObject(h)
			if err != nil {
				return plumbing.ZeroHash, err
			}
			h = o.Target
		case t == plumbing.CommitObject && kind == "tree":
			c, err := r.CommitObject(h)
			if err != nil {
				return plumbing.ZeroHash, err
			}
			return c.TreeHash, nil
		default:
			return plumbing.ZeroHash, fatalf("%s is a %s, not a %s", rev, t, kind)
		}
	}
	return plumbing.ZeroHash, fatalf("too many tags before the object of '%s'", rev)
}

// byPrefix returns the object whose name starts with the digits s. ok is
// false when there is none, or when s is not the start of a name.
func (r *repo) byPrefix(s string) (h plumbing.Hash, ok bool, err error) {
	st, isFile := r.Storer.(*packStore)
	low := strings.ToLower(s)
	if !isFile || len(low) < 4 || strings.Trim(low, "0123456789abcdef") != "" {
		return h, false, nil
	}
	b, _ := hex.DecodeString(low[:len(low)&^1])
	list, err := st.HashesWithPrefix(b)
	if err != nil {
		return h, false, err
	}
	for _, o := range list {
		if o == h || !strings.HasPrefix(o.String(), low) {
			continue
		}
		if ok {
			return h, false, ambiguousError{&stop{statusFatal, "fatal: short object ID " + s + " is ambiguous"}}
		}
		h, ok = o, true
	}
	return h, ok, nil
}

// upstream returns the branch that the branch name follows, or that the
// current branch follows when name is "".
func (r *repo) upstream(name string) (*plumbing.Reference, error) {
	if name == "" || name == "HEAD" || name == "@" {
		head, err := r.Reference(plumbing.HEAD, false)
		if err != nil || head.Type() != plumbing.SymbolicReference {
			return nil, fatalf("HEAD does not point to a branch")
		}
		name = head.Target().Short()
	}
	b, err := r.Branch(name)
	if err != nil || b.Merge == "" {
		return nil, fatalf("no upstream configured for branch '%s'", name)
	}
	at := plumbing.NewRemoteReferenceName(b.Remote, b.Merge.Short())
	if b.Remote == "." {
		at = b.Merge
	}
	ref, err := r.Reference(at, true)
	if err != nil {
		return nil, fatalf("no upstream configured for branch '%s'", name)
	}
	return ref, nil
}

// commitOf returns the commit that the revision rev names.
func (r *repo) commitOf(rev string) (*object.Commit, error) {
	h, err := r.resolve(rev)
	if err != nil {
		return nil, err
	}
	c, err := r.peel(h)
	if errors.Is(err, plumbing.ErrObjectNotFound) {
		return nil, fatalf("bad object %s", rev)
	}
	return c, err
}

// peel returns the commit with the name h, or the one that the tag with the
// name h names.
func (r *repo) peel(h plumbing.Hash) (*object.Commit, error) {
	// a tag can name a tag, so the count has a bound
	for range 16 {
		o, err := r.Object(plumbing.AnyObject, h)
		if err != nil {
			return nil, err
		}
		switch o := o.(type) {
		case *object.Commit:
			return o, nil
		case *object.Tag:
			h = o.Target
		default:
			return nil, fatalf("%s is a %s, not a commit", h, o.Type())
		}
	}
	return nil, fatalf("too many tags before the commit")
}

// abbrev returns how many digits a short name has at least. Git takes more
// than 7 for a repository with many objects, and counts the packed ones.
func (g *git) abbrev(r *repo) int {
	if v, ok := g.lookup(r, "core.abbrev"); ok {
		switch n, err := strconv.Atoi(v); {
		case err == nil && n >= 4:
			return min(n, 64)
		case v == "no" || v == "off" || v == "false":
			return 64
		}
	}
	dir := r.common + "/objects/pack"
	fsys, name, err := g.inv.Resolve(dir)
	if err != nil {
		return 7
	}
	list, _ := fs.ReadDir(fsys, name)
	total := uint64(0)
	for _, e := range list {
		if strings.HasSuffix(e.Name(), ".idx") {
			total += g.packed(dir + "/" + e.Name())
		}
	}
	// 2^n objects need about n/2 bits more than n to have names of their
	// own, and a digit holds 4 bits
	return max(7, (bits.Len64(total)+1)/2)
}

// packed returns the number of objects that the index p of a pack names,
// which is the last number of its first table.
func (g *git) packed(p string) uint64 {
	f, err := g.inv.Open(p)
	if err != nil {
		return 0
	}
	defer f.Close()
	var b [8 + 4*256]byte
	if _, err := io.ReadFull(f, b[:]); err != nil {
		return 0
	}
	return uint64(binary.BigEndian.Uint32(b[len(b)-4:]))
}

// short returns the name h with at least n digits, and as many as it needs
// to name one object only.
func (r *repo) short(h plumbing.Hash, n int) string {
	s := h.String()
	st, ok := r.Storer.(*packStore)
	if !ok || n >= len(s) {
		return s[:min(n, len(s))]
	}
	n = max(n, 4)
	list, err := st.HashesWithPrefix(h.Bytes()[:n/2])
	if err != nil {
		return s[:n]
	}
	for ; n < len(s); n++ {
		same := 0
		for _, o := range list {
			if o != h && strings.HasPrefix(o.String(), s[:n]) {
				same++
			}
		}
		if same == 0 {
			break
		}
	}
	return s[:n]
}

// quotePath returns the name p of a file as Git prints it: in quotes, when
// it holds a control character, a quote or a character out of ASCII.
func (g *git) quotePath(r *repo, p string) string {
	high := g.isTrue(r, "core.quotepath", true)
	plain := true
	for i := range len(p) {
		c := p[i]
		plain = plain && c >= ' ' && c != '"' && c != '\\' && c != 0x7f && (c < 0x80 || !high)
	}
	if plain {
		return p
	}
	var b strings.Builder
	b.WriteByte('"')
	for i := range len(p) {
		c := p[i]
		if j := strings.IndexByte("\a\b\t\n\v\f\r\"\\", c); j >= 0 {
			b.WriteByte('\\')
			b.WriteByte(`abtnvfr"\`[j])
			continue
		}
		if c < ' ' || c == 0x7f || c >= 0x80 && high {
			fmt.Fprintf(&b, `\%03o`, c)
			continue
		}
		b.WriteByte(c)
	}
	b.WriteByte('"')
	return b.String()
}

// relative returns the name p of a file, which is relative to the top of
// the work tree, relative to the working directory.
func (r *repo) relative(p string) string {
	if r.prefix == "" {
		return p
	}
	if rest, ok := strings.CutPrefix(p, r.prefix); ok {
		if rest == "" {
			return "./"
		}
		return rest
	}
	from, to := strings.Split(strings.TrimSuffix(r.prefix, "/"), "/"), strings.Split(p, "/")
	for len(from) > 0 && len(to) > 1 && from[0] == to[0] {
		from, to = from[1:], to[1:]
	}
	return strings.Repeat("../", len(from)) + strings.Join(to, "/")
}

// noRepository reports whether the error err of open says that there is no
// repository, also when GIT_DIR names a folder that is not one yet.
func (g *git) noRepository(err error) bool {
	if isNoRepo(err) || g.gitDir == "" {
		return isNoRepo(err)
	}
	_, ok := g.isRepo(g.clean(g.gitDir))
	return !ok
}

// isNoRepo reports whether the error err says that there is no repository.
func isNoRepo(err error) bool { return errors.Is(err, errNoRepo) }

// glob reports whether the pattern pat matches the whole of s. A * and a ?
// also match a slash, as in a path of Git.
func glob(pat, s string) bool {
	// path.Match does not let * match a slash, so each slash becomes a
	// character that no name holds
	ok, err := path.Match(strings.ReplaceAll(pat, "/", "\x00"), strings.ReplaceAll(s, "/", "\x00"))
	return err == nil && ok
}

// hostTop returns the top of the work tree as Git prints it.
func hostTop(p string) string {
	if runtime.GOOS == "windows" {
		return strings.ReplaceAll(hostPath(p), `\`, "/")
	}
	return p
}

// errText returns the text of an error of a file.
func errText(err error) string { return applet.ErrorText(err) }
