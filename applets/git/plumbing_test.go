//go:build !tinygo && !js && !wasip1

package git

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
)

// alike runs a command in the folder dir with the applet and with Git, and
// compares the outputs and the statuses.
func (e *env) alike(dir string, args ...string) {
	e.t.Helper()
	got, want := e.git(dir, args...), e.real(dir, args...)
	if got.status != want.status || got.stdout != want.stdout {
		e.t.Errorf("git %q in %s, input %q:\n got %d %q %q\nwant %d %q %q", args, dir, e.input, got.status, got.stdout, got.stderr, want.status, want.stdout, want.stderr)
	}
}

// some returns the forms to run here. A run of Git takes long on another
// system than Linux, so a test takes one in n there.
func some[T any](forms []T, n int) []T {
	if runtime.GOOS == "linux" {
		return forms
	}
	var out []T
	for i := 0; i < len(forms); i += n {
		out = append(out, forms[i])
	}
	return out
}

// plumbingRepo makes a repository with objects of each type, and a clone of
// it with branches that follow others.
func (e *env) plumbingRepo() *project {
	e.t.Helper()
	p := e.newProject("src.git")
	s := p.store
	s.ref("refs/tags/outer", s.object("tag", fmt.Sprintf("object %s\ntype tag\ntag outer\ntagger Bob <bob@example.com> %d +0200\n\nOuter\n", p.tag, s.clock+60)))
	s.ref("refs/tags/blob", s.object("blob", "no newline"))
	s.ref("refs/tags/tree", s.files(map[string]string{"x": "x"}))
	// messages of odd forms
	tree := s.files(map[string]string{"a": "a"})
	for i, msg := range []string{
		"", "\n\n", "x", "Two\nlines\n", "\n\nLate \n  start\t\n\n\n body \n\nmore\n\n", "S\n\nb\n-----BEGIN PGP SIGNATURE-----\n\nabc\n-----END PGP SIGNATURE-----\n",
		"it's 50% \"new\" $x!\n", "caf\u00e9\n",
	} {
		s.ref(fmt.Sprintf("refs/odd/c%d", i), s.object("commit", fmt.Sprintf("tree %s\nauthor A B <a@b> 1600000000 -0330\ncommitter C <c@d> %d +0000\n\n%s", tree, 1600000000+i, msg)))
		s.ref(fmt.Sprintf("refs/odd/t%d", i), s.object("tag", fmt.Sprintf("object %s\ntype commit\ntag t%d\ntagger C <c@d> %d +0530\n\n%s", p.first, i, 1600000000-i, msg)))
	}
	s.ref("refs/odd/old", s.object("tag", fmt.Sprintf("object %s\ntype commit\ntag old\n\nNo tagger\n", p.first)))
	s.ref("refs/odd/sig", s.object("commit", fmt.Sprintf("tree %s\nauthor A <a@b> 1600000000 +0000\ncommitter <c@d> 1600000000 -0000\ngpgsig -----BEGIN PGP SIGNATURE-----\n \n abc\n -----END PGP SIGNATURE-----\n\nSigned\n", tree)))
	e.real("", "clone", "-q", "--ref-format=files", "src.git", "c").ok()
	for _, args := range [][]string{
		{"checkout", "-q", "-b", "work", "--track", "origin/dev"},
		{"commit", "-q", "--allow-empty", "-m", "Work"},
		{"branch", "-q", "--track", "gone", "origin/topic/a"},
		{"config", "branch.gone.merge", "refs/heads/gone"},
		{"branch", "-q", "--track", "behind", "origin/main"},
		{"branch", "-q", "-f", "behind", "v1.0"},
		{"branch", "-q", "--track", "local", "main"},
		{"branch", "-q", "v1.0"},
		{"update-ref", "refs/heads/heads/main", "HEAD"},
		{"symbolic-ref", "refs/heads/dangling", "refs/heads/nothing"},
	} {
		e.real("c", args...).ok()
	}
	return p
}

