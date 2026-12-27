//go:build !tinygo && !js && !wasip1

package git

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// index returns the kind, the object and the name of each tracked file.
func (e *env) index(dir string) string {
	e.t.Helper()
	return e.git(dir, "ls-files", "-s").ok()
}

// isPlain reports whether the file name is a plain file.
func (e *env) isPlain(name string) bool {
	e.t.Helper()
	fi, err := os.Lstat(e.path(filepath.FromSlash(name)))
	if err != nil {
		e.t.Fatal(err)
	}
	return fi.Mode().IsRegular()
}

// clean fails the test when the applet or Git finds a change in dir.
func (e *env) clean(dir string) {
	e.t.Helper()
	if got := e.git(dir, "status", "--porcelain").ok(); got != "" {
		e.t.Errorf("%s: status: %q", dir, got)
	}
	if got := e.git(dir, "diff").ok(); got != "" {
		e.t.Errorf("%s: diff: %q", dir, got)
	}
	if hasReal() {
		if got := e.real(dir, "status", "--porcelain").ok(); got != "" {
			e.t.Errorf("%s: Git finds changes: %q", dir, got)
		}
	}
}

// TestPlainLinks checks that with core.symlinks=false each link of a
// repository is a plain file that holds its target, as Git writes it.
func TestPlainLinks(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	s := e.newStore("src.git")
	files := map[string]string{"README": "a\n", "latest@": "src/main.c", "src/up@": "../README", "src/main.c": "int x;\n", "turn": "file\n"}
	first := s.commit(s.files(files), "One")
	s.ref("refs/tags/v1", first)
	files["latest@"] = "README"
	files["src/more@"] = "main.c"
	delete(files, "turn")
	files["turn@"] = "file\n"
	s.ref("refs/heads/main", s.commit(s.files(files), "Two", first))
	e.write(".gitconfig", "[core]\n\tsymlinks = false\n")

	e.git("", "clone", "-q", "src.git", "a").ok()
	if got := e.read("a/latest") + "|" + e.read("a/src/up"); got != "README|../README" || !e.isPlain("a/latest") || !e.isPlain("a/src/up") {
		t.Errorf("the links: %q", got)
	}
	if got := e.git("a", "config", "core.symlinks").ok(); got != "false\n" {
		t.Errorf("core.symlinks: %q", got)
	}
	if got := e.index("a"); strings.Count(got, "120000 ") != 4 {
		t.Errorf("the index: %q", got)
	}
	e.clean("a")
	dirs := []string{"a"}
	if hasReal() {
		e.real("", "clone", "-q", "--ref-format=files", "src.git", "b").ok()
		e.same("a", "b")
		e.clean("b")
		dirs = append(dirs, "b")
	}
	// the setting of the repository counts without the one of the user
	e.write(".gitconfig", "")
	e.clean("a")
	e.write(".gitconfig", "[core]\n\tsymlinks = false\n")
	for _, dir := range dirs {
		e.clean(dir)
		for _, rev := range []string{"v1", "main", "v1"} {
			e.git(dir, "checkout", "-q", rev).ok()
			e.clean(dir)
		}
		if got := e.read(dir + "/latest"); got != "src/main.c" {
			t.Errorf("%s: latest at v1: %q", dir, got)
		}
		e.git(dir, "checkout", "-q", "main").ok()

		// a changed link, a moved one, a new file, and one that is gone
		e.write(dir+"/latest", "src/up")
		if got := e.git(dir, "status", "--porcelain").ok(); got != " M latest\n" {
			t.Errorf("%s: status of a changed link: %q", dir, got)
		}
		if got := e.git(dir, "diff").ok(); !strings.Contains(got, " 120000\n") || !strings.Contains(got, "+src/up\n") {
			t.Errorf("%s: diff of a changed link: %q", dir, got)
		}
		e.git(dir, "checkout", "--", "latest").ok()
		if got := e.read(dir + "/latest"); got != "README" {
			t.Errorf("%s: latest after the restore: %q", dir, got)
		}
		e.clean(dir)
		e.write(dir+"/latest", "src/up")
		e.write(dir+"/new", "README")
		e.git(dir, "mv", "src/up", "up").ok()
		e.git(dir, "rm", "-q", "src/more").ok()
		e.git(dir, "add", "-A").ok()
		e.git(dir, "commit", "-qm", "Links").ok()
		e.clean(dir)
		got := e.index(dir)
		for _, want := range []string{"120000 ", "\tlatest\n", "\tup\n"} {
			if !strings.Contains(got, want) {
				t.Errorf("%s: the index %q lacks %q", dir, got, want)
			}
		}
		if n := strings.Count(got, "120000 "); n != 3 || !strings.Contains(got, "\tnew\n") {
			t.Errorf("%s: %d links in %q", dir, n, got)
		}
		e.git(dir, "reset", "-q", "--hard", "HEAD~1").ok()
		e.clean(dir)
	}
	if hasReal() {
		e.same("a", "b")
		// both make the same commit from the same changes
		for _, run := range []func(string, ...string) result{e.git, e.real} {
			e.write("a/latest", "src")
			run("a", "commit", "-qam", "Change").ok()
			e.set("LAST", e.git("a", "rev-parse", "HEAD^{tree}").ok())
			run("a", "reset", "-q", "--hard", "HEAD~1").ok()
		}
		if n := len(e.vars); e.vars[n-1] != e.vars[n-2] {
			t.Errorf("the trees differ: %q", e.vars[n-2:])
		}
	}
}

