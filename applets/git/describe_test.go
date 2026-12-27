//go:build !tinygo && !js && !wasip1

package git

import (
	"fmt"
	"math/rand/v2"
	"os"
	"runtime"
	"strings"
	"testing"
)

// agree runs describe with args in the folder dir with the applet and with
// Git, and compares the outputs and the statuses.
func (e *env) agree(dir string, args ...string) {
	e.t.Helper()
	e.agreeOn(dir, func(s string) string { return s }, args...)
}

// agreeOn is agree on the part of the output that part returns.
func (e *env) agreeOn(dir string, part func(string) string, args ...string) {
	e.t.Helper()
	args = append([]string{"describe"}, args...)
	got, want := e.git(dir, args...), e.real(dir, args...)
	got.stdout, want.stdout = part(got.stdout), part(want.stdout)
	if got.status != want.status || got.stdout != want.stdout {
		e.t.Errorf("git %q in %s: %d %q %q, want %d %q %q", args, dir, got.status, got.stdout, got.stderr, want.status, want.stdout, want.stderr)
	}
	if (got.status == 0) != (got.stderr == "") {
		e.t.Errorf("git %q: status %d with %q", args, got.status, got.stderr)
	}
}

// describeForms are the options that each repository of a test gets.
var describeForms = [][]string{
	nil, {"--tags"}, {"--always"}, {"--tags", "--always"}, {"--long"}, {"--tags", "--long"}, {"--abbrev=0"}, {"--tags", "--abbrev=0"},
	{"--abbrev=2"}, {"--abbrev=12", "--tags"}, {"--abbrev=40"}, {"--abbrev"}, {"--exact-match"}, {"--exact-match", "--tags"}, {"--exact-match", "--always"},
	{"--always", "--abbrev=0"}, {"--always", "--abbrev=10"}, {"--always", "--long"}, {"--long", "--abbrev=0"}, {"--abbrev=x"},
	{"--match", "v1*"}, {"--tags", "--match", "v1*"}, {"--tags", "--match=v*", "--exclude=*rc*"}, {"--tags", "--match", "v1*", "--match", "r/*"},
	{"--tags", "--exclude", "v*"}, {"--match", "none"}, {"--match", "none", "--always"}, {"--tags", "--match=v[!1]*"}, {"--tags", "--match=v?.0"}, {"--tags", "--match", "a,b*"},
	{"--dirty"}, {"--dirty=.mod", "--tags"}, {"--dirty", "--always"}, {"--dirty", "--tags", "--abbrev=0"}, {"--dirty", "--tags", "--long"}, {"--dirty="}, {"--dirty", "HEAD"},
	{"--tags", "HEAD~1"}, {"--tags", "HEAD^{tree}"}, {"--tags", "nothing"},
}

