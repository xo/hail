//go:build !tinygo && !js && !wasip1

package git

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// nest makes three repositories: top has mid as a submodule, and mid has
// low. mid names low with a URL that is relative to its own.
func (e *env) nest(start string) (top *store, low, mid string) {
	e.t.Helper()
	// a "\\" of a path of Windows starts an escape in .gitmodules
	start = filepath.ToSlash(start)
	l := e.newProject("low.git")
	m := e.newStore("mid.git")
	mods := m.object("blob", "[submodule \"low\"]\n\tpath = lib/low\n\turl = ../low.git\n")
	mid = m.commit(m.tree(entry{"100644", ".gitmodules", mods}, entry{"40000", "lib", m.tree(entry{"160000", "low", l.first})}, entry{"100644", "mid.txt", m.object("blob", "mid\n")}), "Mid")
	m.ref("refs/heads/main", mid)
	top = e.newStore("top.git")
	mods = top.object("blob", "[submodule \"the mid\"]\n\tpath = mid\n\turl = "+start+"/mid.git\n[submodule \"gone\"]\n\tpath = gone\n\turl = "+start+"/gone.git\n")
	top.ref("refs/heads/main", top.commit(top.tree(entry{"100644", ".gitmodules", mods}, entry{"160000", "mid", mid}, entry{"100644", "top.txt", top.object("blob", "top\n")}), "Top"))
	return top, l.first, mid
}

