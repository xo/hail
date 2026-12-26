//go:build !tinygo && !js && !wasip1

package git

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path"
	"strconv"
	"strings"
	"time"

	gogit "github.com/go-git/go-git/v6"
	"github.com/go-git/go-git/v6/config"
	"github.com/go-git/go-git/v6/plumbing"
	"github.com/go-git/go-git/v6/plumbing/filemode"
	"github.com/go-git/go-git/v6/plumbing/format/gitattributes"
	"github.com/go-git/go-git/v6/plumbing/object"
	"github.com/go-git/go-git/v6/plumbing/transport"
	"github.com/xo/ox"
)

// maxMessage is the most bytes of a message of a commit.
const maxMessage = 16 << 20

// hook returns an error when the repository has one of the hooks names,
// which Git runs and which can stop a commit or a push.
func (g *git) hook(r *repo, names ...string) error {
	dir := r.common + "/hooks"
	if v, ok := g.lookup(r, "core.hookspath"); ok && v != "" {
		if rest, isHome := strings.CutPrefix(v, "~/"); isHome {
			v = g.inv.Env.Get("HOME") + "/" + rest
		}
		dir = under(r.top, v)
	}
	for _, name := range names {
		p := dir + "/" + name
		if fi, err := g.inv.Stat(p); err == nil && fi.Mode().IsRegular() && (!hasExecutableBit || fi.Mode()&0o111 != 0) {
			return fatalf("the repository has the hook '%s', and git of hail runs no hooks. The option --no-verify goes on without it", name)
		}
	}
	return nil
}

// signature returns the author or the committer: kind is AUTHOR or
// COMMITTER.
func (g *git) signature(r *repo, kind string) (*object.Signature, error) {
	env, low := g.inv.Env, strings.ToLower(kind)
	pick := func(what string) string {
		if v := env.Get("GIT_" + kind + "_" + what); v != "" {
			return v
		}
		key := strings.ToLower(what)
		if v, _ := g.lookup(r, low+"."+key); v != "" {
			return v
		}
		v, _ := g.lookup(r, "user."+key)
		return v
	}
	s := &object.Signature{Name: pick("NAME"), Email: pick("EMAIL")}
	if s.Email == "" {
		s.Email = env.Get("EMAIL")
	}
	if s.Name == "" || s.Email == "" {
		return nil, fatalf("no name and address for the %s. Set GIT_%s_NAME and GIT_%s_EMAIL, or use 'git -c user.name=NAME -c user.email=ADDRESS'", low, kind, kind)
	}
	s.When = g.inv.Now().In(g.inv.Zone())
	if v := env.Get("GIT_" + kind + "_DATE"); v != "" {
		t, err := g.parseDate(v)
		if err != nil {
			return nil, err
		}
		s.When = t
	}
	return s, nil
}

// parseDate reads a date of GIT_AUTHOR_DATE or --date: seconds with a zone,
// ISO 8601, or the form of an email.
func (g *git) parseDate(v string) (time.Time, error) {
	v = strings.TrimSpace(v)
	secs, zone, _ := strings.Cut(strings.TrimPrefix(v, "@"), " ")
	if n, err := strconv.ParseInt(secs, 10, 64); err == nil && (len(secs) > 8 || strings.HasPrefix(v, "@")) {
		t := time.Unix(n, 0).In(g.inv.Zone())
		if zone != "" {
			z, err := time.Parse("-0700", strings.TrimSpace(zone))
			if err != nil {
				return time.Time{}, fatalf("invalid date format: %s", v)
			}
			t = t.In(z.Location())
		}
		return t, nil
	}
	for _, form := range []string{
		time.RFC3339, "2006-01-02T15:04:05-0700", "2006-01-02 15:04:05 -0700", "2006-01-02 15:04:05 -07:00",
		"Mon, 2 Jan 2006 15:04:05 -0700", "2 Jan 2006 15:04:05 -0700", "Mon Jan 2 15:04:05 2006 -0700",
	} {
		if t, err := time.Parse(form, v); err == nil {
			return t, nil
		}
	}
	for _, form := range []string{"2006-01-02T15:04:05", "2006-01-02 15:04:05", "Mon Jan 2 15:04:05 2006"} {
		if t, err := time.ParseInLocation(form, v, g.inv.Zone()); err == nil {
			return t, nil
		}
	}
	return time.Time{}, fatalf("invalid date format: %s", v)
}