// TestDescribe compares describe on tags of each kind.
func TestDescribe(t *testing.T) {
	t.Parallel()
	realGit(t)
	e := newEnv(t)
	s := e.newStore("src.git")
	tree := func(n int) string { return s.files(map[string]string{"a": fmt.Sprintln(n), ".gitignore": "*.o\n"}) }
	first := s.commit(tree(1), "One")
	s.ref("refs/heads/none", first)
	second := s.commit(tree(2), "Two", first)
	s.ref("refs/heads/main", second)
	e.real("", "clone", "-q", "--ref-format=files", "src.git", "none").ok()
	for _, form := range describeForms {
		e.agree("none", form...)
	}

	s.ref("refs/tags/v1.0", first)
	e.real("", "clone", "-q", "--ref-format=files", "src.git", "light").ok()
	for _, form := range describeForms {
		e.agree("light", form...)
	}
	e.git("light", "describe").fails(128, "Try --tags")

	// several tags on one commit: two without a message, two of one date, a
	// newer one, and a tag of a tag
	third := s.commit(tree(3), "Three", second)
	s.ref("refs/tags/a,b", third)
	s.ref("refs/tags/v1.1", third)
	s.ref("refs/tags/aa", third)
	fourth := s.commit(tree(4), "Four", third)
	s.ref("refs/tags/v2.0rc", fourth)
	s.tag("v1.9", fourth, "Old")
	s.tag("v1.8", fourth, "Old")
	fifth := s.commit(tree(5), "Five", fourth)
	s.tag("v2.0", fifth, "First")
	s.clock += 60
	s.tag("v1.5", fifth, "Later")
	s.ref("refs/tags/r/x", fifth)
	outer := s.object("tag", fmt.Sprintf("object %s\ntype tag\ntag outer\ntagger Bob <bob@example.com> %d +0200\n\nOuter\n", s.tag("inner", third, "Inner"), s.clock+60))
	s.ref("refs/tags/outer", outer)
	// a tag of a file, which describes no commit
	s.ref("refs/tags/blob", s.object("blob", "x"))
	sixth := s.commit(tree(6), "Six", fifth)
	s.ref("refs/heads/main", sixth)
	e.real("", "clone", "-q", "--ref-format=files", "src.git", "all").ok()
	for i, at := range []string{third, fourth, fifth, sixth} {
		e.real("all", "checkout", "-q", "--detach", at).ok()
		for j, form := range describeForms {
			// a run of Git takes 0.2 seconds on a Mac, so each commit gets
			// a part of the forms there
			if runtime.GOOS != "linux" && i != j%4 {
				continue
			}
			e.agree("all", form...)
		}
	}
	e.agree("src.git", "--tags")
	for _, rev := range []string{"v2.0", "v1.0", "outer", "origin/none", "HEAD~2"} {
		e.agree("all", "--tags", rev)
		e.agree("all", rev)
	}
	// an older Git writes an empty line here
	e.git("all", "describe", "--tags", "blob").fails(128, "not a commit")

	// the states of the work tree
	dirty := [][]string{{"--dirty"}, {"--dirty=+", "--tags"}, {"--dirty", "--always", "--match=none"}}
	for _, change := range []func(){
		func() { e.write("all/new", "x") },
		func() { e.write("all/x.o", "x") },
		func() { e.write("all/a", "changed\n") },
		func() { e.real("all", "add", "a").ok() },
		func() { e.real("all", "reset", "-q", "--hard").ok(); _ = os.Remove(e.path("all", "a")) },
		func() { e.real("all", "reset", "-q", "--hard").ok(); e.write("all/a", e.read("all/a")) },
	} {
		change()
		for _, form := range dirty {
			e.agree("all", form...)
		}
	}
	e.git("src.git", "describe", "--dirty").fails(128, "work tree")
}

// TestDescribeShallow compares describe in clones without their whole history.
func TestDescribeShallow(t *testing.T) {
	t.Parallel()
	realGit(t)
	e := newEnv(t)
	s := e.newStore("src.git")
	tree := s.files(map[string]string{"a": "a"})
	last := ""
	for i := range 6 {
		if last == "" {
			last = s.commit(tree, "First")
		} else {
			last = s.commit(tree, "Next", last)
		}
		if i == 2 {
			s.tag("v1", last, "One")
		}
	}
	s.ref("refs/heads/main", last)
	for _, depth := range []string{"1", "2", "3", "4", "5"} {
		dir := "d" + depth
		e.git("", "clone", "-q", "--depth", depth, "file://"+e.path("src.git"), dir).ok()
		e.agree(dir)
		e.agree(dir, "--always")
		e.git(dir, "fetch", "-q", "--tags", "--depth", depth).ok()
		for _, form := range [][]string{nil, {"--always"}, {"--abbrev=0"}, {"v1"}} {
			e.agree(dir, form...)
		}
	}
}

// TestDescribeMany compares describe on more tags than it looks at.
func TestDescribeMany(t *testing.T) {
	t.Parallel()
	realGit(t)
	counts := []int{9, 10, 11, 14}
	if runtime.GOOS != "linux" {
		counts = []int{9, 11}
	}
	for _, longestFirst := range []bool{false, true} {
		for _, branches := range counts {
			e := newEnv(t)
			s := e.newStore("r.git")
			tree := s.files(map[string]string{"a": "a"})
			root := s.commit(tree, "Root")
			var tips []string
			for b := range branches {
				length, c := b+1, root
				if longestFirst {
					length = branches - b
				}
				for i := range length {
					c = s.commit(tree, fmt.Sprint(b, i), c)
				}
				s.tag(fmt.Sprintf("v%d", b), c, "Tag")
				tips = append(tips, c)
			}
			all := s.commit(tree, "All", tips...)
			s.ref("refs/heads/main", s.commit(tree, "End", all))
			e.agree("r.git")
			pair := s.commit(tree, "Pair", tips[0], tips[1])
			for _, tip := range tips[2:] {
				pair = s.commit(tree, "Pair", pair, tip)
			}
			s.ref("refs/heads/main", pair)
			e.agree("r.git")
		}
	}
}