// TestLinksByDefault checks which links a clone makes without a setting, and
// that core.symlinks=true gives real links.
func TestLinksByDefault(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	if !e.canLink() {
		t.Skip("this user cannot make a link")
	}
	s := e.newStore("src.git")
	s.ref("refs/heads/main", s.commit(s.files(map[string]string{"README": "a\n", "d/up@": "../README"}), "One"))
	e.git("", "clone", "-q", "src.git", "a").ok()
	windows := runtime.GOOS == "windows"
	if e.isPlain("a/d/up") != windows {
		t.Errorf("plain file: %v", !windows)
	}
	if r := e.git("a", "config", "core.symlinks"); (r.stdout == "false\n") != windows {
		t.Errorf("core.symlinks: %q", r.stdout)
	}
	e.clean("a")
	if hasReal() {
		e.real("", "clone", "-q", "--ref-format=files", "src.git", "b").ok()
		e.same("a", "b")
		e.clean("b")
	}
	e.write(".gitconfig", "[core]\n\tsymlinks = true\n")
	e.git("", "clone", "-q", "src.git", "c").ok()
	if e.isPlain("c/d/up") {
		t.Error("core.symlinks=true gives a plain file")
	}
	e.clean("c")
	if hasReal() {
		e.real("", "clone", "-q", "--ref-format=files", "src.git", "d").ok()
		e.same("c", "d")
		e.clean("d")
	}
}

