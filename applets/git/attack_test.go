//go:build !tinygo && !js && !wasip1

package git

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// TestAttack clones repositories that try to write outside of the work
// tree, or into .git. Each one must fail and leave no folder, or write only
// inside the work tree.
func TestAttack(t *testing.T) {
	t.Parallel()
	type tree = func(s *store) string
	blob := func(s *store) string { return s.object("blob", "#!/bin/sh\necho owned\n") }
	inDir := func(name string) tree {
		return func(s *store) string {
			return s.tree(entry{"40000", name, s.tree(entry{"100755", "post-checkout", blob(s)})})
		}
	}
	file := func(name string) tree {
		return func(s *store) string { return s.tree(entry{"100644", name, blob(s)}) }
	}
	for name, make := range map[string]tree{
		"dot git":         inDir(".git"),
		"upper git":       inDir(".GIT"),
		"mixed git":       inDir(".Git"),
		"short name":      inDir("git~1"),
		"upper short":     inDir("GIT~1"),
		"git with a dot":  inDir(".git."),
		"git with blanks": inDir(".git "),
		"git stream":      inDir(".git::$INDEX_ALLOCATION"),
		"hfs git":         inDir(".g\u200cit"),
		"file git":        file(".git"),
		"up":              inDir(".."),
		"here":            inDir("."),
		"up in a name":    file("../owned"),
		"slash":           file("a/b"),
		"absolute":        file("/tmp/owned"),
		"empty name":      file(""),
		"backslash up":    file(`..\owned`),
		"backslash git":   file(`.git\hooks\post-checkout`),
		"deep git": func(s *store) string {
			return s.tree(entry{"40000", "a", s.tree(entry{"40000", ".git", s.tree(entry{"100644", "config", blob(s)})})})
		},
		"modules link": func(s *store) string {
			return s.tree(entry{"120000", ".gitmodules", s.object("blob", "../../owned")})
		},
	} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t)
			s := e.newStore("src.git")
			s.ref("refs/heads/main", s.commit(make(s), "Attack"))
			for _, args := range [][]string{{"clone", "src.git", "work/c"}, {"clone", "--recurse-submodules", "src.git", "work/c"}} {
				r := e.git("", args...)
				ownedNowhere(t, e, "work/c")
				if r.status == 0 {
					// a system that has such a name can keep it
					allowed := runtime.GOOS != "windows" && strings.HasPrefix(name, "backslash up")
					if !allowed {
						t.Errorf("git %q: status 0, tree %v", args, e.treeOf("work/c"))
					}
					if err := os.RemoveAll(e.path("work")); err != nil {
						t.Fatal(err)
					}
					continue
				}
				if e.exists("work") {
					t.Errorf("git %q left a folder: %q", args, r.stderr)
				}
			}
			// the same tree in a repository that is there
			e.git("", "init", "-q", "w").ok()
			e.write("w/keep", "mine")
			e.git("w", "fetch", "-q", "../src.git", "main")
			e.git("w", "checkout", "-q", "FETCH_HEAD")
			ownedNowhere(t, e, "w")
			if e.read("w/keep") != "mine" {
				t.Error("the checkout changed a file")
			}
		})
	}
}

