//go:build !tinygo && !js && !wasip1

package git

import (
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
)

// TestTagList compares the forms of tag that list.
func TestTagList(t *testing.T) {
	t.Parallel()
	realGit(t)
	e := newEnv(t)
	e.plumbingRepo()
	for _, form := range some([][]string{
		nil, {"-l"}, {"-l", "v*"}, {"--list", "V*"}, {"-l", "v1*", "o*"}, {"-l", "nothing"},
		{"-n"}, {"-n1"}, {"-n2", "-l", "v*"}, {"-n99"}, {"-n0"}, {"-n3", "v2.0"},
		{"--sort=-refname"}, {"--sort=v:refname"}, {"--sort=-version:refname", "-l", "v*"}, {"--sort=creatordate"}, {"--sort=nope"},
		{"--format=%(refname:short) %(objecttype) %(*objectname)"}, {"--format=%(nope)"}, {"-n2", "--format=x"},
		{"--merged"}, {"--merged=v1.0"}, {"--merged", "v2.0"}, {"--no-merged"}, {"--no-merged", "v1.0"},
		{"--contains"}, {"--contains", "v1.0"}, {"--contains=HEAD"}, {"--no-contains", "v2.0"}, {"--contains=nope"},
		{"--points-at"}, {"--points-at", "v2.0"}, {"--points-at=v1.0", "-n"}, {"--points-at=nope"},
		{"--merged", "v2.0", "v1*"}, {"--contains", "v1.0", "--sort=-v:refname", "-n1", "v*"},
	}, 5) {
		e.alike("c", append([]string{"tag"}, form...)...)
	}
	e.real("c", "config", "tag.sort", "-refname").ok()
	e.alike("c", "tag")
	e.alike("c", "tag", "--sort=refname")
	e.real("c", "config", "--add", "tag.sort", "objecttype").ok()
	e.alike("c", "tag")
}

// TestBranchList compares the forms of branch that list.
func TestBranchList(t *testing.T) {
	t.Parallel()
	realGit(t)
	e := newEnv(t)
	e.plumbingRepo()
	// Git complains about a link to a branch that is not there
	e.real("c", "symbolic-ref", "-d", "refs/heads/dangling").ok()
	forms := [][]string{
		nil, {"-a"}, {"-r"}, {"-v"}, {"-vv"}, {"-v", "-v"}, {"-avv"}, {"-a", "-vv"}, {"-rv"}, {"--list", "m*"}, {"-l", "w*", "b*"}, {"-r", "-l", "origin/*"}, {"--list", "nothing"},
		{"--sort=-refname"}, {"--sort=committerdate"}, {"-a", "--sort=-committerdate"}, {"--sort=nope"},
		{"--format=%(refname:short)"}, {"-a", "--format=%(HEAD) %(refname) %(upstream:track)"}, {"-r", "--format=%(refname:lstrip=3)"}, {"--format=%(nope)"},
		{"--merged"}, {"--merged", "v1.0"}, {"--no-merged"}, {"--no-merged", "main"}, {"-a", "--merged=HEAD"}, {"-r", "--merged", "v2.0"},
		{"--contains"}, {"--contains", "HEAD"}, {"-a", "--contains", "v1.0"}, {"-r", "--contains=v2.0"}, {"--no-contains", "v2.0"}, {"--contains=nope"},
		{"--points-at", "HEAD"}, {"--points-at=main", "-a"}, {"--show-current"}, {"--no-color"}, {"-r", "--no-color", "-v"},
	}
	for _, form := range some(forms, 5) {
		e.alike("c", append([]string{"branch"}, form...)...)
	}
	e.real("c", "config", "branch.sort", "-committerdate").ok()
	e.alike("c", "branch", "-a")
	e.alike("c", "branch", "--sort=refname")
	e.real("c", "config", "--unset", "branch.sort").ok()
	e.real("c", "checkout", "-q", "--detach").ok()
	for _, form := range some(forms, 7) {
		e.alike("c", append([]string{"branch"}, form...)...)
	}
}

// TestVersionSuffix compares the order of versions with the setting
// versionsort.suffix.
func TestVersionSuffix(t *testing.T) {
	t.Parallel()
	realGit(t)
	for seed := range runsOf(t, 20, 1) {
		t.Run(fmt.Sprint(seed), func(t *testing.T) {
			t.Parallel()
			e := newEnv(t)
			rnd := rand.New(rand.NewPCG(uint64(seed), 301))
			s := e.newStore("r.git")
			c := s.commit(s.files(map[string]string{"a": "a"}), "First")
			s.ref("refs/heads/main", c)
			parts := []string{"-rc", "-pre", "-beta", "rc", "", "-", "1", "2", "10", ".1", ".0", "-rc1", "-rcfoo", "r", "c"}
			var names []string
			for range 25 {
				name := "v1"
				for range 1 + rnd.IntN(4) {
					name += parts[rnd.IntN(len(parts))]
				}
				if !slices.Contains(names, name) && !strings.Contains(name, "..") {
					names = append(names, name)
					s.ref("refs/tags/"+name, c)
				}
			}
			var args []string
			for range 1 + rnd.IntN(4) {
				args = append(args, "-c", "versionsort.suffix="+[]string{"-rc", "-pre", "-beta", "rc", "-", "", "-r", ".", "1"}[rnd.IntN(9)])
			}
			// a suffix can put three names in a circle, so that their order is
			// the one of the way to sort. So this compares two at a time.
			for range 12 {
				a, b := names[rnd.IntN(len(names))], names[rnd.IntN(len(names))]
				e.alike("r.git", append(slices.Clone(args), "tag", "--sort=v:refname", "-l", a, b)...)
			}
		})
	}
}