// TestSubmodules gets submodules in submodules, in one step and in two.
func TestSubmodules(t *testing.T) {
	t.Parallel()
	for _, realServer := range []bool{false, true} {
		if realServer && !hasReal() {
			continue
		}
		e := newEnv(t)
		_, start := e.http(e.handler(realServer), false)
		top, low, mid := e.nest(start)
		url := start + "/top.git"
		e.git("", "clone", "-q", "--recurse-submodules", url, "a").ok()
		if got := e.git("a", "submodule", "status", "--recursive").ok(); got != " "+mid+" mid ("+mid[:7]+")\n "+low+" mid/lib/low ("+low[:7]+")\n" {
			t.Errorf("submodule status: %q", got)
		}
		e.git("", "clone", "-q", url, "b").ok()
		if got := e.git("b", "submodule").ok(); got != "-"+mid+" mid\n" {
			t.Errorf("submodule status before the update: %q", got)
		}
		if got := e.git("b", "status", "--porcelain").ok(); got != "" {
			t.Errorf("status before the update: %q", got)
		}
		r := e.git("b", "submodule", "update", "--init", "--recursive")
		r.ok()
		if want := "Submodule path 'mid': checked out '" + mid + "'\nSubmodule path 'mid/lib/low'"; !strings.HasPrefix(r.stdout, want[:40]) || !strings.Contains(r.stderr, "Submodule 'the mid' (") {
			t.Errorf("submodule update: %q %q", r.stdout, r.stderr)
		}
		e.same("a", "b")
		if !e.exists("a/mid/lib/low/src/main.c") || e.exists("a/mid/lib/low/NEWS") {
			t.Error("the submodule low is not at its commit")
		}
		e.git("", "clone", "-q", "--recurse-submodules", "--shallow-submodules", "--depth=1", url, "s").ok()
		e.same("a", "s")
		if got := e.git("s/mid/lib/low", "rev-list", "--count", "HEAD").ok(); got != "1\n" {
			t.Errorf("--shallow-submodules: %q commits", got)
		}
		for _, d := range []string{"a", "b", "s"} {
			if got := e.git(d, "status", "--porcelain").ok(); got != "" {
				t.Errorf("%s: status: %q", d, got)
			}
			if !hasReal() {
				continue
			}
			for _, sub := range []string{"", "/mid", "/mid/lib/low"} {
				e.real(d+sub, "fsck", "--full").ok()
				if got := e.real(d+sub, "status", "--porcelain").ok(); got != "" {
					t.Errorf("%s: Git finds changes: %q", d+sub, got)
				}
			}
			if got := e.real(d, "submodule", "status", "--recursive").ok(); !strings.HasPrefix(got, " "+mid+" mid (") || !strings.Contains(got, "\n "+low+" mid/lib/low (") {
				t.Errorf("%s: submodule status of Git: %q", d, got)
			}
		}
		if hasReal() {
			e.real("", "clone", "-q", "--ref-format=files", "--recurse-submodules", url, "r").ok()
			e.same("a", "r")
			if got := e.git("r", "submodule", "status", "--recursive").ok(); !strings.HasPrefix(got, " "+mid+" mid (") {
				t.Errorf("submodule status in a clone of Git: %q", got)
			}
			if got := e.git("r", "status", "--porcelain").ok(); got != "" {
				t.Errorf("status in a clone of Git: %q", got)
			}
			e.git("r", "submodule", "update", "--init", "--recursive").ok()
		}
		// a new commit of the submodule, and a change that must stay
		m := &store{e: e, dir: "mid.git", clock: 1700005000}
		next := m.commit(m.files(map[string]string{"mid.txt": "next\n"}), "Next", mid)
		m.ref("refs/heads/main", next)
		mods := e.git("a", "show", "HEAD:.gitmodules").ok()
		top.ref("refs/heads/main", top.commit(top.tree(entry{"100644", ".gitmodules", top.object("blob", mods)}, entry{"160000", "mid", next}, entry{"100644", "top.txt", top.object("blob", "top\n")}), "Next",
			strings.TrimSpace(e.git("a", "rev-parse", "HEAD").ok())))
		e.git("a", "pull", "-q").ok()
		if got := e.git("a", "status", "--porcelain").ok(); got != " M mid\n" {
			t.Errorf("status after the pull: %q", got)
		}
		if got := e.git("a", "diff").ok(); !strings.HasSuffix(got, "-Subproject commit "+next+"\n+Subproject commit "+mid+"\n") {
			t.Errorf("diff after the pull: %q", got)
		}
		e.write("a/mid/mid.txt", "mine\n")
		e.git("a", "submodule", "update").fails(1, "mid.txt")
		if e.read("a/mid/mid.txt") != "mine\n" {
			t.Fatal("the update lost a change")
		}
		e.git("a", "submodule", "update", "--force").ok()
		if e.read("a/mid/mid.txt") != "next\n" {
			t.Error("submodule update did not go to the new commit")
		}
	}
	// a checkout where a submodule that was never here changes, and whose
	// name is not its path
	e := newEnv(t)
	top, _, mid := e.nest(e.path())
	other := &store{e: e, dir: "mid.git"}
	next := other.commit(other.files(map[string]string{"a": "b"}), "Next", mid)
	top.ref("refs/heads/next", top.commit(top.tree(entry{"100644", ".gitmodules", top.object("blob", e.git("", "--git-dir=top.git", "show", "HEAD:.gitmodules").ok())}, entry{"160000", "mid", next}), "Next"))
	e.git("", "clone", "-q", "top.git", "u").ok()
	for _, rev := range []string{"next", "main", "next"} {
		e.git("u", "checkout", "-q", rev).ok()
		if got := e.git("u", "status", "--porcelain").ok(); got != "" {
			t.Errorf("status at %s: %q", rev, got)
		}
	}
	if got := e.git("u", "submodule", "status").ok(); got != "-"+next+" mid\n" {
		t.Errorf("submodule status after the checkout: %q", got)
	}

	e = newEnv(t)
	e.nest(e.path())
	// Git refuses a submodule on the same machine, and the applet too
	r := e.git("", "clone", "--recurse-submodules", "top.git", "c")
	r.fails(128, "transport 'file' not allowed")
	if e.exists("c") {
		t.Error("the clone left its folder")
	}
	e.git("", "-c", "protocol.file.allow=always", "clone", "-q", "--recurse-submodules", "top.git", "c").ok()
}