// tidy takes the blanks at the end of each line and the extra empty lines
// out of a message, as Git does.
func tidy(msg string) string {
	var out []string
	for line := range strings.SplitSeq(msg, "\n") {
		line = strings.TrimRight(line, " \t\r\v\f")
		if line == "" && (len(out) == 0 || out[len(out)-1] == "") {
			continue
		}
		out = append(out, line)
	}
	for len(out) > 0 && out[len(out)-1] == "" {
		out = out[:len(out)-1]
	}
	if len(out) == 0 {
		return ""
	}
	return strings.Join(out, "\n") + "\n"
}

// commit is the command commit.
func (g *git) commit(args []string) error {
	var all, amend, empty, quiet, noVerify, noSign, noEdit, signoff, emptyMessage bool
	var file, author, when, sign string
	var signSet bool
	var messages []string
	ops, after, _, err := g.options("commit", "make a commit", "[FILE]...", args, ox.Flags().
		Slice("message", "the message of the commit", ox.Spec("TEXT"), ox.Short("m"), ox.Bind(&messages)).
		String("file", "read the message from FILE", ox.Spec("FILE"), ox.Short("F"), ox.Bind(&file)).
		Bool("all", "take every tracked file that changed", ox.Short("a"), ox.Bind(&all)).
		Bool("amend", "replace the last commit", ox.Bind(&amend)).
		Bool("no-edit", "with --amend, keep the message", ox.Bind(&noEdit)).
		Bool("allow-empty", "make a commit also when nothing changed", ox.Bind(&empty)).
		Bool("allow-empty-message", "make a commit without a message", ox.Bind(&emptyMessage)).
		String("author", "the author, as in 'NAME <ADDRESS>'", ox.Spec("AUTHOR"), ox.Bind(&author)).
		String("date", "the date of the author", ox.Spec("DATE"), ox.Bind(&when)).
		Bool("signoff", "add a line Signed-off-by", ox.Short("s"), ox.Bind(&signoff)).
		Bool("no-verify", "go on although the repository has a hook", ox.Short("n"), ox.Bind(&noVerify)).
		String("gpg-sign", "not supported", ox.Spec("KEY"), ox.Short("S"), ox.NoArg(true, ""), ox.OptionalValue("KEY"), ox.BindSet(&sign, &signSet)).
		Bool("no-gpg-sign", "make a commit without a signature", ox.Bind(&noSign)).
		Bool("quiet", "write only errors", ox.Short("q"), ox.Bind(&quiet)))
	if err != nil {
		return err
	}
	if len(ops)+len(after) > 0 {
		return fatalf("commit takes no files. Use 'git add FILE' first")
	}
	r, err := g.openTree()
	if err != nil {
		return err
	}
	defer func() { _ = r.Close() }()
	if signSet || g.isTrue(r, "commit.gpgsign", false) && !noSign {
		return fatalf("git of hail signs no commits. The option --no-gpg-sign makes one without a signature")
	}
	for _, name := range []string{"MERGE_HEAD", "CHERRY_PICK_HEAD", "REVERT_HEAD", "rebase-merge", "rebase-apply"} {
		if g.exists(r.git + "/" + name) {
			return fatalf("another git began a merge or a rebase here, which git of hail cannot finish")
		}
	}
	if !noVerify {
		if err := g.hook(r, "pre-commit", "prepare-commit-msg", "commit-msg"); err != nil {
			return err
		}
	}
	old, err := r.Head()
	if err != nil && !errors.Is(err, plumbing.ErrReferenceNotFound) {
		return err
	}
	first := err != nil
	msg := strings.Join(messages, "\n\n")
	var last *object.Commit
	if amend {
		if first {
			return fatalf("You have nothing to amend.")
		}
		if last, err = r.CommitObject(old.Hash()); err != nil {
			return err
		}
	}
	switch {
	case file != "" && len(messages) > 0:
		return fatalf("options '-m' and '-F' cannot be used together")
	case file == "-":
		b, err := io.ReadAll(io.LimitReader(g.inv.Stdin, maxMessage))
		if err != nil {
			return err
		}
		msg = string(b)
	case file != "":
		f, err := g.inv.Open(file)
		if err != nil {
			return fatalf("could not read log file '%s': %s", file, errText(err))
		}
		b, err := io.ReadAll(io.LimitReader(f, maxMessage))
		if err := errors.Join(err, f.Close()); err != nil {
			return fatalf("could not read log file '%s': %s", file, errText(err))
		}
		msg = string(b)
	case len(messages) == 0 && amend && noEdit:
		msg = last.Message
	case len(messages) == 0:
		return fatalf("git of hail starts no editor. Give the message with -m or -F")
	}
	if msg = tidy(msg); msg == "" && !emptyMessage {
		return &stop{1, "Aborting commit due to empty commit message."}
	}
	committer, err := g.signature(r, "COMMITTER")
	if err != nil {
		return err
	}
	var by *object.Signature
	if amend {
		// the author stays, with the date
		a := last.Author
		by = &a
	} else if author == "" {
		if by, err = g.signature(r, "AUTHOR"); err != nil {
			return err
		}
	} else {
		by = &object.Signature{When: committer.When}
	}
	if author != "" {
		name, rest, ok := strings.Cut(author, "<")
		mail, _, closed := strings.Cut(rest, ">")
		if !ok || !closed {
			return fatalf("--author '%s' is not 'Name <email>'", author)
		}
		by.Name, by.Email = strings.TrimSpace(name), strings.TrimSpace(mail)
	}
	if when != "" {
		if by.When, err = g.parseDate(when); err != nil {
			return err
		}
	}
	if signoff {
		line := "Signed-off-by: " + person(*committer) + "\n"
		if !strings.HasSuffix(msg, line) {
			if !strings.Contains(msg[strings.LastIndex("\n"+strings.TrimRight(msg, "\n"), "\n"):], "-by: ") {
				msg += "\n"
			}
			msg += line
		}
	}
	if all {
		tracked, _, err := g.changes(r, nil, true)
		if err != nil {
			return err
		}
		var names []string
		for _, c := range tracked {
			if c.y != ' ' {
				names = append(names, c.name)
			}
		}
		if err := g.checkAdd(r, names); err != nil {
			return err
		}
		modes, err := g.fileModes(r)
		if err != nil {
			return err
		}
		for _, name := range names {
			if err := r.tree.AddWithOptions(&gogit.AddOptions{Path: name, SkipStatus: true}); err != nil {
				return err
			}
		}
		if err := g.keepModes(r, modes); err != nil {
			return err
		}
	}
	h, err := r.tree.Commit(msg, &gogit.CommitOptions{Author: by, Committer: committer, Amend: amend, AllowEmptyCommits: empty || amend})
	if errors.Is(err, gogit.ErrEmptyCommit) {
		if quiet {
			return &stop{status: 1}
		}
		tracked, others, err := g.changes(r, nil, false)
		if err != nil {
			return err
		}
		if err := g.longStatus(r, tracked, others); err != nil {
			return err
		}
		return &stop{status: 1}
	}
	if err != nil {
		return err
	}
	if quiet {
		return nil
	}
	name := "detached HEAD"
	if ref, err := r.Reference(plumbing.HEAD, false); err == nil && ref.Type() == plumbing.SymbolicReference {
		name = ref.Target().Short()
	}
	if first {
		name += " (root-commit)"
	}
	fmt.Fprintf(g.out, "[%s %s] %s\n", name, r.short(h, g.abbrev(r)), subject(msg))
	return nil
}