// TestDescribeModule compares --dirty with a submodule in each state.
func TestDescribeModule(t *testing.T) {
	t.Parallel()
	realGit(t)
	e := newEnv(t)
	sub := e.newStore("sub.git")
	one := sub.commit(sub.files(map[string]string{"s": "one"}), "One")
	two := sub.commit(sub.files(map[string]string{"s": "two"}), "Two", one)
	sub.ref("refs/heads/main", two)
	s := e.newStore("src.git")
	s.ref("refs/heads/main", s.commit(s.tree(entry{"100644", ".gitmodules", s.object("blob", "[submodule \"m\"]\n\tpath = m\n\turl = ../sub.git\n")}, entry{"160000", "m", one}), "Top"))
	e.real("", "clone", "-q", "--ref-format=files", "--recurse-submodules", "src.git", "c").ok()
	for _, change := range []func(){
		func() {},
		func() { e.write("c/m/new", "x") },
		func() { e.write("c/m/s", "changed") },
		func() { e.real("c/m", "checkout", "-q", "-f", two).ok() },
	} {
		change()
		e.agree("c", "--always", "--dirty")
	}
}

// TestDescribeRandom compares describe on random histories with merges.
// HAIL_DESCRIBE_RUNS sets how many.
func TestDescribeRandom(t *testing.T) {
	t.Parallel()
	realGit(t)
	runs := 12
	if runtime.GOOS != "linux" {
		runs = 2
	}
	if v := os.Getenv("HAIL_DESCRIBE_RUNS"); v != "" {
		if _, err := fmt.Sscan(v, &runs); err != nil {
			t.Fatal(err)
		}
	}
	for seed := range runs {
		t.Run(fmt.Sprint(seed), func(t *testing.T) {
			e := newEnv(t)
			rnd := rand.New(rand.NewPCG(uint64(seed), 124))
			s := e.newStore("r.git")
			tree := s.files(map[string]string{"a": "a"})
			commits := []string{s.commit(tree, "First")}
			// one in four histories has many commits of one time, and one in
			// four has clocks that go back. A walk by time then counts some
			// commits wrong, and so does Git, so only the tag counts there.
			kind := rnd.IntN(4)
			part := func(s string) string { return s }
			if kind < 2 {
				part = func(s string) string {
					tag, _, _ := strings.Cut(s, "-")
					return tag
				}
			}
			tagged := 1 + rnd.IntN(12)
			// half of the histories have long branches side by side
			tips := make([]string, 2+rnd.IntN(14))
			for i := range tips {
				tips[i] = commits[0]
			}
			wide := rnd.IntN(2) == 0
			for i := range 20 + rnd.IntN(60) {
				switch kind {
				case 0:
					s.clock -= 60 * int64(rnd.IntN(2))
				case 1:
					s.clock += 60 * int64(rnd.IntN(12)-5)
				}
				var parents []string
				tip := rnd.IntN(len(tips))
				for range 1 + max(0, rnd.IntN(5)-2) {
					p := commits[max(0, len(commits)-1-rnd.IntN(8))]
					if wide {
						p = tips[tip]
						if len(parents) > 0 {
							p = tips[rnd.IntN(len(tips))]
						}
					}
					if !strings.Contains(strings.Join(parents, " "), p) {
						parents = append(parents, p)
					}
				}
				c := s.commit(tree, fmt.Sprint(i), parents...)
				commits = append(commits, c)
				tips[tip] = c
				if rnd.IntN(tagged) == 0 {
					if rnd.IntN(3) == 0 {
						s.ref(fmt.Sprintf("refs/tags/l%d", i), c)
					} else {
						s.tag(fmt.Sprintf("v%d", i), c, "Tag")
					}
				}
			}
			for i, c := range commits[max(0, len(commits)-12):] {
				s.ref(fmt.Sprintf("refs/heads/b%d", i), c)
				s.ref("refs/heads/main", c)
				e.agreeOn("r.git", part, c)
				e.agreeOn("r.git", part, "--tags", c)
			}
			e.agreeOn("r.git", part, "--tags", "--match", "*1*")
			if t.Failed() {
				t.Logf("the kind of the clock is %d, with %d tags in %d commits", kind, tagged, len(commits))
			}
		})
	}
}