// TestAttributes checks that a file that a checkout would write in a wrong
// form stops the checkout, or gives a warning.
func TestAttributes(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	s := e.newStore("src.git")
	pointer := "version https://git-lfs.github.com/spec/v1\noid sha256:4d7a214614ab2935c943f9e0ff69d22eadbb8f32b1258daaa5e2ca24d17e2393\nsize 12345\n"
	files := map[string]string{".gitattributes": "*.psd filter=lfs diff=lfs merge=lfs -text\n", "a.psd": pointer, "deep/b.psd": pointer, "small.psd": "not a pointer", "c.txt": "text\n"}
	s.ref("refs/heads/main", s.commit(s.files(files), "LFS"))
	r := e.git("", "clone", "src.git", "c")
	r.fails(128, "2 files of this commit are in LFS", "a.psd", "deep/b.psd", "GIT_LFS_SKIP_SMUDGE=1")
	if e.exists("c") || strings.Contains(r.stderr, "small.psd") {
		t.Errorf("LFS: %q", r.stderr)
	}
	e.set("GIT_LFS_SKIP_SMUDGE", "1")
	e.git("", "clone", "-q", "src.git", "c").ok()
	if e.read("c/a.psd") != pointer {
		t.Error("a.psd is not the pointer")
	}
	e.write("c/a.psd", "mine")
	e.git("c", "add", "a.psd").fails(128, "the filter 'lfs'")
	e.git("c", "commit", "-am", "x").fails(128, "the filter 'lfs'")

	s = e.newStore("eol.git")
	s.ref("refs/heads/main", s.commit(s.files(map[string]string{".gitattributes": "*.bat eol=crlf\n*.u16 working-tree-encoding=UTF-16\n*.id ident\n*.txt text\n", "x.bat": "a\n", "y.u16": "a\n", "z.id": "$Id$\n", "t.txt": "a\n", "sub/.gitattributes": "*.bat -eol\n", "sub/n.bat": "a\n"}), "EOL"))
	r = e.git("", "clone", "-q", "eol.git", "d")
	r.ok()
	for _, want := range []string{"x.bat", "y.u16", "z.id", "CR LF", "encoding"} {
		if !strings.Contains(r.stderr, want) {
			t.Errorf("no warning about %s: %q", want, r.stderr)
		}
	}
	if strings.Contains(r.stderr, "n.bat") || strings.Contains(r.stderr, "t.txt") {
		t.Errorf("a warning about too much: %q", r.stderr)
	}
	e.write("d/t.txt", "a\r\n")
	e.git("d", "add", "t.txt").fails(128, "lines that end in CR LF")
	e.write("d/other", "a\r\n")
	e.git("d", "add", "other").ok()
}

// TestReftable checks the message for a repository whose references are in
// the format reftable, which Git 2.98 makes.
func TestReftable(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.write("r/.git/HEAD", "ref: refs/heads/.invalid\n")
	e.write("r/.git/config", "[core]\n\trepositoryformatversion = 1\n[extensions]\n\trefstorage = reftable\n")
	for _, d := range []string{"objects", "refs", "reftable"} {
		if err := os.MkdirAll(e.path("r", ".git", d), 0o777); err != nil {
			t.Fatal(err)
		}
	}
	for _, args := range [][]string{{"status"}, {"log"}, {"clone", "../r", "../c"}, {"ls-remote", "../r"}} {
		r := e.git("r", args...)
		if r.status == 0 || !strings.Contains(r.stderr, "reftable") || !strings.Contains(r.stderr, "go-git") {
			t.Errorf("git %q: %d %q", args, r.status, r.stderr)
		}
	}
	if !hasReal() {
		return
	}
	if r := e.real("", "init", "-q", "--ref-format=reftable", "n"); r.status != 0 {
		t.Skip("this Git does not make the format")
	}
	r := e.git("n", "status")
	if r.status == 0 || !strings.Contains(r.stderr, "reftable") {
		t.Errorf("status: %d %q", r.status, r.stderr)
	}
}

