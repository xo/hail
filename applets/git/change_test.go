//go:build !tinygo && !js && !wasip1

package git

import (
	"os"
	"runtime"
	"strings"
	"testing"
)

// TestCheckout goes to branches, tags and commits, and checks that no
// change of the user is lost on the way.
func TestCheckout(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	p := e.newProject("src.git")
	e.git("", "clone", "-q", "src.git", "c").ok()
	head := func(want, branch string) {
		t.Helper()
		if got := e.git("c", "rev-parse", "HEAD").ok(); got != want+"\n" {
			t.Fatalf("HEAD is %q, want %q", got, want)
		}
		if got := e.git("c", "branch", "--show-current").ok(); strings.TrimSpace(got) != branch {
			t.Fatalf("the branch is %q, want %q", got, branch)
		}
		if got := e.git("c", "status", "--porcelain").ok(); got != "" {
			t.Fatalf("status: %q", got)
		}
	}
	for _, step := range []struct {
		args         []string
		want, branch string
	}{
		{[]string{"checkout", "v1.0"}, p.first, ""},
		{[]string{"checkout", "v2.0"}, p.second, ""},
		{[]string{"checkout", p.first}, p.first, ""},
		{[]string{"checkout", p.second[:8]}, p.second, ""},
		{[]string{"checkout", "main"}, p.third, "main"},
		{[]string{"checkout", "dev"}, p.dev, "dev"},
		{[]string{"checkout", "main~1"}, p.second, ""},
		{[]string{"checkout", "-b", "mine", "v1.0"}, p.first, "mine"},
		{[]string{"switch", "main"}, p.third, "main"},
		{[]string{"switch", "-c", "other"}, p.third, "other"},
		{[]string{"switch", "--detach", "v1.0"}, p.first, ""},
		{[]string{"switch", "topic/a"}, p.second, "topic/a"},
		{[]string{"checkout", "--detach"}, p.second, ""},
		{[]string{"checkout", "-B", "mine", "origin/dev"}, p.dev, "mine"},
		{[]string{"reset", "--hard", "HEAD~1"}, p.second, "mine"},
		{[]string{"reset", "-q", "--hard", "origin/main"}, p.third, "mine"},
		{[]string{"checkout", "-f", "main"}, p.third, "main"},
	} {
		e.git("c", step.args...).ok()
		head(step.want, step.branch)
	}
	if hasReal() {
		e.real("c", "fsck").ok()
		if out := e.real("c", "status", "--porcelain").ok(); out != "" {
			t.Errorf("Git finds changes: %q", out)
		}
		e.git("c", "checkout", "-q", "v1.0").ok()
		e.real("", "clone", "-q", "-b", "v1.0", "-c", "advice.detachedHead=false", "src.git", "real").ok()
		e.same("c", "real")
		e.git("c", "checkout", "-q", "main").ok()
	}
	e.git("c", "switch", "v1.0").fails(128, "a branch is expected, got")
	e.git("c", "checkout", "nothing").fails(1, "pathspec 'nothing' did not match any file(s) known to git")
	e.git("c", "checkout", "-b", "main").fails(128, "a branch named 'main' already exists")

	// a change in a file, in the next commit, and a file in the way
	e.write("c/README", "mine\n")
	e.git("c", "checkout", "v1.0").fails(1, "README")
	e.git("c", "switch", "dev").fails(1, "README")
	e.git("c", "add", "README").ok()
	e.git("c", "checkout", "v1.0").fails(1, "README")
	if e.read("c/README") != "mine\n" {
		t.Fatal("the checkout lost a change")
	}
	// a new branch at the same commit keeps the changes
	e.git("c", "checkout", "-q", "-b", "keep").ok()
	if got := e.git("c", "status", "--porcelain").ok(); got != "M  README\n" {
		t.Fatalf("status after checkout -b: %q", got)
	}
	e.git("c", "reset", "-q", "--hard").ok()
	head(p.third, "keep")
	e.write("c/dev.txt", "mine\n")
	e.git("c", "checkout", "dev").fails(1, "dev.txt")
	e.git("c", "pull", "-q", "origin", "dev").fails(128)
	if e.read("c/dev.txt") != "mine\n" {
		t.Fatal("the checkout lost a file")
	}
	e.write("c/zz", "mine\n")
	if err := os.Remove(e.path("c", "dev.txt")); err != nil {
		t.Fatal(err)
	}
	e.git("c", "checkout", "-q", "dev").ok()
	if e.read("c/zz") != "mine\n" {
		t.Error("the checkout lost a file that is not tracked")
	}
}