// TestCatFile compares cat-file on each type of an object.
func TestCatFile(t *testing.T) {
	t.Parallel()
	realGit(t)
	e := newEnv(t)
	p := e.plumbingRepo()
	revs := []string{
		"HEAD", "v2.0", "outer", "blob", "tree", "HEAD^{tree}", "v2.0^{tree}", "v2.0^{}", "outer^{tag}", "outer^{commit}", "v2.0^{object}", "HEAD^{blob}", "v2.0^{nope}",
		"HEAD:README", "v2.0:src/main.c", "HEAD:src", "HEAD:src/", "HEAD:README/", "HEAD:", "HEAD^{tree}:src/main.c", "tree:x", "HEAD:nope", "nope:x", "nope",
		":README", ":0:README", ":nope", "HEAD:empty", "v1.0:empty", "HEAD:data.bin", "HEAD:doc", p.first, p.first[:9], strings.Repeat("12", 20), "HEAD~1", "refs/odd/c1", "blob:x",
	}
	for i, rev := range revs {
		for j, option := range []string{"-t", "-s", "-e", "-p", "blob", "tree", "commit", "tag"} {
			if runtime.GOOS != "linux" && (i+3*j)%16 != 0 {
				continue
			}
			e.alike("c", "cat-file", option, rev)
		}
	}
	for _, args := range [][]string{{"-p", "HEAD:./main.c"}, {"-t", "HEAD:main.c"}, {"-p", ":./main.c"}} {
		e.alike("c/src", append([]string{"cat-file"}, args...)...)
	}
	e.alike("c", "cat-file", "--end-of-options", "blob", "HEAD:README")
	e.alike("src.git", "cat-file", "blob", "HEAD:README")
	for _, args := range [][]string{{}, {"blob"}, {"HEAD"}, {"-t"}, {"-t", "HEAD", "HEAD"}, {"-t", "-s", "HEAD"}, {"--batch", "HEAD"}, {"--batch", "-p"}, {"--nothing"}} {
		if r := e.git("c", append([]string{"cat-file"}, args...)...); r.status != statusUsage || r.stdout != "" {
			t.Errorf("cat-file %q: %d %q", args, r.status, r.stdout)
		}
	}
	e.alike("c", "cat-file", "blah", "HEAD")
	e.git("", "cat-file", "-t", "HEAD").fails(128, "not a git repository")

	e.input = strings.Join(revs, "\n") + "\n\nHEAD v2.0\nHEAD\tx  y \n HEAD\nHEAD\r\nv1.0"
	for _, args := range [][]string{
		{"--batch"}, {"--batch-check"}, {"--batch", "--buffer"}, {"--batch-check=%(objecttype) %(objectname)|%(rest)|%%%n%x"}, {"--batch=%(rest) %(objectsize)"}, {"--batch-check="}, {"--batch="},
	} {
		e.alike("c", append([]string{"cat-file"}, args...)...)
	}

	// two objects whose names start with the same digits
	seen := map[string]string{}
	for i := range 100000 {
		data := fmt.Sprint(i)
		sum := sha1.Sum([]byte(fmt.Sprintf("blob %d\x00%s", len(data), data)))
		start := hex.EncodeToString(sum[:2])
		if other, ok := seen[start]; ok {
			s := &store{e: e, dir: "c/.git"}
			s.object("blob", data)
			s.object("blob", other)
			e.input = start + "\n"
			e.alike("c", "cat-file", "--batch-check")
			e.alike("c", "cat-file", "-t", start)
			e.alike("c", "rev-parse", "-q", "--verify", start)
			break
		}
		seen[start] = data
	}

	e.input = "HEAD\n"
	for _, format := range []string{"%(nope)", "%(objectname", "%()"} {
		e.alike("c", "cat-file", "--batch-check="+format)
	}
	e.git("c", "cat-file", "--batch-check=%(deltabase)").fails(128, "%(deltabase)")
}

// TestCatFileModule compares the answers for the commit of a submodule, which
// the repository does not have.
func TestCatFileModule(t *testing.T) {
	t.Parallel()
	realGit(t)
	e := newEnv(t)
	s := e.newStore("r.git")
	s.ref("refs/heads/main", s.commit(s.tree(entry{"100644", "a", s.object("blob", "a")}, entry{"160000", "m", strings.Repeat("12", 20)}), "Top"))
	e.alike("r.git", "cat-file", "-p", "HEAD^{tree}")
	e.alike("r.git", "cat-file", "-e", "HEAD:m")
	// an older Git writes "HEAD:m missing"
	lost := strings.Repeat("12", 20)
	e.input = "HEAD:m\n" + lost + "\n"
	if got, want := e.git("r.git", "cat-file", "--batch-check").ok(), lost+" submodule\n"+lost+" missing\n"; got != want {
		t.Errorf("the answers are %q, want %q", got, want)
	}
}

