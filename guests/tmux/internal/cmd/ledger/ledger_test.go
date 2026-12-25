package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// repo is a git repository of a test.
type repo struct {
	t   *testing.T
	dir string
}

// git runs git in the repository and returns its output.
func (r repo) git(args ...string) string {
	r.t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = r.dir
	cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_CONFIG_NOSYSTEM=1",
		"GIT_AUTHOR_NAME=test", "GIT_AUTHOR_EMAIL=test@example.com",
		"GIT_COMMITTER_NAME=test", "GIT_COMMITTER_EMAIL=test@example.com")
	out, err := cmd.CombinedOutput()
	if err != nil {
		r.t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, out)
	}
	return strings.TrimSpace(string(out))
}

// commit writes text to the file name and commits it.
func (r repo) commit(name, text string) string {
	r.t.Helper()
	p := filepath.Join(r.dir, name)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		r.t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
		r.t.Fatal(err)
	}
	r.git("add", ".")
	r.git("commit", "-q", "-m", "Change "+name)
	return r.git("rev-parse", "HEAD")
}

// TestNewCommitsFindsWhatAMergeDrops checks the reason of --remerge-diff
// (D101): a merge that keeps one side of a conflict drops the change of the
// other side, and the combined diff shows nothing.
func TestNewCommitsFindsWhatAMergeDrops(t *testing.T) {
	t.Parallel()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git on PATH")
	}
	r := repo{t: t, dir: t.TempDir()}
	r.git("init", "-q", "-b", "master")
	base := r.commit("a.c", "one\n")
	r.git("switch", "-q", "-c", "openbsd")
	theirs := r.commit("a.c", "theirs\n")
	r.git("switch", "-q", "master")
	ours := r.commit("a.c", "ours\n")
	r.git("merge", "-q", "-s", "ours", "-m", "Merge that drops a change", "openbsd")
	dropped := r.git("rev-parse", "HEAD")
	r.git("switch", "-q", "openbsd")
	readme := r.commit("README", "text\n")
	r.git("switch", "-q", "master")
	r.git("merge", "-q", "--no-ff", "-m", "Clean merge", "openbsd")
	clean := r.git("rev-parse", "HEAD")

	if out := r.git("show", "--format=", "--cc", dropped); out != "" {
		t.Errorf("expected an empty combined diff, got: %q", out)
	}
	commits, err := newCommits(r.dir, base, "master")
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}
	got := make(map[string]commit)
	order := make([]string, 0, len(commits))
	for _, c := range commits {
		got[c.hash] = c
		order = append(order, c.hash)
	}
	if len(commits) != 5 {
		t.Fatalf("expected 5 commits, got: %d", len(commits))
	}
	for _, p := range [][2]string{{theirs, dropped}, {ours, dropped}, {dropped, clean}, {readme, clean}} {
		if slices.Index(order, p[0]) > slices.Index(order, p[1]) {
			t.Errorf("commit %s comes after its child %s", p[0], p[1])
		}
	}
	rules := pathRules{{"*.c", rulePort}, {"README*", ruleNone}, {"*", ruleReview}}
	for hash, want := range map[string]string{
		theirs: pending, ours: pending, dropped: pending, readme: notApplicable, clean: notApplicable,
	} {
		if e := rules.entry(got[hash]); e.status != want {
			t.Errorf("%s: expected %s, got: %s (%s)", got[hash].subject, want, e.status, e.note)
		}
	}
}

// TestLookup checks the patterns of paths.tsv.
func TestLookup(t *testing.T) {
	t.Parallel()
	rules, err := readRules(filepath.Join("..", "..", "..", "docs", "upstream", "paths.tsv"))
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}
	for file, want := range map[string]rule{
		"window-copy.c":              rulePort,
		"cmd-parse.y":                rulePort,
		"tmux.h":                     rulePort,
		"tmux.1":                     rulePort,
		"osdep-linux.c":              rulePort,
		"osdep-haiku.c":              ruleNone,
		"compat/imsg-buffer.c":       rulePort,
		"compat/vis.c":               ruleReview,
		"regress/conf/a.conf":        rulePort,
		"regress/alerts.sh":          rulePort,
		"SYNCING.md":                 ruleNone,
		".github/workflows/lock.yml": ruleNone,
		"new-folder/file.c":          ruleReview,
	} {
		got, ok := rules.lookup(file)
		if !ok || got != want {
			t.Errorf("%s: expected rule %d, got: %d", file, want, got)
		}
	}
}