// TestRestore puts back files, and takes them out of the next commit.
func TestRestore(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.newProject("src.git")
	e.git("", "clone", "-q", "src.git", "c").ok()
	want := e.read("c/README")
	change := func() {
		e.write("c/README", "x")
		e.write("c/NEWS", "x")
		if err := os.Remove(e.path("c", "src", "main.c")); err != nil {
			t.Fatal(err)
		}
	}
	for _, args := range [][]string{{"checkout", "--", "."}, {"checkout", "."}, {"restore", "."}, {"restore", "README", "NEWS", "src"}, {"checkout", "HEAD", "--", "."}, {"restore", "--source=HEAD", "--staged", "--worktree", "."}} {
		change()
		if strings.Contains(strings.Join(args, " "), "HEAD") {
			e.git("c", "add", "-A").ok()
		}
		e.git("c", args...).ok()
		if out := e.git("c", "status", "--porcelain").ok(); out != "" || e.read("c/README") != want {
			t.Errorf("git %q: %q", args, out)
		}
	}
	change()
	e.git("c", "checkout", "--", "NEWS").ok()
	if out := e.git("c", "status", "--porcelain").ok(); out != " M README\n D src/main.c\n" {
		t.Errorf("after one file: %q", out)
	}
	head := e.git("c", "rev-parse", "HEAD").ok()
	e.git("c", "checkout", "v1.0", "--", "src/main.c").fails(128, "cannot restore files from another commit")
	if got := e.git("c", "rev-parse", "HEAD").ok(); got != head {
		t.Errorf("HEAD moved to %q", got)
	}
	e.git("c", "checkout", "--", "src").ok()
	e.write("c/src/main.c", "x")
	e.git("c", "add", "src/main.c").ok()
	e.git("c", "restore", "--source=HEAD", "src/main.c").fails(1, "has a staged change")
	e.git("c", "restore", "--staged", "src/main.c").ok()
	if out := e.git("c", "status", "--porcelain").ok(); out != " M README\n M src/main.c\n" {
		t.Errorf("after restore --staged: %q", out)
	}
	e.git("c", "add", "README").ok()
	e.git("c", "reset", "-q", "README").ok()
	e.git("c", "add", "README").ok()
	e.git("c", "reset", "-q").ok()
	if out := e.git("c", "status", "--porcelain").ok(); out != " M README\n M src/main.c\n" {
		t.Errorf("after reset: %q", out)
	}
	e.git("c", "checkout", "--", "nothing").fails(1, "pathspec 'nothing' did not match any file(s) known to git")
	e.git("c", "restore").fails(128)
}

