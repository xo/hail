package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path"
	"slices"
	"strings"
)

// The statuses that the program writes. A person writes ported.
const (
	pending       = "pending"
	notApplicable = "not-applicable"
)

// upstream is a row of upstreams.tsv.
type upstream struct {
	checkout string
	base     string
}

// readUpstream reads the row of the repository repo from the file name.
func readUpstream(name, repo string) (upstream, error) {
	rows, err := readTSV(name, 8)
	if err != nil {
		return upstream{}, err
	}
	for _, r := range rows {
		if r[0] == repo {
			return upstream{checkout: r[2], base: r[6]}, nil
		}
	}
	return upstream{}, fmt.Errorf("%s has no row for %s", name, repo)
}

// readTSV reads the rows after the header of a file of tab-separated values
// with n columns.
func readTSV(name string, n int) ([][]string, error) {
	b, err := os.ReadFile(name)
	if err != nil {
		return nil, fmt.Errorf("reading %s: %w", name, err)
	}
	lines := strings.Split(strings.TrimSuffix(string(b), "\n"), "\n")
	rows := make([][]string, 0, len(lines))
	for i, line := range lines[1:] {
		cols := strings.Split(line, "\t")
		if len(cols) != n {
			return nil, fmt.Errorf("%s:%d: expected %d columns, got: %d", name, i+2, n, len(cols))
		}
		rows = append(rows, cols)
	}
	return rows, nil
}

// ledgerCommits returns the commits that the ledger text holds, and the last
// one, which is empty for a ledger with no line.
func ledgerCommits(text string) (known map[string]bool, last string) {
	known = make(map[string]bool)
	lines := strings.Split(strings.TrimSuffix(text, "\n"), "\n")
	for _, line := range lines[1:] {
		last, _, _ = strings.Cut(line, "\t")
		known[last] = true
	}
	return known, last
}

// commit is one commit of upstream.
type commit struct {
	hash    string
	date    string
	merge   bool
	subject string
	// files holds the paths that the commit changes. For a merge, these are
	// only the paths where the result differs from what git merges by itself.
	files []string
}

// newCommits returns the commits of the checkout dir that the commit to
// reaches and the commit from does not, each one after its parents.
//
// A merge can hold a change that no commit it merges has. The option
// --remerge-diff merges the parents again and compares the result, so it also
// finds a merge that drops a change of one side. The combined diff (--cc) does
// not show that (D101).
func newCommits(dir, from, to string) ([]commit, error) {
	cmd := exec.Command("git", "-C", dir, "log", "--reverse", "--topo-order", "--remerge-diff",
		"--name-only", "--no-renames", "--format=%x00%H%x09%cs%x09%P%x09%s", from+".."+to)
	out, err := cmd.Output()
	if err != nil {
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			return nil, fmt.Errorf("listing %s..%s in %s: %w: %s", from, to, dir, err, ee.Stderr)
		}
		return nil, fmt.Errorf("listing %s..%s in %s: %w", from, to, dir, err)
	}
	var commits []commit
	for _, rec := range strings.Split(string(out), "\x00") {
		if rec == "" {
			continue
		}
		head, files, _ := strings.Cut(rec, "\n")
		f := strings.SplitN(head, "\t", 4)
		if len(f) != 4 {
			return nil, fmt.Errorf("reading the output of git log: unexpected line %q", head)
		}
		commits = append(commits, commit{
			hash:    f[0],
			date:    f[1],
			merge:   strings.Contains(f[2], " "),
			subject: strings.ReplaceAll(f[3], "\t", " "),
			files:   strings.Fields(files),
		})
	}
	return commits, nil
}

// rule is what a change of a path means for the port, from the weakest to
// the strongest.
type rule int

const (
	ruleNone rule = iota
	ruleReview
	rulePort
)

// ruleNames holds the name of each rule in paths.tsv.
var ruleNames = map[string]rule{"not-applicable": ruleNone, "review": ruleReview, "port": rulePort}

// pathRule gives the rule of the paths that match pattern.
type pathRule struct {
	pattern string
	rule    rule
}

// pathRules is the table of paths.tsv. The first pattern that matches wins.
type pathRules []pathRule

// readRules reads the table of the rules from the file name.
func readRules(name string) (pathRules, error) {
	rows, err := readTSV(name, 4)
	if err != nil {
		return nil, err
	}
	rules := make(pathRules, 0, len(rows))
	for _, r := range rows {
		v, ok := ruleNames[r[1]]
		if !ok {
			return nil, fmt.Errorf("%s: the rule %q of %s is not port, review or not-applicable", name, r[1], r[0])
		}
		rules = append(rules, pathRule{pattern: r[0], rule: v})
	}
	return rules, nil
}

// lookup returns the rule of file. A pattern that ends in "/*" matches every
// path below the folder. Another pattern with a "/" is a pattern of the whole
// path. A pattern without a "/" matches a file in the root, except "*", which
// matches every path.
func (pr pathRules) lookup(file string) (rule, bool) {
	for _, r := range pr {
		if r.pattern == "*" {
			return r.rule, true
		}
		if dir, ok := strings.CutSuffix(r.pattern, "/*"); ok {
			if strings.HasPrefix(file, dir+"/") {
				return r.rule, true
			}
			continue
		}
		if ok, err := path.Match(r.pattern, file); err == nil && ok {
			return r.rule, true
		}
	}
	return ruleReview, false
}

// entry is the status and the note of a commit in the ledger.
type entry struct {
	status string
	note   string
}

// entry returns the first status of c. A commit takes the strongest rule of
// the paths that it changes.
func (pr pathRules) entry(c commit) entry {
	if len(c.files) == 0 {
		if c.merge {
			return entry{notApplicable, c.subject + ". Not applicable: a merge, whose changes are in the commits that it merges"}
		}
		return entry{notApplicable, c.subject + ". Not applicable: it changes no file"}
	}
	strongest := ruleNone
	for _, f := range c.files {
		r, _ := pr.lookup(f)
		strongest = max(strongest, r)
	}
	what := "It changes " + summarize(c.files)
	if c.merge {
		what = "A merge with changes of its own, in " + summarize(c.files)
	}
	if strongest == ruleNone {
		return entry{notApplicable, c.subject + ". " + what + ". Not applicable: no path that the port follows"}
	}
	return entry{pending, c.subject + ". " + what}
}

// summarize lists files for a note, with one entry for each folder.
func summarize(files []string) string {
	const limit = 8
	var names []string
	for _, f := range files {
		if dir, _, ok := strings.Cut(f, "/"); ok {
			f = dir + "/"
		}
		if !slices.Contains(names, f) {
			names = append(names, f)
		}
	}
	slices.Sort(names)
	if len(names) > limit {
		return fmt.Sprintf("%s and %d more", strings.Join(names[:limit], ", "), len(names)-limit)
	}
	return strings.Join(names, ", ")
}