// refForms are the options of for-each-ref that each repository gets.
var refForms = [][]string{
	nil, {"refs/heads"}, {"refs/heads/"}, {"refs/head"}, {"refs/tags/v*"}, {"refs/*"}, {"refs/heads/*", "refs/tags"}, {"HEAD"}, {"refs/**/main"}, {"**/main"}, {"refs/**"}, {"**"}, {"*"},
	{"refs/*/*/HEAD"}, {"refs/heads/m?in"}, {"refs/heads/[lm]*"}, {"refs/heads/m**n"}, {"refs/heads/main"}, {"refs"}, {"refs/"}, {"/refs"}, {""},
	{"--exclude=refs/heads"}, {"--exclude=refs/odd", "--exclude", "refs/tags/v*", "refs/odd", "refs/tags"},
	{"--count=3"}, {"--count", "0"}, {"--count=100"}, {"--count=x"}, {"--count=-1"},
	{"--points-at=HEAD"}, {"--points-at", "v2.0"}, {"--points-at=v2.0^{}"}, {"--points-at=v1.0", "--points-at=v2.0"}, {"--points-at=blob"}, {"--points-at=nope"},
	{"--merged"}, {"--merged=origin/main"}, {"--merged", "v2.0", "refs/heads"}, {"--no-merged"}, {"--no-merged", "origin/main"}, {"--merged=HEAD", "--no-merged=v2.0"}, {"--merged=HEAD", "--merged=origin/main"},
	{"--merged=nope"}, {"--contains=nope"}, {"--contains=v1.0^{tree}"},
	{"--contains"}, {"--contains=v2.0"}, {"--contains", "HEAD", "refs/heads"}, {"--no-contains=v2.0"}, {"--contains=v1.0", "--no-contains=v2.0"}, {"--contains=HEAD", "--contains=origin/main"},
	{"--sort=-refname"}, {"--sort=objecttype", "--sort=-refname"}, {"--sort=nope"}, {"--sort="}, {"--shell", "--format=%(refname) %(subject) %(HEAD) %(color:red)x"},
	{"--format=%% %41|%0a|%zz %09|", "refs/heads"}, {"--format=%", "refs/heads/main"}, {"--format=", "refs/heads"}, {"--format=%(nope)"}, {"--format=%(refname:nope)"},
	{"--format=%(HEAD:x)"}, {"--format=%(objectname:short=x)"}, {"--format=%(objectname:short=0)"}, {"--format=%(refname:lstrip=x)"}, {"--format=%(committerdate:nope)"}, {"--format=%()"}, {"--format"},
}

// refFields are the fields that a test writes and sorts by.
var refFields = []string{
	"refname", "refname:short", "refname:lstrip=2", "refname:lstrip=-1", "refname:strip=1", "refname:rstrip=1", "refname:rstrip=-1", "refname:lstrip=9", "refname:lstrip=-9", "refname:rstrip=0", "refname:",
	"objectname", "objectname:short", "objectname:short=10", "objectname:short=1", "objecttype", "objectsize", "*objectname", "*objectname:short", "*objecttype", "*objectsize", "*refname", "*subject", "*authordate", "*committerdate:unix", "*body", "*tree",
	"HEAD", "symref", "symref:short", "upstream", "upstream:short", "upstream:lstrip=2", "upstream:track", "upstream:track,nobracket", "upstream:trackshort", "upstream:remotename", "upstream:remoteref",
	"subject", "body", "contents", "contents:subject", "contents:body", "contents:signature", "contents:size",
	"author", "authorname", "authoremail", "authoremail:trim", "authoremail:localpart", "authordate", "committer", "committername", "committeremail", "committerdate", "tagger", "taggername", "taggeremail", "taggerdate", "creator", "creatordate",
	"creatordate:short", "creatordate:iso", "creatordate:iso8601", "creatordate:unix", "creatordate:raw", "creatordate:rfc2822", "creatordate:format:%Y-%m-%d %H", "creatordate:local", "creatordate:iso-local", "creatordate:short-local", "creatordate:format-local:%H",
	"tree", "tree:short", "parent", "parent:short", "numparent", "object", "type", "tag",
}