// TestClean removes what is not tracked, and nothing else.
func TestClean(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.newProject("src.git")
	fill := func() {
		if err := os.RemoveAll(e.path("c")); err != nil {
			t.Fatal(err)
		}
		e.git("", "clone", "-q", "src.git", "c").ok()
		for _, f := range []string{"new", "dir/a", "dir/b.o", "x.o", "build/y", "src/z", "inner/f"} {
			e.write("c/"+f, "x")
		}
		e.git("c/inner", "init", "-q").ok()
	}
	for _, x := range []struct {
		args []string
		left string
	}{
		{[]string{"-f"}, "dir/a dir/b.o x.o build/y inner/f"},
		{[]string{"-fd"}, "dir/b.o x.o build/y inner/f"},
		{[]string{"-fdx"}, "inner/f"},
		{[]string{"-ffdx"}, ""},
		{[]string{"-fdX"}, "new dir/a src/z inner/f"},
		{[]string{"-fd", "dir"}, "new dir/b.o x.o build/y src/z inner/f"},
		{[]string{"-nd"}, "new dir/a dir/b.o x.o build/y src/z inner/f"},
	} {
		fill()
		e.git("c", append([]string{"clean", "-q"}, x.args...)...).ok()
		var left []string
		for _, f := range strings.Fields("new dir/a dir/b.o x.o build/y src/z inner/f") {
			if e.exists("c/" + f) {
				left = append(left, f)
			}
		}
		if got := strings.Join(left, " "); got != x.left {
			t.Errorf("clean %q left %q, want %q", x.args, got, x.left)
		}
		if out := e.git("c", "ls-files", "-d").ok(); out != "" {
			t.Errorf("clean %q removed %q", x.args, out)
		}
		if hasReal() && x.args[0] != "-nd" {
			fill()
			e.real("c", append([]string{"clean", "-q"}, x.args...)...).ok()
			for _, f := range strings.Fields("new dir/a dir/b.o x.o build/y src/z inner/f") {
				if e.exists("c/"+f) != strings.Contains(" "+x.left+" ", " "+f+" ") {
					t.Errorf("clean %q of Git differs for %s", x.args, f)
				}
			}
		}
	}
	e.git("c", "clean").fails(128, "refusing to clean")
}

// TestPull goes forward, and refuses what it cannot do.
func TestPull(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	p := e.newProject("src.git")
	e.git("", "clone", "-q", "src.git", "c").ok()
	files := map[string]string{"README": "new\n"}
	fourth := p.commit(p.files(files), "Fourth", p.third)
	p.ref("refs/heads/main", fourth)
	e.git("c", "fetch").ok()
	if got := e.git("c", "status", "-sb").ok(); got != "## main...origin/main [behind 1]\n" {
		t.Errorf("status: %q", got)
	}
	e.write("c/README", "mine\n")
	r := e.git("c", "pull")
	if r.status == 0 || e.read("c/README") != "mine\n" {
		t.Fatalf("a pull over a change: %d %q", r.status, r.stderr)
	}
	e.git("c", "checkout", "--", ".").ok()
	r = e.git("c", "pull")
	r.ok()
	if got := e.git("c", "rev-parse", "HEAD").ok(); got != fourth+"\n" || e.read("c/README") != "new\n" || e.exists("c/src") {
		t.Errorf("after the pull: %q %q", got, r.stdout)
	}
	if got := e.git("c", "pull").ok(); !strings.Contains(got, "Already up to date.") {
		t.Errorf("a second pull: %q", got)
	}
	// both sides have a new commit
	e.write("c/mine", "x\n")
	e.git("c", "add", ".").ok()
	e.git("c", "commit", "-qm", "Mine").ok()
	mine := e.git("c", "rev-parse", "HEAD").ok()
	p.ref("refs/heads/main", p.commit(p.files(files), "Fifth", fourth))
	e.git("c", "pull").fails(128, "Not possible to fast-forward")
	if got := e.git("c", "rev-parse", "HEAD").ok(); got != mine {
		t.Errorf("a pull that failed moved the branch to %q", got)
	}
	if got := e.git("c", "status", "-sb").ok(); got != "## main...origin/main [ahead 1, behind 1]\n" {
		t.Errorf("status: %q", got)
	}
	// a shallow clone goes forward too
	_, start := e.http(e.handler(false), false)
	p.ref("refs/heads/main", fourth)
	e.git("", "clone", "-q", "--depth=1", start+"/src.git", "s").ok()
	fifth := p.commit(p.files(map[string]string{"README": "five\n"}), "Five", fourth)
	p.ref("refs/heads/main", fifth)
	e.git("s", "pull", "-q").ok()
	if got := e.git("s", "rev-parse", "HEAD").ok(); got != fifth+"\n" || e.read("s/README") != "five\n" {
		t.Errorf("a pull in a shallow repository: %q", got)
	}
	if hasReal() {
		e.real("s", "fsck").ok()
	}
}

