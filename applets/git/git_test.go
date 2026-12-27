//go:build !tinygo && !js && !wasip1

package git

import (
	"os"
	"regexp"
	"runtime"
	"strings"
	"testing"
)

// TestVersion checks the line that a script reads, and that it names the
// release of go-git of go.mod.
func TestVersion(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	out := e.git("", "--version").ok()
	if !regexp.MustCompile(`^git version 2\.23\.0 \(hail [^ ]+, go-git v[^ ]+\)\n$`).MatchString(out) {
		t.Errorf("--version: %q", out)
	}
	if got := e.git("", "version").ok(); got != out {
		t.Errorf("version: %q", got)
	}
	mod, err := os.ReadFile("../../go.mod")
	if err != nil {
		t.Fatal(err)
	}
	if want := "github.com/go-git/go-git/v6 " + library + "\n"; !strings.Contains(string(mod), want) {
		t.Errorf("go.mod does not hold %q, which --version names", want)
	}
}

// TestMissing checks that each command and option that is not there ends
// with an error that says so.
func TestMissing(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.newProject("src.git")
	e.git("", "clone", "-q", "src.git", "c").ok()
	for _, name := range []string{"merge", "rebase", "stash", "cherry-pick", "revert", "bisect", "worktree", "gc", "am", "apply"} {
		r := e.git("c", name)
		r.fails(1, "hail has no 'git "+name+"'")
		if r.stdout != "" {
			t.Errorf("%s: %q", name, r.stdout)
		}
	}
	e.git("c", "no-such-command").fails(1, "'no-such-command' is not a command")
	for _, args := range [][]string{
		{"clone", "--no-such", "a"}, {"clone", "--reference", "../src.git", "../src.git", "x"},
		{"log", "--graph"}, {"describe", "--all"}, {"describe", "--contains"}, {"describe", "--candidates=3"}, {"describe", "HEAD", "HEAD"}, {"log", "--simplify-by-decoration"}, {"log", "--format=%(trailers)"}, {"blame", "README"}, {"log", "--format=%G?"}, {"log", "--format=nothing"},
		{"diff", "--word-diff"}, {"status", "--porcelain=v2"}, {"commit", "--fixup=HEAD"}, {"push", "--mirror"},
		{"pull", "--rebase"}, {"rev-parse", "--no-such"}, {"config", "--edit"}, {"config", "--remove-section", "core"}, {"config", "--show-origin", "core.bare"},
		{"cat-file", "--batch-check", "--batch-all-objects"}, {"cat-file", "--batch-command"}, {"cat-file", "--textconv", "HEAD:README"},
		{"for-each-ref", "--stdin"}, {"for-each-ref", "--perl"}, {"for-each-ref", "--ignore-case"}, {"symbolic-ref", "--no-recurse", "HEAD"},
		{"reset", "--keep"}, {"submodule", "deinit", "x"}, {"submodule", "summary"}, {"sparse-checkout", "set", "src"}, {"ls-files", "-o", "--directory"}, {"update-ref", "--stdin"}, {"init", "--object-format=sha256", "x"}, {"rev-list", "--objects", "HEAD"}, {"status", "--ignored"}, {"diff-tree", "--stdin"}, {"update-index", "--add", "README"}, {"tag", "-s", "x"}, {"branch", "--edit-description"}, {"merge-base", "--fork-point", "main"}, {"archive", "--remote=x", "HEAD"},
		{"add", "-p"}, {"init", "--ref-format=reftable", "x"},
	} {
		r := e.git("c", args...)
		if r.status == 0 || r.stderr == "" {
			t.Errorf("git %q: %d %q %q", args, r.status, r.stdout, r.stderr)
		}
	}
	if e.exists("c/x") {
		t.Error("a clone that failed left a folder")
	}
}

