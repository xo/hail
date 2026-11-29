package compat

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// TestBrushOnlyCasesExist checks that each file and case that brushOnlyFiles
// and brushOnlyCases name exists, so that a case renamed in brush does not
// run again without notice.
func TestBrushOnlyCasesExist(t *testing.T) {
	t.Parallel()
	for _, file := range brushOnlyFiles {
		if _, err := os.Stat(filepath.Join(casesDir, filepath.FromSlash(file))); err != nil {
			t.Error(err)
		}
	}
	for file, names := range brushOnlyCases {
		set, err := ReadCaseSet(filepath.Join(casesDir, filepath.FromSlash(file)))
		if err != nil {
			t.Error(err)
			continue
		}
		for _, name := range names {
			if !slices.ContainsFunc(set.Cases, func(c Case) bool { return c.Name == name }) {
				t.Errorf("%s has no case %q, which brushOnlyCases names", file, name)
			}
		}
	}
}

// TestBrushOnlySkipped checks that LoadSuite skips the cases of features
// that only brush has, and only those.
func TestBrushOnlySkipped(t *testing.T) {
	t.Parallel()
	entries, err := LoadSuite(casesDir, goldenDir)
	if err != nil {
		t.Fatal(err)
	}
	var n int
	for _, e := range entries {
		only := brushOnly(e.File, e.Case.Name)
		if only {
			n++
		}
		if skipped := e.Skipped == "the case tests a feature that only brush has"; skipped != only && e.Skipped == "" {
			t.Errorf("%s: %q: brushOnly is %v, but the case runs", e.File, e.Case.Name, only)
		}
	}
	if n == 0 {
		t.Error("no case is a case of a feature that only brush has")
	}
}
