// Command ledger adds the new commits of C tmux to the ledger in
// guests/tmux/docs/upstream/tmux.tsv (D101).
//
//	git -C guests/tmux/upstream/tmux fetch
//	go run ./guests/tmux/internal/cmd/ledger
//
// Each commit gets a status from the paths that it changes, as
// guests/tmux/docs/upstream/paths.tsv says. A commit that changes a path with the rule
// port or review is pending until a person or an agent reads it. The program
// changes no line that the ledger has. Run it in the root of the repository.
package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

func main() {
	to := flag.String("to", "origin/master", "the upstream commit to add up to")
	dry := flag.Bool("n", false, "print the new lines, and do not write them")
	flag.Parse()
	// The tables and the checkout are below the folder of the port.
	err := os.Chdir(filepath.Join("guests", "tmux"))
	if err == nil {
		err = run(*to, *dry)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "ledger:", err)
		os.Exit(1)
	}
}

// run adds the commits up to the commit to, or prints them when dry is true.
func run(to string, dry bool) error {
	dir := filepath.Join("docs", "upstream")
	up, err := readUpstream(filepath.Join(dir, "upstreams.tsv"), "tmux")
	if err != nil {
		return err
	}
	rules, err := readRules(filepath.Join(dir, "paths.tsv"))
	if err != nil {
		return err
	}
	name := filepath.Join(dir, "tmux.tsv")
	old, err := os.ReadFile(name)
	if err != nil {
		return fmt.Errorf("reading the ledger: %w", err)
	}
	known, last := ledgerCommits(string(old))
	if last == "" {
		last = up.base
	}
	commits, err := newCommits(up.checkout, last, to)
	if err != nil {
		return err
	}
	var b strings.Builder
	count := make(map[string]int)
	for _, c := range commits {
		if known[c.hash] {
			return fmt.Errorf("commit %s is in the ledger and also after its last line", c.hash)
		}
		e := rules.entry(c)
		count[e.status]++
		fmt.Fprintf(&b, "%s\t%s\t%s\t\t%s\n", c.hash, c.date, e.status, e.note)
	}
	if dry {
		fmt.Print(b.String())
	} else if len(commits) > 0 {
		if err := os.WriteFile(name, append(old, b.String()...), 0o644); err != nil {
			return fmt.Errorf("writing the ledger: %w", err)
		}
	}
	fmt.Fprintf(os.Stderr, "%d new commits: %d pending, %d not applicable\n",
		len(commits), count[pending], count[notApplicable])
	return nil
}
