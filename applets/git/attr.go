//go:build !tinygo && !js && !wasip1

package git

import (
	"bytes"
	"io"
	"path"
	"slices"
	"strings"

	"github.com/go-git/go-git/v6/plumbing/filemode"
	"github.com/go-git/go-git/v6/plumbing/format/gitattributes"
	"github.com/go-git/go-git/v6/plumbing/object"
)

// lfsStart is how the text starts that LFS keeps in a repository in place of
// the content of a file.
const lfsStart = "version https://git-lfs.github.com/spec/"

// maxAttributes is the most bytes of a file .gitattributes that Git reads.
const maxAttributes = 100 << 20

// special lists the attributes that change the content of a file between the
// repository and the work tree. go-git knows none of them.
var special = []string{"filter", "eol", "working-tree-encoding", "ident"}

// treeFile is one file of a tree.
type treeFile struct {
	name  string
	entry object.TreeEntry
}

// attributes reads every file .gitattributes of the tree t. It returns the
// lines that can change the content of a file, and every file of the tree
// when there is such a line.
func (g *git) attributes(r *repo, t *object.Tree) ([]gitattributes.MatchAttribute, []treeFile, error) {
	var files, found []treeFile
	w := object.NewTreeWalker(t, true, nil)
	defer w.Close()
	for {
		name, e, err := w.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, nil, err
		}
		if g.ctx.Err() != nil {
			return nil, nil, g.ctx.Err()
		}
		if !e.Mode.IsFile() || e.Mode == filemode.Symlink {
			continue
		}
		files = append(files, treeFile{name, e})
		if path.Base(name) == ".gitattributes" {
			found = append(found, treeFile{name, e})
		}
	}
	// a file in a deeper folder wins, so its lines come later
	slices.SortStableFunc(found, func(a, b treeFile) int {
		return strings.Count(a.name, "/") - strings.Count(b.name, "/")
	})
	var rules []gitattributes.MatchAttribute
	for _, f := range found {
		var b bytes.Buffer
		blob, err := r.BlobObject(f.entry.Hash)
		if err != nil {
			return nil, nil, err
		}
		if blob.Size > maxAttributes {
			continue
		}
		if err := r.copyBlob(&b, f.entry.Hash); err != nil {
			return nil, nil, err
		}
		var domain []string
		if dir := path.Dir(f.name); dir != "." {
			domain = strings.Split(dir, "/")
		}
		for line := range strings.Lines(b.String()) {
			if !slices.ContainsFunc(special, func(s string) bool { return strings.Contains(line, s) }) {
				continue
			}
			m, err := gitattributes.ParseAttributesLine(strings.TrimRight(line, "\r\n"), domain, len(domain) == 0)
			if err == nil && m.Pattern != nil {
				rules = append(rules, m)
			}
		}
	}
	if len(rules) == 0 {
		return nil, nil, nil
	}
	return rules, files, nil
}

// valueOf returns the value of the attribute name for the file p, or "".
// An attribute that is only set has the value "set".
func valueOf(m gitattributes.Matcher, p, name string) string {
	list, ok := m.Match(strings.Split(p, "/"), []string{name})
	if !ok {
		return ""
	}
	a, ok := list[name]
	switch {
	case !ok:
		return ""
	case a.IsValueSet():
		return a.Value()
	case a.IsSet():
		return "set"
	}
	return ""
}

// checkAttributes looks for files of the commit c that a checkout by go-git
// writes in another form than Git does. A file of LFS is an error, because
// the work tree gets a small text in its place. The others give a warning.
func (g *git) checkAttributes(r *repo, c *object.Commit) error {
	t, err := c.Tree()
	if err != nil {
		return err
	}
	rules, files, err := g.attributes(r, t)
	if err != nil || len(rules) == 0 {
		return err
	}
	m := gitattributes.NewMatcher(rules)
	skip, _ := parseBool(g.inv.Env.Get("GIT_LFS_SKIP_SMUDGE"))
	var lfs, crlf, coded, ident []string
	for _, f := range files {
		if valueOf(m, f.name, "filter") == "lfs" && !skip {
			ok, err := r.isPointer(f.entry)
			if err != nil {
				return err
			}
			if ok {
				lfs = append(lfs, f.name)
			}
		}
		if valueOf(m, f.name, "eol") == "crlf" {
			crlf = append(crlf, f.name)
		}
		if v := valueOf(m, f.name, "working-tree-encoding"); v != "" && !strings.EqualFold(v, "utf-8") {
			coded = append(coded, f.name)
		}
		if valueOf(m, f.name, "ident") == "set" {
			ident = append(ident, f.name)
		}
	}
	if len(lfs) > 0 {
		return fatalf("%d %s of this commit %s in LFS, which git of hail cannot get:%s\n"+
			"With GIT_LFS_SKIP_SMUDGE=1 in the environment, it writes the pointers of LFS in their place.", len(lfs), plural(len(lfs), "file"), isAre(len(lfs)), g.nameList(r, lfs))
	}
	for _, w := range []struct {
		files []string
		what  string
	}{
		{crlf, "want CR LF at the end of each line, and get the LF that the repository has"},
		{coded, "want another encoding, and stay in UTF-8"},
		{ident, "want the name of the object at $Id$, and stay without it"},
	} {
		if len(w.files) > 0 {
			g.notef("warning: .gitattributes: %d %s %s:%s", len(w.files), plural(len(w.files), "file"), w.what, g.nameList(r, w.files))
		}
	}
	return nil
}

// isAre returns the verb for n things.
func isAre(n int) string {
	if n == 1 {
		return "is"
	}
	return "are"
}

// isPointer reports whether the file e holds a pointer of LFS and not a
// content of its own.
func (r *repo) isPointer(e object.TreeEntry) (bool, error) {
	b, err := r.BlobObject(e.Hash)
	if err != nil || b.Size > 1024 || b.Size < int64(len(lfsStart)) {
		return false, err
	}
	rd, err := b.Reader()
	if err != nil {
		return false, err
	}
	defer rd.Close()
	start := make([]byte, len(lfsStart))
	if _, err := io.ReadFull(rd, start); err != nil {
		return false, err
	}
	return string(start) == lfsStart, nil
}
