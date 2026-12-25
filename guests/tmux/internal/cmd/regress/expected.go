package main

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// The results that expected.tsv can give for a script.
const (
	// wantPass is for a script that the port must pass.
	wantPass = "pass"
	// wantTodo is for a script that the port does not pass yet.
	wantTodo = "todo"
	// wantNever is for a script that the port will not pass, for the reason
	// in the note. It names a decision.
	wantNever = "never"
)

// expectation is a row of expected.tsv.
type expectation struct {
	script string
	want   string
	note   string
}

// readExpected reads the table of the expected results, by script.
func readExpected(name string) (map[string]expectation, error) {
	b, err := os.ReadFile(name)
	if err != nil {
		return nil, fmt.Errorf("reading the expected results: %w", err)
	}
	return parseExpected(name, string(b))
}

// parseExpected reads the text of expected.tsv. name is for the messages.
func parseExpected(name, text string) (map[string]expectation, error) {
	lines := strings.Split(strings.TrimSuffix(text, "\n"), "\n")
	if lines[0] != "script\twant\tnote" {
		return nil, fmt.Errorf("%s: unexpected header %q", name, lines[0])
	}
	out := make(map[string]expectation, len(lines))
	prev := ""
	for i, line := range lines[1:] {
		f := strings.Split(line, "\t")
		if len(f) != 3 {
			return nil, fmt.Errorf("%s:%d: expected 3 columns, got: %d", name, i+2, len(f))
		}
		e := expectation{script: f[0], want: f[1], note: f[2]}
		switch e.want {
		case wantPass, wantTodo:
		case wantNever:
			if e.note == "" {
				return nil, fmt.Errorf("%s:%d: %s is never, and its note gives no reason", name, i+2, e.script)
			}
		default:
			return nil, fmt.Errorf("%s:%d: %q is not pass, todo or never", name, i+2, e.want)
		}
		if e.script <= prev {
			return nil, fmt.Errorf("%s:%d: %s is not in order, or is there twice", name, i+2, e.script)
		}
		prev = e.script
		out[e.script] = e
	}
	return out, nil
}

// listScripts returns the names of the scripts in dir, without ".sh".
func listScripts(dir string) ([]string, error) {
	files, err := filepath.Glob(filepath.Join(dir, "*.sh"))
	if err != nil {
		return nil, fmt.Errorf("listing the scripts: %w", err)
	}
	if len(files) == 0 {
		return nil, fmt.Errorf("%s holds no script. Run test/oracle/build.sh", dir)
	}
	names := make([]string, 0, len(files))
	for _, f := range files {
		names = append(names, strings.TrimSuffix(filepath.Base(f), ".sh"))
	}
	slices.Sort(names)
	return names, nil
}

// compareLists returns a problem for each script with no row, and for each
// row with no script. Upstream adds and removes scripts, and each one must
// get a row.
func compareLists(scripts []string, want map[string]expectation) []string {
	var problems []string
	for _, s := range scripts {
		if _, ok := want[s]; !ok {
			problems = append(problems, fmt.Sprintf("%s has no row in expected.tsv", s))
		}
	}
	for s := range want {
		if _, ok := slices.BinarySearch(scripts, s); !ok {
			problems = append(problems, fmt.Sprintf("%s has a row in expected.tsv, and upstream has no such script", s))
		}
	}
	slices.Sort(problems)
	return problems
}

// judge returns a problem for each result that is not expected. A script that
// passes and is marked todo is a problem too, so that the table never lags
// behind the port. For the reference, every script must pass.
func judge(results []result, want map[string]expectation, reference bool) []string {
	var problems []string
	for _, r := range results {
		passed := r.verdict == verdictPass
		switch {
		case reference:
			if !passed {
				problems = append(problems, fmt.Sprintf("%s: C tmux gives %s", r.script, r.verdict))
			}
		case want[r.script].want == wantPass && !passed:
			problems = append(problems, fmt.Sprintf("%s: %s, and it must pass", r.script, r.verdict))
		case want[r.script].want == wantTodo && passed:
			problems = append(problems, fmt.Sprintf("%s passes. Change its row in expected.tsv to pass", r.script))
		}
	}
	return problems
}