// TestForEachRef compares for-each-ref on references of each kind.
func TestForEachRef(t *testing.T) {
	t.Parallel()
	realGit(t)
	e := newEnv(t)
	e.plumbingRepo()
	for _, form := range some(refForms, 9) {
		e.alike("c", append([]string{"for-each-ref"}, form...)...)
	}
	for i, f := range some(refFields, 17) {
		e.alike("c", "for-each-ref", "--format=[%(refname)] {%("+f+")}")
		sorted := f
		if i%2 == 1 && !strings.Contains(f, "date:") {
			// Git gives equal dates with a form another order than the one
			// of the names when the order is reversed
			sorted = "-" + f
		}
		e.alike("c", "for-each-ref", "--sort="+sorted, "--format=%(refname)")
	}
	// all fields at once, on another repository and without a branch
	all := "--format=%(" + strings.Join(refFields, ")|%(") + ")"
	e.alike("src.git", "for-each-ref", all)
	e.real("c", "checkout", "-q", "--detach").ok()
	e.alike("c", "for-each-ref", all)
	e.real("c", "pack-refs", "--all").ok()
	e.real("c", "gc", "-q").ok()
	e.alike("c", "for-each-ref", all)
	e.alike("c", "for-each-ref", "--merged=v2.0")

	e.real("", "init", "-q", "--ref-format=files", "empty").ok()
	for _, form := range [][]string{nil, {"--merged"}, {"--contains"}} {
		e.alike("empty", append([]string{"for-each-ref"}, form...)...)
	}
	e.real("", "clone", "-q", "--ref-format=files", "--no-local", "--depth=1", "src.git", "shallow").ok()
	for _, form := range [][]string{{"--merged"}, {"--contains"}, {"--format=%(refname) %(parent) %(numparent)"}} {
		e.alike("shallow", append([]string{"for-each-ref"}, form...)...)
	}
	e.git("", "for-each-ref").fails(128, "not a git repository")
	e.git("c", "for-each-ref", "--format=%(refname").fails(128, "has no ')'")
	for _, f := range []string{"if", "align:20", "worktreepath", "raw", "authordate:relative"} {
		e.git("c", "for-each-ref", "--format=%("+f+")").fails(128, "git of hail has no")
	}
	// a reference to an object that is not there
	e.write("empty/.git/refs/heads/lost", strings.Repeat("12", 20)+"\n")
	e.alike("empty", "for-each-ref", "--format=%(refname) %(objectname)")
	e.alike("empty", "for-each-ref")
	e.alike("empty", "for-each-ref", "--merged=refs/heads/lost")
}

// runsOf returns how many random repositories a test makes. The variable
// HAIL_DESCRIBE_RUNS sets another number.
func runsOf(t *testing.T, linux, other int) int {
	t.Helper()
	runs := linux
	if runtime.GOOS != "linux" {
		runs = other
	}
	if v := os.Getenv("HAIL_DESCRIBE_RUNS"); v != "" {
		if _, err := fmt.Sscan(v, &runs); err != nil {
			t.Fatal(err)
		}
	}
	return runs
}

// TestForEachRefRandom compares for-each-ref and cat-file on random
// histories with merges, with names of versions.
func TestForEachRefRandom(t *testing.T) {
	t.Parallel()
	realGit(t)
	for seed := range runsOf(t, 12, 1) {
		t.Run(fmt.Sprint(seed), func(t *testing.T) {
			e := newEnv(t)
			rnd := rand.New(rand.NewPCG(uint64(seed), 300))
			s := e.newStore("r.git")
			tree := s.files(map[string]string{"a": "a"})
			commits := []string{s.commit(tree, "First")}
			names := []string{"refs/heads/main"}
			number := func() string {
				return []string{"0", "1", "2", "9", "10", "11", "01", "001", "00", "010", "09", "100", "a", "rc1", "-rc2", ""}[rnd.IntN(16)]
			}
			for i := range 15 + rnd.IntN(40) {
				// some clocks go back
				s.clock += 60 * int64(rnd.IntN(6)-2)
				var parents []string
				for range 1 + max(0, rnd.IntN(5)-2) {
					if p := commits[max(0, len(commits)-1-rnd.IntN(8))]; !slices.Contains(parents, p) {
						parents = append(parents, p)
					}
				}
				c := s.commit(tree, fmt.Sprintf("Commit %d\nmore\n\nbody", i), parents...)
				commits = append(commits, c)
				name := fmt.Sprintf("v%s.%s%s", number(), number(), number())
				if strings.HasSuffix(name, ".") || strings.Contains(name, "..") {
					continue
				}
				switch full := "refs/tags/" + name; rnd.IntN(4) {
				case 0:
					s.tag(name, c, "Tag "+name)
					names = append(names, full)
				case 1:
					s.ref(full, c)
					names = append(names, full)
				case 2:
					// the short name can be the one of a tag too
					s.ref("refs/heads/"+name, c)
					names = append(names, "refs/heads/"+name)
				}
			}
			s.ref("refs/heads/main", commits[len(commits)-1])
			any := func(list []string) string { return list[rnd.IntN(len(list))] }
			for range len(some(make([]int, 4), 4)) {
				for _, args := range [][]string{
					{"--merged=" + any(commits), "--format=%(refname)"},
					{"--no-merged=" + any(commits), "--contains=" + any(commits)},
					{"--contains=" + any(names), "--sort=-creatordate"},
					{"--no-contains=" + any(commits), "--contains=" + any(commits), "--contains=" + any(commits)},
					{"--points-at=" + any(commits)},
					{"--sort=" + any([]string{"", "-"}) + any([]string{"v:refname", "version:refname:short", "committerdate", "*objectname", "subject", "taggerdate", "objectsize", "version:subject"}), "--format=%(refname:short)"},
				} {
					e.alike("r.git", append([]string{"for-each-ref"}, args...)...)
				}
			}
			e.input = ""
			for range 30 {
				e.input += any(append(slices.Clone(names), commits...)) + any([]string{"", "^{tree}", "^{}", ":a", "~1", "^{commit}", ":b"}) + "\n"
			}
			e.alike("r.git", "cat-file", "--batch-check")
			e.alike("r.git", "cat-file", "--batch")
		})
	}
}