// checkAdd returns an error for a file that go-git would put in the
// repository in another form than Git does.
func (g *git) checkAdd(r *repo, names []string) error {
	folders := map[string]bool{}
	links, err := r.gitlinks()
	if err != nil {
		return err
	}
	rules, err := g.workAttributes(r, names)
	if err != nil {
		return err
	}
	m := gitattributes.NewMatcher(rules)
	for _, name := range names {
		if links[name] {
			return fatalf("git of hail does not add a submodule: '%s'", name)
		}
		for d := path.Dir(name); d != "." && !folders[d]; d = path.Dir(d) {
			folders[d] = true
			if _, err := r.work.Lstat(d + "/.git"); err == nil {
				return fatalf("'%s' is a repository of its own, which git of hail does not add", d)
			}
		}
		if len(rules) == 0 {
			continue
		}
		fi, err := r.work.Lstat(name)
		if err != nil || !fi.Mode().IsRegular() {
			continue
		}
		if v := valueOf(m, name, "filter"); v != "" && v != "set" {
			return fatalf(".gitattributes gives '%s' the filter '%s', and git of hail runs no filter", name, v)
		}
		if v := valueOf(m, name, "working-tree-encoding"); v != "" && !strings.EqualFold(v, "utf-8") {
			return fatalf(".gitattributes gives '%s' the encoding %s, which git of hail does not change", name, v)
		}
		if valueOf(m, name, "ident") == "set" {
			return fatalf(".gitattributes gives '%s' the attribute ident, which git of hail does not know", name)
		}
		text, eol := valueOf(m, name, "text"), valueOf(m, name, "eol")
		if text != "set" && text != "auto" && eol == "" {
			continue
		}
		cr, err := r.hasCRLF(name, text == "auto")
		if err != nil {
			return err
		}
		if cr {
			return fatalf(".gitattributes makes '%s' a text, and it has lines that end in CR LF, which git of hail does not change to LF", name)
		}
	}
	return nil
}