// ownedNowhere fails the test when a file outside of the work tree dir, or
// in its .git, has the text of the attack.
func ownedNowhere(t *testing.T, e *env, dir string) {
	t.Helper()
	err := filepath.WalkDir(e.home, func(p string, d os.DirEntry, err error) error {
		if err != nil || !d.Type().IsRegular() {
			return err
		}
		rel, err := filepath.Rel(e.home, p)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		if strings.Contains(rel, "/objects/") {
			// a short text stays readable in a compressed object
			return nil
		}
		inWork := strings.HasPrefix(rel, dir+"/") && !strings.Contains(strings.ToLower(strings.TrimPrefix(rel, dir)), "/.git/")
		b, err := os.ReadFile(p)
		if err == nil && strings.Contains(string(b), "echo owned") && !inWork {
			t.Errorf("the attack wrote %s", rel)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
}

// TestAttackLinks checks that no write follows a link that an earlier
// commit, or the same tree, put in the work tree.
func TestAttackLinks(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	if !e.canLink() {
		t.Skip("no symbolic links")
	}
	s := e.newStore("src.git")
	e.write("out/f", "mine")
	target := e.path("out")
	owned := s.object("blob", "echo owned\n")
	link := func(to string) entry { return entry{"120000", "d", s.object("blob", to)} }
	dir := entry{"40000", "d", s.tree(entry{"100644", "f", owned}, entry{"100644", "g", owned})}
	first := s.commit(s.tree(link(target)), "A link")
	second := s.commit(s.tree(dir), "A folder", first)
	// a tree with one name two times, as a link and as a folder
	both := s.commit(s.tree(link(target), dir), "Both")
	both2 := s.commit(s.tree(link("../out"), dir), "Both, relative")
	gitLink := s.commit(s.tree(link(".git/hooks"), entry{"40000", "d", s.tree(entry{"100755", "post-checkout", owned})}), "Into .git")
	upper := s.commit(s.tree(entry{"120000", "D", s.object("blob", target)}, dir), "Upper case")
	for name, h := range map[string]string{"main": second, "first": first, "both": both, "both2": both2, "gitlink": gitLink, "upper": upper} {
		s.ref("refs/heads/"+name, h)
	}
	check := func(what string) {
		t.Helper()
		if e.read("out/f") != "mine" || e.exists("out/g") {
			t.Fatalf("%s: the checkout wrote through a link", what)
		}
	}
	for _, name := range []string{"main", "both", "both2", "gitlink", "upper"} {
		e.git("", "clone", "-q", "-b", name, "src.git", "c-"+name)
		check(name)
		if e.exists("c-" + name + "/.git/hooks/post-checkout") {
			t.Errorf("%s: the checkout wrote a hook", name)
		}
	}
	e.git("", "clone", "-q", "-b", "first", "src.git", "w").ok()
	e.git("w", "checkout", "-q", "main").ok()
	check("checkout over a link")
	if got := e.read("w/d/f"); got != "echo owned\n" {
		t.Errorf("d/f: %q", got)
	}
	// a link that the user made in place of a folder
	if err := os.RemoveAll(e.path("w", "d")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, e.path("w", "d")); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"checkout", "--", "d/f"}, {"checkout", "--", "."}, {"restore", "."}, {"reset", "-q", "--hard"}, {"clean", "-fdx"}, {"add", "d/f"}, {"add", "-A"}} {
		e.git("w", args...)
		check(strings.Join(args, " "))
		if err := os.RemoveAll(e.path("w", "d")); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(target, e.path("w", "d")); err != nil {
			t.Fatal(err)
		}
	}
}

// TestAttackModules checks the names, the paths and the URLs of submodules.
func TestAttackModules(t *testing.T) {
	t.Parallel()
	text := func(name, path, url string) string {
		return "[submodule \"" + name + "\"]\n\tpath = " + path + "\n\turl = " + url + "\n"
	}
	for what, m := range map[string]struct{ name, path, url string }{
		"name up":       {"../../../x", "sub", "URL"},
		"name git":      {"../hooks", "sub", "URL"},
		"path up":       {"x", "../sub", "URL"},
		"path git":      {"x", ".git/hooks", "URL"},
		"path absolute": {"x", "/tmp/hail-git-attack", "URL"},
		"url option":    {"x", "sub", "--upload-pack=touch owned"},
		"url ext":       {"x", "sub", "ext::touch owned"},
		"url ssh":       {"x", "sub", "ssh://-oProxyCommand=touch%20owned/x"},
	} {
		t.Run(what, func(t *testing.T) {
			e := newEnv(t)
			p := e.newProject("sub.git")
			_, start := e.http(e.handler(false), false)
			s := e.newStore("src.git")
			tree := s.tree(entry{"100644", ".gitmodules", s.object("blob", text(m.name, m.path, strings.Replace(m.url, "URL", start+"/sub.git", 1)))}, entry{"160000", "sub", p.third})
			s.ref("refs/heads/main", s.commit(tree, "Modules"))
			r := e.git("", "clone", "-q", "--recurse-submodules", start+"/src.git", "w/c")
			if e.exists("owned") || e.exists("w/sub") || e.exists("w/x") || e.exists("x") || e.exists("w/c/owned") || e.exists("w/c/.git/hooks/README") {
				t.Errorf("the submodule left its folder: %d %q", r.status, r.stderr)
			}
			if _, err := os.Stat("/tmp/hail-git-attack"); err == nil {
				t.Error("the submodule is in /tmp")
			}
			if r.status == 0 {
				t.Errorf("status 0: %q", r.stderr)
			}
		})
	}
	// a submodule in a place where the tree has a link
	e := newEnv(t)
	if !e.canLink() {
		return
	}
	p := e.newProject("sub.git")
	_, start := e.http(e.handler(false), false)
	s := e.newStore("src.git")
	if err := os.Mkdir(e.path("out"), 0o777); err != nil {
		t.Fatal(err)
	}
	tree := s.tree(entry{"100644", ".gitmodules", s.object("blob", text("x", "a/sub", start+"/sub.git"))},
		entry{"120000", "a", s.object("blob", e.path("out"))}, entry{"40000", "a", s.tree(entry{"160000", "sub", p.third})})
	s.ref("refs/heads/main", s.commit(tree, "Modules"))
	e.git("", "clone", "-q", "--recurse-submodules", start+"/src.git", "c")
	if list, err := os.ReadDir(e.path("out")); err != nil || len(list) > 0 {
		t.Errorf("the submodule is outside of the work tree: %v %v", list, err)
	}
}