// TestSymbolicRef compares symbolic-ref, which reads and changes a
// repository.
func TestSymbolicRef(t *testing.T) {
	t.Parallel()
	realGit(t)
	e := newEnv(t)
	e.newProject("src.git")
	for _, dir := range []string{"mine", "real"} {
		e.real("", "clone", "-q", "--ref-format=files", "src.git", dir).ok()
		e.real(dir, "branch", "other").ok()
		e.real(dir, "tag", "both").ok()
		e.real(dir, "branch", "both").ok()
		e.real(dir, "pack-refs", "--all").ok()
	}
	n := 0
	run := func(args ...string) {
		t.Helper()
		n++
		got, want := e.git("mine", args...), e.real("real", args...)
		if got.status != want.status || got.stdout != want.stdout {
			t.Errorf("run %d, git %q:\n got %d %q %q\nwant %d %q %q", n, args, got.status, got.stdout, got.stderr, want.status, want.stdout, want.stderr)
		}
	}
	for _, args := range [][]string{
		{"HEAD"}, {"--short", "HEAD"}, {"-q", "HEAD"}, {"--", "HEAD"}, {"refs/remotes/origin/HEAD"}, {"--short", "refs/remotes/origin/HEAD"},
		{"refs/heads/main"}, {"-q", "refs/heads/main"}, {"nope"}, {"-q", "nope"}, {}, {"a", "b", "c"}, {"-d"}, {"-d", "a", "b"},
		{"HEAD", "refs/heads/other"}, {"HEAD"}, {"HEAD", "other"}, {"HEAD", "HEAD"}, {"HEAD", "refs/heads/bad..name"}, {"HEAD", "refs/heads/new"}, {"HEAD"}, {"--short", "HEAD"},
		{"-m", "why", "HEAD", "refs/heads/both"}, {"--short", "HEAD"}, {"-m", "", "HEAD", "refs/heads/main"}, {"HEAD"},
		{"FOO_HEAD", "refs/heads/main"}, {"FOO_HEAD"}, {"-d", "FOO_HEAD"}, {"FOO_HEAD"}, {"-d", "HEAD"}, {"-d", "refs/heads/main"}, {"-d", "nope"}, {"-q", "-d", "nope"},
		{"refs/heads/x", "refs/heads/main"}, {"refs/heads/y", "refs/heads/x"}, {"refs/heads/y"}, {"--short", "refs/heads/y"}, {"--delete", "refs/heads/x"}, {"refs/heads/y"},
		{"x y", "refs/heads/main"}, {"../x", "refs/heads/main"}, {"config", "refs/heads/main"}, {"refs/heads/main/sub", "refs/heads/other"}, {"refs/heads", "refs/heads/other"},
		{"-d", "refs/remotes/origin/HEAD"}, {"refs/remotes/origin/HEAD"}, {"refs/remotes/origin/HEAD", "refs/remotes/origin/main"},
	} {
		run(append([]string{"symbolic-ref"}, args...)...)
		if args := []string{"for-each-ref", "--format=%(refname) %(symref) %(HEAD)"}; runtime.GOOS == "linux" {
			run(args...)
		}
	}
	if mine, real := e.read("mine/.git/HEAD"), e.read("real/.git/HEAD"); mine != real {
		t.Errorf("HEAD is %q, want %q", mine, real)
	}
	run("rev-parse", "--abbrev-ref", "HEAD")
	run("branch", "--show-current")
	for _, dir := range []string{"mine", "real"} {
		e.real(dir, "checkout", "-q", "--detach").ok()
	}
	for _, args := range [][]string{{"HEAD"}, {"-q", "HEAD"}, {"--short", "HEAD"}, {"--short", "-q", "HEAD"}, {"HEAD", "refs/heads/main"}, {"HEAD"}} {
		run(append([]string{"symbolic-ref"}, args...)...)
	}
	run("symbolic-ref", "-d", "refs/heads/y")
	e.real("mine", "fsck").ok()
	// go-git writes no other name outside of refs/
	e.git("mine", "symbolic-ref", "FOO", "refs/heads/main").fails(1, "bad name")
	e.git("", "symbolic-ref", "HEAD").fails(128, "not a git repository")
}