// TestPlainLinksStayInside checks that core.symlinks=false does not let a
// write go through a real link that somebody put into the work tree.
func TestPlainLinksStayInside(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	if !e.canLink() {
		t.Skip("this user cannot make a link")
	}
	s := e.newStore("src.git")
	first := s.commit(s.files(map[string]string{"a": "a\n", "l@": "x"}), "One")
	s.ref("refs/tags/v1", first)
	s.ref("refs/heads/main", s.commit(s.files(map[string]string{"a": "a\n", "d/f": "evil\n", "l@": "evil"}), "Two", first))
	e.write("out/f", "mine\n")
	e.write("victim", "mine\n")
	e.write(".gitconfig", "[core]\n\tsymlinks = false\n")
	e.git("", "clone", "-q", "-b", "v1", "src.git", "w").ok()
	if err := os.Symlink(e.path("out"), e.path("w", "d")); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(e.path("w", "l")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(e.path("victim"), e.path("w", "l")); err != nil {
		t.Fatal(err)
	}
	e.git("w", "checkout", "-qf", "main")
	e.git("w", "reset", "-q", "--hard", "origin/main")
	if e.read("out/f") != "mine\n" || e.read("victim") != "mine\n" {
		t.Errorf("a write left the work tree: %q %q", e.read("out/f"), e.read("victim"))
	}
}

// TestFileMode checks that a file that can run keeps this in a commit when
// core.filemode is false, as on Windows.
func TestFileMode(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	s := e.newStore("src.git")
	s.ref("refs/heads/main", s.commit(s.files(map[string]string{"move*": "a\n", "run*": "b\n", "text": "c\n"}), "One"))
	runs := []func(string, ...string) result{e.git}
	if hasReal() {
		runs = append(runs, e.real)
	}
	for i, run := range runs {
		dir := string(rune('a' + i))
		e.git("", "clone", "-q", "src.git", dir).ok()
		e.write(dir+"/.git/config", strings.Replace(e.read(dir+"/.git/config"), "filemode = true", "filemode = false", 1))
		modes := func() string {
			got := ""
			for line := range strings.Lines(e.index(dir)) {
				f := strings.Fields(line)
				got += f[0] + " " + f[3] + "\n"
			}
			return got
		}
		// flip gives each file the wrong bit, where the system has one
		flip := func(text string) {
			for name, mode := range map[string]os.FileMode{"run": 0o644, "text": 0o755, "new": 0o755} {
				e.write(dir+"/"+name, text)
				if err := os.Chmod(e.path(dir, name), mode); err != nil {
					t.Fatal(err)
				}
			}
		}
		flip("one\n")
		run(dir, "add", "-A").ok()
		run(dir, "mv", "move", "moved").ok()
		want := "100755 moved\n100644 new\n100755 run\n100644 text\n"
		if got := modes(); got != want {
			t.Errorf("%s: the modes after add -A: %q, want %q", dir, got, want)
		}
		run(dir, "commit", "-qm", "Two").ok()
		e.clean(dir)
		flip("two\n")
		run(dir, "add", "run", "text").ok()
		flip("three\n")
		run(dir, "commit", "-qam", "Three").ok()
		if got := modes(); got != want {
			t.Errorf("%s: the modes after commit -a: %q, want %q", dir, got, want)
		}
		e.clean(dir)
	}
}

// TestLineEnds checks that core.autocrlf counts also when it is not in the
// file of the repository, and that no command writes it there.
func TestLineEnds(t *testing.T) {
	t.Parallel()
	for _, value := range []string{"true", "input", "false"} {
		e := newEnv(t)
		s := e.newStore("src.git")
		s.ref("refs/heads/main", s.commit(s.files(map[string]string{"text": "a\nb\n", "data": "\x00\n", "l@": "text"}), "One"))
		e.write(".gitconfig", "[core]\n\tautocrlf = "+value+"\n")
		e.git("", "clone", "-q", "src.git", "a").ok()
		want := "a\nb\n"
		if value == "true" {
			want = "a\r\nb\r\n"
		}
		if got := e.read("a/text") + e.read("a/data"); got != want+"\x00\n" {
			t.Errorf("%s: the files: %q", value, got)
		}
		dirs := []string{"a"}
		if hasReal() {
			e.real("", "clone", "-q", "--ref-format=files", "src.git", "b").ok()
			e.same("a", "b")
			dirs = append(dirs, "b")
		}
		for _, dir := range dirs {
			e.clean(dir)
			// another time makes both read the file
			later := time.Now().Add(time.Hour)
			if err := os.Chtimes(e.path(dir, "text"), later, later); err != nil {
				t.Fatal(err)
			}
			e.clean(dir)
			e.write(dir+"/new", "x\r\ny\r\n")
			e.git(dir, "add", "new").ok()
			want := "x\ny\n"
			if value == "false" {
				want = "x\r\ny\r\n"
			}
			e.git(dir, "commit", "-qm", "New").ok()
			if got := e.git(dir, "show", "HEAD:new").ok(); got != want {
				t.Errorf("%s: %s: the object: %q, want %q", value, dir, got, want)
			}
			e.clean(dir)
			e.git(dir, "remote", "add", "other", "https://example.invalid/x").ok()
			if got := e.read(dir + "/.git/config"); strings.Contains(got, "autocrlf") {
				t.Errorf("%s: %s: the configuration: %q", value, dir, got)
			}
		}
	}
}

// TestModuleSettings checks that a new submodule takes core.autocrlf and
// core.symlinks from the user, and not from the file of the repository above
// it.
func TestModuleSettings(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	_, start := e.http(e.handler(false), false)
	e.nest(start)
	e.git("", "clone", "-q", start+"/top.git", "a").ok()
	e.write("a/.git/config", e.read("a/.git/config")+"[core]\n\tautocrlf = true\n\tsymlinks = false\n\tfilemode = false\n")
	e.git("a", "submodule", "update", "--init", "--recursive").ok()
	if got := e.read("a/mid/mid.txt"); got != "mid\n" {
		t.Errorf("mid.txt: %q", got)
	}
	e.clean("a/mid")
	e.clean("a/mid/lib/low")
	e.write(".gitconfig", "[core]\n\tautocrlf = true\n\tsymlinks = false\n")
	e.git("", "clone", "-q", "--recurse-submodules", start+"/top.git", "b").ok()
	if got := e.read("b/mid/mid.txt"); got != "mid\r\n" {
		t.Errorf("mid.txt with the setting of the user: %q", got)
	}
	e.clean("b/mid")
	e.clean("b/mid/lib/low")
}

// TestGitForWindows checks that the applet and Git for Windows find no
// change in a clone of the other one with the settings of the installer.
func TestGitForWindows(t *testing.T) {
	t.Parallel()
	if runtime.GOOS != "windows" || !hasReal() {
		t.Skip("only for Git for Windows")
	}
	e := newEnv(t)
	e.newProject("src.git")
	e.set("GIT_CONFIG_NOSYSTEM", "0")
	if got, want := e.git("", "config", "--system", "core.autocrlf").stdout, e.real("", "config", "--system", "core.autocrlf").stdout; got != want {
		t.Errorf("core.autocrlf: %q, want %q", got, want)
	}
	e.git("", "clone", "-q", "src.git", "a").ok()
	e.real("", "clone", "-q", "--ref-format=files", "src.git", "b").ok()
	e.same("a", "b")
	for _, dir := range []string{"a", "b"} {
		e.clean(dir)
		later := time.Now().Add(time.Hour)
		if err := os.Chtimes(e.path(dir, "README"), later, later); err != nil {
			t.Fatal(err)
		}
		e.clean(dir)
		e.git(dir, "checkout", "-q", "dev").ok()
		e.clean(dir)
	}
}