// TestCommit adds, renames and removes files, commits, and pushes. Git
// reads the result, and makes the same commit from the same files.
func TestCommit(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.newProject("src.git")
	e.git("", "clone", "-q", "src.git", "c").ok()
	dirs := []string{"c"}
	if hasReal() {
		e.real("", "clone", "-q", "--ref-format=files", "src.git", "r").ok()
		dirs = append(dirs, "r")
	}
	run := func(dir string, args ...string) result {
		t.Helper()
		if dir == "r" {
			return e.real(dir, args...)
		}
		return e.git(dir, args...)
	}
	for _, d := range dirs {
		e.write(d+"/new/a b", "x\n")
		e.write(d+"/new/\u00e9", "y\n")
		e.write(d+"/README", "changed\n")
		e.write(d+"/x.o", "ignored")
		if runtime.GOOS != "windows" {
			if err := os.Chmod(e.path(d, "README"), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink("README", e.path(d, "new", "link")); err != nil {
				t.Fatal(err)
			}
		}
		run(d, "add", "new", "README").ok()
		run(d, "rm", "-q", "NEWS").ok()
		run(d, "rm", "README").fails(1)
		run(d, "mv", "data.bin", "src/d.bin").ok()
		if d == "c" {
			if got := run(d, "status", "--porcelain").ok(); !strings.HasPrefix(got, "D  NEWS\nM  README\n") || !strings.Contains(got, "\nR  data.bin -> src/d.bin\n") {
				t.Errorf("status: %q", got)
			}
			if out := e.git(d, "add", "x.o"); out.status != 1 || !strings.Contains(out.stderr, "is ignored by one of your .gitignore files") {
				t.Errorf("add of an ignored file: %d %q", out.status, out.stderr)
			}
		}
		run(d, "commit", "-q", "-m", "  Change it  ", "-m", "More text.\n\n\nEnd.").ok()
		run(d, "tag", "-a", "v3.0", "-m", "Version 3").ok()
		run(d, "tag", "light").ok()
		e.write(d+"/README", "again\n")
		run(d, "commit", "-q", "-a", "-m", "Again", "--author", "Cyd <cyd@example.com>", "--date", "2023-01-02T03:04:05+0200").ok()
		run(d, "commit", "-q", "-m", "Nothing").fails(1)
		run(d, "commit", "-q", "--allow-empty", "-m", "Nothing").ok()
		run(d, "commit", "-q", "--amend", "--allow-empty", "-m", "Nothing, amended").ok()
		if got := run(d, "status", "--porcelain").ok(); got != "" {
			t.Errorf("%s: status after the commit: %q", d, got)
		}
	}
	if len(dirs) > 1 {
		for _, args := range [][]string{{"log", "--format=raw"}, {"rev-parse", "v3.0", "light", "HEAD"}, {"ls-files", "-s"}} {
			if a, b := e.real("c", args...).ok(), e.real("r", args...).ok(); a != b {
				t.Errorf("git %q: got %q\nwant %q", args, a, b)
			}
		}
		e.real("c", "fsck", "--full", "--strict").ok()
		if got := e.real("c", "status", "--porcelain").ok(); got != "" {
			t.Errorf("Git finds changes: %q", got)
		}
	}
	e.write("c/.git/hooks/pre-commit", "#!/bin/sh\nexit 1\n")
	if err := os.Chmod(e.path("c", ".git", "hooks", "pre-commit"), 0o755); err != nil {
		t.Fatal(err)
	}
	e.write("c/README", "hook\n")
	e.git("c", "commit", "-am", "Hook").fails(128, "the repository has the hook 'pre-commit'")
	e.git("c", "-c", "commit.gpgSign=true", "commit", "-anm", "Hook").fails(128, "signs no commits")
	e.git("c", "commit", "-qanm", "Hook").ok()
	noName := *e
	noName.vars = append(append([]string{}, e.vars...), "GIT_AUTHOR_NAME=", "GIT_COMMITTER_NAME=")
	noName.write("c/README", "who\n")
	noName.git("c", "commit", "-anm", "Who").fails(128, "no name and address")
}

// TestPush sends commits to a server of Git, where it is on PATH, and to
// one of go-git.
func TestPush(t *testing.T) {
	t.Parallel()
	for _, realServer := range []bool{false, true} {
		if realServer && (!hasReal() || runtime.GOOS == "windows") {
			continue
		}
		e := newEnv(t)
		p := e.newProject("src.git")
		e.write("src.git/config", e.read("src.git/config")+"[http]\n\treceivepack = true\n")
		_, start := e.http(e.handler(realServer), false)
		start = strings.Replace(start, "http://", "http://ann:pw@", 1)
		e.git("", "clone", "-q", start+"/src.git", "c").ok()
		remote := func(name string) string {
			return strings.TrimSpace(e.git("", "--git-dir=src.git", "rev-parse", "--verify", "-q", name).stdout)
		}
		head := func() string { return strings.TrimSpace(e.git("c", "rev-parse", "HEAD").ok()) }
		commit := func(text string) {
			e.write("c/f", text)
			e.git("c", "add", "f").ok()
			e.git("c", "commit", "-qm", text).ok()
		}
		commit("one")
		r := e.git("c", "push")
		r.ok()
		if remote("main") != head() || strings.Contains(r.stderr, "pw") {
			t.Errorf("after the push: %q", r.stderr)
		}
		e.git("c", "push").ok()
		e.git("c", "checkout", "-q", "-b", "mine").ok()
		commit("two")
		e.git("c", "push").fails(128, "has no upstream branch")
		e.git("c", "push", "-q", "-u", "origin", "mine").ok()
		if remote("mine") != head() {
			t.Error("the branch mine is not on the other side")
		}
		if got := e.git("c", "status", "-sb").ok(); got != "## mine...origin/mine\n" {
			t.Errorf("status: %q", got)
		}
		e.git("c", "tag", "-a", "v9", "-m", "Nine").ok()
		e.git("c", "push", "-q", "origin", "v9").ok()
		if remote("v9") == "" {
			t.Error("the tag is not on the other side")
		}
		e.git("c", "tag", "v10").ok()
		e.git("c", "push", "-q", "--tags").ok()
		if remote("v10") == "" {
			t.Error("the tags are not on the other side")
		}
		// another commit on the other side must stay
		other := p.commit(p.files(map[string]string{"x": "y"}), "Other", remote("mine"))
		p.ref("refs/heads/mine", other)
		commit("three")
		r = e.git("c", "push")
		if r.status == 0 || remote("mine") != other {
			t.Errorf("a push that drops a commit: %d %q", r.status, r.stderr)
		}
		e.git("c", "push", "-q", "--force").ok()
		if remote("mine") != head() {
			t.Error("push --force did nothing")
		}
		e.git("c", "push", "-q", "origin", "--delete", "mine").ok()
		if remote("mine") != "" {
			t.Error("the branch is still there")
		}
		if hasReal() {
			e.real("src.git", "fsck", "--full").ok()
		}
		e.git("", "clone", "-q", "--depth=1", start+"/src.git", "s").ok()
		e.git("s", "push", "origin", "HEAD:refs/heads/x").fails(128, "does not push from a shallow repository")
		e.git("c", "push", "../src.git", "main")
	}
}