// TestGoBuild builds a module with go, where the applet is the only git on
// PATH, and reads the version that go wrote into the binary. go asks for it
// with cat-file and for-each-ref.
func TestGoBuild(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("go of Windows does not start a link with the name git")
	}
	tool, err := exec.LookPath("go")
	if err != nil {
		t.Skip("no go on PATH")
	}
	cache, err := exec.Command(tool, "env", "GOCACHE").Output()
	if err != nil {
		t.Skipf("go env: %v", err)
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	e := newEnv(t)
	s := e.newStore("src.git")
	files := map[string]string{"go.mod": "module example.com/m\n\ngo 1.24\n", "main.go": "package main\n\nfunc main() {}\n"}
	s.ref("refs/heads/main", s.commit(s.files(files), "One"))
	e.git("", "clone", "-q", "src.git", "m").ok()
	if err := os.Mkdir(e.path("bin"), 0o777); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(self, e.path("bin", "git")); err != nil {
		t.Skipf("no link: %v", err)
	}
	build := func() string {
		t.Helper()
		// go keeps the version of a commit in GOPATH, so each build gets a
		// new one
		gopath := t.TempDir()
		run := func(args ...string) string {
			t.Helper()
			ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
			defer cancel()
			cmd := exec.CommandContext(ctx, tool, args...)
			cmd.Dir = e.path("m")
			cmd.Env = append(slices.Clone(e.vars), "PATH="+e.path("bin"), "GOPATH="+gopath, "GOCACHE="+strings.TrimSpace(string(cache)), "GOFLAGS=-modcacherw -p=2",
				"GOENV=off", "GOPROXY=off", "GOTOOLCHAIN=local", "GOTELEMETRY=off", "CGO_ENABLED=0", "GOWORK=off")
			out, err := cmd.CombinedOutput()
			if err != nil {
				t.Fatalf("go %q: %v, %s", args, err, out)
			}
			return string(out)
		}
		run("build", "-o", e.path("m.bin"), ".")
		_, line, _ := strings.Cut(run("version", "-m", e.path("m.bin")), "\tmod\texample.com/m\t")
		version, _, _ := strings.Cut(line, "\n")
		return strings.TrimSpace(version)
	}
	if got := build(); !strings.HasPrefix(got, "v0.0.0-") {
		t.Errorf("without a tag, the version is %q", got)
	}
	e.git("m", "tag", "-m", "x", "v1.2.3").ok()
	if got := build(); got != "v1.2.3" {
		t.Errorf("at the tag, the version is %q", got)
	}
	e.write("m/new", "x")
	e.git("m", "add", "new").ok()
	e.git("m", "commit", "-q", "-m", "Two").ok()
	if got := build(); !strings.HasPrefix(got, "v1.2.4-0.") || strings.Contains(got, "dirty") {
		t.Errorf("after the tag, the version is %q", got)
	}
}