// TestPlaces checks the options -C, --git-dir and --work-tree, the
// variables of the environment, and a run in a folder below the top.
func TestPlaces(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	p := e.newProject("src.git")
	e.git("", "clone", "-q", "src.git", "c").ok()
	for _, x := range []struct {
		dir  string
		args []string
	}{
		{"", []string{"-C", "c", "rev-parse", "HEAD"}},
		{"", []string{"-C", "c", "-C", "src", "rev-parse", "HEAD"}},
		{"", []string{"--git-dir=c/.git", "rev-parse", "HEAD"}},
		{"", []string{"--git-dir", "c/.git", "--work-tree", "c", "rev-parse", "HEAD"}},
		{"c/src/deep", []string{"rev-parse", "HEAD"}},
		{"c/.git", []string{"rev-parse", "HEAD"}},
		{"c", []string{"--no-pager", "-c", "a.b=c", "rev-parse", "HEAD"}},
	} {
		if got := e.git(x.dir, x.args...).ok(); got != p.third+"\n" {
			t.Errorf("in %q, git %q: %q", x.dir, x.args, got)
		}
	}
	if got := e.git("", "--git-dir=c/.git", "--work-tree=c", "status", "--porcelain").ok(); got != "" {
		t.Errorf("status with --work-tree: %q", got)
	}
	if got := e.git("c/src", "rev-parse", "--show-prefix", "--is-inside-work-tree").ok(); got != "src/\ntrue\n" {
		t.Errorf("rev-parse: %q", got)
	}
	if got := e.git("", "-c", "a.b=c", "config", "a.b").ok(); got != "c\n" {
		t.Errorf("config: %q", got)
	}
	e.git("", "status").fails(128, "not a git repository")
	e.git("", "rev-parse", "--show-toplevel").fails(128, "not a git repository")
	e.set("GIT_DIR", e.path("c", ".git"))
	e.set("GIT_WORK_TREE", e.path("c"))
	if got := e.git("", "rev-parse", "HEAD").ok(); got != p.third+"\n" {
		t.Errorf("with GIT_DIR: %q", got)
	}
}

// TestModuleCommands compares submodule foreach and submodule sync with
// those of Git, also for a submodule in a submodule.
func TestModuleCommands(t *testing.T) {
	t.Parallel()
	realGit(t)
	e := newEnv(t)
	_, start := e.http(e.handler(false), false)
	e.nest(start)
	for _, d := range []string{"mine", "real"} {
		e.git("", "clone", "-q", "--recurse-submodules", start+"/top.git", d).ok()
	}
	both := func(dir string, args ...string) {
		t.Helper()
		got, want := e.git("mine"+dir, args...), e.real("real"+dir, args...)
		if got.status != want.status || got.stdout != strings.ReplaceAll(want.stdout, "/real", "/mine") {
			t.Errorf("git %q in %q\n got %d %q %q\nwant %d %q %q", args, dir, got.status, got.stdout, got.stderr, want.status, want.stdout, want.stderr)
		}
	}
	both("", "submodule", "foreach", `echo "$name|$sm_path|$displaypath|$sha1|$toplevel"`)
	both("", "submodule", "foreach", "--recursive", `echo "$name|$sm_path|$displaypath|$sha1|$toplevel"`)
	both("", "submodule", "foreach", "--quiet", "--recursive", "git rev-parse HEAD")
	both("", "submodule", "--quiet", "foreach", "echo", "a  b", "$name")
	both("", "submodule", "foreach", "exit 3")
	both("", "submodule", "foreach", `echo "$path"; env | grep "^path="; :`)
	both("", "submodule", "foreach", "sh", "-c", `echo "$path"`)
	both("", "submodule", "foreach", "--recursive", "false || :")
	both("/mid", "submodule", "foreach", "pwd")
	both("", "ls-files", "--recurse-submodules")
	for _, d := range []string{"mine", "real"} {
		text := strings.Replace(e.read(d+"/.gitmodules"), start+"/mid.git", "../else/mid.git", 1)
		e.write(d+"/.gitmodules", text)
		e.write(d+"/mid/.gitmodules", strings.Replace(e.read(d+"/mid/.gitmodules"), "../low.git", "../../far/low.git", 1))
	}
	both("", "submodule", "sync", "--recursive")
	for _, d := range []string{"", "/mid", "/mid/lib/low"} {
		both(d, "config", "--get", "remote.origin.url")
	}
	both("", "config", "--get-regexp", `^submodule\..*\.url$`)
	both("/mid", "config", "--get-regexp", `^submodule\..*\.url$`)
}