// TestReleaseSuffix compares the order of the names of real releases.
func TestReleaseSuffix(t *testing.T) {
	t.Parallel()
	realGit(t)
	e := newEnv(t)
	s := e.newStore("r.git")
	c := s.commit(s.files(map[string]string{"a": "a"}), "First")
	s.ref("refs/heads/main", c)
	for _, name := range strings.Fields("v1.0 v1.0-rc1 v1.0-rc2 v1.0-rc10 v1.0-beta1 v1.0-alpha v1.0.1 v1.0.1-rc1 v1.1 v1.10 v1.10-rc1 v1.10-beta.2 v1.10-beta.11 v1.9 v2.0.0+incompatible v2.0.0") {
		s.ref("refs/tags/"+name, c)
	}
	e.real("r.git", "config", "versionsort.suffix", "-alpha").ok()
	e.real("r.git", "config", "--add", "versionsort.suffix", "-beta").ok()
	e.real("r.git", "config", "--add", "versionsort.suffix", "-rc").ok()
	e.alike("r.git", "tag", "--sort=v:refname")
	e.alike("r.git", "tag", "--sort=-v:refname", "v1*")
	e.alike("r.git", "for-each-ref", "--sort=version:refname", "refs/tags")
	e.alike("r.git", "-c", "versionsort.suffix=-", "tag", "--sort=-version:refname")
}

// TestMergeBase compares merge-base on random histories.
func TestMergeBase(t *testing.T) {
	t.Parallel()
	realGit(t)
	for seed := range runsOf(t, 15, 1) {
		t.Run(fmt.Sprint(seed), func(t *testing.T) {
			t.Parallel()
			e := newEnv(t)
			rnd := rand.New(rand.NewPCG(uint64(seed), 302))
			s := e.newStore("r.git")
			tree := s.files(map[string]string{"a": "a"})
			commits := []string{s.commit(tree, "First"), s.commit(tree, "Other root")}
			for i := range 25 {
				s.clock += 60 * int64(rnd.IntN(5)-1)
				var parents []string
				for range 1 + rnd.IntN(2) + rnd.IntN(2) {
					if p := commits[max(0, len(commits)-1-rnd.IntN(8))]; !slices.Contains(parents, p) {
						parents = append(parents, p)
					}
				}
				commits = append(commits, s.commit(tree, fmt.Sprint(i), parents...))
			}
			s.ref("refs/heads/main", commits[len(commits)-1])
			s.tag("v1", commits[9], "One")
			one := func() string { return commits[rnd.IntN(len(commits))] }
			for range 10 {
				a, b, c := one(), one(), one()
				got := strings.Fields(e.git("r.git", "merge-base", "--all", a, b).stdout)
				want := strings.Fields(e.real("r.git", "merge-base", "--all", a, b).stdout)
				// Git gives commits of the same second in the order of its
				// walk
				slices.Sort(got)
				slices.Sort(want)
				if !slices.Equal(got, want) {
					t.Errorf("merge-base --all %s %s: %q, want %q", a, b, got, want)
				}
				if len(want) < 2 {
					e.alike("r.git", "merge-base", a, b)
				}
				e.alike("r.git", "merge-base", "--is-ancestor", a, b)
				got = strings.Fields(e.git("r.git", "merge-base", "-a", a, b, c).stdout)
				want = strings.Fields(e.real("r.git", "merge-base", "-a", a, b, c).stdout)
				slices.Sort(got)
				slices.Sort(want)
				if !slices.Equal(got, want) {
					t.Errorf("merge-base --all %s %s %s: %q, want %q", a, b, c, got, want)
				}
			}
			e.alike("r.git", "merge-base", "v1", "main")
			e.alike("r.git", "merge-base", "--is-ancestor", "v1", "main")
			e.alike("r.git", "merge-base", "--is-ancestor", "main", "v1")
			e.alike("r.git", "merge-base", "main")
			e.alike("r.git", "merge-base", "main", "nope")
			e.alike("r.git", "merge-base", "--is-ancestor", "nope", "main")
			e.alike("r.git", "merge-base", "--is-ancestor", "main", "main^{tree}")
		})
	}
}