// TestGoModDownload downloads modules with go out of repositories, where the
// applet is the only git on PATH, and compares the checksums with those that
// the git of the system gives.
func TestGoModDownload(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("go of Windows does not start a link with the name git")
	}
	reference := realGit(t)
	tool, err := exec.LookPath("go")
	if err != nil {
		t.Skip("no go on PATH")
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	e := newEnv(t)
	s := e.newStore("lib.git")
	files := map[string]string{
		".gitattributes": "*.txt export-ignore\nversion.go export-subst\n*.bat eol=crlf\n",
		"go.mod":         "module example.test/lib.git\n\ngo 1.20\n", "lib.go": "package lib\n", "notes.txt": "notes\n", "run.bat": "one\ntwo\n",
		"version.go":  "package lib\n\nconst Commit = \"$Format:%H$\"\n",
		"deep/go.mod": "module example.test/lib.git/deep\n\ngo 1.20\n", "deep/deep.go": "package deep\n", "deep/a/b/c.txt": "c\n",
		"LICENSE": "A license\n",
	}
	one := s.commit(s.files(files), "One")
	s.tag("v1.0.0", one, "One")
	s.ref("refs/tags/deep/v0.3.0", one)
	files["lib.go"] = "package lib\n\nconst Two = 2\n"
	two := s.commit(s.files(files), "Two", one)
	files["lib.go"] = "package lib\n\nconst Three = 3\n"
	three := s.commit(s.files(files), "Three", two)
	s.ref("refs/heads/main", three)
	s.ref("refs/heads/feature", two)
	files["go.mod"] = "module example.test/lib.git/v2\n\ngo 1.20\n"
	s.ref("refs/tags/v2.0.0", s.commit(s.files(files), "Next", three))
	old := e.newStore("old.git")
	c := old.commit(old.files(map[string]string{"old.go": "package old\n", "vendor/x/x.go": "package x\n"}), "Old")
	old.ref("refs/tags/v3.1.0", c)
	old.ref("refs/heads/main", c)

	sums := func(git string) string {
		t.Helper()
		dir := t.TempDir()
		if err := os.Mkdir(filepath.Join(dir, "bin"), 0o777); err != nil {
			t.Fatal(err)
		}
		link := filepath.Join(dir, "bin", "git")
		if git == self {
			if err := os.Symlink(git, link); err != nil {
				t.Skipf("no link: %v", err)
			}
		} else if err := os.WriteFile(link, []byte("#!/bin/sh\nexec '"+git+"' \"$@\"\n"), 0o755); err != nil {
			// Git of Apple looks for its other programs beside a link
			t.Fatal(err)
		}
		ctx, cancel := context.WithTimeout(t.Context(), 4*time.Minute)
		defer cancel()
		cmd := exec.CommandContext(ctx, tool, "mod", "download", "-json",
			"example.test/lib.git@v1.0.0", "example.test/lib.git@"+two[:12], "example.test/lib.git@feature", "example.test/lib.git@latest", "example.test/lib.git/v2@v2.0.0",
			"example.test/lib.git/deep@v0.3.0", "example.test/lib.git/deep@main", "example.test/old.git@v3.1.0+incompatible", "example.test/old.git@latest")
		cmd.Dir = dir
		cmd.Env = append(slices.Clone(e.vars), "PATH="+filepath.Join(dir, "bin"), "GOPATH="+filepath.Join(dir, "gopath"), "GOCACHE="+filepath.Join(dir, "cache"), "GOFLAGS=-modcacherw -p=2",
			"GOENV=off", "GOPROXY=direct", "GOSUMDB=off", "GOTOOLCHAIN=local", "GOTELEMETRY=off", "GOWORK=off", "GOVCS=*:git",
			"GIT_CONFIG_COUNT=1", "GIT_CONFIG_KEY_0=url."+filepath.ToSlash(e.path())+"/.insteadOf", "GIT_CONFIG_VALUE_0=https://example.test/")
		var stdout, stderr bytes.Buffer
		cmd.Stdout, cmd.Stderr = &stdout, &stderr
		if err := cmd.Run(); err != nil {
			t.Fatalf("go mod download with %s: %v\n%.3000s\n%.1000s", git, err, stdout.String(), stderr.String())
		}
		var out strings.Builder
		for d := json.NewDecoder(&stdout); d.More(); {
			var m struct{ Path, Version, Sum, GoModSum string }
			if err := d.Decode(&m); err != nil {
				t.Fatal(err)
			}
			fmt.Fprintf(&out, "%s %s %s %s\n", m.Path, m.Version, m.Sum, m.GoModSum)
		}
		return out.String()
	}
	got, want := sums(self), sums(reference)
	if got != want || strings.Count(got, "h1:") < 18 {
		t.Errorf("the checksums are\n%s\nwant\n%s", got, want)
	}
}

// TestCatFileAnswers checks that each answer of cat-file --batch arrives
// before the next question, because a script can wait for it.
func TestCatFileAnswers(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	p := e.newProject("src.git")
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	ask, stdin := io.Pipe()
	stdout, answer := io.Pipe()
	inv := e.invocation("src.git", answer, io.Discard, "cat-file", "--batch-check=%(objecttype)")
	inv.Stdin = ask
	done := make(chan int, 1)
	go func() {
		res := Git.Run(ctx, inv)
		_ = answer.Close()
		done <- res.Status
	}()
	stop := context.AfterFunc(ctx, func() { _ = answer.CloseWithError(ctx.Err()) })
	defer stop()
	in := bufio.NewReader(stdout)
	for _, q := range [][2]string{{p.first, "commit\n"}, {p.tag, "tag\n"}, {"nope", "nope missing\n"}} {
		if _, err := io.WriteString(stdin, q[0]+"\n"); err != nil {
			t.Fatal(err)
		}
		if got, err := in.ReadString('\n'); err != nil || got != q[1] {
			t.Fatalf("for %s the answer is %q, %v", q[0], got, err)
		}
	}
	_ = stdin.Close()
	if status := <-done; status != 0 {
		t.Errorf("the status is %d", status)
	}
}