// hasCRLF reports whether a line of the file name ends in CR LF. With auto,
// a binary file has none.
func (r *repo) hasCRLF(name string, auto bool) (bool, error) {
	f, err := r.work.Open(name)
	if err != nil {
		return false, err
	}
	defer f.Close()
	buf := make([]byte, 64<<10)
	last, first := byte(0), true
	for {
		n, err := f.Read(buf)
		b := buf[:n]
		if first && auto && isBinary(b) {
			return false, nil
		}
		if n > 0 {
			if last == '\r' && b[0] == '\n' || bytes.Contains(b, []byte("\r\n")) {
				return true, nil
			}
			last, first = b[n-1], false
		}
		if err == io.EOF {
			return false, nil
		}
		if err != nil {
			return false, err
		}
	}
}

// workAttributes returns the rules of the files .gitattributes of the work
// tree that count for the files names.
func (g *git) workAttributes(r *repo, names []string) ([]gitattributes.MatchAttribute, error) {
	dirs := map[string]bool{".": true}
	for _, name := range names {
		for d := path.Dir(name); d != "." && !dirs[d]; d = path.Dir(d) {
			dirs[d] = true
		}
	}
	list := sortedKeys(dirs)
	var rules []gitattributes.MatchAttribute
	for depth := 0; depth <= 1000 && len(list) > 0; depth++ {
		var deeper []string
		for _, d := range list {
			n := 0
			if d != "." {
				n = strings.Count(d, "/") + 1
			}
			if n > depth {
				deeper = append(deeper, d)
				continue
			}
			var domain []string
			if d != "." {
				domain = strings.Split(d, "/")
			}
			f, err := r.work.Open(path.Join(d, ".gitattributes"))
			if errors.Is(err, fs.ErrNotExist) {
				continue
			}
			if err != nil {
				return nil, err
			}
			more, err := gitattributes.ReadAttributes(io.LimitReader(f, maxAttributes), domain, d == ".")
			if err := errors.Join(err, f.Close()); err != nil {
				return nil, err
			}
			rules = append(rules, more...)
		}
		list = deeper
	}
	return rules, nil
}