// TestCompare clones the project and compares the files and the answers
// with those of Git.
func TestCompare(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.newProject("src.git")
	e.real("", "clone", "-q", "--ref-format=files", "src.git", "real").ok()
	e.git("", "clone", "-q", "src.git", "mine").ok()
	e.same("mine", "real")
	e.real("mine", "fsck", "--full", "--strict").ok()
	if out := e.real("mine", "status", "--porcelain").ok(); out != "" {
		t.Errorf("Git finds changes after the clone: %q", out)
	}
	if out := e.git("real", "status", "--porcelain").ok(); out != "" {
		t.Errorf("the applet finds changes after the clone of Git: %q", out)
	}
	e.write("mine/src/main.c", "int main(void)\n{\n\treturn 1;\n}\n")
	e.write("real/src/main.c", "int main(void)\n{\n\treturn 1;\n}\n")
	for _, d := range []string{"mine", "real"} {
		e.write(d+"/new/a b", "x")
		e.write(d+"/new/c", "x")
		e.write(d+"/x.o", "ignored")
		e.write(d+"/build/x", "ignored")
		e.write(d+"/caf\u00e9", "x")
		if err := os.Remove(e.path(d, "NEWS")); err != nil {
			t.Fatal(err)
		}
	}
	for _, args := range [][]string{
		{"rev-parse", "HEAD"}, {"rev-parse", "--short", "HEAD"}, {"rev-parse", "HEAD~1", "v2.0", "v2.0^{commit}", "v2.0^{}", "HEAD^{tree}", "origin/dev", "@{u}"},
		{"rev-parse", "HEAD:src/main.c"}, {"rev-parse", "--abbrev-ref", "HEAD"}, {"rev-parse", "--abbrev-ref", "@{u}"}, {"rev-parse", "--symbolic-full-name", "HEAD"},
		{"rev-parse", "--git-dir"}, {"rev-parse", "--show-prefix"}, {"rev-parse", "--is-inside-work-tree", "--is-bare-repository", "--is-shallow-repository"},
		{"rev-parse", "--verify", "HEAD"}, {"rev-parse", "--verify", "-q", "nothing"}, {"rev-parse", "v1.0..v2.0"}, {"rev-parse", "--verify", "-q", "--end-of-options", "--short"},
		{"log"}, {"log", "--oneline"}, {"log", "-1"}, {"log", "-n", "2", "--oneline"}, {"log", "--oneline", "--all"}, {"log", "--oneline", "v1.0..HEAD"},
		{"log", "--oneline", "--", "NEWS"}, {"log", "--oneline", "HEAD", "--", "src"}, {"log", "--oneline", "empty"}, {"log", "--reverse", "--format=%h"},
		{"log", "--format=%H%n%h%n%T%n%t%n%P%n%p%n%an%n%ae%n%ad%n%aI%n%ai%n%at%n%aD%n%as%n%cn%n%ce%n%cd%n%cI%n%ct%n%s%n%b%n%B%n%%%x41%d%D"},
		{"log", "--pretty=format:%h %s"}, {"log", "--pretty=tformat:%h %s", "-2"}, {"log", "--pretty=short"}, {"log", "--pretty=fuller"}, {"log", "--pretty=full"},
		{"log", "-1", "--date=short", "--format=%cd"}, {"log", "-1", "--date=iso", "--format=%cd"}, {"log", "-1", "--date=format:%Y%m%d", "--format=%cd"}, {"log", "-1", "--date=raw", "--format=%cd"}, {"log", "-1", "--date=rfc"},
		{"-c", "log.showsignature=false", "log", "-1", "--format=%H:%ct"}, {"log", "--skip=1", "--max-count=1", "--format=%s"},
		{"log", "--no-decorate", "-n1", "--format=format:%H %ct %D", "--end-of-options", "v2.0", "--"},
		{"rev-list", "HEAD"}, {"rev-list", "--count", "HEAD"}, {"rev-list", "--count", "v1.0..HEAD"}, {"rev-list", "--max-count=1", "HEAD"}, {"rev-list", "HEAD", "^v2.0"},
		{"show"}, {"show", "v2.0"}, {"show", "HEAD:src/main.c"}, {"show", "v1.0", "--stat"}, {"show", "-s", "--format=%ci"}, {"show", "--name-only", "HEAD"}, {"show", "HEAD:src"}, {"show", "--oneline", "HEAD~1"},
		{"diff"}, {"diff", "--stat"}, {"diff", "--name-only"}, {"diff", "--name-status"}, {"diff", "--quiet"}, {"diff", "--exit-code", "--name-only"}, {"diff", "HEAD"}, {"diff", "--cached"}, {"diff", "HEAD~2"},
		{"diff", "v1.0", "v2.0"}, {"diff", "v1.0..v2.0"}, {"diff", "main...origin/dev"}, {"diff", "--numstat", "v1.0", "origin/dev"}, {"diff", "--shortstat", "v1.0"}, {"diff", "-U0", "v1.0", "HEAD", "--", "src"}, {"diff", "--", "src/main.c"}, {"diff", "src"},
		{"status", "--porcelain"}, {"status", "-s"}, {"status", "--short", "--branch"}, {"status", "--porcelain", "-z"}, {"status", "--porcelain", "-uall"}, {"status", "--porcelain", "-uno"}, {"status", "--porcelain", "src"},
		{"branch"}, {"branch", "-a"}, {"branch", "-r"}, {"branch", "-v"}, {"branch", "--show-current"}, {"branch", "--list", "m*"},
		{"tag"}, {"tag", "-l", "v2*"}, {"tag", "--points-at", "HEAD~1"},
		{"ls-files"}, {"ls-files", "-s"}, {"ls-files", "-z"}, {"ls-files", "src"}, {"ls-files", "*.c"}, {"ls-files", "-m"}, {"ls-files", "-d"}, {"ls-files", "-o", "--exclude-standard"}, {"ls-files", "--error-unmatch", "README"},
		{"config", "--get", "remote.origin.url"}, {"config", "remote.origin.fetch"}, {"config", "--get", "no.such"}, {"config", "--bool", "core.bare"}, {"config", "--get", "branch.main.merge"},
		{"remote"}, {"remote", "-v"}, {"remote", "get-url", "origin"}, {"ls-remote"}, {"ls-remote", "--tags", "origin"}, {"ls-remote", "--heads", "../src.git"}, {"ls-remote", "../src.git", "v2.0"}, {"ls-remote", "../src.git", "HEAD"},
		{"clean", "-nd"}, {"clean", "-ndx"},
	} {
		// the two folders have the same content, and the answers of Git
		// come from its own clone
		if args[0] == "ls-files" && runtime.GOOS == "windows" && args[len(args)-1] == "*.c" {
			continue
		}
		want, got := e.real("real", args...), e.git("mine", args...)
		if want.status != got.status || want.stdout != got.stdout {
			t.Errorf("git %q:\n got %d %q\nwant %d %q\n(%q)", args, got.status, got.stdout, want.status, want.stdout, got.stderr)
		}
	}
	for _, args := range [][]string{{"ls-files"}, {"status", "-s"}, {"rev-parse", "--show-prefix"}, {"rev-parse", "--show-cdup"}, {"diff", "--name-only"}, {"log", "--oneline", "--", "main.c"}, {"show", "HEAD:./main.c"}, {"ls-files", "../README"}, {"status", "--porcelain", "."}} {
		want, got := e.real("real/src", args...), e.git("mine/src", args...)
		if want.status != got.status || want.stdout != got.stdout {
			t.Errorf("in src, git %q:\n got %d %q\nwant %d %q\n(%q)", args, got.status, got.stdout, want.status, want.stdout, got.stderr)
		}
	}
}