// TestCatFilePacked compares the types, the sizes and the contents of the
// objects in a pack with those of Git: whole ones, deltas on deltas in both
// forms, and a pack that is damaged.
func TestCatFilePacked(t *testing.T) {
	t.Parallel()
	realGit(t)
	e := newEnv(t)
	s := e.newStore("r.git")
	rnd := rand.New(rand.NewPCG(1, 304))
	files := map[string]string{"empty": ""}
	var parent []string
	line := func() string { return fmt.Sprintf("%x\n", rnd.Uint64()) }
	big := strings.Repeat(line()+line(), 4000)
	for i := range 40 {
		big += line()
		files["big"] = big
		files[fmt.Sprintf("d%d/f", i%5)] = strings.Repeat(line(), rnd.IntN(40))
		parent = []string{s.commit(s.files(files), fmt.Sprint(i), parent...)}
	}
	s.ref("refs/heads/main", parent[0])
	s.tag("v1", parent[0], "One")
	names := strings.Join(strings.Fields(e.real("r.git", "cat-file", "--batch-all-objects", "--batch-check=%(objectname)").ok()), "\n")
	names += "\n" + strings.Repeat("0", 40) + "\nmain:big\nv1\nnope\n"
	ask := func() {
		t.Helper()
		e.input = names
		defer func() { e.input = "" }()
		e.alike("r.git", "cat-file", "--batch-check")
		e.alike("r.git", "cat-file", "--batch-check=%(objectsize) %(objecttype)")
		e.alike("r.git", "cat-file", "--batch")
	}
	ask()
	for _, offsets := range []string{"false", "true"} {
		e.real("r.git", "-c", "repack.useDeltaBaseOffset="+offsets, "repack", "-q", "-a", "-d", "-f", "--depth=20", "--window=20").ok()
		if v := e.real("r.git", "count-objects", "-v").ok(); !strings.Contains(v, "\npacks: 1\n") || !strings.HasPrefix(v, "count: 0\n") {
			t.Fatalf("the repository has no single pack: %q", v)
		}
		ask()
	}
	packs, err := filepath.Glob(e.path("r.git", "objects", "pack", "*.pack"))
	if err != nil || len(packs) != 1 {
		t.Fatalf("the packs are %q, %v", packs, err)
	}
	whole, err := os.ReadFile(packs[0])
	if err != nil {
		t.Fatal(err)
	}
	good := e.git("r.git", "rev-list", "--count", "HEAD").ok()
	if good != "40\n" {
		t.Fatalf("%q commits", good)
	}
	if err := os.Chmod(packs[0], 0o600); err != nil {
		t.Fatal(err)
	}
	for range 40 {
		bad := bytes.Clone(whole)
		if rnd.IntN(3) == 0 {
			bad = bad[:rnd.IntN(len(bad))]
		} else {
			for range 3 {
				bad[12+rnd.IntN(len(bad)-12)] ^= byte(1 + rnd.IntN(255))
			}
		}
		if err := os.WriteFile(packs[0], bad, 0o600); err != nil {
			t.Fatal(err)
		}
		// the answer is not Git's for each object, but no content is wrong:
		// the name of an object is the hash of what comes
		e.input = names
		e.git("r.git", "cat-file", "--batch-check")
		out := e.git("r.git", "cat-file", "--batch").stdout
		for out != "" {
			head, rest, ok := strings.Cut(out, "\n")
			var name, kind string
			var size int
			if n, _ := fmt.Sscanf(head, "%s %s %d", &name, &kind, &size); n != 3 {
				out = rest
				continue
			}
			if !ok || len(rest) < size+1 {
				break
			}
			if got := fmt.Sprintf("%x", sha1.Sum([]byte(fmt.Sprintf("%s %d\x00%s", kind, size, rest[:size])))); got != name {
				t.Errorf("the content of %s has the name %s", name, got)
			}
			out = rest[size+1:]
		}
		e.input = ""
	}
}
