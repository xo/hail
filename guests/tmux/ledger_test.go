//go:build !tinygo && !js && !wasip1

package tmux_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

var (
	fullHash  = regexp.MustCompile(`^[0-9a-f]{40}$`)
	shortHash = regexp.MustCompile(`^[0-9a-f]{7,40}$`)
	isoDate   = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}$`)
)

// readTSV reads the rows of a file of tab-separated values, and checks its
// header.
func readTSV(t *testing.T, path, header string) [][]string {
	t.Helper()
	lines := strings.Split(strings.TrimSuffix(read(t, path), "\n"), "\n")
	header = strings.ReplaceAll(header, " ", "\t")
	if lines[0] != header {
		t.Fatalf("%s: expected the header %q, got: %q", path, header, lines[0])
	}
	rows := make([][]string, 0, len(lines)-1)
	for i, line := range lines[1:] {
		cols := strings.Split(line, "\t")
		if want := strings.Count(header, "\t") + 1; len(cols) != want {
			t.Fatalf("%s:%d: expected %d columns, got: %d", path, i+2, want, len(cols))
		}
		rows = append(rows, cols)
	}
	return rows
}

// TestTheLedgerIsComplete holds D101. A gap in the ledger is a change of
// upstream that nobody looked at. The comparison with upstream needs the
// checkout. The form of each line is checked everywhere.
func TestTheLedgerIsComplete(t *testing.T) {
	t.Parallel()
	ups := readTSV(t, filepath.Join("docs", "upstream", "upstreams.tsv"),
		"repository url checkout ports tmux policy base matched")
	if len(ups) != 1 || ups[0][0] != "tmux" {
		t.Fatalf("expected the one upstream tmux, got: %q", ups)
	}
	checkout, base, matched := ups[0][2], ups[0][6], ups[0][7]
	if !fullHash.MatchString(base) {
		t.Fatalf("the base %q is not a full hash", base)
	}
	path := filepath.Join("docs", "upstream", "tmux.tsv")
	rows := readTSV(t, path, "upstream date status tmux note")
	line := make(map[string]int, len(rows))
	pending := 0
	for i, r := range rows {
		n := i + 2
		hash, date, status, port, note := r[0], r[1], r[2], r[3], r[4]
		if !fullHash.MatchString(hash) || line[hash] != 0 {
			t.Errorf("%s:%d: %q is not a full hash, or is there twice", path, n, hash)
		}
		line[hash] = n
		if !isoDate.MatchString(date) {
			t.Errorf("%s:%d: the date %q is not YYYY-MM-DD", path, n, date)
		}
		switch status {
		case "pending":
			if pending == 0 {
				pending = n
			}
		case "ported", "not-applicable":
		default:
			t.Errorf("%s:%d: the status %q is not pending, ported or not-applicable", path, n, status)
		}
		if port != "" && (status != "ported" || !shortHash.MatchString(port)) {
			t.Errorf("%s:%d: only a ported line names a commit, by its hash, got: %q", path, n, port)
		}
		if strings.TrimSpace(note) == "" {
			t.Errorf("%s:%d: the note is empty", path, n)
		}
	}
	if matched != "" && matched != base {
		switch n := line[matched]; {
		case n == 0:
			t.Errorf("matched is %s, which is not in the ledger", matched)
		case pending != 0 && pending <= n:
			t.Errorf("matched is %s, and line %d of the ledger is still pending", matched, pending)
		}
	}
	if len(rows) == 0 {
		return
	}
	if _, err := os.Stat(filepath.Join(checkout, ".git")); err != nil {
		t.Skipf("no checkout in %s, so the ledger is not compared with upstream", checkout)
	}
	// A later merge can bring commits with an earlier date, so the order of
	// git log changes. The set of the commits does not, and a parent always
	// comes before its child.
	last := rows[len(rows)-1][0]
	out, err := exec.Command("git", "-C", checkout, "rev-list", "--parents", base+".."+last).Output()
	if err != nil {
		t.Fatalf("listing %s..%s: %v. Fetch the checkout", base, last, err)
	}
	want := strings.Split(strings.TrimSpace(string(out)), "\n")
	if len(want) != len(rows) {
		t.Errorf("%s has %d lines, and upstream has %d commits", path, len(rows), len(want))
	}
	for _, l := range want {
		hashes := strings.Fields(l)
		n := line[hashes[0]]
		if n == 0 {
			t.Errorf("%s does not hold commit %s", path, hashes[0])
			continue
		}
		for _, p := range hashes[1:] {
			if line[p] > n {
				t.Errorf("%s:%d: commit %s comes before its parent %s", path, n, hashes[0], p)
			}
		}
	}
}

// read returns the content of the file at path.
func read(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}