// rm is the command rm.
func (g *git) rm(args []string) error {
	var recursive, force, cached, quiet, dry bool
	ops, after, _, err := g.options("rm", "remove tracked files", "FILE...", args, ox.Flags().
		Bool("recursive", "remove folders too", ox.Short("r"), ox.ShortOnly(), ox.Bind(&recursive)).
		Bool("force", "remove a file that has changes", ox.Short("f"), ox.Bind(&force)).
		Bool("cached", "not supported", ox.Bind(&cached)).
		Bool("dry-run", "only list the files", ox.Short("n"), ox.Bind(&dry)).
		Bool("quiet", "write only errors", ox.Short("q"), ox.Bind(&quiet)))
	if err != nil {
		return err
	}
	if ops = append(ops, after...); len(ops) == 0 {
		return fatalf("No pathspec was given. Which files should I remove?")
	}
	if cached {
		return fatalf("the library go-git cannot keep the file, so rm has no --cached")
	}
	r, err := g.openTree()
	if err != nil {
		return err
	}
	defer func() { _ = r.Close() }()
	entries, err := g.tracked(r, ops)
	if err != nil {
		return err
	}
	list, err := g.specs(r, ops)
	if err != nil {
		return err
	}
	st, err := r.tree.Status()
	if err != nil {
		return err
	}
	var changed []string
	for _, e := range entries {
		if e.Mode == filemode.Submodule {
			return fatalf("git of hail does not remove a submodule: '%s'", e.Name)
		}
		if !recursive {
			for i, p := range list {
				if p != e.Name && !strings.ContainsAny(p, "*?[") && list.one(i, e.Name) {
					return fatalf("not removing '%s' recursively without -r", ops[i])
				}
			}
		}
		if s, ok := st[e.Name]; ok && (s.Staging != gogit.Unmodified || s.Worktree == gogit.Modified) {
			changed = append(changed, e.Name)
		}
	}
	if len(changed) > 0 && !force {
		return errorf("these files have changes that are in no commit:%s\n(use -f to force removal)", g.nameList(r, changed))
	}
	for _, e := range entries {
		if !quiet {
			fmt.Fprintf(g.out, "rm '%s'\n", e.Name)
		}
		if dry {
			continue
		}
		if _, err := r.tree.Remove(e.Name); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	return nil
}

// mv is the command mv.
func (g *git) mv(args []string) error {
	var force, dry, verbose, skip bool
	ops, after, _, err := g.options("mv", "rename a tracked file", "FILE NAME", args, ox.Flags().
		Bool("force", "not supported", ox.Short("f"), ox.Bind(&force)).
		Bool("skip", "not supported", ox.Short("k"), ox.ShortOnly(), ox.Bind(&skip)).
		Bool("dry-run", "only list the files", ox.Short("n"), ox.Bind(&dry)).
		Bool("verbose", "list the files", ox.Short("v"), ox.Bind(&verbose)))
	if err != nil {
		return err
	}
	if ops = append(ops, after...); len(ops) != 2 {
		return usagef("mv takes one file and its new name")
	}
	if force || skip {
		return fatalf("git of hail has no mv with -f or -k")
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
	from, to := list[0], list[1]
	fi, err := r.work.Lstat(from)
	if err != nil {
		return fatalf("bad source, source=%s, destination=%s", from, to)
	}
	if fi.IsDir() {
		return fatalf("the library go-git renames one file at a time, and '%s' is a folder", ops[0])
	}
	idx, err := r.Storer.Index()
	if err != nil {
		return err
	}
	if _, err := idx.Entry(from); err != nil {
		return fatalf("not under version control, source=%s, destination=%s", from, to)
	}
	if fi, err := r.work.Lstat(to); err == nil && fi.IsDir() {
		to = path.Join(to, path.Base(from))
	}
	if _, err := r.work.Lstat(to); err == nil {
		return fatalf("destination exists, source=%s, destination=%s", from, to)
	}
	if dir := path.Dir(to); dir != "." {
		if fi, err := r.work.Lstat(dir); err != nil || !fi.IsDir() {
			return fatalf("destination directory does not exist, source=%s, destination=%s", from, to)
		}
	}
	if verbose || dry {
		fmt.Fprintf(g.out, "Renaming %s to %s\n", from, to)
	}
	if dry {
		return nil
	}
	modes, err := g.fileModes(r)
	if err != nil {
		return err
	}
	if modes != nil {
		modes[to] = modes[from]
	}
	if _, err := r.tree.Move(from, to); err != nil {
		return err
	}
	return g.keepModes(r, modes)
}

// fileModes returns the mode of each file of the index, when the files of
// this computer or core.filemode=false do not say which file can run. It
// returns nil when they do.
func (g *git) fileModes(r *repo) (map[string]filemode.FileMode, error) {
	if hasExecutableBit && g.isTrue(r, "core.filemode", true) {
		return nil, nil
	}
	idx, err := r.Storer.Index()
	if err != nil {
		return nil, err
	}
	modes := map[string]filemode.FileMode{}
	for _, e := range idx.Entries {
		modes[e.Name] = e.Mode
	}
	return modes, nil
}

// keepModes gives each file of the index its mode of modes again, after
// go-git took the mode from the file. A file that is new cannot run, as in
// Git.
func (g *git) keepModes(r *repo, modes map[string]filemode.FileMode) error {
	if modes == nil {
		return nil
	}
	idx, err := r.Storer.Index()
	if err != nil {
		return err
	}
	changed := false
	for _, e := range idx.Entries {
		if e.Mode != filemode.Regular && e.Mode != filemode.Executable {
			continue
		}
		mode := filemode.Regular
		if modes[e.Name] == filemode.Executable {
			mode = filemode.Executable
		}
		if e.Mode != mode {
			e.Mode, changed = mode, true
		}
	}
	if !changed {
		return nil
	}
	return r.Storer.SetIndex(idx)
}

// push is the command push.
func (g *git) push(args []string) error {
	var force, tags, upstream, del, quiet, verbose, progress, dry, noVerify, all, mirror, follow, porcelain, atomic bool
	var lease string
	var leaseSet bool
	ops, after, _, err := g.options("push", "send commits to another repository", "[REMOTE [REF]...]", args, ox.Flags().
		Bool("force", "replace a branch also when the new commit does not follow the old one", ox.Short("f"), ox.Bind(&force)).
		Bool("tags", "send every tag", ox.Bind(&tags)).
		Bool("set-upstream", "follow the branch from now on", ox.Short("u"), ox.Bind(&upstream)).
		Bool("delete", "delete the references", ox.Short("d"), ox.Bind(&del)).
		Bool("quiet", "write only errors", ox.Short("q"), ox.Bind(&quiet)).
		Bool("verbose", "accepted, and does nothing", ox.Short("v"), ox.Bind(&verbose)).
		Bool("progress", "show the progress, also when it does not go to a terminal", ox.Bind(&progress)).
		Bool("no-verify", "go on although the repository has a hook", ox.Bind(&noVerify)).
		Bool("atomic", "send every reference or none", ox.Bind(&atomic)).
		Bool("dry-run", "not supported", ox.Short("n"), ox.Bind(&dry)).
		Bool("all", "not supported", ox.Bind(&all)).
		Bool("mirror", "not supported", ox.Bind(&mirror)).
		Bool("follow-tags", "not supported", ox.Bind(&follow)).
		Bool("porcelain", "not supported", ox.Bind(&porcelain)).
		String("force-with-lease", "not supported", ox.Spec("REF"), ox.NoArg(true, ""), ox.OptionalValue("REF"), ox.BindSet(&lease, &leaseSet)))
	if err != nil {
		return err
	}
	ops = append(ops, after...)
	if dry || all || mirror || follow || porcelain || leaseSet {
		return fatalf("git of hail has no push with --dry-run, --all, --mirror, --follow-tags, --porcelain or --force-with-lease")
	}
	r, err := g.open()
	if err != nil {
		return err
	}
	defer func() { _ = r.Close() }()
	if cut, err := r.Storer.Shallow(); err != nil {
		return err
	} else if len(cut) > 0 {
		return fatalf("git of hail does not push from a shallow repository, because go-git cannot tell there if it would drop commits of the other side. 'git fetch --unshallow' gets the rest")
	}
	if !noVerify {
		if err := g.hook(r, "pre-push"); err != nil {
			return err
		}
	}
	cfg, err := r.Config()
	if err != nil {
		return err
	}
	from, merge := r.follows(cfg)
	remote := from
	if len(ops) > 0 {
		remote, ops = ops[0], ops[1:]
	}
	if remote == "" {
		remote = gogit.DefaultRemoteName
	}
	raw := remote
	if rc := cfg.Remotes[remote]; rc != nil && len(rc.URLs) > 0 {
		raw = rc.URLs[0]
		for _, s := range g.all(r) {
			if strings.EqualFold(s.section, "remote") && s.sub == remote && strings.EqualFold(s.key, "pushurl") {
				raw = s.value
			}
		}
	} else if !strings.ContainsAny(remote, "/:\\.") {
		return fatalf("'%s' does not appear to be a git repository", remote)
	} else if upstream {
		return fatalf("--set-upstream needs the name of a remote")
	}
	_, use, err := g.remoteURL(r, raw)
	if err != nil {
		return err
	}
	branch := plumbing.ReferenceName("")
	if head, err := r.Reference(plumbing.HEAD, false); err == nil && head.Type() == plumbing.SymbolicReference {
		branch = head.Target()
	}
	if len(ops) == 0 && !tags {
		switch {
		case del:
			return fatalf("--delete doesn't make sense without any refs")
		case branch == "":
			return fatalf("You are not currently on a branch. Name one, as in 'git push origin HEAD:main'")
		case !upstream && merge == "" && remote == from, !upstream && from == "" && cfg.Remotes[remote] != nil:
			return fatalf("The current branch %s has no upstream branch. 'git push -u %s %s' sets one", branch.Short(), remote, branch.Short())
		case !upstream && remote == from && merge.Short() != branch.Short():
			return fatalf("the upstream branch '%s' has another name than the current branch. Name both, as in 'git push %s HEAD:%s'", merge.Short(), remote, merge.Short())
		}
		ops = []string{branch.String()}
	}
	specs, err := g.pushSpecs(r, ops, del, force)
	if err != nil {
		return err
	}
	if tags {
		specs = append(specs, "refs/tags/*:refs/tags/*")
	}
	opts, err := g.clientOptions(r)
	if err != nil {
		return err
	}
	name := "anonymous"
	if cfg.Remotes[remote] != nil {
		name = remote
	}
	po := &gogit.PushOptions{RemoteName: name, RemoteURL: use, RefSpecs: specs, ClientOptions: opts, Force: force, Atomic: atomic, Quiet: quiet}
	if w := g.showProgress(progress, quiet); w != nil {
		po.Progress = w
	}
	if name == remote {
		err = r.PushContext(g.ctx, po)
	} else {
		var rem *gogit.Remote
		if rem, err = r.CreateRemoteAnonymous(&config.RemoteConfig{Name: name, URLs: []string{use}}); err != nil {
			return err
		}
		err = rem.PushContext(g.ctx, po)
	}
	g.net.progress.end()
	g.net.progress = nil
	fresh := errors.Is(err, gogit.NoErrAlreadyUpToDate)
	switch {
	case err == nil, fresh:
	case errors.Is(err, transport.ErrEmptyRemoteRepository):
	case strings.Contains(err.Error(), "non-fast-forward"):
		return errorf("the other side has commits that this repository does not have: %s. Fetch them first", explain(err))
	default:
		return g.accessError(use, err)
	}
	if !quiet {
		if fresh {
			g.notef("Everything up-to-date")
		} else {
			g.notef("To %s", use)
			for _, s := range specs {
				src, dst := s.Src(), s.Dst("").String()
				switch {
				case s.IsDelete():
					g.notef(" - [deleted]  %s", plumbing.ReferenceName(dst).Short())
				case !s.IsWildcard():
					g.notef("   %s -> %s", plumbing.ReferenceName(src).Short(), plumbing.ReferenceName(dst).Short())
				}
			}
		}
	}
	if !upstream {
		return nil
	}
	for _, s := range specs {
		src, dst := plumbing.ReferenceName(s.Src()), s.Dst("")
		if s.IsWildcard() || s.IsDelete() || !src.IsBranch() || !dst.IsBranch() {
			continue
		}
		if err := g.follow(r, src.Short(), remote, dst); err != nil {
			return err
		}
		if !quiet {
			fmt.Fprintf(g.out, "branch '%s' set up to track '%s/%s'.\n", src.Short(), remote, dst.Short())
		}
	}
	return nil
}

// pushSpecs returns the refspecs for the names of a push.
func (g *git) pushSpecs(r *repo, names []string, del, force bool) ([]config.RefSpec, error) {
	var specs []config.RefSpec
	for _, name := range names {
		plus := ""
		if rest, ok := strings.CutPrefix(name, "+"); ok {
			plus, name = "+", rest
		}
		if force {
			plus = "+"
		}
		src, dst, hasDst := strings.Cut(name, ":")
		if strings.Contains(name, "*") || hasDst && dst == "" {
			return nil, fatalf("invalid refspec '%s'", name)
		}
		if del || src == "" {
			if del {
				dst = src
			}
			if !strings.HasPrefix(dst, "refs/") {
				kind := "refs/heads/"
				if _, err := r.Reference(plumbing.NewTagReferenceName(dst), true); err == nil {
					kind = "refs/tags/"
				}
				dst = kind + dst
			}
			specs = append(specs, config.RefSpec(":"+dst))
			continue
		}
		full, err := r.fullName(src)
		if err != nil {
			return nil, errorf("src refspec %s does not match any", src)
		}
		from := full.String()
		if full == "" {
			// a commit without a name
			h, err := r.resolve(src)
			if err != nil {
				return nil, err
			}
			from = h.String()
		}
		switch {
		case !hasDst && full == "":
			return nil, fatalf("the commit '%s' needs a name on the other side, as in '%s:refs/heads/NAME'", src, src)
		case !hasDst:
			dst = from
		case !strings.HasPrefix(dst, "refs/"):
			kind := "refs/heads/"
			if full.IsTag() {
				kind = "refs/tags/"
			}
			dst = kind + dst
		}
		if !validName(dst) {
			return nil, fatalf("invalid refspec '%s'", name)
		}
		specs = append(specs, config.RefSpec(plus+from+":"+dst))
	}
	return specs, nil
}
